// Package copilotstudio reads what the agents of Microsoft Copilot Studio ask before
// they run a tool, and writes the answers. The facts are in docs/connectors.md,
// section 8. Nobody has tested it with a real account.
package copilotstudio

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/clouds"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/entra"
)

const (
	// ID is the name of this connector.
	ID = "copilot_studio"
	// MaxBody is the most that Pharos reads. The vendor names no limit.
	MaxBody = 16 << 20

	maxParts  = 2000 // recent messages and answers
	maxInput  = 1 << 20
	maxName   = 150
	maxID     = 100
	maxReason = 500
)

// Abilities is what the vendor lets Pharos do. A message is seen only when a tool
// follows, and by then the model has it.
var Abilities = contracts.AbilitySet{
	SeesPrompt: "yes", CanBlockPrompt: "no", CanBlockToolCall: "yes", CanRewriteToolCall: "no",
	CanAskUser: "no", SeesToolResult: "yes", CanRewriteToolResult: "no",
	CoversAllTools: "no", StrictOnFailure: "unknown", UserCannotDisable: "yes",
}

// ErrUnreadable never repeats the request. It has to become a block.
var ErrUnreadable = errors.New("the request does not have the form that was expected")

type output struct {
	ToolID   text           `json:"toolId"`
	ToolName text           `json:"toolName"`
	Outputs  jsontext.Value `json:"outputs"`
	At       text           `json:"timestamp"`
}

type request struct {
	Planner *struct {
		UserMessage text `json:"userMessage"`
		History     []struct {
			ID      text `json:"id"`
			Role    text `json:"role"`
			Content text `json:"content"`
			At      text `json:"timestamp"`
		} `json:"chatHistory"`
		// The page of the vendor has both names.
		Outputs []output `json:"previousToolOutputs"`
		Others  []output `json:"previousToolsOutputs"`
	} `json:"plannerContext"`
	Tool *struct {
		ID   text `json:"id"`
		Name text `json:"name"`
	} `json:"toolDefinition"`
	Input jsontext.Value `json:"inputValues"`
	About *struct {
		Agent *struct {
			ID          text `json:"id"`
			Tenant      text `json:"tenantId"`
			Environment text `json:"environmentId"`
		} `json:"agent"`
		User *struct {
			ID     text `json:"id"`
			Tenant text `json:"tenantId"`
		} `json:"user"`
		Conversation text `json:"conversationId"`
	} `json:"conversationMetadata"`
}

// text takes null as well. Another form than a text is an error.
type text string

// Read turns a request into a step: the recent messages and answers, and the tool that
// wants to run. Tenant is the one of the agent.
func Read(body []byte) (clouds.Frame, error) {
	var from request
	// Broken letters are replaced, because an agent can write them.
	if len(body) > MaxBody || json.Unmarshal(body, &from, jsontext.AllowInvalidUTF8(true)) != nil {
		return clouds.Frame{}, ErrUnreadable
	}
	if from.Planner == nil || from.Tool == nil || from.Tool.ID == "" || from.About == nil || from.About.Agent == nil ||
		from.About.Agent.ID == "" || from.About.Conversation == "" || from.Input.Kind() != '{' {
		return clouds.Frame{}, ErrUnreadable
	}
	planner, agent := from.Planner, from.About.Agent
	outputs := slices.Concat(planner.Outputs, planner.Others)
	if len(planner.History)+len(outputs) > maxParts {
		return clouds.Frame{}, ErrUnreadable
	}
	server := "copilot:" + idOf(string(agent.Environment)) + "/" + idOf(string(agent.ID))
	frame := clouds.Frame{
		Kind: "step", Organization: strings.ToLower(string(agent.Tenant)), Product: ID,
		SessionID: stable(string(from.About.Conversation)), Person: personOf(from),
	}
	said := false
	for _, one := range planner.History {
		part := clouds.Part{Role: "assistant", Kind: "text", Text: string(one.Content), Hash: sum("message", one.ID, one.Role, one.Content, one.At)}
		if !strings.EqualFold(string(one.Role), "assistant") { // a new role is not trusted more than a person
			part.Role = "user"
			said = said || one.Content == planner.UserMessage
		}
		frame.Parts = append(frame.Parts, part)
	}
	if !said && planner.UserMessage != "" {
		frame.Parts = append(frame.Parts, clouds.Part{Role: "user", Kind: "text", Text: string(planner.UserMessage), Hash: sum("asked", planner.UserMessage)})
	}
	for _, one := range outputs {
		tool := &contracts.Tool{Kind: "mcp_tool", Name: nameOf(string(one.ToolName), string(one.ToolID)), MCPServer: &server, Input: jsontext.Value(`{}`)}
		frame.Parts = append(frame.Parts, clouds.Part{
			Role: "user", Kind: "tool_result", Text: valuesOf(one.Outputs), Tool: tool, Hash: sum("output", one.ToolID, one.ToolName, one.At, text(one.Outputs)),
		})
	}
	call := &contracts.Tool{Kind: "mcp_tool", Name: nameOf(string(from.Tool.Name), string(from.Tool.ID)), MCPServer: &server, Input: from.Input}
	if !readable(call) {
		// Without its input, no description of the tool may count.
		call = &contracts.Tool{Kind: "other", Name: "unreadable:" + call.Name, Input: jsontext.Value(`{}`)}
	}
	frame.Parts = append(frame.Parts, clouds.Part{Role: "assistant", Kind: "tool_use", Tool: call})
	return frame, nil
}

