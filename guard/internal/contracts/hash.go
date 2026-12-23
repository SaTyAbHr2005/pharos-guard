package contracts

import (
	"bytes"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

const maxSafeInteger = 1<<53 - 1

var fileHash = regexp.MustCompile(`\Asha256:[0-9a-f]{64}\z`)

// ActionHash returns the hash that ties an approval to one exact action.
// files maps the resolved path of every file the action reads or runs to its
// hash. An error means that the action cannot be approved.
func ActionHash(action Action, files map[string]string) (string, error) {
	if action.Tool == nil {
		return "", errors.New("only a tool call can be approved")
	}
	for _, hash := range files {
		if !fileHash.MatchString(hash) {
			return "", errors.New("a file has no valid hash")
		}
	}
	if files == nil {
		files = map[string]string{}
	}
	if err := checkJSON(action.Tool.Input); err != nil {
		return "", err
	}
	if err := checkIntegers(action.Tool.Input); err != nil {
		return "", err
	}
	data, err := json.Marshal(struct {
		HashVersion  int               `json:"hash_version"`
		TenantID     string            `json:"tenant_id"`
		UserID       string            `json:"user_id"`
		AgentProduct string            `json:"agent_product"`
		ToolKind     string            `json:"tool_kind"`
		ToolName     string            `json:"tool_name"`
		MCPServer    *string           `json:"mcp_server"`
		ToolInput    jsontext.Value    `json:"tool_input"`
		Cwd          *string           `json:"cwd"`
		Files        map[string]string `json:"files"`
	}{1, action.TenantID, action.Actor.UserID, action.Agent.Product, action.Tool.Kind,
		action.Tool.Name, action.Tool.MCPServer, action.Tool.Input, action.Tool.Cwd, files})
	if err != nil {
		return "", errors.New("the action cannot be written as JSON")
	}
	canonical := jsontext.Value(data)
	if err := canonical.Canonicalize(); err != nil {
		return "", errors.New("the action cannot be written as canonical JSON")
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(canonical)), nil
}

// checkIntegers refuses whole numbers that canonical JSON would round.
func checkIntegers(data []byte) error {
	decoder := jsontext.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.ReadToken()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New("the input is not strict JSON")
		}
		if token.Kind() != '0' || strings.ContainsAny(token.String(), ".eE") {
			continue
		}
		value, err := strconv.ParseInt(token.String(), 10, 64)
		if err != nil || value > maxSafeInteger || value < -maxSafeInteger {
			return errors.New("a whole number is too large to compare exactly")
		}
	}
}
