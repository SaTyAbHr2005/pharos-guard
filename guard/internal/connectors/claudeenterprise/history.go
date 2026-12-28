package claudeenterprise

import (
	"encoding/json/jsontext"
	"time"
)

// HistoryMessage is one message that the Compliance API remembers.
type HistoryMessage struct {
	ID, Role  string
	CreatedAt string // in the form of the messages of Pharos
	Parts     []Part
}

var messageFields = []string{"id", "created_at", "files"}

// ReadHistory reads the messages of a chat, or of a session on a computer or in the
// cloud of the vendor. There the input of a call is a text with JSON, and it can be
// cut off. An error means that the list cannot be read.
func ReadHistory(messages jsontext.Value) ([]HistoryMessage, error) {
	if len(messages) > MaxBody {
		return nil, ErrTooLarge
	}
	r, c := newReader(messages), newCollector(true)
	if r.next() != '[' {
		return nil, ErrNotJSON
	}
	found, ends := []HistoryMessage{}, []int{}
	err := r.list(func() error {
		if r.next() != '{' {
			return ErrMissing
		}
		var f [3]jsontext.Value
		role, err := c.message(r, messageFields, f[:])
		if err != nil {
			return err
		}
		if err := c.files(f[2]); err != nil {
			return err
		}
		at, err := time.Parse(time.RFC3339Nano, text(f[1]))
		one := HistoryMessage{ID: stable(text(f[0])), Role: role, CreatedAt: at.UTC().Format("2006-01-02T15:04:05.000Z")}
		if err != nil || one.ID == "" {
			return ErrMissing
		}
		if c.rest.used {
			return ErrTooLarge
		}
		found, ends = append(found, one), append(ends, len(c.list))
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !r.ended() {
		return nil, ErrNotJSON
	}
	c.link()
	start := 0
	for i, end := range ends {
		found[i].Parts = c.list[start:end:end]
		start = end
	}
	return found, nil
}

// files adds the files of a chat message. Only their names are there.
func (c *collector) files(value jsontext.Value) error {
	if value.Kind() != '[' {
		return nil
	}
	r := newReader(value)
	return r.list(func() error {
		one, err := r.value()
		if err != nil {
			return err
		}
		var f [1]jsontext.Value
		if err := fields(one, []string{"filename"}, f[:]); err != nil {
			return err
		}
		if name := text(f[0]); name != "" {
			part := Part{Role: "user", Kind: "attachment", FileName: fileName(name)}
			part.Hash = c.sum(part.Role, part.Kind, name, "")
			c.put(part)
		}
		return nil
	})
}
