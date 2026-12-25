package edge

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// pretend answers like the detectors of a server and remembers what it got.
type pretend struct {
	seen  Seen
	err   error
	parts []Part
	limit time.Duration
	// What the server says about orders in a text. It runs in the background.
	orders func([]Part) (Seen, error)
}

func (p *pretend) Look(_ context.Context, limit time.Duration, parts []Part) (Seen, error) {
	p.parts, p.limit = append(p.parts, parts...), limit
	return p.seen, p.err
}

func (p *pretend) Orders(ctx context.Context, parts []Part) (Seen, error) {
	if p.orders == nil {
		return Seen{Complete: true}, nil
	}
	return p.orders(parts)
}

func found(category string, field string) contracts.Finding {
	return contracts.Finding{
		FindingID: "fnd_01MAH2YB56AWYFHD07AETKF7TB", Detector: "test", DetectorVersion: "1", Category: category,
		Severity: "high", Confidence: 0.9, Note: "A thing", Location: &contracts.Location{Field: field, Start: 0, Length: 1},
	}
}

func does(kind, target, value string) contracts.Effect {
	return contracts.Effect{Type: kind, Target: contracts.Target{Kind: target, Value: value}, Certainty: "exact"}
}

// withServer is an edge that has a bundle from its company.
func withServer(t *testing.T, seen Seen) (setup, *pretend) {
	t.Helper()
	s, server := start(t, nil), &pretend{seen: seen}
	s.detectors = server
	s.rules.Load().version = 7
	return s, server
}

func TestWhatIsSentToTheServer(t *testing.T) {
	page := contracts.Tool{Kind: "web_fetch", Name: "WebFetch", Input: text(map[string]string{"url": "https://news.example.net/a"})}
	for name, c := range map[string]struct {
		action func(session string) contracts.Action
		want   []string // the kind and the start of each part
	}{
		"a command that is clear": {func(id string) contracts.Action { return bash(t, id, "cat notes.txt && rm a.txt") }, nil},
		"a program nobody knows":  {func(id string) contracts.Action { return bash(t, id, "make all") }, []string{"bash make all"}},
		"code in a command": {func(id string) contracts.Action { return bash(t, id, `python -c "print(1)"`) },
			[]string{`bash python -c`, "python print(1)"}},
		"code on standard input": {func(id string) contracts.Action { return bash(t, id, "python - <<'E'\nprint(2)\nE") },
			[]string{"bash python -", "python print(2)"}},
		"SQL in a command": {func(id string) contracts.Action { return bash(t, id, `psql -c "select 1 from a"`) },
			[]string{"bash psql", "sql select 1"}},
		"PowerShell": {func(id string) contracts.Action {
			return call(t, id, "shell", "PowerShell", map[string]string{"command": "Invoke-Something"})
		}, []string{"powershell Invoke-Something"}},
		"a program that is written": {func(id string) contracts.Action {
			return call(t, id, "file_write", "Write", map[string]string{"file_path": "a.py", "content": "import os\nprint(3)"})
		}, []string{"python import os"}},
		"a text that is written": {func(id string) contracts.Action {
			return call(t, id, "file_write", "Write", map[string]string{"file_path": "a.md", "content": "one\ntwo"})
		}, nil},
		"a result": {func(id string) contracts.Action { return ran(t, bash(t, id, "cat notes.txt"), "Dear Sam") }, []string{"text Dear Sam"}},
		"a result of a write": {func(id string) contracts.Action {
			return ran(t, bash(t, id, "touch a"), "done")
		}, nil},
		"a message": {func(id string) contracts.Action { return says(t, id, "call Sam") }, []string{"text call Sam"}},
		"a message with a key": {func(id string) contracts.Action {
			return says(t, id, "use AKIA"+strings.Repeat("Q7", 8))
		}, nil},
		"a page before it is there": {func(id string) contracts.Action {
			action := bash(t, id, "x")
			action.Tool = &page
			return action
		}, nil},
	} {
		s, server := withServer(t, Seen{Complete: true})
		s.decide(t, c.action(newID(t, "ses")))
		ok := len(server.parts) == len(c.want)
		for i := 0; ok && i < len(c.want); i++ {
			ok = strings.HasPrefix(server.parts[i].Kind+" "+server.parts[i].Text, c.want[i])
		}
		if !ok || len(c.want) > 0 && server.limit != 250*time.Millisecond {
			t.Errorf("%s: sent %+v, want %q", name, server.parts, c.want)
		}
	}
}

