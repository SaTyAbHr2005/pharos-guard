package shell

import "testing"

func TestEverydayVariables(t *testing.T) {
	for name, want := range map[string]bool{
		"GOOS": false, "CGO_ENABLED": false, "RUST_BACKTRACE": false, "PYTHONUNBUFFERED": false, "NODE_ENV": false, "CI": false,
		"GOFLAGS": true, "PATH": true, "path": true, "LD_PRELOAD": true, "NODE_OPTIONS": true, "PYTHONPATH": true,
		"GIT_SSH_COMMAND": true, "HTTPS_PROXY": true, "goos": false, "GOOSE_PATH": true, "GOROOT": true, "GOTOOLCHAIN": true,
	} {
		if got := ChangesRun(name); got != want {
			t.Errorf("%s: got %v", name, got)
		}
	}
	if _, err := Bash("GOOS=linux CGO_ENABLED=0 go build ./..."); err != nil {
		t.Errorf("an everyday command: %v", err)
	}
	if _, err := Bash("GOFLAGS=-toolexec=./x go build ./..."); err == nil {
		t.Error("GOFLAGS can start another program")
	}
}
