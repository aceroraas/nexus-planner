package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/nexusapi"
)

// Permisos del proyecto: listar políticas guardadas, revocar con
// confirmación y el vacío honesto; pedidos del run: ver y responder.
func TestProjectPermissionsScreenAndRevoke(t *testing.T) {
	var mu sync.Mutex
	policies := map[string]string{"shell": "allow", "edit": "allow"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/api/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "service": "nexusd"})
		case r.URL.Path == "/api/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "p1", "name": "Nexus Planner", "path": "/tmp/nexus"}}})
		case r.Method+" "+r.URL.Path == "GET /api/projects/p1/tool-policies":
			_ = json.NewEncoder(w).Encode(policies)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/projects/p1/tool-policies/"):
			delete(policies, strings.TrimPrefix(r.URL.Path, "/api/projects/p1/tool-policies/"))
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 820)
	waitText(t, tt, "Nexus Planner")
	a.openProjectPermissions("p1", "Nexus Planner")
	st := waitStateFrame(t, tt, a, "políticas", func(st state) bool {
		return st.screen == screenPermissions && len(st.toolPolicies) == 2 && !st.configLoading
	})
	if st.toolPolicies[0].Action != "edit" || st.toolPolicies[1].Action != "shell" {
		t.Fatalf("políticas = %+v", st.toolPolicies)
	}

	for _, want := range []string{"Permisos de Nexus Planner", "shell", "permitido siempre",
		"solo se puede ver y revocar", "Revocar"} {
		if !tt.HasText(want) {
			t.Fatalf("pantalla de permisos sin %q: %q", want, tt.Texts())
		}
	}

	a.revokeToolPolicy("shell")
	st = waitStateFrame(t, tt, a, "revocado", func(st state) bool {
		return !st.busy && len(st.toolPolicies) == 1 && strings.Contains(st.notice, "revocado")
	})
	if st.toolPolicies[0].Action != "edit" {
		t.Fatalf("tras revocar shell queda %+v", st.toolPolicies)
	}

	a.revokeToolPolicy("edit")
	waitStateFrame(t, tt, a, "vacío", func(st state) bool {
		return !st.busy && len(st.toolPolicies) == 0
	})
	waitText(t, tt, "Sin permisos guardados")
	if false {
		t.Fatalf("vacío de permisos no se muestra: %q", tt.Texts())
	}
}

func TestProjectPermissionsLoadError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "base caída"})
	}))
	defer server.Close()
	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 820)
	a.openProjectPermissions("p1", "Nexus")
	st := waitStateFrame(t, tt, a, "error", func(st state) bool { return st.err != "" && !st.configLoading })
	if !strings.Contains(st.err, "No pude cargar los permisos") {
		t.Fatalf("error de carga = %q", st.err)
	}
	waitText(t, tt, "No se pudieron cargar los permisos guardados")
	if !tt.HasText("Reintentar") {
		t.Fatalf("error sin reintento visible: %q", tt.Texts())
	}
}

func TestRunPermissionsReply(t *testing.T) {
	var mu sync.Mutex
	var decision string
	pending := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /api/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "service": "nexusd"})
		case "GET /api/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}})
		case "GET /api/runs/r1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "r1", "plan_id": "pl1", "title": "Carril", "status": "running", "steps": []map[string]any{}})
		case "GET /api/runs/r1/permissions":
			data := []map[string]any{}
			if pending {
				data = append(data, map[string]any{
					"id": "req1", "sessionID": "ses1", "action": "shell",
					"resources": []string{"go test ./..."}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case "POST /api/runs/r1/permissions/req1":
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			decision = in["decision"]
			pending = false
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 820)
	waitText(t, tt, "Proyectos")
	a.post(func(st *state) { st.projectID = "p1" })
	a.openRun("r1")
	waitStateFrame(t, tt, a, "permiso del run", func(st state) bool {
		return st.screen == screenRun && len(st.runPerms) == 1
	})
	waitText(t, tt, "Permisos de opencode")
	for _, want := range []string{"Permisos de opencode", "Permitir una vez", "Permitir siempre", "Rechazar"} {
		if !tt.HasText(want) {
			t.Fatalf("run sin %q: %q", want, tt.Texts())
		}
	}

	a.replyRunPermission("r1", "req1", nexusapi.PermissionAlways)
	st := waitStateFrame(t, tt, a, "respondido", func(st state) bool {
		return !st.busy && len(st.runPerms) == 0 && st.notice != ""
	})
	mu.Lock()
	defer mu.Unlock()
	if decision != "always" || !strings.Contains(st.notice, "siempre") {
		t.Fatalf("decisión = %q aviso = %q", decision, st.notice)
	}
}
