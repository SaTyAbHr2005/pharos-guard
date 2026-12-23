package leaks

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

func quoteJSON(t *testing.T, text string) string {
	t.Helper()
	out, err := jsontext.AppendQuote(nil, text)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestInJSON(t *testing.T) {
	key := quoteJSON(t, block)
	cases := []struct{ name, value, want, redacted string }{
		{"nothing", `{"a": ["b", 1, null, true, {"c": "d"}]}`, "", ""},
		{"a string alone", `"` + github + `"`, "/in 0 40", `"[SECRET]"`},
		{"inside a string", `{"a": [1, "é😀 ` + github + `."]}`, "/in/a/1 3 40", `{"a": [1, "é😀 [SECRET]."]}`},
		{"by its name", `{"password": "hunter2-x"}`, "/in/password 0 9", `{"password": "[SECRET]"}`},
		{"a short value", `{"password": "x"}`, "/in/password 0 1", `{"password": "[SECRET]"}`},
		{"a list with a name", `{"db_passwords": ["hunter2", "hunter3"]}`, "/in/db_passwords/0 0 7, /in/db_passwords/1 0 7", `{"db_passwords": ["[SECRET]", "[SECRET]"]}`},
		{"a header", `{"Authorization": "Bearer q1w2e3"}`, "/in/Authorization 7 6", `{"Authorization": "Bearer [SECRET]"}`},
		{"neighbours", `["--password", "x"]`, "/in/1 0 1", `["--password", "[SECRET]"]`},
		{"neighbours with a sign", `["token:", "x y"]`, "/in/1 0 3", `["token:", "[SECRET]"]`},
		{"curl in a list", `["curl", "-u", "bob:hunter 2"]`, "/in/2 4 8", `["curl", "-u", "bob:[SECRET]"]`},
		{"mysql next to its list", `{"command": "mysql", "args": ["-u", "root", "-phunter2"]}`, "/in/args/2 2 7", `{"command": "mysql", "args": ["-u", "root", "-p[SECRET]"]}`},
		{"key block in lines", `["` + begin + `", "abcdef", "` + end + ` x", "y"]`,
			"/in/0 0 31, /in/1 0 6, /in/2 0 29", `["[SECRET]", "[SECRET]", "[SECRET] x", "y"]`},
		{"key block", `{"k": ` + key + `}`, fmt.Sprintf("/in/k 0 %d", len(block)), `{"k": "[SECRET]"}`},
		{"escaped pointer", `{"a/b~c": {"": "` + awsID + `"}}`, "/in/a~1b~0c/ 0 20", `{"a/b~c": {"": "[SECRET]"}}`},
		{"in a name", `{"a": {"` + awsID + `": "b"}}`, "/in/a 0 20", `{"a": {"[SECRET]": "b"}}`},
		{"in a name at the top", `{"x ` + awsID + `": 1}`, "/in 2 20", `{"x [SECRET]": 1}`},
		{"below a name with a secret", `{"` + awsID + `": {"password": ["hunter2"]}}`, "/in 0 20, null", `{"[SECRET]": {"password": ["[SECRET]"]}}`},
		{"directly below a name with a secret", `{"` + awsID + `": "` + github + `"}`, "/in 0 20, null", `{"[SECRET]": "[SECRET]"}`},
		{"a name equal to the value", `{"hunter2-x": {"password": "hunter2-x"}, "password": "hunter2-x"}`, "/in/hunter2-x/password 0 9, /in/password 0 9", ""},
		{"equal names after redaction", `{"` + awsID + `": 1, "[SECRET]": 2, "` + github + `": 3, "[SECRET 2]": 4}`,
			"/in 0 20, /in 0 40", `{"[SECRET 3]": 1, "[SECRET]": 2, "[SECRET 4]": 3, "[SECRET 2]": 4}`},
		{"exact spelling", "{\"z\" : 1.50E+3,\n \"a\":\"\\u0041\\/\", \"token\" :\t\"hunter2\", \"n\": 12345678901234567890}", "/in/token 0 7",
			"{\"z\" : 1.50E+3,\n \"a\":\"\\u0041\\/\", \"token\" :\t\"[SECRET]\", \"n\": 12345678901234567890}"},
		{"a pointer that is too long", `{"` + strings.Repeat("a ", 600) + `": {"password": "hunter2"}}`, "null", ""},
		{"a secret split over two names", `{"password=": {"hunter2": {"token": "x"}}}`, "null", ""},
		{"name and value", `[{"name": "DB_PASSWORD", "value": "x"}]`, "/in/0/value 0 1", `[{"name": "DB_PASSWORD", "value": "[SECRET]"}]`},
		{"value before name", `{"value": "x", "a": "` + awsID + `", "Key": "DB_PASSWORD"}`, "/in/value 0 1, /in/a 0 20", `{"value": "[SECRET]", "a": "[SECRET]", "Key": "DB_PASSWORD"}`},
		{"a number", `{"password": 12345678, "n": 12345678}`, "/in/password 0 8", `{"password": "[SECRET]", "n": 12345678}`},
		{"a number as a value", `{"name": "db_password", "value": 1234}`, "/in/value 0 4", `{"name": "db_password", "value": "[SECRET]"}`},
		{"harmless numbers", `{"password": 123, "max_tokens": 4096, "password_updated_at": 1700000000, "token": 123456, "pwd": -123, "passwd": 0.12345}`, "", ""},
		{"a harmless name and value", `{"name": "color", "value": "red"}`, "", ""},
		{"docker in a list", `["docker", "login", "-u", "bob", "-p", "x y"]`, "/in/5 0 3", `["docker", "login", "-u", "bob", "-p", "[SECRET]"]`},
		{"a cookie", `{"Cookie": "theme=dark; session=q1w2e3"}`, "/in/Cookie 20 6", `{"Cookie": "theme=dark; session=[SECRET]"}`},
		{"harmless values", `{"password": "string", "token": "", "secret": "${X}", "max_tokens": "4096", "api_key": "[SECRET]", "Authorization": "none"}`, "", ""},
		{"names in a list", `["username", "password", "email"]`, "", ""},
		{"an option without a value", `["--password", "--host", "x"]`, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			findings, err := InJSON("/in", jsontext.Value(c.value))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range findings {
				if _, err := contracts.Encode(f); err != nil {
					t.Errorf("breaks the contract: %v", err)
				}
				if !ids.Valid(f.FindingID) || f.Detector != "secret_patterns" || f.DetectorVersion != "0.1.0" || f.Category != "secret" {
					t.Errorf("wrong finding %+v", f)
				}
				if f.Location == nil {
					got = append(got, "null")
				} else {
					got = append(got, fmt.Sprintf("%s %d %d", f.Location.Field, f.Location.Start, f.Location.Length))
				}
			}
			if c.name == "a name equal to the value" {
				if len(got) != 2 || got[0] != "null" {
					t.Errorf("the pointer shows the secret: %q", got)
				}
			} else if strings.Join(got, ", ") != c.want {
				t.Errorf("got %q, want %q", strings.Join(got, ", "), c.want)
			}
			redacted, err := RedactJSON(jsontext.Value(c.value))
			if err != nil {
				t.Fatal(err)
			}
			want := c.redacted
			if len(findings) == 0 {
				want = c.value
			}
			if want != "" && string(redacted) != want {
				t.Errorf("RedactJSON = %s\nwant %s", redacted, want)
			}
			if left, err := InJSON("/in", redacted); err != nil || len(left) != 0 {
				t.Errorf("after redaction: %+v, %v", left, err)
			}
		})
	}
}

