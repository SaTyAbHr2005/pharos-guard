package contracts

import "encoding/json/jsontext"

// The types below follow contracts/schemas. A pointer is a field that may be null.

// Session is one conversation or task with one agent.
type Session struct {
	ID              string  `json:"id"`
	VendorSessionID *string `json:"vendor_session_id"`
	ParentSessionID *string `json:"parent_session_id"`
	SubAgentID      *string `json:"sub_agent_id"`
}

// Actor is the person and the device behind a message.
type Actor struct {
	UserID         string   `json:"user_id"`
	DeviceID       string   `json:"device_id"`
	Groups         []string `json:"groups"`
	IdentitySource string   `json:"identity_source"`
}

// Agent is the program that acts for the person.
type Agent struct {
	Vendor    string  `json:"vendor"`
	Product   string  `json:"product"`
	Version   *string `json:"version"`
	Connector string  `json:"connector"`
}

// Target is what an effect touches.
type Target struct {
	Kind   string   `json:"kind"`
	Value  string   `json:"value"`
	Labels []string `json:"labels"`
}

// Effect is something an action would really do.
type Effect struct {
	Type      string `json:"type"`
	Target    Target `json:"target"`
	Certainty string `json:"certainty"`
}

// Tool is the tool call inside an action.
type Tool struct {
	Kind         string         `json:"kind"`
	Name         string         `json:"name"`
	VendorCallID *string        `json:"vendor_call_id"`
	MCPServer    *string        `json:"mcp_server"`
	Input        jsontext.Value `json:"input"`
	Cwd          *string        `json:"cwd"`
	Declared     *Declared      `json:"declared"` // only for a function
}

// Declared is what a developer says that a function does.
type Declared struct {
	Effects []string `json:"effects"`
	Labels  []string `json:"labels"`
}

// Content is a message to or from the agent.
type Content struct {
	Role     string   `json:"role"`
	Text     string   `json:"text"`
	Mentions []string `json:"mentions"`
}

// Result is what a tool returned.
type Result struct {
	IsError    *bool          `json:"is_error"` // nil when the agent does not say
	Value      jsontext.Value `json:"value"`
	DurationMS *int64         `json:"duration_ms"`
}

// Action is what a connector sends to the decision engine.
type Action struct {
	SchemaVersion string                    `json:"schema_version"`
	ActionID      string                    `json:"action_id"`
	Checkpoint    string                    `json:"checkpoint"`
	OccurredAt    string                    `json:"occurred_at"`
	TenantID      string                    `json:"tenant_id"`
	Session       Session                   `json:"session"`
	Actor         Actor                     `json:"actor"`
	Agent         Agent                     `json:"agent"`
	Tool          *Tool                     `json:"tool"`
	Content       *Content                  `json:"content"`
	Result        *Result                   `json:"result"`
	Extensions    map[string]jsontext.Value `json:"extensions,omitzero"`
}

// Location points at a part of an action, counted in Unicode code points.
type Location struct {
	Field  string `json:"field"`
	Start  int64  `json:"start"`
	Length int64  `json:"length"`
}

// Finding is what a detector reports. It is information, never a verdict.
type Finding struct {
	FindingID       string    `json:"finding_id"`
	Detector        string    `json:"detector"`
	DetectorVersion string    `json:"detector_version"`
	Category        string    `json:"category"`
	Severity        string    `json:"severity"`
	Confidence      float64   `json:"confidence"`
	Location        *Location `json:"location"`
	Note            string    `json:"note"`
}

// VerdictApproval says who may approve a denied action.
type VerdictApproval struct {
	Approvers  []string `json:"approvers"`
	ApprovalID *string  `json:"approval_id"`
	URL        *string  `json:"url"`
	ExpiresAt  *string  `json:"expires_at"`
}

// Transform is a cleaned replacement for a part of an action.
type Transform struct {
	Target  string         `json:"target"`
	Value   jsontext.Value `json:"value"`
	Changes []string       `json:"changes"`
}

// Message explains a verdict to a person.
type Message struct {
	What string `json:"what"`
	Why  string `json:"why"`
	Next string `json:"next"`
}

// DetectPart is one piece of content for the detectors. Field is a JSON Pointer
// into the action.
type DetectPart struct {
	Field string `json:"field"`
	Kind  string `json:"kind"`
	Text  string `json:"text"`
}

// DetectRequest is what a device asks the detectors of the server.
type DetectRequest struct {
	SchemaVersion string       `json:"schema_version"`
	Parts         []DetectPart `json:"parts"`
}

