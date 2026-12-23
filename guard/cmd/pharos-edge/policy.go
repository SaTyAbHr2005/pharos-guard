package main

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
)

const maxFileSize = 1 << 20

var errTestsFailed = errors.New("a policy test failed")

// policyTest is one test in a policy test file.
type policyTest struct {
	Name  string `json:"name"`
	Given struct {
		Labels            []string             `json:"labels"`
		FindingCategories []string             `json:"finding_categories"`
		Groups            []string             `json:"groups"`
		Degraded          bool                 `json:"degraded"`
		Connector         string               `json:"connector"`
		AgentProduct      string               `json:"agent_product"`
		Tool              *contracts.EventTool `json:"tool"`
		Effects           []contracts.Effect   `json:"effects"`
		Prompt            *struct {
			Labels []string `json:"labels"`
		} `json:"prompt"`
	} `json:"given"`
	Expect struct {
		Decision  string   `json:"decision"`
		Approvers []string `json:"approvers"`
		PolicyIDs []string `json:"policy_ids"`
	} `json:"expect"`
}

// testPolicies runs every test file in a folder and prints the results. An empty
// policyFolder means the built-in policies.
func testPolicies(policyFolder, testFolder string, out io.Writer) error {
	policies, err := decision.BuiltIn()
	if policyFolder != "" {
		policies, err = readPolicies(policyFolder)
	}
	if err != nil {
		return err
	}
	engine, err := decision.New(policies)
	if err != nil {
		return err
	}
	files, err := readFolder(testFolder, ".json")
	if err != nil {
		return err
	}
	total, failed := 0, 0
	report := func(policy, name, problem string) {
		if total++; problem == "" {
			fmt.Fprintf(out, "ok      %s: %s\n", policy, name)
			return
		}
		failed++
		fmt.Fprintf(out, "FAILED  %s: %s: %s\n", policy, name, problem)
	}
	for _, policy := range policies {
		tests, err := readTests(files[policy.ID])
		if err != nil {
			return fmt.Errorf("%s.json: %w", policy.ID, err)
		}
		delete(files, policy.ID)
		for _, test := range tests {
			report(policy.ID, test.Name, test.run(engine))
		}
		report(policy.ID, "has the tests it needs", missingTest(policy.ID, tests))
	}
	for id := range files {
		return fmt.Errorf("%s.json: there is no policy with this ID", id)
	}
	fmt.Fprintf(out, "\n%d policies, %d checks, %d failed\n", len(policies), total, failed)
	if failed > 0 {
		return errTestsFailed
	}
	return nil
}

func readPolicies(folder string) ([]contracts.Policy, error) {
	files, err := readFolder(folder, ".cedar")
	if err != nil {
		return nil, err
	}
	var policies []contracts.Policy
	for id, text := range files {
		policies = append(policies, contracts.Policy{ID: id, Mode: "enforce", Cedar: string(text)})
	}
	slices.SortFunc(policies, func(a, b contracts.Policy) int { return cmp.Compare(a.ID, b.ID) })
	return policies, nil
}

// readFolder returns the content of each file by its name without the ending. A
// file with another ending is an error, because a policy that is skipped
// silently protects nobody.
func readFolder(folder, ending string) (map[string][]byte, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, entry := range entries {
		id, found := strings.CutSuffix(entry.Name(), ending)
		if !found || entry.IsDir() {
			return nil, fmt.Errorf("%s: only %s files belong in this folder", entry.Name(), ending)
		}
		file, err := os.Open(filepath.Join(folder, entry.Name()))
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(file, maxFileSize+1))
		file.Close()
		if err != nil {
			return nil, err
		}
		if len(data) > maxFileSize {
			return nil, fmt.Errorf("%s: larger than %d bytes", entry.Name(), maxFileSize)
		}
		files[id] = data
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s: no %s files found", folder, ending)
	}
	return files, nil
}

func readTests(data []byte) ([]policyTest, error) {
	if data == nil {
		return nil, nil
	}
	var tests []policyTest
	// A misspelled field would make a test useless, so it is an error here.
	if err := json.Unmarshal(data, &tests, json.RejectUnknownMembers(true)); err != nil {
		return nil, err
	}
	return tests, nil
}

// run returns what went wrong, or nothing.
func (test policyTest) run(engine *decision.Engine) string {
	given := test.Given
	question := decision.Question{
		UserID: "usr_local", Groups: given.Groups, Labels: given.Labels,
		Connector:         cmp.Or(given.Connector, "test"),
		AgentProduct:      cmp.Or(given.AgentProduct, "test"),
		FindingCategories: given.FindingCategories, Degraded: given.Degraded,
		Tool: given.Tool, Effects: given.Effects,
	}
	if given.Prompt != nil {
		question.Prompt = &decision.Prompt{Labels: given.Prompt.Labels}
	} else if question.Tool == nil {
		question.Tool = &contracts.EventTool{Kind: "other", Name: "test"}
	}
	got, want := engine.Decide(question), test.Expect
	if got.Decision == want.Decision && slices.Equal(got.Approvers, want.Approvers) && slices.Equal(got.PolicyIDs, want.PolicyIDs) {
		return ""
	}
	return fmt.Sprintf("want %s, approvers %q, policies %q, but got %s (%s), approvers %q, policies %q",
		want.Decision, want.Approvers, want.PolicyIDs, got.Decision, got.ReasonCode, got.Approvers, got.PolicyIDs)
}

func missingTest(id string, tests []policyTest) string {
	stops, lets, named := false, false, false
	for _, test := range tests {
		stops = stops || test.Expect.Decision != "allow"
		lets = lets || test.Expect.Decision == "allow"
		named = named || slices.Contains(test.Expect.PolicyIDs, id)
	}
	switch {
	case len(tests) == 0:
		return "it has no tests"
	case !stops:
		return "no test stops something"
	case !lets:
		return "no test lets something through"
	case !named:
		return "no test names this policy"
	}
	return ""
}
