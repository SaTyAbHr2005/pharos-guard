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

// CheckURL says whether an address may be used, for a server that is here or not.
func CheckURL(address string, here bool) error { return checkURL(address, here) }

// InProject says whether a program is in the folder of the agent.
func InProject(program string) bool { return inProject(program) }
