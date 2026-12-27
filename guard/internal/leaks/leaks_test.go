package leaks

import (
	"bytes"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

// The keys are built from pieces, so that secret scanners stay quiet.
var (
	letters  = strings.Repeat("aB3dE", 12)
	github   = "gh" + "p_" + letters[:36]
	awsID    = "AK" + "IA" + strings.Repeat("Q7", 8)
	awsKey   = strings.Repeat("wJ/a+", 8)
	webToken = "ey" + "J" + letters[:20] + ".ey" + "J" + letters[:20] + "." + letters[:30]
	begin    = "-----BEGIN RSA " + "PRIVATE KEY-----"
	end      = "-----END RSA " + "PRIVATE KEY-----"
	block    = begin + "\n" + letters + "\n" + letters + "\n" + end
)

// The server has the same check in Python. Both must agree about these cases. A
// ¦ cuts a fake key in two, so that secret scanners stay quiet.
//
//go:embed testdata/cases.json
var sharedCases []byte

type cases struct {
	Found   []struct{ Name, Before, Secret, After string }
	Nothing []string
}

func shared(t *testing.T) cases {
	t.Helper()
	var out cases
	text := strings.ReplaceAll(string(sharedCases), "¦", "")
	if err := json.Unmarshal([]byte(text), &out, json.MatchCaseInsensitiveNames(true)); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFindSecrets(t *testing.T) {
	for _, c := range shared(t).Found {
		t.Run(c.Name, func(t *testing.T) {
			text := c.Before + c.Secret + c.After
			got := Find(text)
			start, length := utf8.RuneCountInString(c.Before), utf8.RuneCountInString(c.Secret)
			if len(got) != 1 || got[0].Start != start || got[0].Length != length {
				t.Fatalf("got %+v, want one at %d with length %d", got, start, length)
			}
			if got[0].Note == "" || got[0].Severity == "" || got[0].Confidence <= 0 || got[0].Confidence > 1 {
				t.Errorf("incomplete match %+v", got[0])
			}
			if redacted := Redact(text); redacted != c.Before+mark+c.After {
				t.Errorf("Redact = %q", redacted)
			}
		})
	}
}

// Every row must be found as it is and in lower case.
func TestEveryFormat(t *testing.T) {
	for _, f := range formats {
		body := letters[:f.least]
		if !f.inside('a') {
			body = strings.ToUpper(body)
		}
		text := "see " + f.prefix + strings.Repeat("a.", f.dots) + body
		if got := Find(text); len(got) != 1 || got[0].Start != 4 || got[0].Length != len(text)-4 || got[0].Severity == "" {
			t.Errorf("%s: found %+v", f.prefix, got)
		}
		if got := RedactAnyCase(strings.ToLower(text)); got != "see "+mark {
			t.Errorf("%s in lower case: %q", f.prefix, got)
		}
	}
}

// The server has no Go, so it reads the table from a file. After a change, write
// it again with PHAROS_WRITE_FORMATS=1.
func TestFormatsFile(t *testing.T) {
	const file = "../../../server/src/pharos_server/detect/formats.json"
	type row struct {
		Prefix     string  `json:"prefix"`
		Inside     string  `json:"inside"`
		Least      int     `json:"least"`
		Dots       int     `json:"dots"`
		Note       string  `json:"note"`
		Severity   string  `json:"severity"`
		Confidence float64 `json:"confidence"`
		Source     string  `json:"source"`
	}
	var rows []row
	for _, f := range formats {
		inside := ""
		for c := byte('!'); c <= '~'; c++ {
			if f.inside(c) {
				inside += string(rune(c))
			}
		}
		rows = append(rows, row{f.prefix, inside, f.least, f.dots, f.note, f.severity, f.confidence, f.source})
	}
	want, err := json.Marshal(rows, jsontext.WithIndent("  "))
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	if os.Getenv("PHAROS_WRITE_FORMATS") != "" {
		if err := os.WriteFile(file, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n"))) != string(want) {
		t.Error("formats.json is not the same as the table in patterns.go")
	}
}

func TestFindNothing(t *testing.T) {
	for _, text := range shared(t).Nothing {
		if got := Find(text); len(got) != 0 {
			t.Errorf("Find(%q) = %+v", text, got)
		}
		if got := Redact(text); got != text {
			t.Errorf("Redact(%q) = %q", text, got)
		}
	}
}

func TestRedactAnyCase(t *testing.T) {
	key := "AKIA" + strings.Repeat("Q7", 8)
	for text, want := range map[string]string{
		"C:/work/" + strings.ToLower(key) + "/a.txt":       "C:/work/[SECRET]/a.txt",
		"C:/work/" + key + ".txt":                          "C:/work/[SECRET].txt",
		"/x/" + strings.ToLower("GOC"+"SPX-"+letters[:28]): "/x/[SECRET]",
		"C:/Work/notes.txt":                                "C:/Work/notes.txt",
		"":                                                 "",
		// This letter has another length in lower case.
		"/home/sam/HR/\u0130.csv":                         "/home/sam/HR/\u0130.csv",
		"/home/\u0130/" + strings.ToLower(key) + "/a.txt": "/home/i/[SECRET]/a.txt",
	} {
		if got := RedactAnyCase(text); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestSeveral(t *testing.T) {
	text := "password=" + github + " and " + awsID + "\ntoken: hunter2"
	got := Find(text)
	if len(got) != 3 || got[0].Note != "GitHub token" || got[0].Severity != "critical" || got[0].Confidence != 1 {
		t.Fatalf("got %+v", got)
	}
	if want := "password=[SECRET] and [SECRET]\ntoken: [SECRET]"; Redact(text) != want {
		t.Errorf("Redact = %q", Redact(text))
	}
	account := `{"type": "service_account", "private_key": "` + strings.ReplaceAll(block, "\n", `\n`) + `"}`
	if got := Find(account); len(got) != 1 || got[0].Note != "Google service account key" {
		t.Errorf("service account: %+v", got)
	}
}

func TestPreview(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"short", "hello\n\tx", "hello\n\tx"},
		{"long", strings.Repeat("é", 600), strings.Repeat("é", 500)},
		{"a secret at the cut", strings.Repeat(" ", 495) + github, strings.Repeat(" ", 495) + mark[:5]},
		{"a key block that is cut", strings.Repeat(" ", 480) + block, strings.Repeat(" ", 480) + mark},
		{"control characters", "a\x00b\rc\x1b[1m\u0085", "a\uFFFDb\uFFFDc\uFFFD[1m\uFFFD"},
		{"direction characters", "a\u202Eb\u2066c\u2069", "a\uFFFDb\uFFFDc\uFFFD"},
		{"broken text", "a\xff\xfeb", "a\uFFFD\uFFFDb"},
		{"a key block with a broken end", begin + "\n" + blockEnd + "a" + strings.Repeat("é", 40), mark + strings.Repeat("é", 8)},
		{"a secret after a control character", "password=\x01hunter2", "password=" + mark},
	}
	for _, c := range cases {
		if got := Preview(c.text); got != c.want {
			t.Errorf("%s: Preview = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestHuge(t *testing.T) {
	// The last secret is after the first MiB, so nothing may be cut off.
	const size = 3 << 19
	for _, part := range []string{"a", " ", "=", ":", "-", "a:b ", "://", "://a:b", "eyJ-", "sk-", "password=", `password="`, `password='<a `,
		`password=\"`, "password=a\"b ", "password=)", "curl -u ", "curl -u a:b ", "-----BEGIN ", begin, "\xff", "a,b=", "token: x\n", "?sig=", "Cookie:", "value:", "</password>", "token is ", "machine a login ", "1", `\`, "\\\"password\\\":\\\\\\\""} {
		text := strings.Repeat(part, size/len(part)) + "\n" + block
		got := Find(text)
		if len(got) == 0 {
			t.Fatalf("%q: the secret at the end was not found", part)
		}
		if last := got[len(got)-1]; last.Start+last.Length != utf8.RuneCountInString(text) {
			t.Errorf("%q: the last match ends at %d", part, last.Start+last.Length)
		}
		checkMatches(t, strings.Repeat(part, 1<<14/len(part)))
	}
}

func checkMatches(t *testing.T, text string) {
	t.Helper()
	last, size := 0, utf8.RuneCountInString(text)
	for _, m := range Find(text) {
		if m.Start < last || m.Length < 1 || m.Start+m.Length > size {
			t.Fatalf("bad match %+v after %d in %d code points", m, last, size)
		}
		last = m.Start + m.Length
	}
	redacted := Redact(text)
	if again := Redact(redacted); again != redacted {
		t.Fatal("redacting twice changed the text")
	}
	if left := Find(redacted); len(left) != 0 {
		t.Fatalf("after redaction: %+v", left)
	}
	preview := Preview(text)
	if !utf8.ValidString(preview) || utf8.RuneCountInString(preview) > maxPreview {
		t.Fatal("the preview is too long or broken")
	}
}

func FuzzFind(f *testing.F) {
	for _, seed := range []string{"password=a\"b c\"d", `{"token": "x"}`, "curl -u a:b", "mysql -p'x", "a://b:c/d@e", github, block, webToken,
		`\"password\": \"a\\\"b\"`, "${PASSWORD:-x}", "Authorization: Bearer x", "password: str = 'x'", "Cookie: sid=a; b", "<token>x</token>", "token is a1", "docker login -p x", "name: pwd value: x", "machine a login b password c", "\xff=\x00", "--password [SECRET]x"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) { checkMatches(t, text) })
}

func ordinary() string {
	part := "The report lists 12 orders: see https://example.com/orders?id=4 for more.\n" +
		"func total(items []Item) int { sum := 0; for _, i := range items { sum += i.Price } return sum }\n" +
		"- step one, run `go test ./...` and read the output; the token count is 42\n"
	return strings.Repeat(part, 10<<10/len(part)+1)[:10<<10]
}

func BenchmarkFind10KB(b *testing.B) {
	text := ordinary()
	if len(Find(text)) != 0 {
		b.Fatal("ordinary text holds no secret")
	}
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		Find(text)
	}
}
