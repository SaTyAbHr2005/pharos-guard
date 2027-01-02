package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"log"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/cloud"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudeenterprise"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/entra"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

const (
	defaultVendorAddress = "127.0.0.1:47607"
	vendorPath           = "/claude-enterprise/"
	maxVendorBody        = claudeenterprise.MaxBody
	defaultMemory        = 512 // MiB for all bodies together
	largeBody            = 8 << 20
	smallBody            = 1 << 20
	firstBytes           = 64 << 10 // memory for a body before anything of it is there
	leastMemory          = 96       // MiB, so that the largest body fits into its part
	memoryWait           = 2 * time.Second
	answerTime           = 9 * time.Second // the vendor never waits longer than 10
	vendorFileTime       = 5 * time.Second // between two looks at the vendor file
	maxVendorFile        = 4 << 20
	maxSecrets           = 3
)

// vendorAccess is what one company has agreed with a vendor.
type vendorAccess struct {
	organization string // empty when it does not matter
	secrets      [][]byte
	header       string // empty without an own header
	value        [sha256.Size]byte

	studio *entra.Rules // nil without Copilot Studio
}

// vendorFile holds the companies of the file. A broken file changes nothing.
type vendorFile struct {
	path   string
	log    *slog.Logger
	last   []byte
	access atomic.Pointer[map[string]vendorAccess]
}

func openVendorFile(path string, log *slog.Logger) (*vendorFile, error) {
	file := &vendorFile{path: path, log: log}
	data, err := file.read()
	if err != nil {
		return nil, err
	}
	access, err := readVendors(data)
	if err != nil {
		return nil, err
	}
	file.last = data
	file.access.Store(&access)
	return file, nil
}

func (f *vendorFile) read() ([]byte, error) {
	file, err := os.Open(f.path)
	if err != nil {
		return nil, errors.New("the vendor file cannot be opened")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxVendorFile+1))
	if err != nil || len(data) > maxVendorFile {
		return nil, errors.New("the vendor file cannot be read, or it is too large")
	}
	return data, nil
}

// look reads the file again when it has changed. It returns the companies when they are new.
func (f *vendorFile) look() []string {
	data, err := f.read()
	if err == nil && bytes.Equal(data, f.last) {
		return nil
	}
	if err != nil {
		data = nil // it is only logged once, and looked at again when it is back
		if f.last == nil {
			return nil
		}
	}
	f.last = data
	var access map[string]vendorAccess
	if err == nil {
		access, err = readVendors(data)
	}
	if err != nil {
		f.log.Error("the vendor file was refused, so nothing changes", "error", err)
		return nil
	}
	f.access.Store(&access)
	f.log.Info("the vendor file was read again", "companies", len(access))
	return f.companies()
}

func (f *vendorFile) companies() []string { return slices.Sorted(maps.Keys(*f.access.Load())) }

func (f *vendorFile) watch(ctx context.Context, changed func([]string)) {
	ticker := time.NewTicker(vendorFileTime)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if companies := f.look(); companies != nil {
				changed(companies)
			}
		}
	}
}

