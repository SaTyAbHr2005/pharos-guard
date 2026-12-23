package local

import (
	"cmp"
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

const maxPolicies = 10_000

// ReadPolicies reads a folder with one policy in each file, all in enforce mode.
// It does not check the texts. That is the work of the decision engine.
func ReadPolicies(folder string) ([]contracts.Policy, error) {
	return readPolicies(folder, maxPolicies, readFile)
}

func readPolicies(folder string, most int, read func(path string, limit int64) ([]byte, error)) ([]contracts.Policy, error) {
	entries, err := list(folder, most+1)
	if err != nil {
		return nil, named(folder, err)
	}
	if len(entries) == 0 {
		return nil, named(folder, errors.New("no .cedar files found"))
	}
	if len(entries) > most {
		return nil, named(folder, fmt.Errorf("more than %d files", most))
	}
	var policies []contracts.Policy
	for _, entry := range entries {
		id, found := strings.CutSuffix(entry.Name(), ".cedar")
		if !found || entry.IsDir() {
			// A policy that is skipped silently protects nobody.
			return nil, named(entry.Name(), errors.New("only .cedar files belong in this folder"))
		}
		text, err := read(filepath.Join(folder, entry.Name()), maxFileSize)
		if err != nil {
			return nil, named(entry.Name(), err)
		}
		policies = append(policies, contracts.Policy{ID: id, Mode: "enforce", Cedar: string(text)})
	}
	slices.SortFunc(policies, func(a, b contracts.Policy) int { return cmp.Compare(a.ID, b.ID) })
	return policies, nil
}

// list returns at most limit names, so that a huge folder does not fill the memory.
func list(folder string, limit int) ([]os.DirEntry, error) {
	file, err := os.Open(folder)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	entries, err := file.ReadDir(limit)
	if errors.Is(err, io.EOF) { // the folder is empty
		err = nil
	}
	return entries, err
}

func makePolicies(folder string) error {
	policies, err := decision.BuiltIn()
	if err != nil {
		return err
	}
	if err := os.Mkdir(folder, 0o700); err != nil {
		return err
	}
	for _, policy := range policies {
		if err := writeNew(filepath.Join(folder, policy.ID+".cedar"), []byte(policy.Cedar)); err != nil {
			return err
		}
	}
	return nil
}
