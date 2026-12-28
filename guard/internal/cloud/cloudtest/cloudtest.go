// Package cloudtest prepares a real PostgreSQL for tests. Only tests use it.
package cloudtest

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Setting names the address of an own database for tests, with a user that may make
// roles. Everything in the schema of a test is deleted.
const Setting = "PHAROS_TEST_POSTGRES"

// Open makes empty tables. It returns the owner, and the address for the role of the
// program. Without the setting, the test is skipped.
func Open(t testing.TB) (owner *pgx.Conn, address string) {
	t.Helper()
	given := os.Getenv(Setting)
	if given == "" {
		t.Skip(Setting + " is not set")
	}
	place, err := url.Parse(given)
	if err != nil || !strings.Contains(place.Path, "test") {
		t.Fatal("the name of the database has to say that it is for tests")
	}
	_, file, _, _ := runtime.Caller(0)
	text, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "testdata", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if owner, err = pgx.Connect(ctx, given); err != nil {
		t.Fatal("the test database cannot be reached")
	}
	// Two tests, also of two programs, never share a name.
	name := "cloud_test_" + time.Now().Format("150405") + "_" + strings.ToLower(rand.Text()[:8])
	run := func(ctx context.Context, sql string) {
		t.Helper()
		if _, err := owner.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	run(ctx, "CREATE ROLE "+name+" NOLOGIN NOSUPERUSER NOBYPASSRLS")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		defer owner.Close(ctx)
		for _, sql := range []string{"DROP SCHEMA IF EXISTS " + name + " CASCADE", "DROP ROLE " + name} {
			if _, err := owner.Exec(ctx, sql); err != nil {
				t.Error(err)
			}
		}
	})
	run(ctx, "CREATE SCHEMA "+name)
	run(ctx, "SET search_path = "+name)
	// Without values, one message can hold many statements.
	if _, err := owner.PgConn().Exec(ctx, strings.NewReplacer("{schema}", name, "{role}", name).Replace(string(text))).ReadAll(); err != nil {
		t.Fatal(err)
	}
	query := place.Query()
	query.Set("options", "-c role="+name+" -c search_path="+name)
	place.RawQuery = strings.ReplaceAll(query.Encode(), "+", "%20") // the driver does not read a plus as a space
	return owner, place.String()
}
