package edge

import (
	"fmt"
	"path/filepath"
	"testing"
)

// Many started agents must not delete more than one agent may.
func TestAFamilyHasOneLimit(t *testing.T) {
	s := start(t, nil)
	// Without this, a path with a short Windows name counts under both names.
	folder, err := filepath.EvalSymlinks(project(t))
	if err != nil {
		t.Fatal(err)
	}
	parent := newID(t, "ses")
	s.decide(t, at(folder, bash(t, parent, "ls")))
	asked := 0
	for child := range 6 {
		session := newID(t, "ses")
		for i := range 10 {
			action := at(folder, bash(t, session, fmt.Sprintf("rm old%d-%d.txt", child, i)))
			action.Session.ParentSessionID = &parent
			if s.decide(t, action).Decision != "allow" {
				asked++
			}
		}
	}
	if asked != 40 {
		t.Errorf("%d of 60 deletes were asked about, not 40", asked)
	}
}
