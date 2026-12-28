package claudeenterprise

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"slices"
	"strings"
	"unicode"
)

// MaxBody is the most that the vendor sends.
const MaxBody = 64 << 20

const (
	maxGroups  = 1000
	maxProduct = 64
)

// Person is who asks, as the vendor says it. ID is "" when nobody is named.
type Person struct {
	ID, Email   string
	Groups      []string
	GroupsKnown bool
}

// Frame is one request of the vendor.
type Frame struct {
	Kind         string // prompt, tool_call, file or unknown
	RequestID    string
	Organization string // the company at the vendor, or ""
	Person       Person
	Product      string // from source.application, with small letters, digits and _
	Client       string // mobile, desktop, web, cli, ide or ""
	// IsTest says that the app calls itself config-test. An app says this about
	// itself, so a test is checked like every other request.
	IsTest    bool
	SessionID string // "" when nobody named one
	Parts     []Part // in order. For a tool_call only the calls, and at least one
}

var (
	frameFields  = []string{"type", "request_id", "tenant_id", "actor", "source", "session_id", "file"}
	actorFields  = []string{"type", "id", "email_address", "groups"}
	sourceFields = []string{"application", "client"}
	clients      = []string{"mobile", "desktop", "web", "cli", "ide"}
)

// ReadFrame reads a request. An error means that it cannot be read. For the vendor
// that is a failure, and a failure can let the request through. So nothing that a
// person or an agent can write into a conversation leads to an error, except more
// than 10,000 levels. That is ErrDeep, and it has to become a no. The parts point into
// body, which must not change any more.
func ReadFrame(body []byte) (Frame, error) {
	frame, err := readFrame(body)
	if err == ErrNotJSON && tooDeep(body) {
		err = ErrDeep
	}
	return frame, err
}

func readFrame(body []byte) (Frame, error) {
	if len(body) > MaxBody {
		return Frame{}, ErrTooLarge
	}
	r := newReader(body)
	if r.next() != '{' {
		return Frame{}, ErrNotJSON
	}
	var f [7]jsontext.Value
	blocks, messages := newCollector(false), jsontext.Kind(0)
	err := r.object(func(name string) error {
		if name != "messages" {
			return r.field(name, frameFields, f[:])
		}
		if messages != 0 {
			return ErrTwice
		}
		if messages = r.next(); messages == '[' {
			return blocks.messages(r)
		}
		_, err := r.value()
		return err
	})
	if err != nil {
		return Frame{}, err
	}
	if !r.ended() {
		return Frame{}, ErrNotJSON
	}
	frame := Frame{RequestID: text(f[1]), Organization: clean(text(f[2])), SessionID: stable(text(f[5]))}
	kind := text(f[0])
	if kind == "" || clean(frame.RequestID) == "" {
		return Frame{}, ErrMissing
	}
	if frame.Person, err = personOf(f[3]); err != nil {
		return Frame{}, err
	}
	var source [2]jsontext.Value
	if err := fields(f[4], sourceFields, source[:]); err != nil {
		return Frame{}, err
	}
	application, client := text(source[0]), text(source[1])
	frame.Product, frame.IsTest = productOf(application), application == "config-test"
	if slices.Contains(clients, client) {
		frame.Client = client
	}
	switch frame.Kind = kind; kind {
	case "prompt", "tool_call":
		// Without messages there is nothing to check. Another form could hide them.
		if messages != 0 && messages != '[' && messages != 'n' {
			return Frame{}, ErrMissing
		}
		if frame.Parts = blocks.parts(); kind == "tool_call" {
			frame.Parts = blocks.calls()
		} else {
			blocks.nameClientTools() // only here, where nothing is decided about a call
		}
	case "file":
		part, err := fileOf(f[6])
		if err != nil {
			return Frame{}, err
		}
		frame.Parts = []Part{part}
	default:
		frame.Kind = "unknown"
	}
	return frame, nil
}

// calls returns only the calls. When none can be seen, or some had no place, there
// is one that nobody can read, so that the request is not let through unseen.
func (c *collector) calls() []Part {
	calls := slices.DeleteFunc(c.list, func(part Part) bool { return part.Kind != "tool_use" })
	if len(calls) == 0 || c.rest.calls {
		calls = append(calls, Part{Hash: c.rest.hash, Role: "assistant", Kind: "tool_use", Tool: toolOf("", "", nil, nil)})
	}
	return calls
}

func personOf(actor jsontext.Value) (Person, error) {
	var f [4]jsontext.Value
	if err := fields(actor, actorFields, f[:]); err != nil {
		return Person{}, err
	}
	if text(f[0]) != "user" { // another type promises nothing about the other fields
		return Person{}, nil
	}
	person := Person{ID: stable(text(f[1])), Email: clean(text(f[2])), GroupsKnown: f[3].Kind() == '['}
	if !person.GroupsKnown {
		return person, nil
	}
	seen, r := map[string]bool{}, newReader(f[3])
	err := r.list(func() error {
		value, err := r.value()
		if err != nil {
			return err
		}
		var one [1]jsontext.Value
		if err := fields(value, []string{"name"}, one[:]); err != nil {
			return err
		}
		if name := clean(text(one[0])); name != "" && !seen[name] && len(seen) < maxGroups {
			seen[name] = true
			person.Groups = append(person.Groups, name)
		}
		return nil
	})
	return person, err
}

// stable returns an ID that every message and the database can hold. A person can
// choose the ID of a session. One that is too long must not give a new session with
// every request, because that would lose its labels.
func stable(id string) string {
	if len(id) <= maxName && !strings.ContainsFunc(id, unicode.IsControl) {
		return id
	}
	hash := sha256.Sum256([]byte(id))
	return "sha256:" + hex.EncodeToString(hash[:])
}

func productOf(application string) string {
	application = application[:min(len(application), maxProduct)]
	product := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, strings.ToLower(application))
	if strings.Trim(product, "_") == "" {
		return nameless
	}
	return product
}
