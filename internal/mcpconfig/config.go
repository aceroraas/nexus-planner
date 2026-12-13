// Package mcpconfig reads and writes the global opencode MCP configuration.
// It preserves unrelated keys and writes atomically with a backup.
package mcpconfig

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

const MaskedPlaceholder = "••••"

var (
	namePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	sensitiveKey = regexp.MustCompile(`(?i)(token|secret|password|passwd|api[_-]?key|authorization|cookie|credential|private[_-]?key)`)
	doc          = map[string]json.RawMessage{}
)

type Config struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Command     []string          `json:"command,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	URL         string            `json:"url,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Enabled     bool              `json:"enabled"`
}

type Store struct {
	path string
}

func NewGlobal() *Store {
	path := globalPath()
	return &Store{path: path}
}

// NewAt is for tests and for an explicit config path.
func NewAt(path string) *Store { return &Store{path: path} }

func (s *Store) Path() string { return s.path }

func globalPath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "opencode", "opencode.json")
	}
	if runtime.GOOS == "windows" {
		if appdata := strings.TrimSpace(os.Getenv("APPDATA")); appdata != "" {
			return filepath.Join(appdata, "opencode", "opencode.json")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join("opencode", "opencode.json")
	}
	return filepath.Join(home, ".config", "opencode", "opencode.json")
}

func (s *Store) ListGlobal() ([]Config, error) {
	doc, nested, err := s.read()
	if err != nil {
		return nil, err
	}
	entries := entriesOf(doc, nested)
	out := make([]Config, 0, len(entries))
	for name, raw := range entries {
		cfg, err := parseEntry(name, raw)
		if err != nil {
			continue
		}
		out = append(out, cfg)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *Store) GetGlobal(name string) (Config, bool, error) {
	doc, nested, err := s.read()
	if err != nil {
		return Config{}, false, err
	}
	raw, ok := entriesOf(doc, nested)[name]
	if !ok {
		return Config{}, false, nil
	}
	cfg, err := parseEntry(name, raw)
	return cfg, true, err
}

func (s *Store) UpsertGlobal(cfg Config) error {
	cfg.Name = strings.TrimSpace(cfg.Name)
	if err := validate(cfg); err != nil {
		return err
	}
	doc, nested, err := s.read()
	if err != nil {
		return err
	}
	entries := entriesOf(doc, nested)
	existing := map[string]json.RawMessage{}
	if raw, ok := entries[cfg.Name]; ok {
		_ = json.Unmarshal(raw, &existing)
	}
	if cfg.Type == "local" {
		if len(cfg.Command) == 0 {
			return fmt.Errorf("un servidor local necesita command")
		}
		existing["type"] = mustJSON("local")
		existing["command"] = mustJSON(cfg.Command)
		if len(cfg.Environment) > 0 {
			existing["environment"] = mustJSON(cfg.Environment)
		} else {
			delete(existing, "environment")
		}
		delete(existing, "url")
		delete(existing, "headers")
	} else {
		if cfg.URL == "" {
			return fmt.Errorf("un servidor remoto necesita url")
		}
		existing["type"] = mustJSON("remote")
		existing["url"] = mustJSON(cfg.URL)
		if len(cfg.Headers) > 0 {
			existing["headers"] = mustJSON(cfg.Headers)
		} else {
			delete(existing, "headers")
		}
		delete(existing, "command")
		delete(existing, "environment")
	}
	delete(existing, "enabled")
	if cfg.Enabled {
		delete(existing, "disabled")
	} else {
		existing["disabled"] = mustJSON(true)
	}
	raw, err := json.Marshal(existing)
	if err != nil {
		return err
	}
	entries[cfg.Name] = raw
	doc, err = setEntries(doc, entries, nested)
	if err != nil {
		return err
	}
	return s.write(doc)
}

func (s *Store) RemoveGlobal(name string) error {
	name = strings.TrimSpace(name)
	if !namePattern.MatchString(name) {
		return fmt.Errorf("nombre de MCP inválido")
	}
	doc, nested, err := s.read()
	if err != nil {
		return err
	}
	entries := entriesOf(doc, nested)
	if _, ok := entries[name]; !ok {
		return fmt.Errorf("MCP no encontrado: %s", name)
	}
	delete(entries, name)
	doc, err = setEntries(doc, entries, nested)
	if err != nil {
		return err
	}
	return s.write(doc)
}

func Mask(cfg Config) Config {
	cfg.Environment = maskMap(cfg.Environment)
	cfg.Headers = maskMap(cfg.Headers)
	return cfg
}

func MergeMasked(existing, incoming Config) Config {
	incoming.Environment = mergeMaskedMap(existing.Environment, incoming.Environment)
	incoming.Headers = mergeMaskedMap(existing.Headers, incoming.Headers)
	return incoming
}

func maskMap(input map[string]string) map[string]string {
	if input == nil {
		return nil
	}
	out := make(map[string]string, len(input))
	for key, value := range input {
		if sensitiveKey.MatchString(key) {
			out[key] = MaskedPlaceholder
		} else {
			out[key] = value
		}
	}
	return out
}

func mergeMaskedMap(existing, incoming map[string]string) map[string]string {
	if incoming == nil {
		return nil
	}
	out := make(map[string]string, len(incoming))
	for key, value := range incoming {
		if value == MaskedPlaceholder && existing != nil && existing[key] != "" {
			out[key] = existing[key]
		} else {
			out[key] = value
		}
	}
	return out
}

func validate(cfg Config) error {
	if !namePattern.MatchString(cfg.Name) {
		return fmt.Errorf("nombre inválido: letras, números, - y _")
	}
	if cfg.Type != "local" && cfg.Type != "remote" {
		return fmt.Errorf("tipo inválido: local o remote")
	}
	if len(cfg.Command) > 64 || len(cfg.Environment) > 64 || len(cfg.Headers) > 64 {
		return fmt.Errorf("demasiadas entradas")
	}
	for _, value := range cfg.Command {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("command tiene un argumento vacío")
		}
	}
	if cfg.Type == "remote" && !strings.HasPrefix(cfg.URL, "http://") && !strings.HasPrefix(cfg.URL, "https://") {
		return fmt.Errorf("url remota inválida")
	}
	for key := range cfg.Environment {
		if strings.TrimSpace(key) == "" {
			return fmt.Errorf("environment tiene una clave vacía")
		}
	}
	for key := range cfg.Headers {
		if strings.TrimSpace(key) == "" {
			return fmt.Errorf("headers tiene una clave vacía")
		}
	}
	return nil
}

