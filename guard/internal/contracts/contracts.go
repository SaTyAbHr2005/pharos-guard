// Package contracts reads and writes the messages that every part of Pharos
// shares. The JSON Schema files are the source of truth: each message is
// checked against them when it is read and again when it is written.
package contracts

import (
	"bytes"
	"embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Version is the version that all messages share. Readers accept every 1.x.
const Version = "1.2"

const (
	maxDepth       = 64
	maxMessageSize = 1 << 20
	maxBundleSize  = 16 << 20
	timeFormat     = "2006-01-02T15:04:05.000Z"
)

// Go can embed only files inside this module, so this folder is a copy of
// contracts/schemas. A test fails when the two differ.
//
//go:embed schemas/*.json
var schemaFiles embed.FS

type named interface{ schemaName() string }

// Contract is any top-level message.
type Contract interface {
	Action | Finding | Verdict | Event | Approval | Abilities | Bundle | DetectRequest | DetectAnswer
	named
}

// Decode reads one message strictly. Errors never repeat the message's values.
func Decode[T Contract](data []byte) (T, error) {
	var message T
	if err := check(message.schemaName(), data); err != nil {
		return *new(T), err
	}
	if err := json.Unmarshal(data, &message); err != nil {
		return *new(T), fmt.Errorf("%s: a value has the wrong type", message.schemaName())
	}
	return message, nil
}

// Encode writes one message, and refuses to write one that breaks the contract.
func Encode[T Contract](message T) ([]byte, error) {
	data, err := json.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot be written as JSON", message.schemaName())
	}
	if err := check(message.schemaName(), data); err != nil {
		return nil, err
	}
	return data, nil
}

func check(name string, data []byte) error {
	limit := maxMessageSize
	if name == "bundle" {
		limit = maxBundleSize
	}
	if len(data) > limit {
		return fmt.Errorf("%s: larger than %d bytes", name, limit)
	}
	if err := checkJSON(data, maxDepth); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	schemas, err := compiled()
	if err != nil {
		return err
	}
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s: not valid JSON", name)
	}
	if err := schemas[name].Validate(value); err != nil {
		var invalid *jsonschema.ValidationError
		if !errors.As(err, &invalid) {
			return fmt.Errorf("%s: does not follow its schema", name)
		}
		for len(invalid.Causes) > 0 {
			invalid = invalid.Causes[0]
		}
		// Only the place is reported. The library's own text can hold values.
		return fmt.Errorf("%s: /%s breaks the rule %q", name,
			strings.Join(invalid.InstanceLocation, "/"), path.Join(invalid.ErrorKind.KeywordPath()...))
	}
	return nil
}

// checkJSON refuses what JSON readers disagree about, before anything is
// parsed into memory. The decoder itself refuses repeated names and broken Unicode.
func checkJSON(data []byte, levels int) error {
	decoder := jsontext.NewDecoder(bytes.NewReader(data))
	for started := false; ; started = true {
		if started && decoder.StackDepth() == 0 {
			if _, err := decoder.ReadToken(); err != io.EOF {
				return errors.New("more than one JSON value")
			}
			return nil
		}
		token, err := decoder.ReadToken()
		if err != nil {
			return fmt.Errorf("not strict JSON at byte %d", decoder.InputOffset())
		}
		if decoder.StackDepth() > levels {
			return fmt.Errorf("more than %d levels", levels)
		}
		if token.Kind() == '0' && !fitsFloat(token.String()) {
			return errors.New("a number does not fit in 64 bits")
		}
	}
}

// CheckInput says whether an action can hold this as the input of a tool. It is
// two levels deep in an action.
func CheckInput(data []byte) error {
	if err := checkJSON(data, maxDepth-2); err != nil {
		return err
	}
	if jsontext.Value(data).Kind() != '{' {
		return errors.New("not an object")
	}
	return nil
}

func fitsFloat(literal string) bool {
	value, err := strconv.ParseFloat(literal, 64)
	if err != nil || math.IsInf(value, 0) {
		return false
	}
	mantissa, _, _ := strings.Cut(strings.ToLower(literal), "e")
	return value != 0 || !strings.ContainsAny(mantissa, "123456789")
}

var compiled = sync.OnceValues(func() (map[string]*jsonschema.Schema, error) {
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	compiler.RegisterFormat(&jsonschema.Format{Name: "date-time", Validate: func(value any) error {
		text, ok := value.(string)
		if !ok {
			return nil
		}
		_, err := time.Parse(timeFormat, text)
		return err
	}})
	files, err := schemaFiles.ReadDir("schemas")
	if err != nil {
		return nil, err
	}
	const base = "https://pharos.example/schemas/"
	for _, file := range files {
		data, err := schemaFiles.ReadFile("schemas/" + file.Name())
		if err != nil {
			return nil, err
		}
		document, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		if err := compiler.AddResource(base+file.Name(), document); err != nil {
			return nil, err
		}
	}
	schemas := map[string]*jsonschema.Schema{}
	for _, file := range files {
		schema, err := compiler.Compile(base + file.Name())
		if err != nil {
			return nil, err
		}
		schemas[strings.TrimSuffix(file.Name(), ".schema.json")] = schema
	}
	return schemas, nil
})
