package analyse

import (
	"regexp"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/shell"
)

var (
	oneMail = regexp.MustCompile(`[^\s<>,;:="'()|]+@[A-Za-z0-9.-]+`)
	// user%files.example.net@example.com and files.example.net!user@example.com
	// ask the server of example.com to pass the mail on.
	passesOn = regexp.MustCompile(`[%!@]`)
	mailPort = regexp.MustCompile(`^(?:25|465|587|2525|smtps?|submissions?|mail)$`)
)

const maxMail = 320

// recipients adds the people who get a mail. A mail server inside the company
// passes a mail on to everybody, so the server alone says nothing about where
// the data goes.
func (r *reader) recipients(w shell.Word) {
	switch {
	case strings.Contains(w.Text, hidden):
		r.add("send_external", "unknown", "", partial)
		return
	case w.Dynamic:
		r.unreadable = true
		return
	}
	for one := range strings.FieldsFuncSeq(w.Text, func(c rune) bool { return c == ',' || c == ';' }) {
		if _, inner, found := strings.Cut(one, "<"); found { // Sam <sam@example.com>
			one, _, _ = strings.Cut(inner, ">")
		}
		if one = strings.TrimSpace(one); one != "" {
			r.recipient(one, w.Glob)
		}
	}
}

func (r *reader) recipient(address string, glob bool) {
	at := strings.LastIndexByte(address, '@')
	if at <= 0 || glob || len(address) > maxMail || strings.ContainsAny(address, " \t\n") || passesOn.MatchString(address[:at]) {
		r.add("send_external", "unknown", "", partial) // a name such as root can stand for anybody
		return
	}
	domain, err := paths.Domain(address[at+1:])
	switch {
	case err != nil || domain == "":
		r.add("send_external", "unknown", "", partial)
	case paths.Trusted(r.settings.TrustedDomains, domain):
		r.add("write", "domain", domain, exact)
	default:
		r.add("send_external", "email", address[:at+1]+domain, exact)
	}
}

// sendsMail is for mail programs. Their own settings, and the text that they
// read, can name more people than the command.
func sendsMail(r *reader, c call) {
	r.other(c)
	r.add("send_external", "unknown", "", partial)
	for _, w := range c.args {
		if w.Dynamic {
			continue // the effect above covers it
		}
		for _, one := range oneMail.FindAllString(w.Text, maxPieces) {
			if text, found := strings.CutPrefix(one, "-"); found && len(text) > 1 { // -ba@example.net
				one = text[1:]
			}
			r.recipient(one, w.Glob)
		}
	}
}

// relays adds what a mail server can pass on, when a command talks to one by itself.
func (r *reader) relays(port string) {
	if mailPort.MatchString(strings.ToLower(port)) {
		r.add("send_external", "unknown", "", partial)
	}
}
