package leaks

import "testing"

func TestPageTokensAreNoSecrets(t *testing.T) {
	const value = "abc123" + "def456"
	for name, want := range map[string]int{
		"nextPageToken":      0,
		"continuation_token": 0,
		"next_token":         0,
		"access_token":       1,
		"page_access_token":  1,
	} {
		for _, text := range []string{name + "=" + value, `{"` + name + `": "` + value + `"}`} {
			if got := len(Find(text)); got != want {
				t.Errorf("%s: found %d, want %d", text, got, want)
			}
		}
	}
}
