package ids

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"
)

type sharedValues struct {
	Generated []struct {
		Prefix    string `json:"prefix"`
		UnixMS    int64  `json:"unix_ms"`
		RandomHex string `json:"random_hex"`
		ID        string `json:"id"`
	} `json:"generated"`
	Valid   []string `json:"valid"`
	Invalid []string `json:"invalid"`
}

func load(t *testing.T) sharedValues {
	t.Helper()
	data, err := os.ReadFile("../../../contracts/testvalues/ids.json")
	if err != nil {
		t.Fatal(err)
	}
	var values sharedValues
	if err := json.Unmarshal(data, &values); err != nil {
		t.Fatal(err)
	}
	if len(values.Generated) == 0 || len(values.Valid) == 0 || len(values.Invalid) == 0 {
		t.Fatal("the shared test values are empty")
	}
	return values
}

func TestSharedValues(t *testing.T) {
	values := load(t)
	for _, c := range values.Generated {
		raw, err := hex.DecodeString(c.RandomHex)
		if err != nil || len(raw) != 10 {
			t.Fatalf("bad random_hex %q", c.RandomHex)
		}
		got, err := build(c.Prefix, c.UnixMS, [10]byte(raw))
		if err != nil || got != c.ID {
			t.Errorf("build(%q, %d) = %q, %v; want %q", c.Prefix, c.UnixMS, got, err, c.ID)
		}
		if !Valid(c.ID) {
			t.Errorf("Valid(%q) = false", c.ID)
		}
	}
	for _, id := range values.Valid {
		if !Valid(id) {
			t.Errorf("Valid(%q) = false", id)
		}
	}
	for _, id := range values.Invalid {
		if Valid(id) {
			t.Errorf("Valid(%q) = true", id)
		}
	}
}

func TestNew(t *testing.T) {
	seen := map[string]bool{}
	for _, prefix := range prefixes {
		for range 100 {
			id, err := New(prefix)
			if err != nil || !Valid(id) || seen[id] {
				t.Fatalf("New(%q) = %q, %v (repeated: %t)", prefix, id, err, seen[id])
			}
			seen[id] = true
		}
	}
}

func TestBuildRefusesBadInput(t *testing.T) {
	if _, err := New("nope"); err == nil {
		t.Error("an unknown prefix was accepted")
	}
	for _, ms := range []int64{-1, maxUnixMS + 1} {
		if _, err := build("act", ms, [10]byte{}); err == nil {
			t.Errorf("time %d was accepted", ms)
		}
	}
}

func TestFrom(t *testing.T) {
	seen := map[string][]string{}
	for _, parts := range [][]string{{"claude_code", "a"}, {"claude_code", "b"}, {"codex", "a"}, {"claude_codea", ""}, {"", ""}, {""}, {}} {
		id, err := From("ses", parts...)
		if err != nil || !Valid(id) {
			t.Fatalf("%q: %q, %v", parts, id, err)
		}
		if again, _ := From("ses", parts...); again != id {
			t.Errorf("%q gave two IDs", parts)
		}
		if other, found := seen[id]; found {
			t.Errorf("%q and %q have the same ID", parts, other)
		}
		seen[id] = parts
	}
	if _, err := From("nope", "a"); err == nil {
		t.Error("an unknown prefix was accepted")
	}
}

func TestFirstIsTheLowestOfItsMoment(t *testing.T) {
	before := time.Now()
	first, err := First("evt", before)
	if err != nil || !Valid(first) {
		t.Fatalf("got %q, %v", first, err)
	}
	made, err := New("evt")
	if err != nil {
		t.Fatal(err)
	}
	later, err := First("evt", time.Now().Add(time.Millisecond))
	if err != nil || made < first || made >= later {
		t.Errorf("%s is not between %s and %s, %v", made, first, later, err)
	}
	if _, err := First("evt", time.Unix(-1, 0)); err == nil {
		t.Error("a time before 1970 has an ID")
	}
}
