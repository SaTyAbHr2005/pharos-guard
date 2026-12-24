package edge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudecode"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// TestMain keeps every test away from the real settings of an agent.
func TestMain(m *testing.M) {
	os.Exit(func() int {
		folder, err := os.MkdirTemp("", "pharos-agents-")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(folder)
		os.Setenv("CLAUDE_CONFIG_DIR", folder)
		return m.Run()
	}())
}

// started is a session that starts with this version of the agent.
func started(t *testing.T, version string) contracts.Action {
	action := moment(t, newID(t, "ses"), "agent_startup")
	action.Agent.Version = &version
	return action
}

// pretendProgram is a file that hooks can name.
func pretendProgram(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pharos-edge.exe")
	if err := os.WriteFile(path, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestChangesOfAConnector(t *testing.T) {
	s := start(t, nil)
	settings := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Dir(settings))
	look := func(e *Edge, want string) {
		t.Helper()
		before, err := s.store.Health(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := e.noteConnectors(t.Context()); err != nil {
			t.Fatal(err)
		}
		after, err := s.store.Health(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if want == "" {
			if after.LastSequence != before.LastSequence {
				t.Errorf("an event too much: %s", s.newest(t).Details)
			}
			return
		}
		event := s.newest(t)
		if after.LastSequence != before.LastSequence+1 || event.EventType != "connector_changed" || string(event.Details) != want {
			t.Errorf("%d events more, the newest is %s %s", after.LastSequence-before.LastSequence, event.EventType, event.Details)
		}
	}
	look(s.Edge, "")
	record, err := claudecode.Layout.Install(settings, pretendProgram(t))
	if err != nil {
		t.Fatal(err)
	}
	look(s.Edge, `{"connector":"claude_code","change":"installed","protection_level":"partly_protected"}`)
	look(s.Edge, "")
	again, err := New(s.files, s.store, os.Args[0], s.Edge.log)
	if err != nil {
		t.Fatal(err)
	}
	look(again, "") // it was recorded before the restart
	if err := claudecode.Layout.Uninstall(settings, &record); err != nil {
		t.Fatal(err)
	}
	look(again, `{"connector":"claude_code","change":"removed","protection_level":"monitor_only"}`)
	look(again, "")
}

func TestOldVersions(t *testing.T) {
	s := start(t, nil)
	if verdict := s.decide(t, started(t, "2.1.357")); verdict.Message != nil {
		t.Errorf("a new version: %+v", verdict.Message)
	}
	verdict := s.decide(t, started(t, "2.1.331"))
	if verdict.Decision != "allow" || verdict.Message == nil || !strings.Contains(verdict.Message.What, "too old") {
		t.Errorf("an old version: %+v", verdict)
	}
	if status := s.connectorStatus(); len(status) != 0 {
		t.Errorf("a connector that is not installed: %+v", status)
	}
	settings := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Dir(settings))
	if _, err := claudecode.Layout.Install(settings, pretendProgram(t)); err != nil {
		t.Fatal(err)
	}
	status := s.connectorStatus()
	if len(status) != 1 || status[0].Scope != "user" || status[0].OldestVersion == nil || *status[0].OldestVersion != "2.1.331" {
		t.Errorf("the status is %+v", status)
	}
}
