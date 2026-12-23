package leaks

import "testing"

func TestPageTokensAreNoSecrets(t *testing.T) {
	for text, want := range map[string]int{
		`{"nextPageToken": "CAUQAA-long-value-1"}`: 0,
		`continuation_token=abc123def456`:          0,
		`"next_token": "abc123def456"`:             0,
		`"access_token": "abc123def456"`:           1,
		`"page_access_token": "abc123def456"`:      1,
	} {
		if got := len(Find(text)); got != want {
			t.Errorf("%s: found %d, want %d", text, got, want)
		}
	}
}
