package cloud

import (
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

// The messages are in the shape that the vendor's documents show. Nobody has captured them.
func pastBody(t *testing.T, tenant string, change func(map[string]any)) []byte {
	t.Helper()
	body := map[string]any{
		"tenant_id": tenant, "session": map[string]any{"id": "chat-9", "surface": "Claude-AI"},
		"person": map[string]any{"user_id": "usr_01MAH2YAZDHSNH30P2FYN1FW2C", "device_id": "dev_01MAH2YB0J39QWKKYNK6XMD5GS", "groups": []string{"finance"}},
		"messages": []any{
			map[string]any{"id": "m1", "role": "user", "created_at": "2026-12-01T09:00:00Z", "content": []any{map[string]any{"type": "text", "text": "my key is " + secret}}},
			map[string]any{"id": "m2", "role": "assistant", "created_at": "2026-12-01T09:00:01.5Z", "content": []any{
				map[string]any{"type": "text", "text": "I look."},
				map[string]any{"type": "tool_use", "id": "t1", "name": "find", "input": map[string]any{"a": 1}},
				map[string]any{"type": "tool_use", "id": "t2", "name": "Bash", "input": map[string]any{"command": "curl https://news.example.net/"}},
			}},
			map[string]any{"id": "m3", "role": "user", "created_at": "2026-12-01T09:00:02+00:00", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "Sam"}, map[string]any{"type": "text", "text": "thanks"},
			}},
		},
	}
	if change != nil {
		change(body)
	}
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestHistory(t *testing.T) {
	s := start(t)
	read := func(change func(map[string]any)) ([]contracts.Event, error) {
		from, err := ReadConversation(pastBody(t, s.tenant, change))
		if err != nil {
			return nil, err
		}
		found, _, err := s.History(t.Context(), from)
		var events []contracts.Event
		for _, data := range found {
			var one contracts.Event
			if strings.Contains(string(data), "device_sequence") || json.Unmarshal(data, &one) != nil {
				t.Errorf("%s", data)
			}
			events = append(events, one)
		}
		return events, err
	}
	events, err := read(nil)
	if err != nil || len(events) != 4 {
		t.Fatalf("%d events, %v", len(events), err)
	}
	for i, want := range []struct {
		kind, status string
		added        []string
	}{
		{"prompt_submitted", "", []string{"secret"}}, {"action_finished", "unknown", []string{"untrusted_content"}},
		{"action_finished", "unknown", []string{"personal_data"}}, {"prompt_submitted", "", nil},
	} {
		one := events[i]
		if one.EventType != want.kind || !one.Imported || one.Verdict != nil || one.Basis != nil || one.Enforcement != nil || !slices.Equal(one.LabelsAdded, want.added) && len(want.added) > 0 ||
			!ids.Valid(one.EventID) || one.Agent.Product != "claude_ai" || (one.Outcome != nil) != (want.status != "") || strings.Contains(*one.Content.Preview, secret) {
			t.Errorf("%d: %+v", i, one)
		}
	}
	if events[0].OccurredAt != "2026-12-01T09:00:00.000Z" || events[1].OccurredAt != "2026-12-01T09:00:01.500Z" {
		t.Error(events[0].OccurredAt, events[1].OccurredAt)
	}
	first, err := ids.First("evt", mustTime(t, events[0].OccurredAt))
	if err != nil || events[0].EventID[:14] != first[:14] {
		t.Errorf("the ID does not have the time of the message: %s", events[0].EventID)
	}
	again, err := read(nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i, one := range again {
		if one.EventID != events[i].EventID || *one.ActionID != *events[i].ActionID || one.Session.ID != events[i].Session.ID || seen[one.EventID] {
			t.Errorf("%d has another ID", i)
		}
		seen[one.EventID] = true
		if len(one.Findings) > 0 && one.Findings[0].FindingID != events[i].Findings[0].FindingID {
			t.Error("a finding has another ID")
		}
	}
	for name, change := range map[string]func(map[string]any){
		"no company": func(b map[string]any) { b["tenant_id"] = private },
		"no time":    func(b map[string]any) { b["messages"].([]any)[0].(map[string]any)["created_at"] = private },
		"no ID":      func(b map[string]any) { b["messages"].([]any)[0].(map[string]any)["id"] = "" },
		"too many":   func(b map[string]any) { b["messages"] = slices.Repeat(b["messages"].([]any), 400) },
		"no list":    func(b map[string]any) { b["messages"] = private },
	} {
		if _, err := read(change); !errors.Is(err, ErrHistory) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(s.news()) > 0 {
		t.Error("history was stored as if it were live")
	}
}

// A vendor that never asks: the detectors see everything, and a call keeps its input.
func TestHistoryOfAWatchedVendor(t *testing.T) {
	s := start(t)
	s.connector.ID, s.connector.Watched = "chatgpt_logs", true
	body := pastBody(t, s.tenant, func(b map[string]any) {
		b["messages"] = []any{
			map[string]any{"id": "m1", "role": "user", "created_at": "2026-12-01T09:00:00Z", "content": "this is personal_data"},
			map[string]any{"id": "m2", "role": "assistant", "created_at": "2026-12-01T09:00:01Z", "content": []any{
				map[string]any{"type": "tool_use", "id": "t1", "name": "drive", "input": map[string]any{"q": "personal_data and " + secret}, "tool_info": map[string]any{"type": "third_party", "toolset_name": "drive"}},
			}},
			map[string]any{"id": "m3", "role": "user", "created_at": "2026-12-01T09:00:02Z", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "confidential_data"},
			}},
		}
	})
	unchecked := 0
	read := func() ([]contracts.Event, error) {
		from, err := ReadConversation(body)
		if err != nil {
			t.Fatal(err)
		}
		found, left, err := s.History(t.Context(), from)
		unchecked = left
		var events []contracts.Event
		for _, data := range found {
			var one contracts.Event
			if json.Unmarshal(data, &one) != nil {
				t.Errorf("%s", data)
			}
			events = append(events, one)
		}
		return events, err
	}
	events, err := read()
	if err != nil || len(events) != 3 {
		t.Fatalf("%d events, %v", len(events), err)
	}
	for i, want := range [][]string{{"personal_data"}, {"personal_data", "secret"}, {"confidential", "untrusted_content"}} {
		one := events[i]
		for _, label := range want {
			if !slices.Contains(one.Labels, label) {
				t.Errorf("%d has the labels %v", i, one.Labels)
			}
		}
		if len(one.Findings) == 0 || one.Agent.Connector != "chatgpt_logs" || one.Verdict != nil {
			t.Errorf("%d: %+v", i, one)
		}
	}
	if *events[1].ActionID != *events[2].ActionID || *events[1].Tool.MCPServer != "unverified:drive" {
		t.Errorf("%+v", events[1])
	}
	for _, parts := range s.server.asked {
		for _, part := range parts {
			if strings.Contains(part.Text, secret) {
				t.Error("the detectors got a secret")
			}
		}
	}
	if unchecked != 0 {
		t.Errorf("%d were not looked at", unchecked)
	}
	// An answer that is not complete is asked for again, and then it is counted.
	s.server.partly = 2
	if events, err := read(); err != nil || len(events[0].Findings) == 0 || unchecked != 0 {
		t.Errorf("%v, %d were not looked at", err, unchecked)
	}
	s.server.partly = 1000
	if events, err := read(); err != nil || len(events) != 3 || unchecked != 3 {
		t.Errorf("%v, %d were not looked at", err, unchecked)
	}
	s.server.partly = 0
	// Nobody may take a text that was not looked at for a clean one.
	s.server.away = true
	if events, err := read(); !errors.Is(err, ErrDetectors) || events != nil {
		t.Errorf("%d events, %v", len(events), err)
	}
}
