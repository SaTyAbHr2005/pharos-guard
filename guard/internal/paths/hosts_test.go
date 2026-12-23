package paths

import (
	"strings"
	"testing"
)

func TestDomain(t *testing.T) {
	cases := []struct{ name, host, want string }{
		{"case", "WWW.Example.COM", "www.example.com"},
		{"dot at the end", "example.com.", "example.com"},
		{"one label", "localhost", "localhost"},
		{"other letters", "bücher.example.com", "xn--bcher-kva.example.com"},
		{"already encoded", "XN--bcher-kva.example.com", "xn--bcher-kva.example.com"},
		{"wide letters", "ｅｘａｍｐｌｅ.com", "example.com"},
		{"wide dot", "example。com", "example.com"},
		{"IPv4", "192.0.2.1", "192.0.2.1"},
		{"IPv4 with a dot", "192.0.2.1.", "192.0.2.1"},
		{"IPv4 in wide digits", "１２７.0.0.1", "127.0.0.1"},
		{"IPv6", "2001:DB8:0:0:0:0:0:1", "2001:db8::1"},
		{"IPv6 in brackets", "[::1]", "::1"},
		{"IPv4 in IPv6", "[::ffff:127.0.0.1]", "127.0.0.1"},
		{"underscore", "My_Bucket.example.com", "my_bucket.example.com"},
		{"three dashes", "r3---sn-x.example.com.", "r3---sn-x.example.com"},
		{"longest label", strings.Repeat("a", 63) + ".test", strings.Repeat("a", 63) + ".test"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got, err := Domain(c.host); err != nil || got != c.want {
				t.Fatalf("got %q and %v, want %q", got, err, c.want)
			}
		})
	}
}

func TestDomainRefuses(t *testing.T) {
	cases := map[string]string{
		"empty":               "",
		"dot":                 ".",
		"empty label":         "a..example.com",
		"two dots at the end": "example.com..",
		"dot at the start":    ".example.com",
		"port":                "example.com:80",
		"port of IPv4":        "192.0.2.1:80",
		"port of IPv6":        "[::1]:80",
		"user":                "user@example.com",
		"slash":               "example.com/x",
		"backslash":           `example.com\x`,
		"space":               "example .com",
		"space at the end":    "example.com ",
		"control character":   "example.com\x00",
		"line break":          "example.com\n",
		"percent":             "example%2ecom",
		"star":                "*.example.com",
		"broken UTF-8":        "\xff.example.com",
		"broken encoding":     "xn--a.example.com",
		"encoded with a _":    "xn--bcher-kva_x.example.com",
		"other letters and _": "bücher_x.example.com",
		"only dots":           "...",
		"one number":          "2130706433",
		"hex":                 "0x7f.1",
		"hex number":          "0x7f000001",
		"octal":               "0177.0.0.1",
		"three parts":         "127.0.1",
		"wide number":         "２１３０７０６４３３",
		"IPv4 out of range":   "256.0.0.1",
		"IPv4 in brackets":    "[192.0.2.1]",
		"open bracket":        "[::1",
		"network card":        "fe80::1%eth0",
		"long label":          strings.Repeat("a", 64) + ".test",
		"long name":           strings.Repeat("a.", 126) + "test",
		"huge":                strings.Repeat("a.", 1<<20),
	}
	for name, host := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Domain(host)
			if err == nil || got != "" {
				t.Fatalf("got %q and %v, want an error", got, err)
			}
			if strings.Contains(err.Error(), "example") {
				t.Errorf("the error repeats the name: %v", err)
			}
		})
	}
}

func TestTrusted(t *testing.T) {
	list := []string{"Example.com", "*.example.net.", "192.0.2.1", "*.0.2.2", "*", "", "*.", "bad host"}
	cases := map[string]bool{
		"example.com":          true,
		"www.example.com":      false,
		"evilexample.com":      false,
		"example.com.test":     false,
		"example.net":          false,
		"a.example.net":        true,
		"a.b.example.net":      true,
		"evilexample.net":      false,
		"192.0.2.1":            true,
		"192.0.2.2":            false,
		"::1":                  false,
		"":                     false,
		"other.test":           false,
		"a.example.net.x.test": false,
	}
	for domain, want := range cases {
		if got := Trusted(list, domain); got != want {
			t.Errorf("Trusted(%q) = %v", domain, got)
		}
	}
	if Trusted(nil, "example.com") {
		t.Error("an empty list trusts somebody")
	}
}
