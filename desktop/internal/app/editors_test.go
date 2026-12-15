package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/nexusapi"
)

type recordedRequest struct {
	method string
	path   string
	body   map[string]any
}

// editorNexusd serves a project with one task and one two-step plan, the
// catalogs, and records every write the editors send.
func editorNexusd(t *testing.T, recorded *[]recordedRequest) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var requestBody map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &requestBody)
		}
		if r.Method != http.MethodGet {
			mu.Lock()
			*recorded = append(*recorded, recordedRequest{r.Method, r.URL.Path, requestBody})
			mu.Unlock()
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "service": "nexusd"})
		case "GET /api/opencode/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"running": true, "version": "1.2.3"})
		case "GET /api/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "p1", "name": "Nexus Planner", "path": "/home/raas/nexus-planner"},
			}})
		case "GET /api/projects/p1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"project": map[string]any{"id": "p1", "name": "Nexus Planner", "path": "/home/raas/nexus-planner"},
				"tasks": []map[string]any{
					{"id": "t1", "project_id": "p1", "title": "Desktop P0", "status": "doing",
						"priority": 1, "due_at": "2026-12-20T00:00:00Z", "plan_id": "pl1", "mode": "plan"},
				},
				"plans": []map[string]any{
					{"id": "pl1", "project_id": "p1", "name": "Carril desktop", "model": "opencode/modelo-fuerte",
						"effort": "high", "enabled": true,
						"steps": []map[string]any{{"id": "s1", "position": 0, "title": "Inicio"}}},
				},
			})
		case "GET /api/projects/p1/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}})
		case "GET /api/plans/pl1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "pl1", "project_id": "p1", "name": "Carril desktop",
				"description": "Estrategia", "enabled": true,
				"model": "opencode/modelo-fuerte", "effort": "high",
				"steps": []map[string]any{
					{"id": "s1", "position": 0, "stage": "diagnosticar", "title": "Inicio",
						"prompt": "Mirar", "approval": true, "skills": []string{"go-review"}},
					{"id": "s2", "position": 1, "stage": "verificar", "title": "Tests",
						"prompt": "Correr tests", "secrets": []string{"NEXUS_API_KEY"}},
				},
			})
		case "GET /api/models":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "modelo-fuerte", "model_id": "modelo-fuerte", "provider_id": "opencode",
					"name": "Modelo Fuerte", "variants": []map[string]any{{"id": "high"}, {"id": "low"}},
					"enabled": true},
			}})
		case "GET /api/skills":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "go-review", "name": "Go review", "description": "Revisa Go"},
			}})
		case "GET /api/projects/p1/secrets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "sec1", "name": "NEXUS_GLOBAL_TOKEN", "scope": "global"},
					{"id": "sec2", "project_id": "p1", "name": "NEXUS_API_KEY", "scope": "project"},
				},
				"project_loaded": true,
			})
		case "POST /api/tasks":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "t9", "project_id": "p1", "title": "Objetivo nuevo", "mode": "direct"})
		case "PATCH /api/tasks/t1":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "t1", "project_id": "p1", "title": "Desktop P0 editada", "mode": "plan"})
		case "DELETE /api/tasks/t1", "DELETE /api/plans/pl1":
			w.WriteHeader(http.StatusNoContent)
		case "POST /api/plans":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "pl9", "project_id": "p1", "name": "Plan nuevo", "enabled": true,
				"steps": []map[string]any{{"id": "s9", "position": 0, "title": "Paso uno"}},
			})
		case "GET /api/plans/pl9":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "pl9", "project_id": "p1", "name": "Plan nuevo", "enabled": true,
				"steps": []map[string]any{{"id": "s9", "position": 0, "title": "Paso uno"}},
			})
		case "PATCH /api/plans/pl1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "pl1", "project_id": "p1", "name": "Carril desktop", "enabled": true,
				"jev_mode": "shadow",
				"steps":    []map[string]any{{"id": "s1", "position": 0, "title": "Inicio", "jev_mode": "on"}},
			})
		case "PATCH /api/projects/p1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "p1", "name": "Nexus Planner", "path": "/home/raas/nexus-planner",
				"jev_mode": requestBody["jev_mode"],
			})
		default:
			http.NotFound(w, r)
		}
	}))
}

