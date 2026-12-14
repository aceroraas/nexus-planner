package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nexus/desktop/internal/nexusapi"
)

func TestParseDeepLinkValid(t *testing.T) {
	cases := map[string]deepLink{
		"nexus://projects/p1":            {Kind: linkProject, ID: "p1"},
		"nexus://projects/p1/":           {Kind: linkProject, ID: "p1"},
		"nexus://projects/p1/permisos":   {Kind: linkProject, ID: "p1", Sub: "permisos"},
		"nexus://proyectos/p1/permisos":  {Kind: linkProject, ID: "p1", Sub: "permisos"},
		"nexus:///projects/p1":           {Kind: linkProject, ID: "p1"},
		"NEXUS://Projects/P1":            {Kind: linkProject, ID: "P1"},
		"nexus://plans/pl1":              {Kind: linkPlan, ID: "pl1"},
		"nexus://tasks/t1":               {Kind: linkTask, ID: "t1"},
		"nexus://tareas/t1":              {Kind: linkTask, ID: "t1"},
		"nexus://runs/r1":                {Kind: linkRun, ID: "r1"},
		"nexus://assistant":              {Kind: linkAssistant},
		"nexus://asistente":              {Kind: linkAssistant},
		"nexus://settings":               {Kind: linkSettings},
		"nexus://ajustes":                {Kind: linkSettings},
		"nexus://home":                   {Kind: linkHome},
		"nexus://":                       {Kind: linkHome},
		"  nexus://runs/abc-123_X.y~z  ": {Kind: linkRun, ID: "abc-123_X.y~z"},
	}
	for raw, want := range cases {
		got, err := parseDeepLink(raw)
		if err != nil || got != want {
			t.Errorf("parseDeepLink(%q) = %+v, %v; quiero %+v", raw, got, err, want)
		}
	}
	// La forma canónica que se copia y documenta.
	if got := (deepLink{Kind: linkProject, ID: "p1", Sub: "permisos"}).String(); got != "nexus://projects/p1/permisos" {
		t.Errorf("String() = %q", got)
	}
	if got := (deepLink{Kind: linkRun, ID: "r1"}).String(); got != "nexus://runs/r1" {
		t.Errorf("String() = %q", got)
	}
}

func TestParseDeepLinkInvalid(t *testing.T) {
	for _, raw := range []string{
		"",
		"https://projects/p1",
		"nexus://projects",                         // falta ID
		"nexus://projects/",                        // falta ID
		"nexus://runs",                             // falta ID
		"nexus://runs/r1/extra",                    // subruta que no existe
		"nexus://projects/p1/secretos",             // subruta no soportada
		"nexus://projects/p1/permisos/x",           // demasiado profundo
		"nexus://inventado/x1",                     // destino desconocido
		"nexus://assistant/algo",                   // asistente sin ID
		"nexus://settings/con/id",                  // ajustes sin ID
		"nexus://runs/con%20espacio",               // ID con espacio
		"nexus://runs/..",                          // ID tramposo
		"nexus://runs/r1?abrir=1",                  // query no se usa
		"nexus://usuario@runs/r1",                  // credenciales no
		"nexus://runs:8080/r1",                     // puerto no
		"nexus://runs/" + strings.Repeat("a", 129), // ID eterno
		"nexus:runs/r1",                            // opaco, sin //
	} {
		if link, err := parseDeepLink(raw); err == nil {
			t.Errorf("parseDeepLink(%q) = %+v sin error", raw, link)
		}
	}
}

// fakeNexusdLinks serves one project with task/plan/run for link routing.
func fakeNexusdLinks(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "p1", "name": "Nexus Planner", "path": "/tmp/nexus"},
			}})
		case "GET /api/projects/p1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"project": map[string]any{"id": "p1", "name": "Nexus Planner", "path": "/tmp/nexus"},
				"tasks":   []map[string]any{{"id": "t1", "project_id": "p1", "title": "Desktop P1", "status": "doing", "mode": "direct"}},
				"plans":   []map[string]any{{"id": "pl1", "project_id": "p1", "name": "Carril", "steps": []map[string]any{}}},
			})
		case "GET /api/projects/p1/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}})
		case "GET /api/projects/p1/tool-policies":
			_, _ = w.Write([]byte(`{"shell":"allow"}`))
		case "GET /api/plans/pl1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "pl1", "project_id": "p1", "name": "Carril", "steps": []map[string]any{}})
		case "GET /api/runs/r1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "r1", "plan_id": "pl1", "title": "Carril", "status": "running", "steps": []map[string]any{}})
		case "GET /api/runs/r1/permissions":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "no encontrado"})
		}
	}))
}

