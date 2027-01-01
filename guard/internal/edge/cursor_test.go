package edge

import (
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/cursor"
)

// Cursor has a tool that deletes a file. Policies have to see which one.
func TestDeletingWithATool(t *testing.T) {
	s := start(t, nil)
	action := call(t, newID(t, "ses"), "file_write", "Delete", map[string]string{"file_path": "C:/work/hr/pay.csv"})
	action.Agent.Connector = cursor.ID
	verdict := s.decide(t, action)
	if len(verdict.Effects) != 1 || verdict.Effects[0].Type != "delete" || verdict.Effects[0].Target.Value != "C:/work/hr/pay.csv" || len(verdict.Effects[0].Target.Labels) != 1 {
		t.Errorf("%+v", verdict.Effects)
	}
}
