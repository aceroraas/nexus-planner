package nexusapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientHealthAndProjects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "nexus" || pass != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "service": "nexusd"})
		case "/api/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{
				{"id": "p1", "name": "STRIX", "path": "/home/raas/dev/strix"},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := New(server.URL, "nexus", "secret")
	health, err := client.Health(context.Background())
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	if health.Status != "ok" || health.Service != "nexusd" {
		t.Fatalf("health = %+v", health)
	}
	projects, err := client.Projects(context.Background())
	if err != nil {
		t.Fatalf("projects: %v", err)
	}
	if len(projects) != 1 || projects[0].Name != "STRIX" {
		t.Fatalf("projects = %+v", projects)
	}
}

func TestClientUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	_, err := New(server.URL, "nexus", "wrong").Health(context.Background())
	if err == nil {
		t.Fatal("esperaba error de autenticación")
	}
}
