package local

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/words"
)

func newKey(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return key, base64.StdEncoding.EncodeToString(public)
}

func newServer(t *testing.T, signing ...string) Server {
	t.Helper()
	key, _ := newKey(t)
	server := Server{Address: "https://pharos.example.com", Groups: []string{"finance"}, SigningKeys: signing, Key: key}
	for prefix, into := range map[string]*string{"ten": &server.TenantID, "usr": &server.UserID, "dev": &server.DeviceID} {
		id, err := ids.New(prefix)
		if err != nil {
			t.Fatal(err)
		}
		*into = id
	}
	return server
}

func newBundle(t *testing.T, tenant string, version int64, names []string, key ed25519.PrivateKey) []byte {
	t.Helper()
	policies, err := decision.BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(contracts.Bundle{
		SchemaVersion: contracts.Version, TenantID: tenant, BundleVersion: version, CreatedAt: "2026-12-24T10:00:00.000Z",
		SigningKeys: names, Policies: policies[:2],
		Settings: contracts.Settings{
			TrustedDomains: []string{"example.com"}, PathLabels: []contracts.PathLabel{}, MCPTools: []contracts.MCPTool{},
			DetectorTimeoutMS: 250, ApprovalRequestHours: 1, ApprovalUseHours: 1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := envelope.Seal(envelope.Bundle, "", payload, key)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestEnrolledFiles(t *testing.T) {
	folder := filepath.Join(t.TempDir(), ".pharos")
	before, err := Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	signer, name := newKey(t)
	server, fingerprint := newServer(t, name), bytes.Repeat([]byte{7}, 32)
	if err := SaveNote(folder, LevelsNote, []byte(`{"codex":"partly_protected"}`)); err != nil {
		t.Fatal(err)
	}
	if err := Enroll(folder, server, fingerprint); err != nil {
		t.Fatal(err)
	}
	if levels, err := ReadNote(folder, LevelsNote); err != nil || levels != nil {
		t.Errorf("the server would never hear of the connectors: %s, %v", levels, err)
	}
	// The language belongs to the person, also on a device of a company.
	path := filepath.Join(folder, "settings.json")
	chosen := words.Languages()[len(words.Languages())-1]
	write(t, path, strings.Replace(read(t, path), `"port"`, `"language": "`+chosen+`", "port"`, 1))
	files, err := Read(folder)
	if err != nil {
		t.Fatal(err)
	}
	if files.Language != chosen || files.ForCaller().Language != chosen {
		t.Errorf("the language is %q", files.Language)
	}
	if files.DeviceID != server.DeviceID || files.TenantID() != server.TenantID || !bytes.Equal(files.FingerprintKey, fingerprint) ||
		!files.Server.Key.Equal(server.Key) || files.Actor().UserID != server.UserID || files.Actor().IdentitySource != "enrolled" {
		t.Errorf("got %+v", files.Actor())
	}
	if len(files.Policies) != len(before.Policies) || files.BundleVersion != 0 {
		t.Error("before the first bundle, the own policies count")
	}
	for _, note := range []string{"server.json", "server-keys.json"} {
		data, err := os.ReadFile(filepath.Join(folder, note))
		if err != nil || bytes.Contains(data, []byte(base64.StdEncoding.EncodeToString(server.Key.Seed()))) && protection == "dpapi" {
			t.Errorf("%s: %v", note, err)
		}
	}

	bundle, err := server.CheckBundle(newBundle(t, server.TenantID, 5, []string{name}, signer), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveBundle(folder, &server, bundle); err != nil {
		t.Fatal(err)
	}
	if files, err = Read(folder); err != nil {
		t.Fatal(err)
	}
	if files.BundleVersion != 5 || len(files.Policies) != 2 || !slices.Equal(files.Settings.TrustedDomains, []string{"example.com"}) || files.Port != before.Port {
		t.Errorf("got version %d, %d policies, %v", files.BundleVersion, len(files.Policies), files.Settings)
	}
	caller, err := ReadForCaller(folder)
	if err != nil {
		t.Fatal(err)
	}
	if got := caller.ForCaller().Settings.TrustedDomains; !slices.Equal(got, []string{"example.com"}) {
		t.Errorf("a caller knows %v", got)
	}

	// Somebody changes a file. The edge must not start with other policies.
	path = filepath.Join(folder, "bundle.json")
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(path, bytes.Replace(data, []byte(`"payload":"e`), []byte(`"payload":"f`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(folder); err == nil || !strings.Contains(err.Error(), "bundle.json") {
		t.Errorf("a changed bundle: %v", err)
	}
	if got := caller.ForCaller().Settings; got.TrustedDomains != nil {
		t.Errorf("with a changed bundle, a caller knows %v", got)
	}
	if err := os.WriteFile(filepath.Join(folder, "server.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(folder); err == nil {
		t.Error("a damaged server.json must stop the edge")
	}
}

func TestCheckBundle(t *testing.T) {
	first, firstName := newKey(t)
	second, secondName := newKey(t)
	server := newServer(t, firstName)
	stranger, strangerName := newKey(t)
	make := func(version int64, names []string, key ed25519.PrivateKey) []byte {
		return newBundle(t, server.TenantID, version, names, key)
	}
	for name, test := range map[string]struct {
		data []byte
		want string // in the error
	}{
		"right":                       {make(8, []string{firstName}, first), ""},
		"a new key is announced":      {make(8, []string{firstName, secondName}, first), ""},
		"the same number":             {make(7, []string{firstName}, first), "not newer"},
		"an older number":             {make(6, []string{firstName}, first), "not newer"},
		"a bad signature":             {make(8, []string{strangerName}, stranger), "trusts"},
		"another company":             {newBundle(t, newServer(t).TenantID, 8, []string{firstName}, first), "another company"},
		"it does not name its signer": {make(8, []string{secondName}, first), "names"},
		"not an envelope":             {[]byte("{}"), "envelope"},
	} {
		bundle, err := server.CheckBundle(test.data, 7)
		if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
			t.Errorf("%s: %v", name, err)
		}
		if (bundle == nil) == (test.want == "") {
			t.Errorf("%s: got %v", name, bundle)
		}
	}
	// After the change, the new key counts and the old one alone does not.
	server.SigningKeys = []string{secondName}
	if _, err := server.CheckBundle(make(9, []string{secondName}, second), 8); err != nil {
		t.Error(err)
	}
	if _, err := server.CheckBundle(make(9, []string{firstName}, first), 8); err == nil {
		t.Error("the old key still counts")
	}
}

func TestStrangeAnswers(t *testing.T) {
	folder := filepath.Join(t.TempDir(), ".pharos")
	if _, err := Open(folder); err != nil {
		t.Fatal(err)
	}
	_, name := newKey(t)
	for what, change := range map[string]func(*Server){
		"no signing key":  func(s *Server) { s.SigningKeys = nil },
		"a wrong company": func(s *Server) { s.TenantID = "ten_local" },
		"a wrong person":  func(s *Server) { s.UserID = s.DeviceID },
		"no groups":       func(s *Server) { s.Groups = nil },
		"no key":          func(s *Server) { s.Key = nil },
	} {
		server := newServer(t, name)
		change(&server)
		if err := Enroll(folder, server, bytes.Repeat([]byte{7}, 32)); err == nil {
			t.Errorf("%s was accepted", what)
		}
	}
	if server, _, err := ReadServer(folder, true); server != nil || err != nil {
		t.Errorf("something was kept: %v, %v", server, err)
	}
}

// A device that was away while the server changed its key has to be able to
// enrol again.
func TestEnrolmentAfterTheKeyChanged(t *testing.T) {
	folder := filepath.Join(t.TempDir(), ".pharos")
	if _, err := Open(folder); err != nil {
		t.Fatal(err)
	}
	old, oldName := newKey(t)
	_, newName := newKey(t)
	server, fingerprint := newServer(t, oldName), bytes.Repeat([]byte{7}, 32)
	bundle, err := server.CheckBundle(newBundle(t, server.TenantID, 5, []string{oldName}, old), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := Enroll(folder, server, fingerprint); err != nil {
		t.Fatal(err)
	}
	if err := SaveBundle(folder, &server, bundle); err != nil {
		t.Fatal(err)
	}
	if err := Enroll(folder, server, fingerprint); err != nil {
		t.Fatal(err)
	}
	if files, err := Read(folder); err != nil || files.BundleVersion != 5 {
		t.Errorf("with the same key, the policies stay: %v", err)
	}
	server.SigningKeys = []string{newName}
	if err := Enroll(folder, server, fingerprint); err != nil {
		t.Fatal(err)
	}
	if files, err := Read(folder); err != nil || files.BundleVersion != 0 {
		t.Errorf("with a new key: %v", err)
	}
}
