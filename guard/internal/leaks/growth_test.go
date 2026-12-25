package leaks

import (
	_ "embed"
	"encoding/json/v2"
	"strings"
	"testing"
	"time"
)

// The start of a text, what is repeated after it, and sometimes its end. The
// server has the same test with the same pieces.
//
//go:embed testdata/pieces.json
var pieces []byte

// No text may make a check take more than linear time. An action can hold 1 MiB,
// and the agent waits for the answer.
func TestTimeGrowsWithTheLength(t *testing.T) {
	const small, times = 1 << 13, 16
	var tries [][]string
	if err := json.Unmarshal([]byte(strings.ReplaceAll(string(pieces), "¦", "")), &tries); err != nil {
		t.Fatal(err)
	}
	for _, f := range formats {
		for _, more := range []string{"", "a", "a."} {
			tries = append(tries, []string{"", f.prefix + more})
		}
	}
	for _, k := range keywords {
		for _, sign := range []string{"", "=", ": ", " is "} {
			tries = append(tries, []string{"", k.word + sign})
		}
	}
	took := func(try []string, size int) time.Duration {
		text := try[0] + strings.Repeat(try[1], size/len(try[1])) + strings.Join(try[2:], "")
		start := time.Now()
		Find(text)
		return time.Since(start)
	}
	for _, try := range tries {
		// The clock of Windows is coarse, and another program can make one try slow.
		for left := 3; ; left-- {
			before, after := took(try, small), took(try, small*times)
			if after <= 4*times*before+100*time.Millisecond {
				break
			}
			if left == 1 {
				t.Errorf("%q and then %q: %v, and %v for %d times the length", try[0], try[1], before, after, times)
				break
			}
		}
	}
}
