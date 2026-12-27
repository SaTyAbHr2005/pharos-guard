package main

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"encoding/json/jsontext"
)

// The server turns a form into Cedar text. Its tests compare the text of each case,
// and this one asks the engine whether the text does what the form says.
func TestPoliciesOfForms(t *testing.T) {
	const root = "../../../"
	cases, err := filepath.Glob(root + "server/tests/policyforms/*.json")
	if err != nil || len(cases) < 20 {
		t.Fatalf("%d cases, %v", len(cases), err)
	}
	read := func(path string) []byte {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	allow := read(root + "policies/builtin/base.allow.cedar")
	for _, path := range cases {
		name := strings.TrimSuffix(filepath.Base(path), ".json")
		t.Run(name, func(t *testing.T) {
			var one struct {
				Cedar []string       `json:"cedar"`
				Tests jsontext.Value `json:"tests"`
			}
			if err := json.Unmarshal(read(path), &one); err != nil {
				t.Fatal(err)
			}
			policies, questions := t.TempDir(), t.TempDir()
			for file, data := range map[string][]byte{
				filepath.Join(policies, "base.allow.cedar"):       allow,
				filepath.Join(policies, "company."+name+".cedar"): []byte(strings.Join(one.Cedar, "\n") + "\n"),
				filepath.Join(questions, "company."+name+".json"): one.Tests,
				filepath.Join(questions, "base.allow.json"):       one.Tests, // the runner wants some
			} {
				if err := os.WriteFile(file, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			if err := testPolicies(policies, questions, &out); err != nil {
				t.Fatalf("%v\n%s", err, &out)
			}
		})
	}
}
