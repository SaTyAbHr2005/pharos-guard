package mcpgateway

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"slices"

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
			held = append(held, binary{i, false, item["data"]})
			item["data"] = nothing
		case "resource":
			var resource object
			if jsonv2.Unmarshal(item["resource"], &resource) != nil {
				return nil, nil, bad
			}
			delete(resource, "_meta")
			if blob, has := resource["blob"]; has {
				held = append(held, binary{i, true, blob})
				resource["blob"] = nothing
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
			item["data"] = one.data
			continue
		}
		var resource object
		if jsonv2.Unmarshal(item["resource"], &resource) != nil {
			return nil, bad
		}
		resource["blob"] = one.data
		var err error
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
