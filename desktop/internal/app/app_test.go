package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/nexusapi"
)

func fakeNexusd(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "service": "nexusd"})
		case "GET /api/opencode/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"running": true, "version": "1.2.3"})
		case "GET /api/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "p1", "name": "Nexus Planner", "path": "/home/raas/nexus-planner"},
			}})
		case "GET /api/skills":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "s1", "name": "testing", "description": "Cómo probar cambios", "path": "/skills/testing/SKILL.md"},
			}})
		case "GET /api/opencode/mcps":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"name": "engram", "status": map[string]string{"status": "connected"}},
			}})
		case "GET /api/projects/p1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"project": map[string]any{"id": "p1", "name": "Nexus Planner", "path": "/home/raas/nexus-planner"},
				"tasks": []map[string]any{
					{"id": "t1", "project_id": "p1", "title": "Desktop P0", "status": "doing", "plan_id": "pl1", "mode": "plan"},
				},
				"plans": []map[string]any{
					{"id": "pl1", "project_id": "p1", "name": "Carril desktop", "model": "modelo-base",
						"steps": []map[string]any{{"id": "s1", "position": 0, "title": "Inicio"}}},
				},
			})
		case "GET /api/projects/p1/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "r1", "plan_id": "pl1", "title": "Carril desktop", "status": "waiting_approval", "steps": []map[string]any{}},
			}})
		case "GET /api/plans/pl1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "pl1", "project_id": "p1", "name": "Carril desktop", "model": "modelo-base",
				"steps": []map[string]any{
					{"id": "s1", "position": 0, "stage": "diagnosticar", "title": "Inicio y navegación", "approval": true},
					{"id": "s2", "position": 1, "stage": "verificar", "title": "Tests", "model": "modelo-fuerte"},
				},
			})
		case "GET /api/runs/r1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "r1", "plan_id": "pl1", "title": "Carril desktop", "status": "waiting_approval",
				"steps": []map[string]any{
					{"id": "rs1", "position": 0, "title": "Inicio y navegación", "status": "waiting_approval", "approval": true},
				},
			})
		case "POST /api/projects/analyze":
			var in struct {
				Path string `json:"path"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in.Path == "/tmp/roto" {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "no se pudo analizar la carpeta", "detail": "no existe"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "mi-proyecto", "description": "Brief detectado del proyecto.",
				"stack": []string{"Go"}, "key_dirs": []string{"cmd", "internal"}, "commands": []string{"make test"},
			})
		case "POST /api/projects":
			var in struct {
				Name        string `json:"name"`
				Path        string `json:"path"`
				Description string `json:"description"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "p2", "name": in.Name, "path": in.Path, "description": in.Description})
		case "GET /api/projects/p2":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"project": map[string]any{"id": "p2", "name": "mi-proyecto", "path": "/tmp/mi-proyecto"},
				"tasks":   []map[string]any{}, "plans": []map[string]any{},
			})
		case "GET /api/projects/p2/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}})
		default:
			http.NotFound(w, r)
		}
	}))
}

func waitText(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText(text) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("la vista nunca mostró %q: %q", text, tt.Texts())
}

func TestNavigationHomeProjectPlanRun(t *testing.T) {
	server := fakeNexusd(t)
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 820)

	waitText(t, tt, "Nexus Planner")
	waitText(t, tt, "opencode en línea")

	if err := tt.Click("Abrir proyecto"); err != nil {
		t.Fatalf("click abrir proyecto: %v", err)
	}
	waitText(t, tt, "Desktop P0")
	waitText(t, tt, "Runs recientes")

	if err := tt.Click("Ver plan"); err != nil {
		t.Fatalf("click ver plan: %v", err)
	}
	waitText(t, tt, "Carril")
	waitText(t, tt, "Inicio y navegación")
	waitText(t, tt, "modelo heredado del plan (modelo-base)")

	if err := tt.Click("← Proyecto"); err != nil {
		t.Fatalf("click volver: %v", err)
	}
	waitText(t, tt, "Runs recientes")

	if err := tt.Click("Ver run"); err != nil {
		t.Fatalf("click ver run: %v", err)
	}
	waitText(t, tt, "esperando aprobación")
	waitText(t, tt, "Aprobar paso")
	waitText(t, tt, "Rechazar paso")
	waitText(t, tt, "Cancelar run")
}

func TestOfflineStateIsClear(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()

	a := New(nexusapi.New(url, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 820)

	waitText(t, tt, "Sin conexión con nexusd")
	waitText(t, tt, "nexusd no responde")
	waitText(t, tt, "Reintentar")
}

func TestNewProjectFlow(t *testing.T) {
	server := fakeNexusd(t)
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	a.pickFolder = func() (string, error) { return "/tmp/mi-proyecto", nil }
	tt := ui.NewTester(a.View, 1280, 820)

	waitText(t, tt, "Nuevo proyecto")
	if err := tt.Click("Nuevo proyecto"); err != nil {
		t.Fatalf("click nuevo proyecto: %v", err)
	}
	waitText(t, tt, "Todavía no elegiste carpeta.")
	if err := tt.Click("Elegir carpeta"); err != nil {
		t.Fatalf("click elegir carpeta: %v", err)
	}
	waitText(t, tt, "/tmp/mi-proyecto")
	waitText(t, tt, "Detectado: stack: Go")
	if got := a.newName.Peek(); got != "mi-proyecto" {
		t.Fatalf("nombre detectado = %q", got)
	}
	if got := a.newBrief.Peek(); got != "Brief detectado del proyecto." {
		t.Fatalf("brief = %q", got)
	}
	if err := tt.Click("Crear proyecto"); err != nil {
		t.Fatalf("click crear: %v", err)
	}
	waitText(t, tt, "Proyecto creado: mi-proyecto")
	waitText(t, tt, "Sin tareas todavía.")
}

func TestNewProjectAnalyzeErrorAndCancel(t *testing.T) {
	server := fakeNexusd(t)
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	a.pickFolder = func() (string, error) { return "/tmp/roto", nil }
	tt := ui.NewTester(a.View, 1280, 820)

	waitText(t, tt, "Nuevo proyecto")
	if err := tt.Click("Nuevo proyecto"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Elegir carpeta"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Error: No pude analizar la carpeta: nexusd respondió 400: no se pudo analizar la carpeta — no existe")
	waitText(t, tt, "Analizar carpeta") // retry stays available
	if err := tt.Click("Cancelar"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Proyectos")
}

func TestNewProjectPickerCanceled(t *testing.T) {
	server := fakeNexusd(t)
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	a.pickFolder = func() (string, error) { return "", nil }
	tt := ui.NewTester(a.View, 1280, 820)

	waitText(t, tt, "Nuevo proyecto")
	if err := tt.Click("Nuevo proyecto"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Elegir carpeta"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Todavía no elegiste carpeta.") {
		t.Fatalf("cancelar el picker debe quedarse en el wizard: %q", tt.Texts())
	}
}
