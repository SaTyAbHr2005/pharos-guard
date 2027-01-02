// Command pharos-decision is the decision engine on the server. The Control API
// asks it, because only the engine that uses a policy can say that it is right.
package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	stdlog "log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/cloud"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/entra"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	defaultAddress = "127.0.0.1:47616"
	maxBody        = 16 << 20
	shortestToken  = 32
	shutdownTime   = 5 * time.Second
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// run serves until the context ends.
func run(ctx context.Context, setting func(string) string, out io.Writer) error {
	token, address := setting("PHAROS_DECISION_TOKEN"), setting("PHAROS_DECISION_ADDRESS")
	if len(token) < shortestToken {
		return fmt.Errorf("PHAROS_DECISION_TOKEN needs at least %d characters", shortestToken)
	}
	if address == "" {
		address = defaultAddress
	}
	log := slog.New(slog.NewTextHandler(out, nil))
	var core, studio, logs *cloud.Core // nil without vendors
	var databases []*cloud.Database
	var outer *http.Server
	work, end := context.WithCancel(context.Background())
	var background sync.WaitGroup
	defer func() {
		end()
		background.Wait()
		if core != nil {
			limited, cancel := context.WithTimeout(context.Background(), shutdownTime)
			defer cancel()
			core.Close(limited)
			studio.Close(limited)
			logs.Close(limited)
		}
		for _, one := range databases {
			one.Close()
		}
	}()
	if setting("PHAROS_VENDORS_FILE") != "" || setting("PHAROS_VENDOR_DATABASE_URL") != "" {
		first, database, err := openCore(enterprise, setting, log)
		if err != nil {
			return err
		}
		databases = append(databases, database)
		second, database, err := openCore(copilotStudio, setting, log)
		if err != nil {
			return err
		}
		databases = append(databases, database)
		third, database, err := openCore(watched, setting, log)
		if err != nil {
			return err
		}
		databases = append(databases, database)
		core, studio, logs = first, second, third
		background.Go(func() { core.Run(work) })
		background.Go(func() { studio.Run(work) })
		background.Go(func() { logs.Run(work) })
	}
	if path := setting("PHAROS_VENDORS_FILE"); path != "" {
		file, err := openVendorFile(path, log)
		if err != nil {
			return err
		}
		tokens, err := entra.New(setting("PHAROS_ENTRA_URL"))
		if err != nil {
			return err
		}
		vendors, err := newVendors(core, studio, tokens, file, setting("PHAROS_VENDOR_MEMORY_MB"), log)
		if err != nil {
			return err
		}
		outer = vendors.server(setting("PHAROS_VENDOR_ADDRESS"))
		background.Go(func() {
			vendors.know(work)
			file.watch(work, func([]string) { vendors.know(work) })
		})
	}
	server := &http.Server{
		Addr: address, Handler: handler(token, core, logs, log),
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 60 * time.Second,
		IdleTimeout: time.Minute, MaxHeaderBytes: 8 << 10,
		// Its messages can hold parts of a request.
		ErrorLog: stdlog.New(io.Discard, "", 0),
	}
	servers := []*http.Server{server}
	if outer != nil {
		servers = append(servers, outer)
	}
	failed := make(chan error, len(servers))
	for _, one := range servers {
		go func() { failed <- one.ListenAndServe() }()
	}
	var err error
	select {
	case err = <-failed: // without one of them, the program is of no use
	case <-ctx.Done():
	}
	// Who is asking just now still gets an answer.
	limited, cancel := context.WithTimeout(context.Background(), shutdownTime)
	defer cancel()
	var ending sync.WaitGroup
	for _, one := range servers {
		ending.Go(func() {
			if one.Shutdown(limited) != nil {
				_ = one.Close() // somebody is too slow
			}
		})
	}
	ending.Wait()
	return err
}

