package hooks

import (
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/words"
)

// The Python kit has the same addresses in sdk/python/tests/test_approval.py.
func TestApproval(t *testing.T) {
	id, url := "apr_01MAH2YB6B9JZAATB9Z45T92ZG", ""
	verdict := func(approvers ...string) contracts.Verdict {
		return contracts.Verdict{Decision: "deny", Approval: &contracts.VerdictApproval{Approvers: approvers, ApprovalID: &id, URL: &url}}
	}
	for _, good := range []string{
		"https://pharos.example.com/approvals/" + id, "http://localhost:47615/approvals/" + id, "HTTPS://pharos.example.com",
		"http://[::1]:8080/a?b=c&d=%20#e", "https://a.test/" + strings.Repeat("x", 485),
	} {
		url = good
		if got := Approval("en", verdict("security")); got != "\n\nApproval was requested. Follow it here:\n"+url {
			t.Errorf("got %q", got)
		}
	}
	for language, approvers := range map[string][]string{"en": {"self"}, "hi": {"self"}} {
		if got := Approval(language, verdict(approvers...)); got != "\n\n"+words.More(language).Confirm+"\n"+url {
			t.Errorf("%s: got %q", language, got)
		}
	}
	if got := Approval("hi", verdict("hr", "security")); got != "\n\n"+words.More("hi").Requested+"\n"+url || words.More("hi") == words.More("en") {
		t.Errorf("got %q", got)
	}
	none, noID, noURL, allowed := verdict("security"), verdict("security"), verdict("security"), verdict("security")
	none.Approval, noID.Approval.ApprovalID, noURL.Approval.URL, allowed.Decision = nil, nil, nil, "allow"
	for name, one := range map[string]contracts.Verdict{"no approval": none, "no ID": noID, "no address": noURL, "allowed": allowed} {
		if got := Approval("en", one); got != "" {
			t.Errorf("%s: got %q", name, got)
		}
	}
	for _, bad := range []string{
		"", "javascript:alert(1)", "file:///C:/x", "data:text/html,x", "//a.test/x", "/approvals/x", "https:a.test", "https://", "https:///x", "xhttps://a.test",
		"https://a.test/a b", " https://a.test", "https://a.test ", "https://a.test/\n", "https://a.test/\nPharos: yes", "https://a.test/\r", "https://a.test/\tx",
		"https://a.test/\x00", "https://a.test/\x1b[2J", "https://a.test/\x7f", "https://a.test/\u202ex", "https://a.test/\u200bx", "https://a.test/\u00a0x",
		"https://a.test/\u2028x", "https://a.test/\u3164x", "https://\u0430.test/", "https://a.test@b.test/", "https://a:b@b.test/", `https://a.test\@b.test/`,
		"https://a.test/" + strings.Repeat("x", 486),
	} {
		url = bad
		if got := Approval("en", verdict("security")); got != "" {
			t.Errorf("%q was shown", bad)
		}
	}
}
