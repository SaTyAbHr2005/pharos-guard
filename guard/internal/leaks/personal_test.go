package leaks

import (
	"strings"
	"testing"
)

// All values are made up. How they were chosen is explained in
// server/tests/test_detect_personal.py.
func TestPreviewHidesPersonalData(t *testing.T) {
	for text, want := range map[string]string{
		"write to priya.raman@example.com.":    "write to [PERSONAL_DATA].",
		"?to=anita.k%40corp.test&y":            "?to=[PERSONAL_DATA]&y",
		"call +91 98100 12345 now":             "call [PERSONAL_DATA] now",
		"Aadhaar 9999 0000 1231, 999900001231": "Aadhaar [PERSONAL_DATA], [PERSONAL_DATA]",
		"card 4242 4242 4242 4242":             "card [PERSONAL_DATA]",
		"card 378282246310005":                 "card [PERSONAL_DATA]",
		"PAN ABCPA0000Z":                       "PAN [PERSONAL_DATA]",
		"GSTIN 27ABCPA0000Z1ZO":                "GSTIN [PERSONAL_DATA]",
		"IBAN DE89 3704 0044 0532 0130 00.":    "IBAN [PERSONAL_DATA].",
		"IBAN GB82WEST12345698765432":          "IBAN [PERSONAL_DATA]",
		"é priya@example.com é":                "é [PERSONAL_DATA] é",
		"password=hunter2 a@example.com":       "password=[SECRET] [PERSONAL_DATA]",

		"order 9999 0000 1232":                    "order 9999 0000 1232",
		"id 123e4567-e89b-42d3-a456-426614174000": "id 123e4567-e89b-42d3-a456-426614174000",
		"at 1700000000123":                        "at 1700000000123",
		"icon@2x, @app.route, 1+1":                "icon@2x, @app.route, 1+1",
		"DE88 3704 0044 0532 0130 00":             "DE88 3704 0044 0532 0130 00",
	} {
		if got := Preview(text); got != want {
			t.Errorf("Preview(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestPreviewOfManyAddresses(t *testing.T) {
	// Every one is hidden, also the one at the place where the reading stops.
	for pad := range 40 {
		got := Preview(strings.Repeat("x", pad) + strings.Repeat(" priya.raman.with.a.long.name@example.com", 200))
		if strings.Contains(got, "priya") {
			t.Fatalf("pad %d: %q", pad, got)
		}
	}
}

func TestPreviewOfLongStrangeText(t *testing.T) {
	for _, part := range []string{"a", "@", "1", "1 ", "a@", "+1", "%40", "A1", "a.b@", "\xff"} {
		Preview(strings.Repeat(part, 1<<20/len(part)))
	}
}

func BenchmarkHidePersonal10KB(b *testing.B) {
	text := ordinary()
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		hidePersonal(text)
	}
}