func handler(token string, core, logs *cloud.Core, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/bundles/check", func(w http.ResponseWriter, r *http.Request) {
		body, ok := read(w, r)
		if !ok {
			return
		}
		problems, words := check(body)
		// The reasons quote the policies, so only their number is logged.
		log.Info("checked a bundle", "bytes", len(body), "problems", len(problems))
		answer(w, http.StatusOK, struct {
			Problems []string         `json:"problems"`
			Policies []decision.Words `json:"policies"`
		}{problems, words})
	})
	mux.HandleFunc("GET /v1/policies/built-in", func(w http.ResponseWriter, _ *http.Request) {
		policies, err := builtIn()
		if err != nil {
			log.Error("the built-in policies cannot be read")
			answer(w, http.StatusInternalServerError, problem{"Something went wrong.", http.StatusInternalServerError})
			return
		}
		answer(w, http.StatusOK, struct {
			Policies []ourPolicy `json:"policies"`
		}{policies})
	})
	mux.HandleFunc("POST /v1/decide-again", func(w http.ResponseWriter, r *http.Request) {
		body, ok := read(w, r)
		if !ok {
			return
		}
		start := time.Now()
		result, err := decideAgain(r.Context(), body)
		if refused := (*refusal)(nil); errors.As(err, &refused) {
			log.Info("refused to decide again", "bytes", len(body))
			answer(w, http.StatusUnprocessableEntity, problem{refused.Error(), http.StatusUnprocessableEntity})
			return
		}
		if err != nil {
			log.Error("events cannot be decided again")
			answer(w, http.StatusInternalServerError, problem{"Something went wrong.", http.StatusInternalServerError})
			return
		}
		log.Info("decided again", "asked", result.Asked, "changed", len(result.Changed), "ms", time.Since(start).Milliseconds())
		answer(w, http.StatusOK, result)
	})
	for path, of := range map[string]*cloud.Core{"claude-enterprise": core, "chatgpt-logs": logs} {
		mux.HandleFunc("POST /v1/"+path+"/history", func(w http.ResponseWriter, r *http.Request) {
			if body, ok := read(w, r); ok {
				history(w, r, of, body, log)
			}
		})
	}
	want := sha256.Sum256([]byte("Bearer " + token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recover() != nil {
				log.Error("a request failed in an unexpected way")
				answer(w, http.StatusInternalServerError, problem{"Something went wrong.", http.StatusInternalServerError})
			}
		}()
		if r.Method == http.MethodGet && r.URL.Path == "/health/live" {
			answer(w, http.StatusOK, struct {
				Status string `json:"status"`
			}{"ok"})
			return
		}
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			answer(w, http.StatusUnauthorized, problem{"The token is missing or wrong.", http.StatusUnauthorized})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// read returns the body of a request, or answers that it cannot be used.
func read(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
		answer(w, http.StatusRequestEntityTooLarge, problem{"The request is too large.", http.StatusRequestEntityTooLarge})
		return nil, false
	}
	if err != nil {
		answer(w, http.StatusBadRequest, problem{"The request could not be read.", http.StatusBadRequest})
		return nil, false
	}
	return body, true
}

// ourPolicy is a policy that comes with Pharos.
type ourPolicy struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Cedar string `json:"cedar"`
}

func builtIn() ([]ourPolicy, error) {
	policies, err := decision.BuiltIn()
	if err != nil {
		return nil, err
	}
	engine, err := decision.New(policies)
	if err != nil {
		return nil, err
	}
	words, err := engine.Words()
	if err != nil {
		return nil, err
	}
	titles := map[string]string{}
	for _, one := range words {
		titles[one.ID] = one.Title
	}
	var found []ourPolicy
	for _, policy := range policies {
		found = append(found, ourPolicy{policy.ID, titles[policy.ID], policy.Cedar})
	}
	return found, nil
}

// check says why an edge would refuse this bundle. When it would not, there is no
// reason, and check returns what the policies say to people.
func check(data []byte) ([]string, []decision.Words) {
	bundle, err := contracts.Decode[contracts.Bundle](data)
	if err != nil {
		return []string{err.Error()}, []decision.Words{}
	}
	if err := local.CheckSettings(bundle.Settings); err != nil {
		return []string{err.Error()}, []decision.Words{}
	}
	engine, err := decision.New(bundle.Policies)
	if err != nil {
		return strings.Split(err.Error(), "\n"), []decision.Words{}
	}
	words, err := engine.Words()
	if err != nil {
		return []string{err.Error()}, []decision.Words{}
	}
	return []string{}, words
}

type problem struct {
	Title  string `json:"title"`
	Status int    `json:"status"`
}

func answer(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		status, data = http.StatusInternalServerError, []byte(`{"title":"Something went wrong.","status":500}`)
	}
	kind := "application/json"
	if status >= http.StatusBadRequest {
		kind = "application/problem+json"
	}
	secure(w, kind)
	w.WriteHeader(status)
	_, _ = w.Write(data) // the caller is gone when this fails
}

func secure(w http.ResponseWriter, kind string) {
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
}
