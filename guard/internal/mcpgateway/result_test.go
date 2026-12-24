package mcpgateway

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// taken takes an answer apart and puts it together again, as the gateway does.
func taken(t testing.TB, text string) (checked string, whole map[string]any, ok bool) {
	t.Helper()
	result := new(mcp.CallToolResult)
	if json.Unmarshal([]byte(text), result) != nil {
		return "", nil, false
	}
	part, held, err := open(result)
	if err != nil {
		return "", nil, false
	}
	again, err := closed(part, held, result.IsError)
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return string(part), asMap(t, again), true
}

func asMap(t testing.TB, value any) map[string]any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber() // every digit counts
	if err := decoder.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

var answers = []string{
	`{"content":[]}`,
	`{"content":[{"type":"text","text":"a\u202eb \ud83d\ude00"}],"isError":true}`,
	`{"content":[{"type":"text","text":"a","annotations":{"audience":["user"],"priority":0.5,"lastModified":"2026-01-01"}}]}`,
	`{"content":[{"type":"image","mimeType":"image/png","data":"AAAA"},{"type":"audio","mimeType":"audio/wav","data":"BBBB"}]}`,
	`{"content":[{"type":"resource","resource":{"uri":"a://b","mimeType":"text/plain","text":"hello"}},{"type":"resource","resource":{"uri":"a://c","blob":"CCCC"}}]}`,
	`{"content":[{"type":"resource_link","uri":"a://b","name":"n","title":"t","description":"d","mimeType":"m","size":5}]}`,
	`{"content":[],"structuredContent":{"b":[1,2.50,12345678901234567890,1e400],"a":{"z":null,"y":true}}}`,
	`{"content":[],"structuredContent":[1,"x"]}`,
}

func TestAnswersStayAsTheyAre(t *testing.T) {
	for _, text := range answers {
		_, got, ok := taken(t, text)
		result := new(mcp.CallToolResult)
		if err := json.Unmarshal([]byte(text), result); err != nil {
			t.Fatal(err)
		}
		if want := asMap(t, result); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s\n got %v\nwant %v", text, got, want)
		}
	}
}

// Whatever a server sends, the edge sees every text that the agent gets.
func TestEverythingIsChecked(t *testing.T) {
	for _, text := range []string{
		`{"content":[{"type":"text","text":"MARK"}]}`,
		`{"content":[{"type":"text","text":"a","_meta":{"x":"MARK"}}],"_meta":{"x":"MARK"}}`,
		`{"content":[{"type":"text","text":"a","TEXT":"MARK","Text":"MARK"}]}`,
		`{"content":[{"type":"text","text":"a","other":"MARK"}],"other":"MARK"}`,
		`{"content":[{"type":"image","mimeType":"MARK","data":"AAAA"}]}`,
		`{"content":[{"type":"resource","resource":{"uri":"MARK","_meta":{"x":"MARK"},"blob":"AAAA"}}]}`,
		`{"content":[{"type":"resource_link","uri":"MARK","name":"MARK","description":"MARK","icons":[{"src":"MARK"}]}]}`,
		`{"content":[],"structuredContent":{"MARK":"MARK"}}`,
		`{"content":[],"content":[{"type":"text","text":"MARK"}]}`,
	} {
		checked, whole, ok := taken(t, text)
		if !ok {
			continue // nothing reaches the agent
		}
		data, err := json.Marshal(whole)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "_meta") {
			t.Errorf("%s: the agent gets notes for its program: %s", text, data)
		}
		if strings.Count(string(data), "MARK") > strings.Count(checked, "MARK") {
			t.Errorf("%s:\nchecked %s\nthe agent gets %s", text, checked, data)
		}
	}
}

func FuzzAnswer(f *testing.F) {
	for _, text := range answers {
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		checked, whole, ok := taken(t, text)
		if !ok {
			return
		}
		content, _ := whole["content"].([]any)
		for _, item := range content {
			one, _ := item.(map[string]any)
			if value, is := one["text"].(string); is {
				quoted, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				var found reply
				if json.Unmarshal([]byte(checked), &found) != nil {
					t.Fatal("what was checked is no JSON")
				}
				seen := false
				for _, item := range found.Content {
					var text string
					seen = seen || json.Unmarshal(item["text"], &text) == nil && text == value
				}
				if !seen {
					t.Errorf("nobody checked %s", quoted)
				}
			}
		}
	})
}