func TestWhenNothingIsSent(t *testing.T) {
	unknown := func(s setup) contracts.Verdict { return s.decide(t, bash(t, newID(t, "ses"), "make all")) }
	for name, change := range map[string]func(setup){
		"without a bundle":              func(s setup) { s.rules.Load().version = 0 },
		"while the server is away":      func(s setup) { s.contact.Store(&contact{problem: "the server does not answer"}) },
		"without anybody to ask at all": func(s setup) { s.detectors = nil },
		"when the company says no":      func(s setup) { s.rules.Load().files.AskDetectors = new(bool) },
	} {
		s, server := withServer(t, Seen{})
		change(s)
		if verdict := unknown(s); len(server.parts) > 0 || verdict.Degraded || verdict.Decision != "allow" {
			t.Errorf("%s: sent %+v, %+v", name, server.parts, verdict)
		}
	}
	// The session has every label that a text could add.
	s, server := withServer(t, Seen{Complete: true})
	session, crm := newID(t, "ses"), "crm"
	export := call(t, session, "mcp_tool", "export_contacts", map[string]string{})
	export.Tool.MCPServer = &crm
	s.decide(t, export)
	s.decide(t, bash(t, session, "cat hr/pay.csv"))
	s.decide(t, ran(t, bash(t, session, "cat notes.txt"), "Dear Sam"))
	if len(server.parts) > 0 {
		t.Errorf("sent %+v", server.parts)
	}
}

// The server finds secrets as well, but the edge has them already.
func TestSecretsStayHere(t *testing.T) {
	key := "AKIA" + strings.Repeat("Q7", 8)
	s, server := withServer(t, Seen{Complete: true, Findings: []contracts.Finding{found("destructive", "/tool/input/command")}})
	verdict := s.decide(t, bash(t, newID(t, "ses"), "make deploy KEY="+key))
	if len(server.parts) == 0 || strings.Contains(server.parts[0].Text, key) {
		t.Errorf("sent %+v", server.parts)
	}
	for _, finding := range verdict.Findings {
		if finding.Category == "destructive" && finding.Location != nil {
			t.Error("the place counts in a text that nobody else has")
		}
	}
	if strings.Contains(s.log.String(), key) || strings.Contains(s.log.String(), "deploy") {
		t.Error("the log holds the input")
	}
}

