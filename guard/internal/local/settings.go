package local

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/words"
)

type settingsFile struct {
	contracts.Settings
	Port int `json:"port"`
	// Language belongs to the person, so no bundle has it. Any value is read here,
	// because a wrong one must not keep a hook from asking the edge. Read refuses it.
	Language any `json:"language,omitzero"`
}

func makeSettings(path string) error {
	data, err := json.Marshal(settingsFile{
		Settings: contracts.Settings{DetectorTimeoutMS: 250, ApprovalRequestHours: 24, ApprovalUseHours: 8},
		Port:     DefaultPort,
	}, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	return writeNew(path, append(data, '\n'))
}

func parseSettings(files *Files, data []byte) error {
	var read settingsFile
	// A misspelled setting would protect nothing, and nobody would notice.
	if err := json.Unmarshal(data, &read, json.RejectUnknownMembers(true)); err != nil {
		return describe(data, err)
	}
	if read.Port < 1024 || read.Port > 65535 {
		return errors.New("port must be a number from 1024 to 65535")
	}
	if err := CheckSettings(read.Settings); err != nil {
		return err
	}
	files.Settings, files.Port = read.Settings, read.Port
	files.Language = words.English
	if read.Language != nil {
		files.Language, _ = read.Language.(string) // something else is no language
	}
	return nil
}

// CheckSettings refuses what the schema cannot see, such as the same tool twice.
func CheckSettings(settings contracts.Settings) error {
	// A list that is missing looks like an empty one after it is written again,
	// so the schema below cannot see the difference.
	switch {
	case settings.TrustedDomains == nil:
		return errors.New("trusted_domains is missing")
	case settings.PathLabels == nil:
		return errors.New("path_labels is missing")
	case settings.MCPTools == nil:
		return errors.New("mcp_tools is missing")
	}
	type name struct{ server, tool string }
	seen := map[name]bool{}
	for i, tool := range settings.MCPTools {
		if tool.Labels == nil {
			return fmt.Errorf("/mcp_tools/%d/labels is missing", i)
		}
		if seen[name{tool.Server, tool.Tool}] {
			return fmt.Errorf("/mcp_tools/%d is a tool that is already listed", i)
		}
		seen[name{tool.Server, tool.Tool}] = true
	}
	labels := map[string]bool{}
	for i, one := range settings.SensitivityLabels {
		if labels[one.LabelID] {
			return fmt.Errorf("/sensitivity_labels/%d is a label that is already listed", i)
		}
		labels[one.LabelID] = true
	}
	// Local settings follow the same rules as the ones from a server. Everything
	// around them is invented and always correct.
	_, err := contracts.Encode(contracts.Bundle{
		SchemaVersion: contracts.Version, TenantID: ids.LocalTenant, BundleVersion: 1,
		CreatedAt: "2026-01-01T00:00:00.000Z", Settings: settings,
		SigningKeys: []string{"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="},
	})
	return err
}

// describe says where the JSON is wrong. The decoder's own text can hold values.
func describe(data []byte, err error) error {
	problem, offset := "not strict JSON", int64(0)
	if syntax, found := errors.AsType[*jsontext.SyntacticError](err); found {
		offset = syntax.ByteOffset
	} else if wrong, found := errors.AsType[*json.SemanticError](err); found {
		offset = wrong.ByteOffset
		problem = string(wrong.JSONPointer) + " has the wrong type"
		if errors.Is(err, json.ErrUnknownName) {
			problem = "there is no setting with this name"
		}
	}
	line := 1 + bytes.Count(data[:min(max(offset, 0), int64(len(data)))], []byte("\n"))
	return fmt.Errorf("line %d: %s", line, problem)
}
