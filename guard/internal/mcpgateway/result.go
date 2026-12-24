package mcpgateway

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func rawJSON(value jsontext.Value) json.RawMessage { return json.RawMessage(value) }

type object = map[string]jsontext.Value

// reply is the part of an answer that an agent gets.
type reply struct {
	Content    []object       `json:"content"`
	Structured jsontext.Value `json:"structuredContent,omitzero"`
}

// binary is a picture, a sound or a file that Pharos cannot look into. It stays
// here while the edge checks the rest.
type binary struct {
	item     int
	resource bool
	data     jsontext.Value
	shown    jsontext.Value // what the edge gets instead: nothing, or the text in it
}

var nothing = jsontext.Value(`""`)

// open takes an answer apart: the part that is checked, and binary data.
func open(result *mcp.CallToolResult) (jsontext.Value, []binary, error) {
	bad := errors.New("the answer cannot be read")
	data, err := json.Marshal(result)
	if err != nil {
		return nil, nil, bad
	}
	var answer reply
	if jsonv2.Unmarshal(data, &answer) != nil {
		return nil, nil, bad
	}
	var held []binary
	for i, item := range answer.Content {
		// Notes for the program of the agent. Nobody would see what is in them.
		delete(item, "_meta")
		var kind string
		if jsonv2.Unmarshal(item["type"], &kind) != nil {
			return nil, nil, bad
		}
		switch kind {
		case "image", "audio":
			held = append(held, binary{i, false, item["data"], inside(item["data"])})
			item["data"] = held[len(held)-1].shown
		case "resource":
			var resource object
			if jsonv2.Unmarshal(item["resource"], &resource) != nil {
				return nil, nil, bad
			}
			delete(resource, "_meta")
			if blob, has := resource["blob"]; has {
				held = append(held, binary{i, true, blob, inside(blob)})
				resource["blob"] = held[len(held)-1].shown
			}
			if item["resource"], err = write(resource); err != nil {
				return nil, nil, bad
			}
		}
	}
	checked, err := write(answer)
	return checked, held, err
}

// closed puts an answer together again.
func closed(checked jsontext.Value, held []binary, isError bool) (*mcp.CallToolResult, error) {
	bad := errors.New("the cleaned answer cannot be read")
	var answer reply
	if jsonv2.Unmarshal(checked, &answer) != nil {
		return nil, bad
	}
	for _, one := range held {
		if one.item >= len(answer.Content) {
			return nil, bad
		}
		item := answer.Content[one.item]
		if !one.resource {
			data, err := one.after(item["data"])
			if err != nil {
				return nil, bad
			}
			item["data"] = data
			continue
		}
		var resource object
		if jsonv2.Unmarshal(item["resource"], &resource) != nil {
			return nil, bad
		}
		data, err := one.after(resource["blob"])
		if err != nil {
			return nil, bad
		}
		resource["blob"] = data
		if item["resource"], err = write(resource); err != nil {
			return nil, bad
		}
	}
	data, err := write(answer)
	if err != nil {
		return nil, bad
	}
	result := new(mcp.CallToolResult)
	if json.Unmarshal(data, result) != nil {
		return nil, bad
	}
	result.IsError = isError
	return result, nil
}

// inside returns the text in binary data, such as an SVG picture or a settings
// file. Real binary data looks like nothing.
func inside(data jsontext.Value) jsontext.Value {
	var raw []byte
	if jsonv2.Unmarshal(data, &raw) != nil || !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return nothing
	}
	text, err := jsonv2.Marshal(string(raw))
	if err != nil {
		return nothing
	}
	return text
}

// after returns the data again, or the cleaned text when something was removed.
func (b binary) after(shown jsontext.Value) (jsontext.Value, error) {
	var before, now string
	if jsonv2.Unmarshal(b.shown, &before) != nil || jsonv2.Unmarshal(shown, &now) != nil {
		return nil, errors.New("the cleaned data cannot be read")
	}
	if now == before {
		return b.data, nil
	}
	return jsonv2.Marshal([]byte(now))
}

func write(value any) (jsontext.Value, error) {
	return jsonv2.Marshal(value, jsonv2.Deterministic(true))
}

func says(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, IsError: true}
}

// add puts one more text at the end of an answer.
func add(result *mcp.CallToolResult, text string) {
	result.Content = append(slices.Clip(result.Content), &mcp.TextContent{Text: text})
}
