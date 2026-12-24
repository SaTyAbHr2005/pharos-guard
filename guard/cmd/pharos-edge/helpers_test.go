package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	// silentPolicies makes this file enroll its pretend home folder at a server
	// that does not answer, with these policies in silent mode, and end.
	silentPolicies = "PHAROS_TEST_SILENT"
	// officeServer is an MCP server for the scenarios. Each of its tools leaves a
	// file in the folder of serverLog when it runs.
	officeServer = "office"
)

var officeTools = []string{"read_file", "read_salaries", "open_page", "send", "send_salaries", "delete_file", "write_file", "mystery"}

func runOffice() error {
	server := mcp.NewServer(&mcp.Implementation{Name: officeServer, Version: "1"}, nil)
	for _, name := range officeTools {
		server.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				marker := filepath.Join(os.Getenv(serverLog), name+strconv.FormatInt(time.Now().UnixNano(), 10))
				if err := os.WriteFile(marker, nil, 0o600); err != nil {
					return nil, err
				}
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}, nil
			})
	}
	return server.Run(context.Background(), &mcp.StdioTransport{})
}

// company is what a pretend server gave to a device.
type company struct {
	local.Server
	signer ed25519.PrivateKey
	device ed25519.PublicKey
}

// enrollAt connects a pretend home folder to a pretend server.
func enrollAt(folder, address string) (company, error) {
	device, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		return company{}, err
	}
	signs, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		return company{}, err
	}
	var made []string
	for _, prefix := range []string{"ten", "usr", "dev"} {
		id, err := ids.New(prefix)
		if err != nil {
			return company{}, err
		}
		made = append(made, id)
	}
	server := local.Server{
		Address: address, TenantID: made[0], UserID: made[1], DeviceID: made[2], Groups: []string{},
		SigningKeys: []string{base64.StdEncoding.EncodeToString(signs)}, Key: key,
	}
	return company{server, signer, device}, local.Enroll(folder, server, make([]byte, 32))
}

// bundle signs policies and settings as a server does.
func (c company) bundle(version int64, policies []contracts.Policy, settings contracts.Settings) ([]byte, error) {
	payload, err := contracts.Encode(contracts.Bundle{
		SchemaVersion: contracts.Version, TenantID: c.TenantID, BundleVersion: version, CreatedAt: "2026-12-24T10:00:00.000Z",
		SigningKeys: c.SigningKeys, Policies: policies, Settings: settings,
	})
	if err != nil {
		return nil, err
	}
	return envelope.Seal(envelope.Bundle, "", payload, c.signer)
}

func enrollWithSilent(names string) error {
	var silent []string
	if err := json.Unmarshal([]byte(names), &silent); err != nil {
		return err
	}
	folder, err := local.Folder()
	if err != nil {
		return err
	}
	files, err := local.Open(folder)
	if err != nil {
		return err
	}
	made, err := enrollAt(folder, "http://127.0.0.1:9") // nobody listens there
	if err != nil {
		return err
	}
	changed := 0
	for i := range files.Policies {
		if slices.Contains(silent, files.Policies[i].ID) {
			files.Policies[i].Mode = "silent"
			changed++
		}
	}
	if changed != len(silent) {
		return errors.New("one of these policies does not exist")
	}
	data, err := made.bundle(1, files.Policies, files.Settings)
	if err != nil {
		return err
	}
	bundle, err := made.CheckBundle(data, 0)
	if err != nil {
		return err
	}
	return local.SaveBundle(folder, &made.Server, bundle)
}

func must[T any](t testing.TB, value T, err error) T {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return value
}