func TestWhatTheServerFinds(t *testing.T) {
	const field = "/tool/input/command"
	run := func(seen Seen, command string) (contracts.Verdict, setup, string) {
		s, _ := withServer(t, seen)
		session := newID(t, "ses")
		return s.decide(t, bash(t, session, command)), s, session
	}
	// Python that reads a private file and sends it.
	both := Seen{Complete: true, Effects: []contracts.Effect{does("read", "path", "hr/pay.csv"), does("send_external", "domain", "Files.example.net")}}
	verdict, _, _ := run(both, "python report.py")
	expect(t, "code that reads and sends", verdict, "deny", "approval_unavailable", "flow.private_data_out")

	answers := Seen{Complete: true, Effects: append(slices.Clone(both.Effects), does("fetch_external", "domain", "files.example.net"))}
	verdict, _, _ = run(answers, "python report.py")
	expect(t, "the answer to what it sends", verdict, "deny", "approval_unavailable", "flow.private_data_out")
	answers.Effects = append(answers.Effects, does("fetch_external", "domain", "news.example.net"))
	verdict, _, _ = run(answers, "python report.py")
	expect(t, "it reads another place as well", verdict, "deny", "policy", "flow.private_data_out_after_untrusted")

	trusted := Seen{Complete: true, Effects: []contracts.Effect{does("read", "path", "hr/pay.csv"), does("send_external", "domain", "files.example.com")}}
	verdict, _, _ = run(trusted, "python report.py")
	expect(t, "code that sends inside the company", verdict, "allow", "policy", "base.allow")

	hides := Seen{Complete: true, Effects: []contracts.Effect{{Type: "execute", Target: contracts.Target{Kind: "unknown"}, Certainty: "unknown"}}}
	verdict, _, _ = run(hides, "python report.py")
	expect(t, "code that hides something", verdict, "deny", "approval_unavailable", "base.unreadable")

	own, s, _ := run(Seen{Complete: true}, "python report.py")
	expect(t, "code that does nothing", own, "allow", "policy", "base.allow")
	verdict, _, _ = run(Seen{Complete: true, Effects: []contracts.Effect{does("write", "path", s.files.Folder+"/settings.json")}}, "python report.py")
	if verdict.Decision != "allow" { // another edge has another folder, so this is an ordinary file there
		t.Errorf("a file of nobody: %+v", verdict)
	}
	mine, server := withServer(t, Seen{Complete: true})
	// A folder of this system. A path of Linux means another place in a folder of Windows.
	here := filepath.Dir(mine.files.Folder)
	program := func() contracts.Action {
		action := bash(t, newID(t, "ses"), "python report.py")
		action.Tool.Cwd = &here
		return action
	}
	server.seen.Effects = []contracts.Effect{does("write", "path", mine.files.Folder+"/settings.json")}
	expect(t, "code that changes Pharos", mine.decide(t, program()), "deny", "self_protection")

	// A path gets the same checks as one in a command: the folder, links and files
	// that a system reads by itself.
	server.seen.Effects = []contracts.Effect{does("write", "path", "~/.bashrc"), does("write", "path", "D:/home/sam/Documents/PowerShell/profile.ps1")}
	startup := mine.decide(t, program())
	if expect(t, "code that changes a startup file", startup, "deny", "policy", "persist.powershell_profile"); !slices.ContainsFunc(startup.Effects, func(effect contracts.Effect) bool {
		return effect.Type == "change_persistence" && strings.HasSuffix(effect.Target.Value, "/.bashrc")
	}) {
		t.Errorf("the change of .bashrc is missing: %+v", startup.Effects)
	}
	server.seen.Effects = []contracts.Effect{does("delete", "path", mine.files.Folder)}
	expect(t, "code that deletes Pharos", mine.decide(t, program()), "deny", "self_protection")

	labelled, s, session := run(Seen{Complete: true, Findings: []contracts.Finding{found("personal_data", field)}}, "make all")
	if !slices.Contains(labelled.Labels, "personal_data") || !slices.Contains(s.labelsOf(t, session), "personal_data") {
		t.Errorf("personal data in a command: %q", labelled.Labels)
	}

	// Writing a program does not run it.
	s, _ = withServer(t, both)
	written := call(t, newID(t, "ses"), "file_write", "Write", map[string]string{"file_path": "a.py", "content": "import os\nprint(3)"})
	expect(t, "a program that is written", s.decide(t, written), "allow", "policy", "base.allow")
}

// Nearly every installation has no fixed version. That alone is no reason to ask.
func TestPackages(t *testing.T) {
	for severity, want := range map[string]string{"low": "allow", "medium": "deny", "high": "deny"} {
		finding := found("package_risk", "/tool/input/command")
		finding.Severity = severity
		s, _ := withServer(t, Seen{Complete: true, Findings: []contracts.Finding{finding}})
		verdict := s.decide(t, bash(t, newID(t, "ses"), "pip install something"))
		if verdict.Decision != want || len(verdict.Findings) != 1 || want == "deny" && !slices.Equal(verdict.PolicyIDs, []string{"package.suspicious"}) {
			t.Errorf("%s: %s %q, %d findings", severity, verdict.Decision, verdict.PolicyIDs, len(verdict.Findings))
		}
	}
}

func TestTheServerDoesNotAnswer(t *testing.T) {
	for name, answer := range map[string]pretend{
		"an error":   {err: errors.New("no answer in time")},
		"incomplete": {seen: Seen{Complete: false}},
	} {
		s := start(t, nil)
		s.detectors = &answer
		s.rules.Load().version = 7
		verdict := s.decide(t, bash(t, newID(t, "ses"), "make all"))
		if verdict.Decision != "deny" || !verdict.Degraded {
			t.Errorf("%s: a command that nobody could judge: %+v", name, verdict)
		}
		if clear := s.decide(t, bash(t, newID(t, "ses"), "touch a")); clear.Decision != "allow" || clear.Degraded {
			t.Errorf("%s: a command that needs nobody: %+v", name, clear)
		}
		session := newID(t, "ses")
		if after := s.decide(t, ran(t, bash(t, session, "cat notes.txt"), "Dear Sam")); !after.Degraded || after.Decision != "allow" {
			t.Errorf("%s: a result: %+v", name, after)
		}
		if got := s.labelsOf(t, session); !slices.Equal(got, []string{"personal_data"}) {
			t.Errorf("%s: a result that nobody checked gives %q", name, got)
		}
		if message := s.decide(t, says(t, newID(t, "ses"), "hello")); message.Decision != "allow" || !message.Degraded {
			t.Errorf("%s: a message: %+v", name, message)
		}
	}
}

