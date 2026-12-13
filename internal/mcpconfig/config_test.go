package mcpconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestListUpsertMaskMergeRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode", "opencode.json")
	writeConfig(t, path, `{
  "$schema": "https://opencode.ai/config.json",
  "agent": {"build": {"model": "x"}},
  "mcp": {
    "gitlab": {
      "type": "local",
      "command": ["npx", "-y", "@zereight/mcp-gitlab@latest"],
      "environment": {"GITLAB_API_URL": "http://gitlab/api/v4", "GITLAB_PERSONAL_ACCESS_TOKEN_FILE": "/home/me/.secrets/gitlab.token"}
    },
    "clickup": {"enabled": true, "type": "remote", "url": "https://mcp.clickup.com/mcp"}
  }
}`)
	store := NewAt(path)
	list, err := store.ListGlobal()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list = %+v", list)
	}
	var gitlab Config
	for _, cfg := range list {
		if cfg.Name == "gitlab" {
			gitlab = cfg
		}
	}
	masked := Mask(gitlab)
	if masked.Environment["GITLAB_PERSONAL_ACCESS_TOKEN_FILE"] != MaskedPlaceholder {
		t.Fatalf("token value not masked: %+v", masked.Environment)
	}
	if masked.Environment["GITLAB_API_URL"] == MaskedPlaceholder {
		t.Fatalf("url should not be masked: %+v", masked.Environment)
	}

	existing, ok, err := store.GetGlobal("gitlab")
	if err != nil || !ok {
		t.Fatalf("get: %v %v", ok, err)
	}
	incoming := Config{
		Name: "gitlab", Type: "local", Command: existing.Command, Enabled: true,
		Environment: map[string]string{
			"GITLAB_API_URL":                    "http://gitlab/api/v4",
			"GITLAB_PERSONAL_ACCESS_TOKEN_FILE": MaskedPlaceholder,
		},
	}
	if err := store.UpsertGlobal(MergeMasked(existing, incoming)); err != nil {
		t.Fatalf("upsert update: %v", err)
	}
	updated, _, _ := store.GetGlobal("gitlab")
	if updated.Environment["GITLAB_PERSONAL_ACCESS_TOKEN_FILE"] != "/home/me/.secrets/gitlab.token" {
		t.Fatalf("masked value was not preserved: %+v", updated.Environment)
	}

	if err := store.UpsertGlobal(Config{
		Name: "new-mcp", Type: "local", Command: []string{"/bin/echo", "hi"}, Enabled: false,
		Environment: map[string]string{"API_TOKEN": "secret-value"},
	}); err != nil {
		t.Fatalf("upsert new: %v", err)
	}
	created, ok, _ := store.GetGlobal("new-mcp")
	if !ok || created.Enabled {
		t.Fatalf("created = %+v", created)
	}
	raw, _ := os.ReadFile(path)
	var top map[string]json.RawMessage
	_ = json.Unmarshal(raw, &top)
	if _, ok := top["$schema"]; !ok {
		t.Fatal("$schema no se preservó")
	}
	if _, ok := top["agent"]; !ok {
		t.Fatal("agent no se preservó")
	}
	if !strings.Contains(string(raw), `"disabled": true`) {
		t.Fatalf("new disabled entry no se escribió:\n%s", raw)
	}
	if _, err := os.Stat(path + ".nexus.bak"); err != nil {
		t.Fatal("no se creó el backup")
	}

	if err := store.RemoveGlobal("new-mcp"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, ok, _ := store.GetGlobal("new-mcp"); ok {
		t.Fatal("new-mcp sigue existiendo")
	}
}

func TestNestedServersShape(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	writeConfig(t, path, `{"mcp":{"servers":{"demo":{"type":"remote","url":"https://example.com/mcp"}}}}`)
	store := NewAt(path)
	list, err := store.ListGlobal()
	if err != nil || len(list) != 1 || list[0].Name != "demo" {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	if err := store.UpsertGlobal(Config{Name: "demo2", Type: "remote", URL: "https://example.com/2", Enabled: true}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"servers"`) || !strings.Contains(string(raw), `"demo2"`) {
		t.Fatalf("nested shape no se preservó:\n%s", raw)
	}
}

func TestInvalidNameAndType(t *testing.T) {
	store := NewAt(filepath.Join(t.TempDir(), "opencode.json"))
	if err := store.UpsertGlobal(Config{Name: "../evil", Type: "local", Command: []string{"x"}}); err == nil {
		t.Fatal("nombre inválido aceptado")
	}
	if err := store.UpsertGlobal(Config{Name: "ok", Type: "wat"}); err == nil {
		t.Fatal("tipo inválido aceptado")
	}
}