func personOf(from request) clouds.Person {
	user := from.About.User
	if user == nil || user.ID == "" {
		return clouds.Person{}
	}
	id, tenant := strings.ToLower(string(user.ID)), strings.ToLower(string(user.Tenant))
	person := clouds.Person{ID: stable(tenant + "/" + id)}
	if entra.IsGUID(id) && entra.IsGUID(tenant) {
		person.Directory = person.ID
	}
	return person
}

func readable(tool *contracts.Tool) bool {
	if len(tool.Input) > maxInput {
		return false
	}
	if contracts.CheckInput(tool.Input) == nil {
		return true
	}
	tool.Input = hooks.Repair(tool.Input)
	return contracts.CheckInput(tool.Input) == nil
}

// nameOf has the ID at its end, because anybody who builds an agent can choose a name.
func nameOf(name, id string) string {
	name = strings.TrimSpace(strings.Map(func(letter rune) rune {
		if unicode.IsControl(letter) {
			return -1
		}
		return letter
	}, name))
	if letters := []rune(name); len(letters) > maxName {
		name = string(letters[:maxName]) + "..."
	}
	return cmp.Or(name, "unknown") + " [" + idOf(id) + "]"
}

// idOf returns an ID that is short and cannot look like more than an ID.
func idOf(id string) string {
	plain := !strings.ContainsFunc(id, func(letter rune) bool {
		return !(letter >= 'a' && letter <= 'z' || letter >= 'A' && letter <= 'Z' || letter >= '0' && letter <= '9' || strings.ContainsRune("-_.:", letter))
	})
	if plain && id != "" && len(id) <= maxID {
		return id
	}
	return hashed(id)
}

// stable shortens an ID in a way that always gives the same.
func stable(id string) string {
	if len(id) <= 256 && !strings.ContainsFunc(id, unicode.IsControl) {
		return id
	}
	return hashed(id)
}

func hashed(id string) string {
	hash := sha256.Sum256([]byte(id))
	return "sha256:" + hex.EncodeToString(hash[:])
}

func sum(texts ...text) [16]byte {
	hash := sha256.New()
	for _, one := range texts {
		_, _ = io.WriteString(hash, strconv.Itoa(len(one))+":")
		_, _ = io.WriteString(hash, string(one))
	}
	return [16]byte(hash.Sum(nil))
}

// valuesOf returns every text and number in the outputs of a tool, one in each line. The
// vendor's page has a list, and its example has one object, so the form does not matter.
func valuesOf(value jsontext.Value) string {
	if len(value) == 0 {
		return ""
	}
	decoder := jsontext.NewDecoder(strings.NewReader(string(value)), jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true))
	var found strings.Builder
	for {
		token, err := decoder.ReadToken()
		if err != nil {
			return found.String() // the end
		}
		if kind := token.Kind(); kind == '"' || kind == '0' {
			if found.Len() > 0 {
				found.WriteByte('\n')
			}
			found.WriteString(token.String())
		}
	}
}

// Reasons of our own for a block.
const (
	ByPolicy = iota + 1
	WaitsForApproval
	ByStop
	ByFailure
)

// Allow lets the tool run.
func Allow() []byte { return []byte(`{"blockAction":false}`) }

// Block keeps the tool from running.
func Block(code int, reason, verdict string) []byte {
	reason = strings.TrimSpace(strings.ToValidUTF8(reason, "\uFFFD"))
	if utf8.RuneCountInString(reason) > maxReason {
		reason = string([]rune(reason)[:maxReason-3]) + "..."
	}
	diagnostics := ""
	if verdict != "" {
		inner, _ := json.Marshal(struct {
			Verdict string `json:"verdict_id"`
		}{verdict})
		diagnostics = string(inner) // the vendor wants a text here
	}
	data, err := json.Marshal(struct {
		Block       bool   `json:"blockAction"`
		Code        int    `json:"reasonCode"`
		Reason      string `json:"reason"`
		Diagnostics string `json:"diagnostics,omitzero"`
	}{true, code, cmp.Or(reason, "Pharos stopped this action."), diagnostics})
	if err != nil { // valid texts can always be written
		return []byte(`{"blockAction":true}`)
	}
	return data
}

// HowToGoOn is the end of what a person reads.
func HowToGoOn(string) string { return "To go on, start a new conversation." }