// readVendors never repeats a part of the file, because it holds secrets.
func readVendors(data []byte) (map[string]vendorAccess, error) {
	var file map[string]struct {
		Enterprise *struct {
			Organization *string  `json:"organization"`
			Secrets      []string `json:"signing_secrets"`
			Header       *struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"header"`
		} `json:"claude_enterprise"`
		Studio *struct {
			Tenant    string   `json:"tenant"`
			Audiences []string `json:"audiences"`
			Apps      []string `json:"apps"`
		} `json:"copilot_studio"`
	}
	if json.Unmarshal(data, &file, json.RejectUnknownMembers(true)) != nil || file == nil {
		return nil, errors.New("the vendor file does not have the right form")
	}
	found := map[string]vendorAccess{}
	for tenant, one := range file {
		if !strings.HasPrefix(tenant, "ten_") || !ids.Valid(tenant) {
			return nil, errors.New("the vendor file names something that is no company")
		}
		var access vendorAccess
		if one.Studio != nil {
			rules, err := studioRules(one.Studio.Tenant, one.Studio.Audiences, one.Studio.Apps)
			if err != nil {
				return nil, err
			}
			access.studio = rules
		}
		from := one.Enterprise
		if from == nil {
			found[tenant] = access
			continue
		}
		if len(from.Secrets) == 0 || len(from.Secrets) > maxSecrets {
			return nil, errors.New("a company in the vendor file needs 1 to 3 signing secrets")
		}
		for _, text := range from.Secrets {
			secret, err := claudeenterprise.ParseSecret(text)
			if err != nil {
				return nil, errors.New("a signing secret in the vendor file is wrong")
			}
			access.secrets = append(access.secrets, secret)
		}
		if from.Organization != nil {
			if access.organization = *from.Organization; access.organization == "" {
				return nil, errors.New("an organization in the vendor file is empty. Without one, use null")
			}
		}
		if from.Header != nil {
			if from.Header.Name == "" || from.Header.Value == "" || strings.ContainsAny(from.Header.Name, " \t\r\n:") {
				return nil, errors.New("a header in the vendor file is wrong")
			}
			access.header, access.value = from.Header.Name, sha256.Sum256([]byte(from.Header.Value))
		}
		found[tenant] = access
	}
	return found, nil
}

// vendors is the part of the program that the internet can reach (D-076).
type vendors struct {
	core   *cloud.Core
	studio *cloud.Core // for Copilot Studio
	tokens *entra.Checker
	file   *vendorFile
	small  *semaphore.Weighted // bytes of the bodies up to smallBody, and of the start of every other one
	memory *semaphore.Weighted // bytes of the larger ones. They can fill only their own part
	large  chan struct{}       // holds one thing for each large body that is signed, so that they never keep all processors busy
	log    *slog.Logger
	clock  func() time.Time
}

var enterprise = cloud.Connector{
	ID: claudeenterprise.ID, Vendor: "anthropic", HowToGoOn: claudeenterprise.HowToGoOn, Pace: cloud.Calm,
}

// watched never asks. Its records are read afterwards, so nobody can be told how to go on.
var watched = cloud.Connector{
	ID: "chatgpt_logs", Vendor: "openai", HowToGoOn: func(string) string { return "" }, Pace: cloud.Calm, Watched: true,
}

// openCore gets everything ready that needs the settings for one vendor.
func openCore(connector cloud.Connector, setting func(string) string, log *slog.Logger) (*cloud.Core, *cloud.Database, error) {
	keys, err := envelope.Keys(strings.FieldsFunc(setting("PHAROS_SIGNING_KEYS"), func(r rune) bool { return r == ',' || r == ' ' }))
	if err != nil {
		return nil, nil, errors.New("PHAROS_SIGNING_KEYS is wrong")
	}
	secret, err := base64.StdEncoding.DecodeString(setting("PHAROS_VENDOR_FINGERPRINT_KEY"))
	if err != nil || len(secret) != 32 {
		return nil, nil, errors.New("PHAROS_VENDOR_FINGERPRINT_KEY has to be 32 bytes in base64")
	}
	server, err := cloud.NewServer(setting("PHAROS_API_URL"), setting("PHAROS_VENDOR_TOKEN"))
	if err != nil {
		return nil, nil, err
	}
	database, err := cloud.Open(setting("PHAROS_VENDOR_DATABASE_URL"), connector.ID)
	if err != nil {
		return nil, nil, err
	}
	core, err := cloud.New(cloud.Options{
		Connector: connector, Database: database, Server: server, SigningKeys: keys, FingerprintKey: secret, Log: log,
	})
	if err != nil {
		database.Close()
		return nil, nil, err
	}
	return core, database, nil
}

func newVendors(core, studio *cloud.Core, tokens *entra.Checker, file *vendorFile, megabytes string, log *slog.Logger) (*vendors, error) {
	most := defaultMemory
	if megabytes != "" {
		var err error
		if most, err = strconv.Atoi(megabytes); err != nil || most < leastMemory || most > 1<<20 {
			return nil, errors.New("PHAROS_VENDOR_MEMORY_MB has to be a number from 96 on")
		}
	}
	all := int64(most) << 20
	return &vendors{core, studio, tokens, file, semaphore.NewWeighted(all / 4), semaphore.NewWeighted(all - all/4), make(chan struct{}, max(runtime.GOMAXPROCS(0)/4, 1)), log, time.Now}, nil
}

// server has limits of its own and shares nothing with the inner address.
func (v *vendors) server(address string) *http.Server {
	if address == "" {
		address = defaultVendorAddress
	}
	return &http.Server{
		Addr: address, Handler: v,
		// A body that comes slowly holds memory, and the vendor gives up after 10 seconds.
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 25 * time.Second,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10,
		ErrorLog: log.New(io.Discard, "", 0), // its messages can hold parts of a request
	}
}

func (v *vendors) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.URL.Path == "/health/live" && r.Method == http.MethodGet {
		answer(w, http.StatusOK, struct {
			Status string `json:"status"`
		}{"ok"})
		return
	}
	if rest, ok := strings.CutPrefix(r.URL.Path, studioPath); ok {
		v.serveStudio(w, r, rest)
		return
	}
	tenant, ok := strings.CutPrefix(r.URL.Path, vendorPath)
	access, known := (*v.file.access.Load())[tenant]
	if !ok || !known || len(access.secrets) == 0 || r.Method != http.MethodPost {
		refuse(w, http.StatusNotFound)
		return
	}
	started := false
	defer func() {
		if recover() != nil {
			v.log.Error("a vendor request failed in an unexpected way", "company", tenant)
			v.core.Refused(tenant)
			if !started {
				refuse(w, http.StatusServiceUnavailable)
			}
		}
	}()
	result, status := v.answer(r, tenant, access)
	if status != http.StatusOK {
		v.core.Refused(tenant)
		if status == http.StatusRequestEntityTooLarge || status == http.StatusUnauthorized {
			w.Header().Set("Connection", "close") // the rest of the body is not read
		}
		refuse(w, status)
		return
	}
	body := claudeenterprise.Allow()
	if !result.Allow {
		body = claudeenterprise.Deny(result.Reason, result.Reference)
	}
	started = true
	secure(w, "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	_ = http.NewResponseController(w).Flush()
	if result.After != nil {
		result.After()
	}
}

// answer goes through the checks of docs/contracts.md in their order. The status says
// why there is no verdict.
func (v *vendors) answer(r *http.Request, tenant string, access vendorAccess) (cloud.Answer, int) {
	none := cloud.Answer{}
	if access.header != "" {
		values := r.Header.Values(access.header)
		got := sha256.Sum256([]byte(strings.Join(values, "\x00")))
		if len(values) != 1 || subtle.ConstantTimeCompare(got[:], access.value[:]) != 1 {
			return none, http.StatusUnauthorized
		}
	}
	headers, ok := signatureOf(r.Header)
	if !ok || headers.Check(v.clock()) != nil {
		return none, http.StatusUnauthorized
	}

	// Nothing of the body was read until here.
	if r.ContentLength > maxVendorBody {
		return none, http.StatusRequestEntityTooLarge
	}
	body, free, status := v.read(r.Context(), r, maxVendorBody)
	defer free()
	if status != http.StatusOK {
		return none, status
	}
	if headers.Verify(access.secrets, body) != nil {
		return none, http.StatusUnauthorized
	}
	// Only a signed body can take one of these places. Otherwise a stranger could keep all of them.
	if len(body) > largeBody {
		waiting, cancel := context.WithTimeout(r.Context(), memoryWait)
		defer cancel()
		select {
		case v.large <- struct{}{}:
			defer func() { <-v.large }()
		case <-waiting.Done():
			return none, http.StatusServiceUnavailable
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), answerTime)
	defer cancel()
	frame, err := claudeenterprise.ReadFrame(body)
	if errors.Is(err, claudeenterprise.ErrDeep) {
		// An agent can write this into a call. A failure could let the request through.
		result, err := v.core.Unreadable(ctx, tenant, headers.ID, "It is nested too deeply to be checked.")
		if err != nil {
			return none, http.StatusConflict
		}
		return result, http.StatusOK
	}
	if err != nil {
		if v.core.Repeated(ctx, tenant, headers.ID) {
			return none, http.StatusConflict
		}
		return none, http.StatusUnprocessableEntity
	}
	if frame.RequestID != headers.ID || access.organization != "" && frame.Organization != access.organization {
		return none, http.StatusUnauthorized
	}
	result, err := v.core.Decide(ctx, tenant, frame)
	switch {
	case errors.Is(err, cloud.ErrRepeated):
		return none, http.StatusConflict
	case err != nil:
		return none, http.StatusServiceUnavailable
	}
	return result, http.StatusOK
}

// signatureOf refuses a header that is there twice, because two programs could read two
// different values.
func signatureOf(header http.Header) (claudeenterprise.Headers, bool) {
	var values [3]string
	for i, name := range []string{"Webhook-Id", "Webhook-Timestamp", "Webhook-Signature"} {
		found := header.Values(name)
		if len(found) != 1 || found[0] == "" {
			return claudeenterprise.Headers{}, false
		}
		values[i] = found[0]
	}
	return claudeenterprise.Headers{ID: values[0], Timestamp: values[1], Signature: values[2]}, true
}

// read takes memory only for what has arrived, and not for what a header promises. Only
// who has sent the first smallBody gets the memory for the rest, all at once. The caller
// has to call free.
func (v *vendors) read(ctx context.Context, r *http.Request, most int64) (body []byte, free func(), status int) {
	if r.ContentLength > most {
		return nil, func() {}, http.StatusRequestEntityTooLarge
	}
	if r.ContentLength >= 0 {
		most = r.ContentLength
	}
	pool, held := v.small, int64(0)
	free = func() { pool.Release(held) }
	take := func(from *semaphore.Weighted, count int64) bool {
		waiting, cancel := context.WithTimeout(ctx, memoryWait)
		defer cancel()
		return from.Acquire(waiting, count) == nil
	}
	for {
		room := min(max(4*held, firstBytes), most)
		if room > smallBody && held < smallBody {
			room = smallBody
		}
		if room <= smallBody {
			if !take(pool, room-held) {
				return nil, free, http.StatusServiceUnavailable
			}
		} else if room = most; take(v.memory, room) {
			pool.Release(held)
			pool = v.memory
		} else {
			return nil, free, http.StatusServiceUnavailable
		}
		held = room
		larger := make([]byte, room)
		had := copy(larger, body)
		count, err := io.ReadFull(r.Body, larger[had:])
		body = larger[:had+count]
		if ended := err == io.EOF || err == io.ErrUnexpectedEOF; ended && r.ContentLength < 0 {
			return body, free, http.StatusOK
		} else if err != nil {
			return nil, free, http.StatusUnprocessableEntity // the rest never came
		}
		if held < most {
			continue
		}
		if r.ContentLength < 0 {
			if more, _ := io.ReadFull(r.Body, make([]byte, 1)); more > 0 {
				return nil, free, http.StatusRequestEntityTooLarge
			}
		}
		return body, free, http.StatusOK
	}
}

var refusals = map[int]string{
	http.StatusUnauthorized:          "The request is not signed as agreed.",
	http.StatusNotFound:              "There is nothing here.",
	http.StatusConflict:              "This request was answered before.",
	http.StatusRequestEntityTooLarge: "The request is too large.",
	http.StatusUnprocessableEntity:   "The request cannot be read.",
	http.StatusServiceUnavailable:    "No answer is possible right now.",
}

func refuse(w http.ResponseWriter, status int) {
	answer(w, status, problem{refusals[status], status})
}