// DetectAnswer is what the detectors found.
type DetectAnswer struct {
	Findings []Finding `json:"findings"`
	Effects  []Effect  `json:"effects"`
	Complete bool      `json:"complete"`
}

// Verdict is the engine's answer to one action.
type Verdict struct {
	SchemaVersion   string           `json:"schema_version"`
	VerdictID       string           `json:"verdict_id"`
	ActionID        string           `json:"action_id"`
	Decision        string           `json:"decision"`
	Approval        *VerdictApproval `json:"approval"`
	Transform       *Transform       `json:"transform"`
	ReasonCode      string           `json:"reason_code"`
	Message         *Message         `json:"message"`
	AgentNote       *string          `json:"agent_note"`
	PolicyIDs       []string         `json:"policy_ids"`
	SilentPolicyIDs []string         `json:"silent_policy_ids"`
	Effects         []Effect         `json:"effects"`
	Findings        []Finding        `json:"findings"`
	Labels          []string         `json:"labels"`
	Degraded        bool             `json:"degraded"`
	DecidedBy       string           `json:"decided_by"`
	BundleVersion   int64            `json:"bundle_version"`
	DecisionMS      float64          `json:"decision_ms"`
}

// EventTool names the tool in an event, without its input.
type EventTool struct {
	Kind      string  `json:"kind"`
	Name      string  `json:"name"`
	MCPServer *string `json:"mcp_server"`
}

// EventContent describes content without holding it in full.
type EventContent struct {
	Fingerprint string  `json:"fingerprint"`
	Length      int64   `json:"length"`
	Preview     *string `json:"preview"`
	EvidenceID  *string `json:"evidence_id"`
}

// EventVerdict is the part of a verdict that an event keeps.
type EventVerdict struct {
	VerdictID       string   `json:"verdict_id"`
	Decision        string   `json:"decision"`
	ReasonCode      string   `json:"reason_code"`
	PolicyIDs       []string `json:"policy_ids"`
	SilentPolicyIDs []string `json:"silent_policy_ids"`
	ApprovalID      *string  `json:"approval_id"`
	Degraded        bool     `json:"degraded"`
	BundleVersion   int64    `json:"bundle_version"`
	DecisionMS      float64  `json:"decision_ms"`
}

// Outcome is what happened to an action.
type Outcome struct {
	Status     string `json:"status"`
	DurationMS *int64 `json:"duration_ms"`
}

// Basis is what a verdict depended on and what the rest of the event does not say.
type Basis struct {
	Labels       []string         `json:"labels"`
	Recent       map[string]int64 `json:"recent"` // by effect type, without this action
	Asked        []bool           `json:"asked"`  // for each effect, or empty when none was
	ToItsSubject bool             `json:"to_its_subject"`
	Degraded     bool             `json:"degraded"`
	// So many findings, from the first one, go away with cleaning. Nil when it cannot be cleaned.
	Removable *int64 `json:"removable"`
}

// Event is the permanent record of something that happened.
type Event struct {
	SchemaVersion  string         `json:"schema_version"`
	EventID        string         `json:"event_id"`
	EventType      string         `json:"event_type"`
	OccurredAt     string         `json:"occurred_at"`
	ReceivedAt     *string        `json:"received_at"`
	DeviceSequence int64          `json:"device_sequence"`
	TenantID       string         `json:"tenant_id"`
	Session        *Session       `json:"session"`
	Actor          Actor          `json:"actor"`
	Agent          *Agent         `json:"agent"`
	Checkpoint     *string        `json:"checkpoint"`
	ActionID       *string        `json:"action_id"`
	Tool           *EventTool     `json:"tool"`
	Content        *EventContent  `json:"content"`
	Effects        []Effect       `json:"effects"`
	Findings       []Finding      `json:"findings"`
	Labels         []string       `json:"labels"`
	LabelsAdded    []string       `json:"labels_added"`
	Verdict        *EventVerdict  `json:"verdict"`
	Enforcement    *string        `json:"enforcement"`
	Outcome        *Outcome       `json:"outcome"`
	Details        jsontext.Value `json:"details"` // its shape depends on EventType
	Basis          *Basis         `json:"basis,omitzero"`
	Imported       bool           `json:"imported,omitzero"` // read afterwards from the records of a vendor
}

// ApprovalDecision is one approver's answer.
type ApprovalDecision struct {
	Approver  string  `json:"approver"`
	UserID    string  `json:"user_id"`
	Decision  string  `json:"decision"`
	Reason    *string `json:"reason"`
	DecidedAt string  `json:"decided_at"`
}

