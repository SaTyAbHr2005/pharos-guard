package claudeenterprise

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"regexp"
	"slices"
	"unicode/utf8"
	"unsafe"
)

// Errors never repeat the request.
var (
	ErrTooLarge = errors.New("the request is larger than 64 MiB")
	ErrNotJSON  = errors.New("the request is not the JSON that was expected")
	ErrTwice    = errors.New("a field of the request is there twice")
	ErrDeep     = errors.New("the request has more than 10,000 levels")
	ErrMissing  = errors.New("the request lacks a field that Pharos needs")
)

// reader walks through a request once. What it returns are parts of the request
// itself and not copies, because a request can have 64 MiB.
type reader struct {
	body    []byte
	decoder *jsontext.Decoder
}

// newReader takes broken Unicode and names that are there twice, because both can
// come from a person or an agent: an answer that counts as a failure could let the
// request through. Broken letters are replaced, and field refuses a name twice.
func newReader(body []byte) *reader {
	return &reader{body, jsontext.NewDecoder(bytes.NewBuffer(body), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))}
}

const maxLevels = 10_000 // of the JSON package

// tooDeep says whether the levels are the reason that a body cannot be read.
func tooDeep(body []byte) bool {
	level, quoted := 0, false
	for i := 0; i < len(body); i++ {
		switch one := body[i]; {
		case quoted && one == '\\':
			i++
		case one == '"':
			quoted = !quoted
		case quoted:
		case one == '{' || one == '[':
			if level++; level > maxLevels {
				return true
			}
		case one == '}' || one == ']':
			level--
		}
	}
	return false
}

func (r *reader) next() jsontext.Kind { return r.decoder.PeekKind() }

func (r *reader) token() error {
	if _, err := r.decoder.ReadToken(); err != nil {
		return ErrNotJSON
	}
	return nil
}

func (r *reader) value() (jsontext.Value, error) {
	value, err := r.decoder.ReadValue()
	if err != nil {
		return nil, ErrNotJSON
	}
	// The value of the decoder is only good until the next one is read.
	end := int(r.decoder.InputOffset())
	return r.body[end-len(value) : end : end], nil
}

// ended says whether nothing comes after the value.
func (r *reader) ended() bool {
	_, err := r.decoder.ReadToken()
	return err == io.EOF
}

// object calls each with every name. It has to read the value.
func (r *reader) object(each func(name string) error) error {
	if err := r.token(); err != nil {
		return err
	}
	return r.members(each)
}

// members does the same after the bracket was read.
func (r *reader) members(each func(name string) error) error {
	for r.next() != '}' {
		name, err := r.decoder.ReadToken()
		if err != nil {
			return ErrNotJSON
		}
		if err := each(name.String()); err != nil {
			return err
		}
	}
	return r.token()
}

// list calls each for every value. It has to read the value.
func (r *reader) list(each func() error) error {
	if err := r.token(); err != nil {
		return err
	}
	for r.next() != ']' {
		if err := each(); err != nil {
			return err
		}
	}
	return r.token()
}

// field keeps the value of a name that is in the list, and skips all others.
func (r *reader) field(name string, names []string, into []jsontext.Value) error {
	at := slices.Index(names, name)
	if at < 0 {
		if r.decoder.SkipValue() != nil {
			return ErrNotJSON
		}
		return nil
	}
	if into[at] != nil {
		return ErrTwice
	}
	var err error
	into[at], err = r.value()
	return err
}

// fields reads an object. Something else has no fields.
func fields(value jsontext.Value, names []string, into []jsontext.Value) error {
	if value.Kind() != '{' {
		return nil
	}
	r := newReader(value)
	return r.object(func(name string) error { return r.field(name, names, into) })
}

// text returns a text, or "" for something else. Broken letters are replaced.
func text(value jsontext.Value) string {
	if value.Kind() != '"' {
		return ""
	}
	if inner := value[1 : len(value)-1]; bytes.IndexByte(inner, '\\') < 0 && utf8.Valid(inner) {
		return string(inner)
	}
	return asText(unquote(make([]byte, 0, len(value)), value))
}

// unquote adds the text of a JSON string. The only possible error is about broken
// letters, and those are replaced.
func unquote(to []byte, value jsontext.Value) []byte {
	to, _ = jsontext.AppendUnquote(to, value)
	return to
}

// asText makes a string without a copy. Nobody may change the bytes afterwards.
func asText(data []byte) string { return unsafe.String(unsafe.SliceData(data), len(data)) }

var typeName = regexp.MustCompile(`\A"[a-z0-9_.-]{1,64}"\z`)

// texts returns every text in a value, one in each line. So a form that nobody
// described cannot hide one. Names of fields and names of types are left out.
func texts(value jsontext.Value) string {
	switch value.Kind() {
	case '"':
		return text(value)
	case '{', '[':
	default:
		return ""
	}
	r, found, isType := newReader(value), make([]byte, 0, len(value)), false
	for {
		kind, count := r.decoder.StackIndex(r.decoder.StackDepth())
		if r.next() != '"' {
			if r.token() != nil {
				return asText(found) // the end
			}
			continue
		}
		one, err := r.value()
		if err != nil {
			return asText(found)
		}
		if kind == '{' && count%2 == 0 {
			isType = string(one) == `"type"`
			continue
		}
		if kind == '{' && isType && typeName.Match(one) {
			continue
		}
		if len(found) > 0 {
			found = append(found, '\n')
		}
		found = unquote(found, one)
	}
}
