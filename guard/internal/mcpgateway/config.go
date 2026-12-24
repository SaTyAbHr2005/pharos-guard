package mcpgateway

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	configNote  = "gateway"
	defaultPort = 47601
	maxServers  = 50
)

// Config is gateway.json. Its fields are explained in docs/contracts.md, section 13.
type Config struct {
	Servers  map[string]Server `json:"servers"`
	HTTPPort int               `json:"http_port,omitzero"`
}

// Server is one MCP server behind the gateway, on this machine or on the web.
type Server struct {
	Command  string            `json:"command,omitzero"`
	Args     []string          `json:"args,omitzero"`
	Env      map[string]string `json:"env,omitzero"`
	Logins   map[string]string `json:"logins,omitzero"` // by variable: where its login comes from
	Cwd      string            `json:"cwd,omitzero"`
	URL      string            `json:"url,omitzero"`
	Login    string            `json:"login,omitzero"`
	ClientID string            `json:"client_id,omitzero"`
}

var (
	serverName = regexp.MustCompile(`\A[a-z0-9]+(?:[-_][a-z0-9]+)*\z`)
	variable   = regexp.MustCompile(`\A[A-Za-z_][A-Za-z0-9_]{0,127}\z`)
)

// ReadConfig reads gateway.json, or nothing when there is none.
func ReadConfig(folder string) (Config, error) {
	data, err := local.ReadNote(folder, configNote)
	if err != nil || data == nil {
		return Config{HTTPPort: defaultPort}, err
	}
	var config Config
	// A misspelled field would change what is protected without a word.
	if err := json.Unmarshal(data, &config, json.RejectUnknownMembers(true)); err != nil {
		return Config{}, fmt.Errorf("gateway.json: %w", local.Describe(data, err))
	}
	if found, err := leaks.InJSON("", data); err != nil || len(found) > 0 {
		return Config{}, errors.New("gateway.json: it looks like it holds a password or key. Take it out, and give it to Pharos with: pharos-edge mcp login")
	}
	if config.HTTPPort == 0 {
		config.HTTPPort = defaultPort
	}
	if config.HTTPPort < 1024 || config.HTTPPort > 65535 {
		return Config{}, errors.New("gateway.json: http_port must be a number from 1024 to 65535")
	}
	if len(config.Servers) > maxServers {
		return Config{}, fmt.Errorf("gateway.json: at most %d servers", maxServers)
	}
	for name, server := range config.Servers {
		if len(name) > 32 || !serverName.MatchString(name) {
			return Config{}, errors.New("gateway.json: the name of a server needs 1 to 32 lower case letters and digits, with single - or _ between them")
		}
		if err := server.check(); err != nil {
			return Config{}, fmt.Errorf("gateway.json: %s: %w", name, err)
		}
	}
	return config, nil
}

// MakeConfig makes an empty gateway.json, so that the person only has to fill it.
func MakeConfig(folder string) error {
	return local.KeepNote(folder, configNote, []byte("{\n  \"servers\": {}\n}\n"))
}

func (s Server) check() error {
	if (s.Command == "") == (s.URL == "") {
		return errors.New("it needs either a command or a url")
	}
	if s.URL != "" {
		if len(s.Args)+len(s.Env)+len(s.Logins) > 0 || s.Cwd != "" {
			return errors.New("args, env, logins and cwd are only for a command")
		}
		if err := checkURL(s.URL, true); err != nil {
			return err
		}
		if s.ClientID != "" && s.Login != "browser" {
			return errors.New("client_id is only for the login browser")
		}
		return checkSource(s.Login, true)
	}
	if s.Login != "" || s.ClientID != "" {
		return errors.New("login and client_id are only for a url. A command needs logins")
	}
	// It starts in the person's home folder, so another relative path would lead
	// to a file that nobody meant.
	if strings.ContainsAny(s.Command, `/\`) && !filepath.IsAbs(s.Command) {
		return errors.New("command needs a plain name or a full path")
	}
	if s.Cwd != "" && !filepath.IsAbs(s.Cwd) {
		return errors.New("cwd needs a full path")
	}
	for _, path := range []string{s.Command, s.Cwd} {
		// Looking at a network path would contact its server.
		if strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") {
			return errors.New("command and cwd need a path on this machine")
		}
	}
	for name := range s.Env {
		if !variable.MatchString(name) {
			return errors.New("env has a name that no variable can have")
		}
	}
	for name, source := range s.Logins {
		if _, twice := s.Env[name]; twice || !variable.MatchString(name) || source == "" {
			return errors.New("logins has a name that no variable can have, that is also in env, or no value")
		}
		if err := checkSource(source, false); err != nil {
			return err
		}
	}
	return nil
}

func checkSource(source string, web bool) error {
	name, env := strings.CutPrefix(source, "env:")
	if source == "" || source == "pharos" || web && source == "browser" || env && variable.MatchString(name) {
		return nil
	}
	return errors.New(`a login comes from "pharos" or "env:<NAME>", and for a url also from "browser"`)
}

// checkURL refuses what would send a login or private data over an open line.
// Only a server on this machine may use another address on this machine.
func checkURL(text string, here bool) error {
	address, err := url.Parse(text)
	if err != nil || address.Host == "" || address.User != nil || address.Fragment != "" {
		return errors.New("url is not a plain web address")
	}
	if address.Scheme == "https" || here && address.Scheme == "http" && isLocal(address.Hostname()) {
		return nil
	}
	return errors.New("url needs https. Only a server on this machine can use http")
}

// isHere says whether the server of a login runs on this machine.
func isHere(server string) bool {
	address, err := url.Parse(server)
	return err == nil && isLocal(address.Hostname())
}

func isLocal(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}
