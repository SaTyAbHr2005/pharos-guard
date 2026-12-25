package leaks

import (
	"math/big"
	"regexp"
	"strings"
)

const personal = "[PERSONAL_DATA]"

// details are the kinds of personal data that a fixed form shows without the
// words around them. The server finds more, such as names and account numbers,
// but a preview is made here, and nobody waits for the server to make it.
//
// The formats and their sources are in server/src/pharos_server/detect/personal.py.
var details = []struct {
	form  *regexp.Regexp
	valid func(string) bool // nil when the form is enough
}{
	{regexp.MustCompile(`[A-Z]{2}\d{2}(?:[ -]?[A-Z0-9]{4}){2,7}(?:[ -]?[A-Z0-9]{1,3})?`), iban},
	{regexp.MustCompile(`\d{2}[A-Z]{3}[ABCFGHJLPT][A-Z]\d{4}[A-Z][0-9A-Z]Z[0-9A-Z]`), nil}, // GSTIN
	{regexp.MustCompile(`[A-Z]{3}[ABCFGHJLPT][A-Z]\d{4}[A-Z]`), nil},                       // PAN
	{regexp.MustCompile(`[3-6]\d{3}[ -]?\d{4,6}[ -]?\d{4,5}(?:[ -]?\d{4})?`), card},
	{regexp.MustCompile(`[2-9]\d{3}[ -]?\d{4}[ -]?\d{4}`), aadhaar},
	{regexp.MustCompile(`[\w.+-]+(?:@|%40)[\w-]+(?:\.[\w-]+)*\.[A-Za-z]{2,}`), nil},
	{regexp.MustCompile(`\+\d(?:[ ().-]{0,2}\d){7,14}`), nil}, // a phone number with its country
}

// hidePersonal replaces personal data with [PERSONAL_DATA].
func hidePersonal(text string) string {
	for _, d := range details {
		var out strings.Builder
		last := 0
		for _, at := range d.form.FindAllStringIndex(text, -1) {
			start, end := at[0], at[1]
			if start > 0 && wordOrDash(text[start-1]) || end < len(text) && wordOrDash(text[end]) ||
				d.valid != nil && !d.valid(text[start:end]) {
				continue
			}
			out.WriteString(text[last:start])
			out.WriteString(personal)
			last = end
		}
		if last > 0 {
			out.WriteString(text[last:])
			text = out.String()
		}
	}
	return text
}

var groups = strings.NewReplacer(" ", "", "-", "")

// card checks the Luhn digit.
func card(text string) bool {
	number, sum := groups.Replace(text), 0
	for i := range len(number) {
		digit := int(number[len(number)-1-i] - '0')
		if i%2 == 1 {
			digit *= 2
		}
		sum += digit/10 + digit%10
	}
	return sum%10 == 0
}

// aadhaar checks the Verhoeff digit.
func aadhaar(text string) bool {
	times := [10]string{"0123456789", "1234067895", "2340178956", "3401289567", "4012395678",
		"5987604321", "6598710432", "7659821043", "8765932104", "9876543210"}
	moved := [8]string{"0123456789", "1576283094", "5803796142", "8916043527",
		"9453126870", "4286573901", "2793806415", "7046913258"}
	number, check := groups.Replace(text), byte('0')
	for i := range len(number) {
		check = times[check-'0'][moved[i%8][number[len(number)-1-i]-'0']-'0']
	}
	return check == '0'
}

// iban checks the two check digits.
func iban(text string) bool {
	code, digits := groups.Replace(text), new(strings.Builder)
	for _, c := range code[4:] + code[:4] {
		if c >= 'A' {
			digits.WriteByte('0' + byte(c-'A'+10)/10)
			c = '0' + (c-'A')%10
		}
		digits.WriteRune(c)
	}
	number, ok := new(big.Int).SetString(digits.String(), 10)
	return ok && new(big.Int).Mod(number, big.NewInt(97)).Int64() == 1
}
