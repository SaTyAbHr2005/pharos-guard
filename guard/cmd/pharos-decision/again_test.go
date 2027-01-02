package main

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
)

type fields = map[string]any

// recorded is an event with only the parts that are needed.
func recorded(kind string, change fields) fields {
	event := fields{
		"event_type": kind, "actor": fields{"user_id": "usr_local", "groups": []string{"finance"}},
		"agent": fields{"product": "codex", "connector": "codex"}, "findings": []any{},
		"tool":    fields{"kind": "shell", "name": "Bash", "mcp_server": nil},
		"effects": []any{fields{"type": "delete", "target": fields{"kind": "path", "value": "C:/work/private-name.txt", "labels": []string{}}, "certainty": "exact"}},
		"verdict": fields{"decision": "allow", "reason_code": "policy", "policy_ids": []string{"base.allow"}},
		"basis":   fields{"labels": []string{}, "recent": fields{}, "asked": []bool{}, "to_its_subject": false, "degraded": false, "removable": nil},
	}
	for name, value := range change {
		if value == "left out" {
			delete(event, name)
		} else {
			event[name] = value
		}
	}
	return event
}

func basis(change fields) fields {
	all := recorded("", nil)["basis"].(fields)
	for name, value := range change {
		all[name] = value
	}
	return all
}

func policies(t testing.TB, more ...contracts.Policy) []contracts.Policy {
	t.Helper()
	ours, err := decision.BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	return append(ours, more...)
}

var noDeletes = contracts.Policy{ID: "company.x", Mode: "enforce", Cedar: `@id("company.x") @title("x") @what("a") @why("b") @next("c")
	forbid (principal in Pharos::Group::"finance", action == Pharos::Action::"delete", resource);`}

func post(t testing.TB, log *bytes.Buffer, request any) (int, string) {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	asked := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/decide-again", bytes.NewReader(body))
	asked.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	handler(token, nil, nil, slog.New(slog.NewTextHandler(log, nil))).ServeHTTP(recorder, asked)
	return recorder.Code, recorder.Body.String()
}

func TestDecideAgain(t *testing.T) {
	var log bytes.Buffer
	old := recorded("action_decided", fields{"basis": "left out"})
	prompt := recorded("prompt_submitted", fields{"tool": nil})
	stopped := recorded("action_decided", fields{"basis": "left out", "verdict": fields{"decision": "deny", "reason_code": "policy", "policy_ids": []string{"pharos.stop"}}})
	hook := recorded("action_finished", fields{"basis": "left out", "verdict": nil})
	code, text := post(t, &log, fields{"before": policies(t), "after": policies(t, noDeletes), "events": []any{
		old, prompt, recorded("action_decided", nil), stopped, hook,
		recorded("action_decided", fields{"basis": basis(fields{"recent": fields{"delete": 20}})}), recorded("session_started", fields{"basis": "left out"}),
	}})
	const want = `{"asked":3,"fixed":1,"unknown":1,"changed":[` +
		`{"index":2,"before":{"outcome":"allow","approvers":[],"policy_ids":["base.allow"]},"after":{"outcome":"block","approvers":[],"policy_ids":["company.x"]}},` +
		`{"index":5,"before":{"outcome":"ask_person","approvers":["self"],"policy_ids":["limit.many_deletes"]},"after":{"outcome":"block","approvers":[],"policy_ids":["company.x"]}}]}`
	if code != http.StatusOK || text != want {
		t.Errorf("got %d %s\nwant %s", code, text, want)
	}
	if code, text := post(t, &log, fields{"before": policies(t), "after": policies(t), "events": []any{}}); code != http.StatusOK || text != `{"asked":0,"fixed":0,"unknown":0,"changed":[]}` {
		t.Errorf("nothing to do: %d %s", code, text)
	}
	if strings.Contains(log.String(), "private-name") || strings.Contains(log.String(), "company.x") {
		t.Errorf("the log holds a part of the request: %s", log.String())
	}
}

