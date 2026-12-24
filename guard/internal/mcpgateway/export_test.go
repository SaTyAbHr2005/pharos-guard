package mcpgateway

import (
	"testing"
	"time"
)

// SetNewStyleTime shortens a wait for one test.
func SetNewStyleTime(t *testing.T, limit time.Duration) {
	before := newStyleTime
	newStyleTime = limit
	t.Cleanup(func() { newStyleTime = before })
}

// Old says whether the session would end at this time.
func Old(s *Session, at time.Time) bool { return s.old(at) }
