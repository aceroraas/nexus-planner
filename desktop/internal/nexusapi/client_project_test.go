package nexusapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnalyzeAndCreateProject(t *testing.T) {
	var bodies []map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		switch r.Method + " " + r.URL.Path {
		case "POST /api/projects/analyze":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "mi-proyecto", "description": "Brief.",
				"stack": []string{"Go"}, "key_dirs": []string{"cmd"}, "commands": []string{"make test"},
			})
		case "POST /api/projects":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "p2", "name": body["name"], "path": body["path"]})
		case "PATCH /api/projects/p2":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "p2", "name": body["name"], "path": "/tmp/mi-proyecto", "description": body["description"]})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := New(server.URL, "nexus", "")
	brief, err := client.AnalyzeProject(context.Background(), "/tmp/mi-proyecto")
	if err != nil {
		t.Fatal(err)
	}
	if brief.Name != "mi-proyecto" || len(brief.Stack) != 1 || brief.KeyDirs[0] != "cmd" {
		t.Fatalf("brief inesperado: %+v", brief)
	}
	project, err := client.CreateProject(context.Background(), "mi-proyecto", "/tmp/mi-proyecto", "Brief.")
	if err != nil {
		t.Fatal(err)
	}
	if project.ID != "p2" || bodies[1]["description"] != "Brief." {
		t.Fatalf("proyecto inesperado: %+v bodies=%v", project, bodies)
	}
	updated, err := client.UpdateProject(context.Background(), "p2", "mi-proyecto", "Brief nuevo.")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Description != "Brief nuevo." || bodies[2]["description"] != "Brief nuevo." {
		t.Fatalf("update inesperado: %+v bodies=%v", updated, bodies)
	}
}

func TestAnalyzeProjectErrorIsSpanish(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "no se pudo analizar la carpeta", "detail": "no existe"})
	}))
	defer server.Close()

	_, err := New(server.URL, "nexus", "").AnalyzeProject(context.Background(), "/tmp/roto")
	if err == nil || !strings.Contains(err.Error(), "no se pudo analizar la carpeta") {
		t.Fatalf("error inesperado: %v", err)
	}
}
