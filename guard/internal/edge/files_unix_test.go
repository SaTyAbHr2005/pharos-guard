//go:build !windows

package edge

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
)

// Opening a pipe waits for somebody who writes, so it is never opened.
func TestAPipeIsNoFile(t *testing.T) {
	s := start(t, nil)
	o := office{setup: s, folder: t.TempDir(), session: newID(t, "ses")}
	if err := syscall.Mkfifo(filepath.Join(o.folder, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"cat pipe", "tar czf x.tgz ."} {
		action := o.shell(t, command)
		if _, err := s.filesOf(t.Context(), *action.Tool, effectsOf(s.rules.Load().analyser, "test", *action.Tool)); !errors.Is(err, errHashFile) {
			t.Errorf("%s: %v", command, err)
		}
	}
}
