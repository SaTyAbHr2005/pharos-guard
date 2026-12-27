package edge

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/analyse"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

// Offline answers for the hook command when the edge does not. It uses the risk
// rule, after the stops that the server ordered last. No event is recorded, but the session is marked when the agent may have
// read something. files may hold only the folder.
func Offline(files local.Files, program string, action contracts.Action) (contracts.Verdict, error) {
	start := time.Now()
	files = files.ForCaller()
	own, err := newProtection(files.Folder, program, files.Port)
	if err != nil { // without the program, the folder can still be protected
		own, err = newProtection(files.Folder, files.Folder, files.Port)
	}
	unprotected := err != nil
	analyser := analyse.New(files.Settings, own.Own)
	silent := decision.Answer{Decision: "allow", ReasonCode: "degraded"}
	answer := silent
	var effects []contracts.Effect
	var findings []contracts.Finding
	var transform *contracts.Transform
	switch action.Checkpoint {
	case "pre_tool_call":
		effects = effectsOf(analyser, action.Agent.Connector, *action.Tool)
		switch {
		case unprotected: // nobody can say what belongs to Pharos, so nothing is allowed
			answer = decision.NotRunning(decision.RiskRule(nil, nil), false)
		case own.touched(*action.Tool, effects):
			answer = decision.SelfProtection(nil)
		default:
			answer = decision.NotRunning(decision.RiskRule(effects, nil), false)
		}
	case "input":
		text, err := json.Marshal(action.Content.Text)
		if err != nil {
			return contracts.Verdict{}, err
		}
		findings, err = leaks.InJSON("/content/text", text)
		secret := slices.Contains(decision.LabelsOf(findings), "secret")
		answer = decision.NotRunning(decision.PromptRiskRule(err == nil, decision.LabelsOf(findings)), secret)
		if secret {
			if transform, err = cleanedContent(*action.Content); err != nil {
				return contracts.Verdict{}, err
			}
		}
		if _, _, touched := mentioned(analyser, own, action.Content.Mentions, start); touched {
			answer, transform = decision.SelfProtection(nil), nil
		}
	case "post_tool_call":
		if !connectors[action.Agent.Connector].holdsResults {
			break
		}
		content, checked := jsontext.Value(nil), action.Result != nil
		if checked {
			content = action.Result.Value
			findings, err = leaks.InJSON("/result/value", content)
			checked = err == nil
		}
		answer, transform = resultFor(content, checked, findings, func(found []contracts.Finding) decision.Answer {
			return decision.ResultRiskRule(decision.LabelsOf(found))
		})
	case "agent_startup":
		answer = decision.NotRunning(silent, false)
	}
	canStop := action.Checkpoint == "pre_tool_call" || action.Checkpoint == "input" ||
		action.Checkpoint == "post_tool_call" && connectors[action.Agent.Connector].holdsResults
	if canStop && answer.ReasonCode != "self_protection" && stoppedOffline(files, action) {
		answer, transform = decision.Stopped(nil), nil
	}
	reads := action.Checkpoint == "post_tool_call" || action.Checkpoint == "input" && (len(action.Content.Mentions) > 0 || len(findings) > 0) ||
		slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Target.Kind != "tool" })
	if reads && answer.Decision != "deny" {
		if err := local.AddMissed(files.Folder, action.Session.ID); err != nil {
			return contracts.Verdict{}, err
		}
	}
	verdict, err := newVerdict(action, answer, effects, findings, transform, true, start)
	verdict.Message = forPerson(files.Language, action, verdict)
	return verdict, err
}