// Approval is a request to allow one exact action once.
type Approval struct {
	SchemaVersion string             `json:"schema_version"`
	ApprovalID    string             `json:"approval_id"`
	Status        string             `json:"status"`
	TenantID      string             `json:"tenant_id"`
	RequestedBy   string             `json:"requested_by"`
	SessionID     string             `json:"session_id"`
	ActionID      string             `json:"action_id"`
	ActionHash    string             `json:"action_hash"`
	Summary       string             `json:"summary"`
	PolicyIDs     []string           `json:"policy_ids"`
	Approvers     []string           `json:"approvers"`
	Decisions     []ApprovalDecision `json:"decisions"`
	RequestedAt   string             `json:"requested_at"`
	ExpiresAt     string             `json:"expires_at"`
	UsedAt        *string            `json:"used_at"`
}

// AbilitySet answers what a connector can do: yes, no or unknown.
type AbilitySet struct {
	SeesPrompt           string `json:"sees_prompt"`
	CanBlockPrompt       string `json:"can_block_prompt"`
	CanBlockToolCall     string `json:"can_block_tool_call"`
	CanRewriteToolCall   string `json:"can_rewrite_tool_call"`
	CanAskUser           string `json:"can_ask_user"`
	SeesToolResult       string `json:"sees_tool_result"`
	CanRewriteToolResult string `json:"can_rewrite_tool_result"`
	CoversAllTools       string `json:"covers_all_tools"`
	StrictOnFailure      string `json:"strict_on_failure"`
	UserCannotDisable    string `json:"user_cannot_disable"`
}

// Level works out the protection level. An ability that nobody has tested yet
// counts as missing.
func (a AbilitySet) Level() string {
	switch {
	case a.CanBlockToolCall != "yes":
		return "monitor_only"
	case a.CoversAllTools == "yes" && a.StrictOnFailure == "yes" && a.UserCannotDisable == "yes":
		return "protected"
	}
	return "partly_protected"
}

// Abilities is what one connector can do.
type Abilities struct {
	SchemaVersion string     `json:"schema_version"`
	Connector     string     `json:"connector"`
	Abilities     AbilitySet `json:"abilities"`
}

// Policy is one policy inside a bundle.
type Policy struct {
	ID    string `json:"id"`
	Mode  string `json:"mode"`
	Cedar string `json:"cedar"`
}

// PathLabel gives a label to every path that matches a pattern.
type PathLabel struct {
	Pattern string `json:"pattern"`
	Label   string `json:"label"`
}

// SensitivityLabel gives a label to every file with this label of Microsoft Purview.
type SensitivityLabel struct {
	LabelID string `json:"label_id"`
	Label   string `json:"label"`
}

// MCPTool states what one MCP tool does.
type MCPTool struct {
	Server  string   `json:"server"`
	Tool    string   `json:"tool"`
	Effects []string `json:"effects"`
	Labels  []string `json:"labels"`
}

// Settings are the company's settings for its devices.
type Settings struct {
	TrustedDomains       []string           `json:"trusted_domains"`
	PathLabels           []PathLabel        `json:"path_labels"`
	MCPTools             []MCPTool          `json:"mcp_tools"`
	DetectorTimeoutMS    int64              `json:"detector_timeout_ms"`
	AskDetectors         *bool              `json:"ask_detectors,omitzero"` // nil means yes
	ApprovalRequestHours int64              `json:"approval_request_hours"`
	ApprovalUseHours     int64              `json:"approval_use_hours"`
	SensitivityLabels    []SensitivityLabel `json:"sensitivity_labels,omitzero"`
	UnreadFiles          *string            `json:"unread_files,omitzero"` // the label of a file whose own label could not be read
}

// Bundle holds the policies and settings that a device downloads.
type Bundle struct {
	SchemaVersion string   `json:"schema_version"`
	TenantID      string   `json:"tenant_id"`
	BundleVersion int64    `json:"bundle_version"`
	CreatedAt     string   `json:"created_at"`
	SigningKeys   []string `json:"signing_keys"`
	Policies      []Policy `json:"policies"`
	Settings      Settings `json:"settings"`
}

func (Action) schemaName() string        { return "action" }
func (Finding) schemaName() string       { return "finding" }
func (Verdict) schemaName() string       { return "verdict" }
func (Event) schemaName() string         { return "event" }
func (Approval) schemaName() string      { return "approval" }
func (Abilities) schemaName() string     { return "abilities" }
func (Bundle) schemaName() string        { return "bundle" }
func (DetectRequest) schemaName() string { return "detectrequest" }
func (DetectAnswer) schemaName() string  { return "detectanswer" }
