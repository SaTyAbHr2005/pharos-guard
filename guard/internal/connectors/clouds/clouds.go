// Package clouds holds what the connectors for vendor clouds have in common: one request
// of a vendor in the words of Pharos. Package cloud decides about it.
package clouds

import "github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"

// Person is who asks, as the vendor says it. ID is "" when nobody is named.
type Person struct {
	ID, Email   string
	Directory   string // tenant and object ID in the directory of Microsoft, or ""
	Groups      []string
	GroupsKnown bool
}

// Frame is one request of the vendor.
type Frame struct {
	Kind         string // prompt, tool_call, file, step or unknown
	RequestID    string
	Organization string // the company at the vendor, or ""
	Person       Person
	Product      string // with small letters, digits and _
	Client       string // mobile, desktop, web, cli, ide or ""
	// IsTest says that the app calls itself config-test. An app says this about
	// itself, so a test is checked like every other request.
	IsTest    bool
	SessionID string // "" when nobody named one
	// Parts are in order. For a tool_call only the calls, and at least one. For a step the
	// recent messages and answers of tools, and then one call.
	Parts []Part
}

// Part is one piece of a conversation. The input of a tool is a piece of the
// request itself, so nobody may change it.
type Part struct {
	Hash     [16]byte        // of everything that Pharos reads from the block, and of its role
	Role     string          // user or assistant
	Kind     string          // text, attachment, tool_use, tool_result, file or ignored
	Text     string          // the text, the answer of a tool, or the text of a file
	FileName string          // of an attachment or a file
	Tool     *contracts.Tool // of a call and of an answer
	IsError  *bool
	Label    string   // of a file: "" none, "found", "unread" or "not_applicable"
	LabelIDs []string // of a file, in small letters
}