func TestFindingsNeverShowTheSecret(t *testing.T) {
	const hidden = "zq9Xv7Lk2Wm4"
	for _, value := range []string{
		`{"password": "` + hidden + `"}`, `{"password=` + hidden + `": {"token": "` + hidden + `"}}`,
		`{"name": "token", "value": "` + hidden + `"}`, `["the password is ` + hidden + `", "Cookie: sid=` + hidden + `"]`,
		`["--token", "` + hidden + `"]`, `{"a": {"postgres://u:` + hidden + `@h": ["` + github + `"]}}`,
		`{"` + hidden + `": {"secret": "` + hidden + `"}}`,
	} {
		findings, err := InJSON("/tool/input", jsontext.Value(value))
		if err != nil || len(findings) == 0 {
			t.Fatalf("%s: %+v, %v", value, findings, err)
		}
		data, err := json.Marshal(findings)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{hidden, github} {
			for i := 0; i+4 <= len(secret); i++ {
				if strings.Contains(string(data), secret[i:i+4]) {
					t.Fatalf("a finding shows %q of the secret in %s", secret[i:i+4], value)
				}
			}
		}
	}
}

func TestBadJSON(t *testing.T) {
	const hidden = "zq9Xv7Lk2Wm4"
	cases := []struct{ name, value string }{
		{"empty", ""},
		{"not JSON", hidden},
		{"cut", `{"password": "` + hidden},
		{"two values", `"` + hidden + `" "` + hidden + `"`},
		{"repeated name", `{"` + hidden + `": 1, "` + hidden + `": 2}`},
		{"broken UTF-8", `"` + hidden + "\xff\""},
		{"half of a pair", `"` + hidden + `\ud800"`},
		{"too deep", strings.Repeat("[", 65) + strings.Repeat("]", 65)},
		{"much too deep", strings.Repeat(`{"a":`, 1<<17)},
		{"too large", `"` + strings.Repeat("a", 1<<20) + `"`},
	}
	for _, c := range cases {
		_, err := InJSON("", jsontext.Value(c.value))
		_, redactErr := RedactJSON(jsontext.Value(c.value))
		for _, err := range []error{err, redactErr} {
			if err == nil {
				t.Errorf("%s was accepted", c.name)
			} else if strings.Contains(err.Error(), hidden[:4]) {
				t.Errorf("%s: the error shows the value: %v", c.name, err)
			}
		}
	}
	if _, err := InJSON("", jsontext.Value(strings.Repeat("[", 64)+strings.Repeat("]", 64))); err != nil {
		t.Errorf("64 levels were refused: %v", err)
	}
}

