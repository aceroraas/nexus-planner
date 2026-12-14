package nexusapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// configDaemon serves the exact shapes the secrets/skills/MCP handlers
// return and records every request, so the tests pin method, path, query
// and body against the real API instead of an invented one.
func configDaemon(t *testing.T, bodies *map[string]map[string]any, seen *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.Method+" "+r.URL.RequestURI())
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			var body map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("body inválido en %s %s: %v", r.Method, r.URL.Path, err)
			}
			(*bodies)[r.Method+" "+r.URL.Path] = body
		}
		switch r.Method + " " + r.URL.Path {
		case "PUT /api/secrets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "sec1", "project_id": "", "name": "NEXUS_GLOBAL_DEPLOY_TOKEN", "scope": "global",
				"created_at": "2026-12-13T10:00:00Z", "updated_at": "2026-12-13T10:00:00Z",
			})
		case "PUT /api/projects/p1/secrets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "sec2", "project_id": "p1", "name": "NEXUS_API_KEY", "scope": "project",
				"created_at": "2026-12-13T10:00:00Z", "updated_at": "2026-12-13T10:00:00Z",
			})
		case "DELETE /api/secrets/sec1", "DELETE /api/projects/p1/secrets",
			"DELETE /api/opencode/mcp-config/gitlab":
			w.WriteHeader(http.StatusNoContent)
		case "GET /api/skills":
			// Global: no project_id. Project: merged global + local.
			data := []map[string]any{
				{"id": "find-skills", "name": "Find skills", "description": "Busca skills", "path": "/home/raas/.config/opencode/skills/find-skills"},
			}
			if r.URL.Query().Get("project_id") == "p1" {
				data = append(data, map[string]any{
					"id": "go-review", "name": "Go review", "description": "Revisa Go", "path": "/home/raas/nexus-planner/.opencode/skills/go-review",
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case "GET /api/opencode/mcp-config":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{
					"name": "engram", "type": "local",
					"command":     []string{"/home/raas/.local/bin/engram", "mcp", "--tools=agent"},
					"environment": map[string]string{"ENGRAM_API_KEY": "••••", "ENGRAM_HOME": "/home/raas/.engram"},
					"enabled":     true,
				},
				{
					"name": "gitlab", "type": "remote", "url": "https://mcp.example.com/mcp",
					"headers": map[string]string{"Authorization": "••••"},
					"enabled": false,
				},
			}})
		case "PUT /api/opencode/mcp-config/gitlab":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "gitlab", "type": "remote", "url": "https://mcp.example.com/mcp",
				"headers": map[string]string{"Authorization": "••••"},
				"enabled": true,
			})
		case "GET /api/opencode/mcps":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"name": "engram", "integrationID": "int-1", "status": map[string]any{"status": "connected"}},
				{"name": "suelto", "status": map[string]any{"status": "disconnected", "detail": "sin proceso"}},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestSecretWritesUseRealShapes(t *testing.T) {
	bodies := map[string]map[string]any{}
	var seen []string
	server := configDaemon(t, &bodies, &seen)
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	meta, err := client.SetGlobalSecret(ctx, "NEXUS_GLOBAL_DEPLOY_TOKEN", "valor-de-prueba")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Name != "NEXUS_GLOBAL_DEPLOY_TOKEN" || meta.Scope != "global" || meta.ID != "sec1" {
		t.Fatalf("meta global = %+v", meta)
	}
	if got := bodies["PUT /api/secrets"]; got["name"] != "NEXUS_GLOBAL_DEPLOY_TOKEN" || got["value"] != "valor-de-prueba" {
		t.Fatalf("body global = %v", got)
	}

	meta, err = client.SetProjectSecret(ctx, "p1", "NEXUS_API_KEY", "otro-valor")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Scope != "project" || meta.ProjectID != "p1" {
		t.Fatalf("meta proyecto = %+v", meta)
	}
	if got := bodies["PUT /api/projects/p1/secrets"]; got["scope"] != "project" || got["name"] != "NEXUS_API_KEY" {
		t.Fatalf("body proyecto = %v", got)
	}

	if err := client.DeleteSecret(ctx, "sec1"); err != nil {
		t.Fatal(err)
	}
	if err := client.DeleteProjectSecret(ctx, "p1", "NEXUS_API_KEY"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(seen, "\n")
	for _, want := range []string{
		"DELETE /api/secrets/sec1",
		"DELETE /api/projects/p1/secrets?name=NEXUS_API_KEY&scope=project",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("falta %q en:\n%s", want, joined)
		}
	}
}

func TestSkillsGlobalAndProject(t *testing.T) {
	bodies := map[string]map[string]any{}
	var seen []string
	server := configDaemon(t, &bodies, &seen)
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	global, err := client.Skills(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(global) != 1 || global[0].ID != "find-skills" {
		t.Fatalf("skills globales = %+v", global)
	}
	project, err := client.Skills(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if len(project) != 2 || project[1].Path != "/home/raas/nexus-planner/.opencode/skills/go-review" {
		t.Fatalf("skills proyecto = %+v", project)
	}
	joined := strings.Join(seen, "\n")
	if !strings.Contains(joined, "GET /api/skills\n") && !strings.HasPrefix(joined, "GET /api/skills\n") {
		t.Fatalf("la consulta global no debe llevar project_id:\n%s", joined)
	}
	if !strings.Contains(joined, "GET /api/skills?project_id=p1") {
		t.Fatalf("falta project_id en:\n%s", joined)
	}
}

func TestMCPConfigAndStatusShapes(t *testing.T) {
	bodies := map[string]map[string]any{}
	var seen []string
	server := configDaemon(t, &bodies, &seen)
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	configs, err := client.MCPConfigs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(configs) != 2 {
		t.Fatalf("configs = %+v", configs)
	}
	engram := configs[0]
	if engram.Type != "local" || len(engram.Command) != 3 || engram.Command[2] != "--tools=agent" {
		t.Fatalf("engram = %+v", engram)
	}
	if engram.Environment["ENGRAM_API_KEY"] != MCPMaskedPlaceholder {
		t.Fatalf("el valor sensible debe venir enmascarado: %v", engram.Environment)
	}
	if configs[1].Enabled {
		t.Fatalf("gitlab debería venir deshabilitado: %+v", configs[1])
	}

	saved, err := client.SaveMCPConfig(ctx, MCPConfig{
		Name: "gitlab", Type: "remote", URL: "https://mcp.example.com/mcp",
		Headers: map[string]string{"Authorization": MCPMaskedPlaceholder},
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Headers["Authorization"] != MCPMaskedPlaceholder || !saved.Enabled {
		t.Fatalf("saved = %+v", saved)
	}
	body := bodies["PUT /api/opencode/mcp-config/gitlab"]
	if body["type"] != "remote" || body["url"] != "https://mcp.example.com/mcp" || body["enabled"] != true {
		t.Fatalf("body MCP = %v", body)
	}
	if _, ok := body["command"]; ok {
		t.Fatalf("un remoto no debe mandar command: %v", body)
	}
	if _, ok := body["environment"]; ok {
		t.Fatalf("un remoto no debe mandar environment: %v", body)
	}

	if err := client.DeleteMCPConfig(ctx, "gitlab"); err != nil {
		t.Fatal(err)
	}

	statuses, err := client.MCPStatuses(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 2 || statuses[0].Status.Status != "connected" || statuses[1].Status.Detail != "sin proceso" {
		t.Fatalf("statuses = %+v", statuses)
	}
}
