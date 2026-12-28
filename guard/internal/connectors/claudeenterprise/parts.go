package claudeenterprise

import (
	"bytes"
	"crypto/sha256"
	"encoding/json/jsontext"
	"hash"
	"strconv"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudecode"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// maxParts keeps a request with millions of tiny blocks from using many times its
// size. What comes after them is put together into one part.
const maxParts = 50_000

// Part is one piece of a conversation. The input of a tool is a piece of the
// request itself, so nobody may change it.
type Part struct {
	Hash     [16]byte        // of everything that Pharos reads from the block, and of its role
	Role     string          // user or assistant
	Kind     string          // text, attachment, tool_use, tool_result, file or ignored
	Text     string          // the text, the answer of a tool, or the text of a file
	FileName string          // of an attachment or a file
	Tool     *contracts.Tool // of a call and of an answer
	IsError  *bool
	Label    string   // of a file: "" none, "found", "unread" or "not_applicable"
	LabelIDs []string // of a file, in small letters
}

// The fields of a block. In the history a call has "name", and in a live request
// "tool_name".
var (
	liveFields    = []string{"type", "text", "content", "file_name", "tool_name", "id", "tool_use_id", "input", "tool_info", "is_error"}
	historyFields = []string{"type", "text", "content", "file_name", "name", "id", "tool_use_id", "input", "tool_info", "is_error", "truncated"}
)

const (
	fieldType = iota
	fieldText
	fieldContent
	fieldFileName
	fieldName
	fieldID
	fieldUseID
	fieldInput
	fieldInfo
	fieldIsError
	fieldTruncated
	fieldCount
)

// collector turns blocks into parts.
type collector struct {
	*summer
	names   []string
	history bool
	list    []Part
	uses    map[string]use
	results []result
	bare    []int // the calls without tool_info
	rest    rest
}

// use is a call that an answer can belong to. Two different calls with the same ID
// have no tool here, because nobody knows which one was answered.
type use struct {
	name string
	hash [16]byte
	tool *contracts.Tool
}

type result struct {
	at       int
	id, name string
}

// rest holds what came after maxParts.
type rest struct {
	text  []byte
	hash  [16]byte
	used  bool
	calls bool
}

func newCollector(history bool) *collector {
	c := &collector{summer: newSummer(), names: liveFields, history: history, uses: map[string]use{}}
	if history {
		c.names = historyFields
	}
	return c
}

// messages reads the list of messages.
func (c *collector) messages(r *reader) error {
	return r.list(func() error {
		if r.next() != '{' {
			return c.block(r, "user")
		}
		_, err := c.message(r, nil, nil)
		return err
	})
}

// message reads one message and returns its role. names are more fields to keep.
// The blocks are read at once when the role is known, and otherwise at the end.
func (c *collector) message(r *reader, names []string, into []jsontext.Value) (string, error) {
	role, later, started := "", jsontext.Value(nil), false
	err := r.object(func(name string) error {
		switch name {
		case "role":
			if role != "" {
				return ErrTwice
			}
			value, err := r.value()
			// Nobody knows who speaks in a role that is new, so it is looked at
			// like the text of a person.
			if role = "user"; text(value) == "assistant" {
				role = "assistant"
			}
			return err
		case "content":
			if started {
				return ErrTwice
			}
			started = true
			if role != "" {
				return c.content(r, role)
			}
			var err error
			later, err = r.value()
			return err
		}
		return r.field(name, names, into)
	})
	if role == "" {
		role = "user"
	}
	if err != nil || later == nil {
		return role, err
	}
	return role, c.content(newReader(later), role)
}

func (c *collector) content(r *reader, role string) error {
	switch r.next() {
	case '[':
		return r.list(func() error { return c.block(r, role) })
	case 'n':
		return r.token()
	}
	return c.block(r, role) // a text or one block, without a list
}

func (c *collector) block(r *reader, role string) error {
	if r.next() != '{' {
		value, err := r.value()
		if err == nil {
			c.unknown(role, value)
		}
		return err
	}
	if err := r.token(); err != nil {
		return err
	}
	start := r.decoder.InputOffset() - 1
	var f [fieldCount]jsontext.Value
	if err := r.members(func(name string) error { return r.field(name, c.names, f[:]) }); err != nil {
		return err
	}
	switch text(f[fieldType]) {
	case "text":
		part := Part{Role: role, Kind: "text", Text: textOf(f)}
		part.Hash = c.sum(role, part.Kind, part.Text)
		c.put(part)
	case "attachment": // Claude itself never attaches a file
		name := text(f[fieldFileName])
		part := Part{Role: "user", Kind: "attachment", Text: textOf(f), FileName: fileName(name)}
		part.Hash = c.sum(part.Role, part.Kind, name, part.Text)
		c.put(part)
	case "tool_use":
		c.call(f)
	case "tool_result":
		c.answer(f)
	default:
		c.unknown(role, r.body[start:r.decoder.InputOffset()])
	}
	return nil
}

// textOf reads both fields that can hold the text of a block, so that nothing is
// missed when a block has the other one or both.
func textOf(f [fieldCount]jsontext.Value) string {
	first, second := texts(f[fieldText]), texts(f[fieldContent])
	if first != "" && second != "" {
		return first + "\n" + second
	}
	return first + second
}

// unknown takes the texts out of a block that nobody described.
func (c *collector) unknown(role string, block jsontext.Value) {
	part, written := Part{Role: role, Kind: "ignored"}, []string{"written", asText(block)}
	if bytes.IndexByte(block, '"') >= 0 { // otherwise it has no text and no names
		if part.Text = texts(block); part.Text != "" {
			part.Kind = "text"
		}
		// A request can have millions of blocks. What has no place of its own is not sorted.
		if len(c.list) < maxParts {
			written = canonical(block)
		}
	}
	part.Hash = c.sum(append([]string{role, "unknown"}, written...)...)
	c.put(part)
}

func (c *collector) call(f [fieldCount]jsontext.Value) {
	name, id, input := text(f[fieldName]), text(f[fieldID]), f[fieldInput]
	part := Part{Role: "assistant", Kind: "tool_use"}
	part.Hash = c.sum(append(append([]string{part.Role, part.Kind, name, id}, canonical(input)...), canonical(f[fieldInfo])...)...)
	if c.history && input.Kind() == '"' {
		input = jsontext.Value(text(input))
	}
	if f[fieldTruncated].Kind() == 't' {
		input = nil
	}
	part.Tool = toolOf(name, id, input, f[fieldInfo])
	if !c.put(part) {
		return
	}
	if kind := f[fieldInfo].Kind(); len(f[fieldInfo]) == 0 || kind == 'n' {
		c.bare = append(c.bare, len(c.list)-1)
	}
	if clean(id) == "" {
		return
	}
	one := use{name, part.Hash, part.Tool}
	if before, twice := c.uses[id]; twice && (before.tool == nil || before.hash != one.hash) {
		one.tool = nil
	}
	c.uses[id] = one
}

func (c *collector) answer(f [fieldCount]jsontext.Value) {
	name, id := text(f[fieldName]), text(f[fieldUseID])
	part := Part{Role: "user", Kind: "tool_result", Text: textOf(f)}
	failed := "unknown"
	if kind := f[fieldIsError].Kind(); kind == 't' || kind == 'f' {
		is := kind == 't'
		part.IsError, failed = &is, strconv.FormatBool(is)
	}
	part.Hash = c.sum(part.Role, part.Kind, name, id, failed, part.Text)
	if c.put(part) {
		c.results = append(c.results, result{len(c.list) - 1, id, name})
	}
}

// link gives each answer the tool that it belongs to. An answer that names another
// tool than its call, or none that is there, belongs to a tool without an input.
func (c *collector) link() {
	for _, one := range c.results {
		call, found := c.uses[one.id]
		if found && call.tool != nil && (one.name == "" || one.name == call.name) {
			tool := *call.tool
			c.list[one.at].Tool = &tool
			continue
		}
		if found && one.name == "" {
			one.name = call.name
		}
		c.list[one.at].Tool = toolOf(one.name, one.id, jsontext.Value(`{}`), nil)
	}
}

// nameClientTools gives the calls of a prompt the kinds of Claude Code, so that a
// label of a file that was read is found. These calls have run and nobody decides
// about them. Their answers keep the unknown tool, because a name proves nothing
// and a known tool could mean fewer labels. It comes after link.
func (c *collector) nameClientTools() {
	for _, at := range c.bare {
		tool := c.list[at].Tool
		if tool.Kind != "mcp_tool" { // its input cannot be read
			continue
		}
		if kind := claudecode.Kind(tool.Name, tool.Input); kind != "" {
			tool.Kind, tool.MCPServer = kind, nil
		}
	}
}

// put adds a part and says whether it still has a place of its own.
func (c *collector) put(part Part) bool {
	if len(c.list) < maxParts {
		c.list = append(c.list, part)
		return true
	}
	c.rest.used = true
	c.rest.calls = c.rest.calls || part.Kind == "tool_use"
	c.rest.hash = c.sum(string(c.rest.hash[:]), string(part.Hash[:]))
	more := []string{part.FileName, part.Text}
	if part.Tool != nil {
		more = append(more, texts(part.Tool.Input))
	}
	for _, one := range more {
		if one != "" {
			c.rest.text = append(append(c.rest.text, one...), '\n')
		}
	}
	return false
}

// parts returns everything in order. What had no place of its own counts as the
// answer of a tool that nobody knows, because that is looked at most strictly.
func (c *collector) parts() []Part {
	c.link()
	if !c.rest.used {
		return c.list
	}
	return append(c.list, Part{Hash: c.rest.hash, Role: "user", Kind: "tool_result", Text: asText(c.rest.text), Tool: toolOf("", "", jsontext.Value(`{}`), nil)})
}

// summer makes hashes. One for all parts saves much time when there are millions.
type summer struct {
	hash   hash.Hash
	buffer []byte
}

func newSummer() *summer { return &summer{sha256.New(), make([]byte, 4096)} }

// sum is a hash that keeps "ab", "c" and "a", "bc" apart.
func (s *summer) sum(texts ...string) [16]byte {
	s.hash.Reset()
	for _, one := range texts {
		s.hash.Write(append(strconv.AppendInt(s.buffer[:0], int64(len(one)), 10), ':'))
		for len(one) > 0 { // a conversion would copy a text of many MiB
			n := copy(s.buffer, one)
			s.hash.Write(s.buffer[:n])
			one = one[n:]
		}
	}
	return [16]byte(s.hash.Sum(s.buffer[:0]))
}

// canonical gives the same texts for the same value, in whatever order its names
// are. A value that is too large or has a name twice is taken as it is written:
// then another order only means that it is checked again.
func canonical(value jsontext.Value) []string {
	if len(value) <= maxInput {
		sorted := value.Clone()
		if len(value) > 0 && sorted.Canonicalize(jsontext.CanonicalizeRawInts(false), jsontext.CanonicalizeRawFloats(false)) == nil {
			return []string{"sorted", asText(sorted)}
		}
	}
	return []string{"written", asText(value)}
}
