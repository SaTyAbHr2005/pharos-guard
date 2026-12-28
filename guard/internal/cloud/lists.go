package cloud

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"slices"
	"strings"
)

func shortHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

// union returns the values of both lists, sorted and without repeats.
func union(first, second []string) []string {
	all := slices.Concat(first, second)
	slices.Sort(all)
	return list(slices.Compact(all))
}

func without(values, known []string) []string {
	return list(slices.DeleteFunc(slices.Clone(values), func(value string) bool { return slices.Contains(known, value) }))
}

// list turns nil into an empty list, because a message has no null lists.
func list[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

// eachString calls visit for every string and name in a JSON value.
func eachString(value jsontext.Value, visit func(string)) error {
	decoder := jsontext.NewDecoder(bytes.NewReader(value))
	for {
		token, err := decoder.ReadToken()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if token.Kind() == '"' {
			visit(token.String())
		}
	}
}

// plain returns all texts of a JSON value.
func plain(value jsontext.Value) string {
	var all strings.Builder
	if err := eachString(value, func(text string) { all.WriteString(text + "\n") }); err != nil {
		return string(value)
	}
	return all.String()
}

// readable returns the part of a tool's input that a person would want to see: the
// command, or the text itself, or else the JSON.
func readable(value jsontext.Value) string {
	var text string
	if value.Kind() == '"' && json.Unmarshal(value, &text) == nil {
		return text
	}
	var shell struct {
		Command *string `json:"command"`
	}
	if value.Kind() == '{' && json.Unmarshal(value, &shell) == nil && shell.Command != nil {
		return *shell.Command
	}
	return string(value)
}