func parseEntry(name string, raw json.RawMessage) (Config, error) {
	var entry struct {
		Type        string            `json:"type"`
		Command     []string          `json:"command"`
		Environment map[string]string `json:"environment"`
		URL         string            `json:"url"`
		Headers     map[string]string `json:"headers"`
		Disabled    bool              `json:"disabled"`
		Enabled     *bool             `json:"enabled"`
	}
	if err := json.Unmarshal(raw, &entry); err != nil {
		return Config{}, err
	}
	enabled := !entry.Disabled
	if entry.Enabled != nil && !*entry.Enabled {
		enabled = false
	}
	typ := entry.Type
	if typ == "" {
		if entry.URL != "" {
			typ = "remote"
		} else if len(entry.Command) > 0 {
			typ = "local"
		}
	}
	return Config{
		Name: name, Type: typ, Command: entry.Command, Environment: entry.Environment,
		URL: entry.URL, Headers: entry.Headers, Enabled: enabled,
	}, nil
}

func (s *Store) read() (map[string]json.RawMessage, bool, error) {
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return map[string]json.RawMessage{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, false, fmt.Errorf("la config global de opencode no es JSON válido: %w", err)
	}
	if top == nil {
		top = map[string]json.RawMessage{}
	}
	rawMCP, ok := top["mcp"]
	if !ok {
		return top, false, nil
	}
	var mcp map[string]json.RawMessage
	if err := json.Unmarshal(rawMCP, &mcp); err != nil {
		return nil, false, fmt.Errorf("mcp inválido en la config de opencode: %w", err)
	}
	if serversRaw, ok := mcp["servers"]; ok {
		var servers map[string]json.RawMessage
		if err := json.Unmarshal(serversRaw, &servers); err == nil {
			return top, true, nil
		}
	}
	return top, false, nil
}

func entriesOf(top map[string]json.RawMessage, nested bool) map[string]json.RawMessage {
	rawMCP, ok := top["mcp"]
	if !ok {
		return map[string]json.RawMessage{}
	}
	var mcp map[string]json.RawMessage
	if err := json.Unmarshal(rawMCP, &mcp); err != nil {
		return map[string]json.RawMessage{}
	}
	if nested {
		var servers map[string]json.RawMessage
		if err := json.Unmarshal(mcp["servers"], &servers); err == nil {
			return servers
		}
	}
	return mcp
}

func setEntries(top map[string]json.RawMessage, entries map[string]json.RawMessage, nested bool) (map[string]json.RawMessage, error) {
	if !nested {
		raw, err := json.Marshal(entries)
		if err != nil {
			return nil, err
		}
		top["mcp"] = raw
		return top, nil
	}
	var mcp map[string]json.RawMessage
	if raw, ok := top["mcp"]; ok {
		_ = json.Unmarshal(raw, &mcp)
	}
	if mcp == nil {
		mcp = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	mcp["servers"] = raw
	rawMCP, err := json.Marshal(mcp)
	if err != nil {
		return nil, err
	}
	top["mcp"] = rawMCP
	return top, nil
}

func (s *Store) write(top map[string]json.RawMessage) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if old, err := os.ReadFile(s.path); err == nil {
		_ = os.WriteFile(s.path+".nexus.bak", old, 0o600)
	}
	tmp := s.path + ".tmp-nexus"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func mustJSON(value any) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}