func TestManyFindings(t *testing.T) {
	names, values := "{", "["
	for i := range 3000 {
		names += fmt.Sprintf(`"password=hunter%d": 1,`, i)
		values += `"` + awsID + `",`
	}
	for _, value := range []string{names + `"a": 1}`, values + `1]`,
		`{"` + strings.Repeat("a", 300_000) + `": [` + strings.Repeat(`"pwd=x", `, 40_000) + `1]}`} {
		findings, err := InJSON("", jsontext.Value(value))
		if err != nil || len(findings) != maxFindings {
			t.Fatalf("%d findings, %v", len(findings), err)
		}
		redacted, err := RedactJSON(jsontext.Value(value))
		if err != nil {
			t.Fatal(err)
		}
		if left, err := InJSON("", redacted); err != nil || len(left) != 0 {
			t.Fatalf("after redaction: %d findings, %v", len(left), err)
		}
	}
}

func FuzzInJSON(f *testing.F) {
	for _, seed := range []string{`{"password": "x"}`, `["--password", "x", "-p"]`, `["curl", "-u", "a:b"]`, `{"password=a": 1, "password=b": 2}`,
		`["` + begin + `", "a"]`, `{"a": {"token=x": ["Bearer y"]}}`, `{"name": "pwd", "value": "x"}`, `{"value": 1234, "key": "pwd"}`, `{"Cookie": "sid=a"}`, `[]`, `"\ud83d\ude00 pwd=x"`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		findings, err := InJSON("/tool/input", data)
		if err != nil {
			return
		}
		for _, finding := range findings {
			if _, err := contracts.Encode(finding); err != nil {
				t.Fatal(err)
			}
		}
		redacted, err := RedactJSON(data)
		if err != nil {
			t.Fatal(err)
		}
		if left, err := InJSON("/tool/input", redacted); err != nil || len(left) != 0 {
			t.Fatalf("after redaction: %+v, %v", left, err)
		}
	})
}

func BenchmarkInJSON10KB(b *testing.B) {
	text, err := jsontext.AppendQuote(nil, ordinary())
	if err != nil {
		b.Fatal(err)
	}
	value := jsontext.Value(`{"file_path": "C:/work/a.md", "content": ` + string(text) + `}`)
	b.SetBytes(int64(len(value)))
	for b.Loop() {
		if _, err := InJSON("/tool/input", value); err != nil {
			b.Fatal(err)
		}
	}
}
