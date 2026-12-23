package leaks

import (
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

func TestFindSecrets(t *testing.T) {
	cases := []struct{ name, before, secret, after string }{
		{"private key", "x\n", block, "\ny"},
		{"private key without an end", "x ", begin + "\n" + letters, ""},
		{"private key with written newlines", `"`, strings.ReplaceAll(block, "\n", `\n`), `"`},
		{"PGP private key", "", "-----BEGIN PGP " + "PRIVATE KEY BLOCK-----\n" + letters + "\n-----END PGP " + "PRIVATE KEY BLOCK-----", "\n"},
		{"AWS key ID", "id ", awsID, " end"},
		{"AWS temporary key ID", "id=", "AS" + "IA" + strings.Repeat("Z2", 8), ""},
		{"AWS secret key", "aws_secret_access_key = ", awsKey, "\nregion = x"},
		{"AWS secret key in JSON", `{"SecretAccessKey": "`, awsKey, `"}`},
		{"Google API key", "?key=", "AI" + "za" + letters[:35], "&x=1"},
		{"GitHub token", "use ", github, ", please"},
		{"GitHub token after a written newline", `a\n`, github, " b"},
		{"GitHub token in an address part", "x%3D", github, "&b"},
		{"GitHub fine token", "", "github" + "_pat_" + letters[:40], ""},
		{"GitLab token", "", "gl" + "pat-" + letters[:20], ""},
		{"Slack bot token", "", "xo" + "xb-123456789012-" + letters[:24], ""},
		{"Slack app token", "", "xa" + "pp-1-A1-" + letters[:24], ""},
		{"Slack hook", "https://", "hooks.slack" + ".com/services/T000/B000/" + letters[:24], " x"},
		{"Stripe live key", "", "sk_" + "live_" + letters[:24], ""},
		{"Stripe restricted key", "", "rk_" + "live_" + letters[:24], ""},
		{"Stripe test key", "", "sk_" + "test_" + letters[:24], ""},
		{"OpenAI key", "", "sk" + "-" + letters[:48], ""},
		{"OpenAI project key", "", "sk" + "-proj-" + letters[:48], ""},
		{"Anthropic key", "", "sk" + "-ant-api03-" + letters[:48], ""},
		{"npm token", "//registry.example.com/:_authToken=", "np" + "m_" + letters[:36], ""},
		{"PyPI token", "", "py" + "pi-" + letters[:50], ""},
		{"SendGrid key", "", "S" + "G." + letters[:22] + "." + letters[:43], ""},
		{"Hugging Face token", "", "h" + "f_" + letters[:34], ""},
		{"Azure storage key", "AccountName=x;AccountKey=", strings.Repeat("Ab1+", 21) + "aa==", ";EndpointSuffix=example.net"},
		{"Telegram token", "bot", "123456789:" + "AA" + letters[:33], "/send"},
		{"JSON web token", "", webToken, " x"},
		{"bearer header", "Authorization: Bearer ", "q1w2e3", "\nHost: x"},
		{"basic header", `-H "Authorization: Basic `, "dTpwYXNz", `" x`},
		{"token header", "authorization: token ", "q1w2e3", ""},
		{"header in code", `"Authorization": "Bearer `, "q1w2e3", `"}`},
		{"address", "postgres://bob:", "p@ss:w0rd", "@db.example.com:5432/x"},
		{"address with an open slash", "postgres://bob:", "pa/ss", "@db.example.com/x"},
		{"address without a user", "redis://:", "hunter2", "@db.example.com"},
		{"curl login", "curl -u bob:", "hunter2", " https://example.com"},
		{"curl login in quotes", `curl -sSu "bob:`, "hunter 2", `" https://example.com`},
		{"curl login without a space", "curl -ubob:", "hunter2", " https://example.com"},
		{"curl login on the next line", "curl https://example.com \\\n  --user bob:", "hunter2", ""},
		{"curl login with an equals sign", "curl --user=bob:", "hunter2", " x"},
		{"mysql password", "mysql -u root -p", "hunter2", " shop"},
		{"mysql password in quotes", "mysqldump -p'", "hunter 2", "' shop"},
		{"sshpass", "sshpass -p ", "hunter2", " ssh x"},
		{"password option", "tool --password ", "hunter2", " --x"},
		{"password option with an equals sign", "tool --password=", "hunter2", " --x"},
		{"password option in quotes", "tool --password '", "hunter 2", "' x"},
		{"token option", "tool --token ", "hunter2", ""},
		{"key option", "tool --api-key ", "hunter2", ""},
		{"option in a list", `run(["tool", "--password", "`, "hunter2", `"])`},
		{"environment", "export DB_PASSWORD=", "hunter2", "\nx"},
		{"weak password", "password=", "changeme", ""},
		{"weak password of a setting", "DB_PASSWORD: ", "changeme", ""},
		{"password in one word", "DBPASS=", "hunter2", ""},
		{"password in upper case", "MYSQL_PASS=", "hunter2", ""},
		{"encryption key", "ENCRYPTION_" + "K" + "EY=", letters[:32], ""},
		{"signing key", "SIGNING_KEY=", letters[:32], ""},
		{"session cookie", "Cookie: theme=dark; session=", "q1w2e3", "; lang=en\nHost: x"},
		{"long cookie", "Set-Cookie: id=", letters[:24], "; Path=/; SameSite=Lax"},
		{"cookie in an option", `curl -H "Cookie: sid=`, "q1w2e3", `" https://example.com`},
		{"redis password", "redis-cli -h x -a ", "hunter2", " ping"},
		{"docker password", "docker login -u bob -p ", "hunter2", " example.com"},
		{"docker password with an equals sign", "docker login -p=", "hunter2", " example.com"},
		{"netrc", "machine example.com login bob password ", "hunter2", "\n"},
		{"netrc in lines", "machine example.com\n  login bob\n  password ", "hunter2", "\n"},
		{"XML", "<db><password>", "hunter", "</password></db>"},
		{"sentence", "My password is ", "hunter2zz", " and more"},
		{"sentence with a sign", "the API key is ", "ab$cd", "\n"},
		{"name and value", `{"name": "DB_PASSWORD", "value": "`, "x", `"}`},
		{"name and value in YAML", "- name: DB_PASSWORD\n  value: ", "hunter", "\n"},
		{"name and value in XML", `<add key="DbPassword" value="`, "x", `"/>`},
		{"signature", "https://example.com/a?sv=1&sig=", letters[:40] + "%3D", "&se=2"},
		{"password that is its own name", "DB_PASSWORD=", "password", ""},
		{"JSON", `{"password": "`, "x", `", "a": 1}`},
		{"JSON inside JSON", `{\"password\": \"`, "hunter2", `\", \"a\": 1}`},
		{"JSON twice inside JSON", `{\\\"password\\\": \\\"`, "hunter2", `\\\"}`},
		{"escaped quote in the value", `password = "`, `ab\"cd`, `"`},
		{"PHP", `'client_secret' => '`, "hunter2", `',`},
		{"Go", `apiKey := "`, "hunter2", `"`},
		{"Python type", `password: str = "`, "hunter2", `"`},
		{"Go type", `const password string = "`, "hunter2", `"`},
		{"upper case", "API_KEY=", "hunter2", ""},
		{"two words", "API key: ", "hunter2", ""},
		{"Markdown", "**Password:** ", "hunter2", ""},
		{"index", `config["password"] = "`, "hunter2", `"`},
		{"connection string", "Server=x;Password=", "p;w,d", ";User Id=y"},
		{"address part", "https://example.com/?token=", "hunter2", "&x=1"},
		{"default in a shell", "${DB_PASSWORD:-", "hunter2", "}"},
		{"quote inside a word", "PASSWORD=", `ab"cd ef"gh`, " x"},
		{"two quoted parts", "PASSWORD='", `it''s x`, "' y"},
		{"letters after the quote", "PASSWORD='", `ab'cd`, "' y"},
		{"escaped space", "PASSWORD=", `ab\ cd`, " y"},
		{"a short word", "PASSWORD=", "a", " b"},
		{"option value on the next line", "tool --password \\\n  ", "hunter2", ""},
		{"no end quote", `password="`, "ab cd", "\nx"},
		{"spaces around", "password   =   ", "hunter2", "   # x"},
		{"looks like a reference", "password=", "$2b$12$abc", ""},
		{"too long for a placeholder", `password="`, "<" + strings.Repeat("a", 300) + ">", `"`},
		{"placeholder with a real rest", "password=", "[SECRET]hunter2", ""},
		{"after other letters", "é😀 password=", "ключ1", " é"},
		{"after broken text", "\xff\xfe password=", "hunter2", " \xff"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text := c.before + c.secret + c.after
			got := Find(text)
			start, length := utf8.RuneCountInString(c.before), utf8.RuneCountInString(c.secret)
			if len(got) != 1 || got[0].Start != start || got[0].Length != length {
				t.Fatalf("got %+v, want one at %d with length %d", got, start, length)
			}
			if got[0].Note == "" || got[0].Severity == "" || got[0].Confidence <= 0 || got[0].Confidence > 1 {
				t.Errorf("incomplete match %+v", got[0])
			}
			if redacted := Redact(text); redacted != c.before+mark+c.after {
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

func TestFindNothing(t *testing.T) {
	for _, text := range []string{
		"", "password", "password=",
		"Unexpected token: punc (})", "Token: EOF", "expected token: identifier", "token = tokens[i]", "secrets: inherit",
		"secretKeyRef: db", "secretKeyRef: my-db", "passwd: files systemd", "Reset your password: click the link",
		"Password: at least 12 characters", "Add token: refresh flow", "forgot password: email sent",
		"The password is case-sensitive and the token is base64 encoded.", "the password is 8-character", "the token is user.id2",
		"the password is not set", "the key is a1b2", "PASS: TestFind", "BYPASS=1", "Cookie: theme=dark; lang=en", "Set-Cookie: a=b; Expires=Wed, 21 Oct 2026",
		"Cookie: a small file", "?sig=short", "docker login; docker run -p 8080", "docker run -p 80:80 login", "ls -a login", "machine x login y",
		"<password></password>", "<password>Enter your password</password>", "<token>${TOKEN}</token>", "a</password>",
		"name: DB_HOST\nvalue: abc", `{"name": "password", "value": ""}`, "xai-org/some-long-repository-name", "dop_v1_short", "password: ", `{"password": ""}`, `password = ''`, "password=\nx=1",
		"the password is needed", "The token expired, so ask for a new token.", "password: the one from step 2",
		"password: string", `{"password": "string"}`, "token?: string;", "password: Optional[str] = None",
		"Password string `json:\"password\"`", "tokens: list[str]", "password: z.string().min(8)",
		"password=<your-token>", "password=<your token>", "token: xxxx", "token: xxx-xxx", "password: ****", "password=...",
		"password=${VAR}", "password=$VAR", `password="${A}-${B}"`, "password=$(pass show x)", "password=${{ x.DB }}",
		"password={{ db_password }}", "password=%PASSWORD%", "password=process.env.X", `password = os.environ["X"]`,
		"password=[SECRET]", "password: [SECRET 2]", `"[SECRET]": "x"`, "[SECRET]: my note", "Bearer [SECRET]",
		"password=null", "token: true", "secret = false", "password: None,",
		"Authorization: Bearer $TOKEN", `"Authorization": "Bearer " + token`, `f"Bearer {token}"`, "Authorization: Bearer ${token}",
		"Authorization: Basic auth is needed",
		"password=password", "token: cfg.Token,", "self.password = password", "token = get_token()", `password = input("Password: ")`,
		"accessToken: accessToken,", "token => token.id", `if password == "" {`, "token := strings.TrimSpace(line)",
		"max_tokens=4096", "tokens: 1,234", "password_file=/run/x", "token_type=bearer", "tokenizer=fast", "secretary: Bob",
		"PWD=/home/x", `pwd: C:\work`, "https://example.com:8080/a@b", "http://user@example.com", "postgres://bob:$PASS@example.com",
		"docker run -u 1000:1000 -p 80:80 x", "mkdir -p a/b", "mysql -u root -p shop", "mysql -u root; mkdir -px",
		"tool --password --x", "tool --password-stdin", "--token <token>", "--password PASSWORD", "--token string  the token",
		"curl -u $USER:$PASS https://example.com", "curl -u bob https://example.com",
		"class=\"sk-folding-cube sk-circle-fade-dot\"", "npm_config_registry", "hf_hub_download", "task-" + letters[:20],
		"x" + "AKIA" + strings.Repeat("Q7", 8), "AKIA" + "SHORT", "eyJ" + letters[:30],
		"-----BEGIN PUBLIC KEY-----\nabc\n-----END PUBLIC KEY-----", "a: b, c = d", "::::====",
	} {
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