// One late answer must not put a label on files for 90 days. The session keeps it.
func TestWhatNobodyCheckedDoesNotStick(t *testing.T) {
	huge := strings.Repeat("ä", 300<<10)
	for name, c := range map[string]struct {
		seen   Seen
		result string
		sticks bool
	}{
		"no answer":              {Seen{}, "Dear Sam", false},
		"a result over the size": {Seen{Complete: true}, huge, false},
		"a result with personal data over the size": {
			Seen{Complete: true, Findings: []contracts.Finding{found("personal_data", "/result/value")}}, huge, true,
		},
	} {
		s, server := withServer(t, c.seen)
		folder, session, parent := project(t), newID(t, "ses"), newID(t, "ses")
		s.decide(t, at(folder, bash(t, parent, "ls")))
		mine := func(action contracts.Action) contracts.Action {
			action = at(folder, action)
			action.Session.ParentSessionID = &parent
			return action
		}
		read := mine(ran(t, bash(t, session, "cat notes.txt"), c.result))
		s.decide(t, read)
		// Later actions write, also in the parent and in a session that starts now.
		child := newID(t, "ses")
		next := at(folder, bash(t, child, "echo x > three.txt"))
		next.Session.ParentSessionID = &parent
		for _, action := range []contracts.Action{
			mine(bash(t, session, "echo x > one.txt")), at(folder, bash(t, parent, "echo x > two.txt")), next,
		} {
			s.decide(t, action)
			if got := s.labelsOf(t, action.Session.ID); action.Session.ID != parent && !slices.Contains(got, "personal_data") {
				t.Errorf("%s: a session forgot the label: %q", name, got)
			}
		}
		s.decide(t, ran(t, at(folder, bash(t, parent, "echo x > two.txt")), ""))
		for _, file := range []string{"one.txt", "two.txt", "three.txt"} {
			reader := newID(t, "ses")
			s.decide(t, at(folder, bash(t, reader, "cat "+file)))
			if got := slices.Contains(s.labelsOf(t, reader), "personal_data"); got != c.sticks {
				t.Errorf("%s: the label is on %s: %v", name, file, got)
			}
		}

		// Personal data that is really found later must still stick.
		server.seen = Seen{Complete: true, Findings: []contracts.Finding{found("personal_data", "/result/value")}}
		s.decide(t, mine(ran(t, bash(t, session, "cat notes.txt"), "Dear Sam")))
		s.decide(t, mine(bash(t, session, "echo x > four.txt")))
		reader := newID(t, "ses")
		s.decide(t, at(folder, bash(t, reader, "cat four.txt")))
		if !slices.Contains(s.labelsOf(t, reader), "personal_data") {
			t.Errorf("%s: what was found later does not stick", name)
		}
	}
}

func TestHugeResults(t *testing.T) {
	s, server := withServer(t, Seen{Complete: true})
	session := newID(t, "ses")
	verdict := s.decide(t, ran(t, bash(t, session, "cat notes.txt"), strings.Repeat("ä", 300<<10)))
	if len(server.parts) != 1 || len(server.parts[0].Text) > maxPart || !verdict.Degraded || !slices.Contains(s.labelsOf(t, session), "personal_data") {
		t.Errorf("sent %d parts, degraded %v", len(server.parts), verdict.Degraded)
	}
}

// The gateway holds back or cleans an answer. What stays in it still counts.
func TestDetectorsBehindTheGateway(t *testing.T) {
	s, _ := withServer(t, Seen{Complete: true, Findings: []contracts.Finding{found("personal_data", "/result/value")}})
	server := "crm"
	session := newID(t, "ses")
	action := call(t, session, "mcp_tool", "list", map[string]string{})
	action.Tool.MCPServer, action.Checkpoint, action.Agent.Connector = &server, "post_tool_call", "mcp_gateway"
	action.Result = &contracts.Result{Value: text("Sam, password=hunter2-x")}
	verdict := s.decide(t, action)
	if verdict.Decision != "transform" || !slices.Contains(s.labelsOf(t, session), "personal_data") || slices.Contains(s.labelsOf(t, session), "secret") {
		t.Errorf("got %s, %q", verdict.Decision, s.labelsOf(t, session))
	}
}
