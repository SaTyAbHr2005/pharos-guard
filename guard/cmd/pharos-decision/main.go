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
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	defaultAddress = "127.0.0.1:47616"
	maxBundle      = 16 << 20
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
	server := &http.Server{
		Addr: address, Handler: handler(token, slog.New(slog.NewTextHandler(out, nil))),
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 60 * time.Second,
		IdleTimeout: time.Minute, MaxHeaderBytes: 8 << 10,
		// Its messages can hold parts of a request.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	limited, cancel := context.WithTimeout(context.Background(), shutdownTime)
	defer cancel()
	return server.Shutdown(limited)
}

func handler(token string, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/bundles/check", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBundle))
		if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
			answer(w, http.StatusRequestEntityTooLarge, problem{"The bundle is too large.", http.StatusRequestEntityTooLarge})
			return
		}
		if err != nil {
			answer(w, http.StatusBadRequest, problem{"The bundle could not be read.", http.StatusBadRequest})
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
	return []string{}, engine.Words()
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
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(data) // the caller is gone when this fails
}