// waitStateFrame pumps the tester frame: with a window context, post()
// queues on the UI thread and only a frame applies it.
func waitStateFrame(t *testing.T, tt interface{ Frame() }, a *App, what string, ok func(state) bool) state {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if st := a.snapshot(); ok(st) {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout esperando %s; estado = %+v", what, a.snapshot())
	return state{}
}

func waitState(t *testing.T, a *App, what string, ok func(state) bool) state {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st := a.snapshot(); ok(st) {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout esperando %s; estado = %+v", what, a.snapshot())
	return state{}
}

func TestDeepLinkNavigation(t *testing.T) {
	server := fakeNexusdLinks(t)
	defer server.Close()
	a := New(nexusapi.New(server.URL, "nexus", ""))
	a.started = true // como si la ventana ya existiera

	a.HandleOpenURL("nexus://projects/p1")
	waitState(t, a, "proyecto", func(st state) bool {
		return st.screen == screenProject && st.detail.Project.ID == "p1" && !st.loading
	})

	a.HandleOpenURL("nexus://projects/p1/permisos")
	st := waitState(t, a, "permisos", func(st state) bool {
		return st.screen == screenPermissions && len(st.toolPolicies) == 1
	})
	if st.toolPolicies[0].Action != "shell" || st.permProjectName != "Nexus Planner" {
		t.Fatalf("permisos por enlace = %+v", st)
	}

	a.HandleOpenURL("nexus://plans/pl1")
	waitState(t, a, "plan", func(st state) bool {
		return st.screen == screenPlan && st.plan.ID == "pl1" && st.projectID == "p1"
	})

	a.HandleOpenURL("nexus://runs/r1")
	waitState(t, a, "run", func(st state) bool {
		return st.screen == screenRun && st.run.ID == "r1" && st.projectID == "p1"
	})

	a.HandleOpenURL("nexus://tasks/t1")
	st = waitState(t, a, "tarea", func(st state) bool {
		return st.screen == screenTaskEditor && st.taskDraft != nil
	})
	if st.projectID != "p1" || !strings.Contains(st.notice, "Desktop P1") {
		t.Fatalf("tarea por enlace = proyecto %q aviso %q", st.projectID, st.notice)
	}
	waitState(t, a, "catálogo del editor", func(st state) bool { return st.catalog.loaded })

	a.HandleOpenURL("nexus://settings")
	if st := a.snapshot(); st.screen != screenSettings {
		t.Fatalf("ajustes por enlace: pantalla %v", st.screen)
	}
	// Esperar a que el diagnóstico de Ajustes termine: su goroutine
	// postea estado y no debe filtrarse al test siguiente.
	waitState(t, a, "diagnóstico de ajustes", func(st state) bool {
		return st.settingsDiag != ""
	})
}

func TestDeepLinkMissingAndInvalidStayPut(t *testing.T) {
	server := fakeNexusdLinks(t)
	defer server.Close()
	a := New(nexusapi.New(server.URL, "nexus", ""))
	a.started = true
	a.post(func(st *state) { st.screen, st.loading = screenSettings, false })

	// ID inexistente: error claro, sin navegar.
	a.HandleOpenURL("nexus://runs/no-existe")
	st := waitState(t, a, "error 404", func(st state) bool { return st.err != "" })
	if st.screen != screenSettings || !strings.Contains(st.err, "no existe") ||
		!strings.Contains(st.err, "nexus://runs/no-existe") {
		t.Fatalf("enlace a run inexistente = pantalla %v err %q", st.screen, st.err)
	}

	a.post(func(st *state) { st.err = "" })
	a.HandleOpenURL("nexus://tasks/tampoco")
	st = waitState(t, a, "error tarea", func(st state) bool { return st.err != "" })
	if st.screen != screenSettings || !strings.Contains(st.err, "la tarea") {
		t.Fatalf("enlace a tarea inexistente = pantalla %v err %q", st.screen, st.err)
	}

	// Enlace inválido: error con las formas válidas, sin navegar.
	a.HandleOpenURL("nexus://inventado/x")
	st = a.snapshot()
	if st.screen != screenSettings || !strings.Contains(st.err, "inválido") ||
		!strings.Contains(st.err, "nexus://projects/<id>") {
		t.Fatalf("enlace inválido = pantalla %v err %q", st.screen, st.err)
	}
}

func TestDeepLinkLaunchWaitsForWindow(t *testing.T) {
	server := fakeNexusdLinks(t)
	defer server.Close()
	a := New(nexusapi.New(server.URL, "nexus", ""))
	// Todavía sin ventana (started=false): el enlace queda pendiente.
	a.HandleOpenURL("nexus://runs/r1")
	if a.snapshot().screen == screenRun {
		t.Fatal("sin ventana no debe navegar todavía")
	}
	link := a.takePendingLink()
	if link == nil || link.Kind != linkRun || link.ID != "r1" {
		t.Fatalf("enlace pendiente = %+v", link)
	}
	if a.takePendingLink() != nil {
		t.Fatal("el enlace pendiente se consume una sola vez")
	}
}

func TestHandleSecondInstanceForwardsNexusURL(t *testing.T) {
	a := New(nexusapi.New("http://127.0.0.1:1", "nexus", ""))
	a.HandleSecondInstance([]string{"--flag", "nexus://settings", "otra-cosa"})
	link := a.takePendingLink()
	if link == nil || link.Kind != linkSettings {
		t.Fatalf("pending link = %+v, quiero settings", link)
	}
}
