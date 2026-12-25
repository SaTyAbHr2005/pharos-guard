package leaks

import (
	"encoding/json/v2"
	"os"
	"testing"
	"time"
)

// TestAnswersForTheServer writes what this check says about many texts and how
// long each one took. server/evals compares it with the check in Python.
func TestAnswersForTheServer(t *testing.T) {
	file := os.Getenv("PHAROS_COMPARE")
	if file == "" {
		t.Skip("only for server/evals")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	if err := json.Unmarshal(data, &texts); err != nil {
		t.Fatal(err)
	}
	type answer struct {
		Found []Match
		Nanos int64
	}
	answers := []answer{}
	for _, text := range texts {
		start := time.Now()
		found := Find(text)
		answers = append(answers, answer{append([]Match{}, found...), time.Since(start).Nanoseconds()})
	}
	if data, err = json.Marshal(answers); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file+".answers", data, 0o600); err != nil {
		t.Fatal(err)
	}
}