func openProjectInTester(t *testing.T, server *httptest.Server) (*App, *ui.Tester) {
	t.Helper()
	a := New(nexusapi.New(server.URL, "nexus", ""))
	// Tall window: the whole editor form is reachable for clicks, as it is
	// by scrolling in the real window.
	tt := ui.NewTester(a.View, 1400, 3400)
	waitText(t, tt, "Nexus Planner")
	if err := tt.Click("Abrir proyecto"); err != nil {
		t.Fatalf("click abrir proyecto: %v", err)
	}
	waitText(t, tt, "Nueva tarea")
	waitText(t, tt, "Nuevo plan")
	return a, tt
}

func findRequest(recorded []recordedRequest, method, path string) (map[string]any, bool) {
	for _, req := range recorded {
		if req.method == method && req.path == path {
			return req.body, true
		}
	}
	return nil, false
}

func TestTaskEditorCreateDirectFlow(t *testing.T) {
	var recorded []recordedRequest
	server := editorNexusd(t, &recorded)
	defer server.Close()
	_, tt := openProjectInTester(t, server)

	if err := tt.Click("Nueva tarea"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Objetivo")
	// Validation first: no objective, nothing is sent.
	if err := tt.Click("Crear tarea"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Error: El objetivo es obligatorio.")
	if len(recorded) != 0 {
		t.Fatalf("validación envió requests: %+v", recorded)
	}

	if err := tt.Click("Qué hay que lograr"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Objetivo nuevo")
	// Tipo: Con plan -> Directa, which swaps the plan picker for the
	// direct instruction, model and checklists.
	if err := tt.Click("Con plan"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Directa (sin plan)"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Instrucción directa")
	if err := tt.Click("Qué debe hacer opencode cuando se ejecute esta tarea, sin plan intermedio"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Revisá el repo y dejá un informe")
	// Model from the catalog, effort from its variants.
	waitText(t, tt, "Predeterminado de opencode")
	if err := tt.Click("Predeterminado de opencode"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Modelo Fuerte (opencode/modelo-fuerte)"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Predeterminado"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("high"); err != nil {
		t.Fatal(err)
	}
	// Secret by name and skill, from the catalogs.
	if err := tt.Click("NEXUS_API_KEY (proyecto)"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Go review (go-review)"); err != nil {
		t.Fatal(err)
	}

	if err := tt.Click("Crear tarea"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Tarea creada: Objetivo nuevo")

	body, ok := findRequest(recorded, "POST", "/api/tasks")
	if !ok {
		t.Fatalf("no llegó POST /api/tasks: %+v", recorded)
	}
	for key, want := range map[string]any{
		"project_id": "p1", "title": "Objetivo nuevo", "mode": "direct", "plan_id": "",
		"direct_prompt": "Revisá el repo y dejá un informe",
		"model":         "opencode/modelo-fuerte", "effort": "high", "status": "inbox",
	} {
		if body[key] != want {
			t.Fatalf("body[%s] = %v, quiero %v (body %v)", key, body[key], want, body)
		}
	}
	if skills := body["skills"].([]any); len(skills) != 1 || skills[0] != "go-review" {
		t.Fatalf("skills = %v", body["skills"])
	}
	if secrets := body["secrets"].([]any); len(secrets) != 1 || secrets[0] != "NEXUS_API_KEY" {
		t.Fatalf("secrets = %v", body["secrets"])
	}
}

func TestTaskEditorEditDueLimitAndDelete(t *testing.T) {
	var recorded []recordedRequest
	server := editorNexusd(t, &recorded)
	defer server.Close()
	a, tt := openProjectInTester(t, server)

	if err := tt.Click("Editar tarea"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Editar tarea")
	waitText(t, tt, "Plan asociado")
	draft := a.snapshot().taskDraft
	if draft == nil || draft.due.Peek() != "2026-12-20" || draft.planID.Peek() != "pl1" {
		t.Fatalf("draft = %+v", draft)
	}
	// The API cannot clear a due date; the editor says so instead of lying.
	draft.due.Set("")
	if err := tt.Click("Guardar tarea"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Error: La API todavía no permite quitar el vencimiento de una tarea existente: dejá una fecha o cambiala por otra.")
	draft.due.Set("2026-12-21")
	draft.title.Set("Desktop P0 editada")
	if err := tt.Click("Guardar tarea"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Tarea guardada: Desktop P0 editada")
	body, ok := findRequest(recorded, "PATCH", "/api/tasks/t1")
	if !ok || body["title"] != "Desktop P0 editada" || body["plan_id"] != "pl1" ||
		body["due_at"] != "2026-12-21T00:00:00Z" {
		t.Fatalf("PATCH body = %v", body)
	}

	// Delete asks first, spelling out the consequence.
	waitText(t, tt, "Editar tarea")
	if err := tt.Click("Editar tarea"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Borrar tarea")
	if err := tt.Click("Borrar tarea"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "No borrar")
	if _, ok := findRequest(recorded, "DELETE", "/api/tasks/t1"); ok {
		t.Fatal("borró sin confirmar")
	}
	if err := tt.Click("Sí, borrar"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Tarea borrada: Desktop P0")
	if _, ok := findRequest(recorded, "DELETE", "/api/tasks/t1"); !ok {
		t.Fatalf("no llegó DELETE: %+v", recorded)
	}
}

func TestPlanEditorEditStepsFlow(t *testing.T) {
	var recorded []recordedRequest
	server := editorNexusd(t, &recorded)
	defer server.Close()
	a, tt := openProjectInTester(t, server)

	if err := tt.Click("Editar plan"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Editar plan")
	waitText(t, tt, "Paso 1")
	waitText(t, tt, "Paso 2")
	waitText(t, tt, "Decisiones con Jev del plan")
	waitText(t, tt, "Decisiones con Jev del paso")
	// Inheritance is visible on steps without their own model/effort.
	waitText(t, tt, "Heredar del plan (opencode/modelo-fuerte)")
	waitText(t, tt, "Heredar del plan (high)")

	// Add a step, title it, move it up, approve it.
	if err := tt.Click("Agregar paso"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Paso 3")
	draft := a.snapshot().planDraft
	if draft == nil || len(draft.steps) != 3 {
		t.Fatalf("draft steps = %+v", draft)
	}
	draft.steps[2].title.Set("Publicar")
	draft.steps[2].prompt.Set("Publicá el resultado")
	if err := tt.Click("Subir paso 3"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	draft = a.snapshot().planDraft
	if draft.steps[1].title.Peek() != "Publicar" || draft.steps[2].title.Peek() != "Tests" {
		t.Fatalf("orden tras subir: %q, %q, %q",
			draft.steps[0].title.Peek(), draft.steps[1].title.Peek(), draft.steps[2].title.Peek())
	}
	// Approval checkbox of the (now second) step: labels repeat, so set the
	// signal the checkbox binds and verify it round-trips in the payload.
	draft.steps[1].approval.Set(true)
	draft.jevMode.Set("shadow")
	draft.steps[0].jevMode.Set("on")

	if err := tt.Click("Guardar plan"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Plan guardado: Carril desktop")
	body, ok := findRequest(recorded, "PATCH", "/api/plans/pl1")
	if !ok {
		t.Fatalf("no llegó PATCH /api/plans/pl1: %+v", recorded)
	}
	if body["model"] != "opencode/modelo-fuerte" || body["effort"] != "high" || body["enabled"] != true || body["jev_mode"] != "shadow" {
		t.Fatalf("PATCH plan body = %v", body)
	}
	steps, ok := body["steps"].([]any)
	if !ok || len(steps) != 3 {
		t.Fatalf("steps = %v", body["steps"])
	}
	titles := []string{}
	for _, raw := range steps {
		titles = append(titles, raw.(map[string]any)["title"].(string))
	}
	if strings.Join(titles, ",") != "Inicio,Publicar,Tests" {
		t.Fatalf("títulos = %v", titles)
	}
	first := steps[0].(map[string]any)
	if first["id"] != "s1" || first["approval"] != true || first["jev_mode"] != "on" {
		t.Fatalf("primer paso = %v", first)
	}
	if skills := first["skills"].([]any); len(skills) != 1 || skills[0] != "go-review" {
		t.Fatalf("skills paso 1 = %v", first["skills"])
	}
	second := steps[1].(map[string]any)
	if second["id"] != "" || second["approval"] != true || second["model"] != "" {
		t.Fatalf("paso nuevo = %v", second)
	}
	third := steps[2].(map[string]any)
	if secrets := third["secrets"].([]any); len(secrets) != 1 || secrets[0] != "NEXUS_API_KEY" {
		t.Fatalf("secretos paso 3 = %v", third["secrets"])
	}
}

func TestPlanEditorValidationDiscardAndDelete(t *testing.T) {
	var recorded []recordedRequest
	server := editorNexusd(t, &recorded)
	defer server.Close()
	a, tt := openProjectInTester(t, server)

	if err := tt.Click("Nuevo plan"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Nuevo plan")
	if err := tt.Click("Crear plan"); err != nil {
		t.Fatal(err)
	}
	// Both problems at once; the empty-title step would be dropped by the
	// daemon, so it is an error here, not a silent loss.
	waitText(t, tt, "Error: El plan necesita un nombre. · El paso 1 necesita un título: sin título, nexusd lo descarta al guardar.")
	if len(recorded) != 0 {
		t.Fatalf("validación envió requests: %+v", recorded)
	}

	// Add then remove a step before filling the form.
	if err := tt.Click("Agregar paso"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Paso 2")
	if err := tt.Click("Quitar paso 2"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := len(a.snapshot().planDraft.steps); got != 1 {
		t.Fatalf("pasos tras quitar = %d", got)
	}

	draft := a.snapshot().planDraft
	draft.name.Set("Plan nuevo")
	draft.steps[0].title.Set("Paso uno")
	// Cancel with unsaved changes asks before discarding.
	if err := tt.Click("Cancelar"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Tenés cambios sin guardar. ¿Salir y descartarlos?")
	if err := tt.Click("Seguir editando"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Crear plan")
	if err := tt.Click("Crear plan"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Plan creado: Plan nuevo")
	waitText(t, tt, "Carril")
	if _, ok := findRequest(recorded, "POST", "/api/plans"); !ok {
		t.Fatalf("no llegó POST /api/plans: %+v", recorded)
	}

	// Delete an existing plan from its editor, with confirmation.
	if err := tt.Click("← Proyecto"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Editar plan")
	if err := tt.Click("Editar plan"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Borrar plan")
	if err := tt.Click("Borrar plan"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "No borrar")
	if err := tt.Click("Sí, borrar"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Plan borrado: Carril desktop")
	if _, ok := findRequest(recorded, "DELETE", "/api/plans/pl1"); !ok {
		t.Fatalf("no llegó DELETE plan: %+v", recorded)
	}
}

// Without opencode, models/skills answer 503: the editor must still open,
// say the catalog is incomplete, and let model/secret be written by hand.
func TestTaskEditorWithoutCatalog(t *testing.T) {
	var recorded []recordedRequest
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodGet {
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			recorded = append(recorded, recordedRequest{r.Method, r.URL.Path, body})
			mu.Unlock()
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "service": "nexusd"})
		case "GET /api/opencode/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"running": false, "error": "opencode no disponible"})
		case "GET /api/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "p1", "name": "Nexus Planner", "path": "/home/raas/nexus-planner"},
			}})
		case "GET /api/projects/p1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"project": map[string]any{"id": "p1", "name": "Nexus Planner"},
				"tasks":   []map[string]any{}, "plans": []map[string]any{},
			})
		case "GET /api/projects/p1/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}})
		case "GET /api/models", "GET /api/skills":
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "opencode no disponible"})
		case "GET /api/projects/p1/secrets":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}, "project_loaded": true})
		case "POST /api/tasks":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "t9", "project_id": "p1", "title": "Sin catálogo", "mode": "direct"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	a, tt := openProjectInTester(t, server)

	if err := tt.Click("Nueva tarea"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Catálogo incompleto (servicio no disponible: opencode no disponible). Podés escribir el modelo/effort y agregar skills o secretos por nombre; guardar no depende del catálogo.")
	draft := a.snapshot().taskDraft
	draft.title.Set("Sin catálogo")
	draft.mode.Set("direct")
	draft.directPrompt.Set("Hacé X")
	tt.Frame()
	waitText(t, tt, "Instrucción directa")
	draft.model.Set("opencode/modelo-a-mano")
	draft.secretAdd.Set("NEXUS_A_MANO")
	if err := tt.Click("Agregar secreto"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "NEXUS_A_MANO")
	if err := tt.Click("Crear tarea"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Tarea creada: Sin catálogo")
	body, ok := findRequest(recorded, "POST", "/api/tasks")
	if !ok || body["model"] != "opencode/modelo-a-mano" {
		t.Fatalf("POST body = %v", body)
	}
	if secrets := body["secrets"].([]any); len(secrets) != 1 || secrets[0] != "NEXUS_A_MANO" {
		t.Fatalf("secrets = %v", body["secrets"])
	}
}