func TestWhatIsNotDecidedAgain(t *testing.T) {
	const private = "private-name"
	good := recorded("action_decided", nil)
	bad := func(change fields) []any { return []any{good, recorded("action_decided", change)} }
	broken := contracts.Policy{ID: "x", Mode: "enforce", Cedar: "permit (" + private}
	effect := func(kind, label string) []any {
		return []any{fields{"type": kind, "target": fields{"kind": "path", "value": private, "labels": []string{label}}, "certainty": "exact"}}
	}
	many := make([]any, maxEvents+1)
	for i := range many {
		many[i] = good
	}
	for name, c := range map[string]struct {
		request fields
		want    string
	}{
		"too many":          {fields{"events": many}, "more than 2000 events"},
		"a broken policy":   {fields{"after": policies(t, broken), "events": bad(nil)}, "The policies in after"},
		"no policies":       {fields{"before": nil, "events": bad(nil)}, "right form"},
		"another type":      {fields{"events": bad(fields{"effects": private})}, "right form"},
		"no tool":           {fields{"events": bad(fields{"tool": nil})}, "Event 1 "},
		"no agent":          {fields{"events": bad(fields{"agent": nil})}, "Event 1 "},
		"a strange label":   {fields{"events": bad(fields{"basis": basis(fields{"labels": []string{private}})})}, "Event 1 "},
		"a strange effect":  {fields{"events": bad(fields{"effects": effect(private, "secret")})}, "Event 1 "},
		"a strange mark":    {fields{"events": bad(fields{"effects": effect("read", private)})}, "Event 1 "},
		"a negative number": {fields{"events": bad(fields{"basis": basis(fields{"recent": fields{"delete": -1}})})}, "Event 1 "},
		"too much to clean": {fields{"events": bad(fields{"basis": basis(fields{"removable": 1})})}, "Event 1 "},
		"half asked":        {fields{"events": bad(fields{"basis": basis(fields{"asked": []bool{true, false}})})}, "Event 1 "},
	} {
		request := fields{"before": policies(t), "after": policies(t)}
		for field, value := range c.request {
			request[field] = value
		}
		var log bytes.Buffer
		code, text := post(t, &log, request)
		if code != http.StatusUnprocessableEntity || !strings.Contains(text, c.want) || strings.Contains(text+log.String(), private) {
			t.Errorf("%s: %d %s, log %s", name, code, text, log.String())
		}
	}
}

func TestBuiltInPolicies(t *testing.T) {
	code, text := ask(t, "GET", "/v1/policies/built-in", "Bearer "+token, nil)
	var found struct{ Policies []ourPolicy }
	if err := json.Unmarshal([]byte(text), &found, json.MatchCaseInsensitiveNames(true)); err != nil || code != http.StatusOK {
		t.Fatalf("%d %s", code, text)
	}
	ours := policies(t)
	if len(found.Policies) != len(ours) {
		t.Fatalf("%d policies, want %d", len(found.Policies), len(ours))
	}
	for i, one := range found.Policies {
		if one.ID != ours[i].ID || one.Cedar != ours[i].Cedar || one.Title == "" {
			t.Errorf("%+v", one)
		}
	}
}

// BenchmarkDecideAgain sends the most events that one request may have, with the
// built-in policies and one more.
func BenchmarkDecideAgain(b *testing.B) {
	events := make([]any, maxEvents)
	for i := range events {
		events[i] = recorded("action_decided", fields{"effects": []any{
			fields{"type": "read", "target": fields{"kind": "path", "value": fmt.Sprintf("C:/work/%d.txt", i), "labels": []string{}}, "certainty": "exact"},
			fields{"type": "delete", "target": fields{"kind": "path", "value": fmt.Sprintf("C:/work/%d.txt", i), "labels": []string{}}, "certainty": "exact"},
		}})
	}
	request := fields{"before": policies(b), "after": policies(b, noDeletes), "events": events}
	var log bytes.Buffer
	for b.Loop() {
		if code, text := post(b, &log, request); code != http.StatusOK || !strings.HasPrefix(text, `{"asked":2000,`) {
			b.Fatal(code, text[:min(len(text), 200)])
		}
	}
	b.ReportMetric(maxEvents*float64(b.N)/b.Elapsed().Seconds(), "events/s")
}
