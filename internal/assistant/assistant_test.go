package assistant

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"net/http"
	"net/http/httptest"

	"nexus/internal/mcpconfig"
	"nexus/internal/opencode"
	"nexus/internal/planner"
)

func TestPageContextPromptIncludesAllowlistedFields(t *testing.T) {
	page := &PageContext{
		Route:     "/plans/4f8132f6-86f1-4e83-8f5b-b5536c5e0588",
		ProjectID: "a1b2c3",
		PlanID:    "4f8132f6-86f1-4e83-8f5b-b5536c5e0588",
		Title:     "Ciclo de feature end-to-end (plantilla)",
	}
	got := pageContextPrompt(page)
	for _, want := range []string{
		"solo para este mensaje",
		"no lo arrastres a turnos siguientes",
		"respondé con este contexto",
		page.Route,
		page.ProjectID,
		page.PlanID,
		page.Title,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("pageContextPrompt() no contiene %q:\n%s", want, got)
		}
	}
	raw := jsonObjectFromPrompt(t, got)
	var fields map[string]string
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatalf("el bloque de contexto no es JSON válido: %v\n%s", err, raw)
	}
	for key, want := range map[string]string{
		"route":      page.Route,
		"project_id": page.ProjectID,
		"plan_id":    page.PlanID,
		"title":      page.Title,
	} {
		if fields[key] != want {
			t.Fatalf("campo %q = %q, quiero %q", key, fields[key], want)
		}
	}
	if _, ok := fields["run_id"]; ok {
		t.Fatalf("run_id vacío no debería serializarse: %s", raw)
	}
}

func TestPageContextPromptOmitsWhenEmpty(t *testing.T) {
	cases := []*PageContext{
		nil,
		{},
		{Route: "   ", Title: "\t\n"},
	}
	for _, page := range cases {
		if got := pageContextPrompt(page); got != "" {
			t.Fatalf("pageContextPrompt(%+v) = %q, quiero vacío", page, got)
		}
	}
	text := globalPromptText("SISTEMA", "GLOBAL", nil, "hola")
	if strings.Contains(text, "Contexto de la página actual") {
		t.Fatalf("el prompt sin contexto agregó el bloque de página:\n%s", text)
	}
	if strings.Contains(globalPromptText("SISTEMA", "GLOBAL", &PageContext{}, "hola"), "Contexto de la página actual") {
		t.Fatal("un contexto vacío agregó el bloque de página")
	}
}

func TestPageContextPromptAllowlist(t *testing.T) {
	page := &PageContext{
		Route:     "/projects/p1",
		ProjectID: "p1",
		PlanID:    "pl1",
		RunID:     "r1",
		Title:     "Proyecto",
	}
	got := pageContextPrompt(page)
	var fields map[string]string
	if err := json.Unmarshal([]byte(jsonObjectFromPrompt(t, got)), &fields); err != nil {
		t.Fatalf("JSON inválido: %v\n%s", err, got)
	}
	allowed := map[string]bool{
		"route": true, "project_id": true, "plan_id": true, "run_id": true, "title": true,
	}
	if len(fields) != len(allowed) {
		t.Fatalf("claves = %v, quiero exactamente las cinco de la allowlist", fields)
	}
	for key := range fields {
		if !allowed[key] {
			t.Fatalf("clave fuera de la allowlist: %q", key)
		}
	}
	for _, forbidden := range []string{"path", "description", "steps", "secrets", "output", "files"} {
		if strings.Contains(got, `"`+forbidden+`"`) {
			t.Fatalf("el bloque contiene el campo prohibido %q:\n%s", forbidden, got)
		}
	}
}

func TestPageContextPromptTruncates(t *testing.T) {
	page := &PageContext{
		Route:     "  " + strings.Repeat("á", 400) + "  ",
		ProjectID: strings.Repeat("p", 150),
		PlanID:    strings.Repeat("l", 150),
		RunID:     strings.Repeat("r", 150),
		Title:     strings.Repeat("ñ", 350),
	}
	got := pageContextPrompt(page)
	var fields map[string]string
	if err := json.Unmarshal([]byte(jsonObjectFromPrompt(t, got)), &fields); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	counts := map[string]int{
		"route": 300, "project_id": 100, "plan_id": 100, "run_id": 100, "title": 300,
	}
	for key, max := range counts {
		value := fields[key]
		if n := utf8.RuneCountInString(value); n > max {
			t.Fatalf("%s tiene %d code points, máximo %d", key, n, max)
		}
		if !utf8.ValidString(value) {
			t.Fatalf("%s no es UTF-8 válido tras el recorte: %q", key, value)
		}
		if strings.TrimSpace(value) != value {
			t.Fatalf("%s conserva espacios en los bordes: %q", key, value)
		}
	}
	if strings.HasPrefix(fields["route"], " ") || strings.HasSuffix(fields["route"], " ") {
		t.Fatalf("route no se recortó: %q", fields["route"])
	}
}

func TestPlanSupportRulesKeepObjectiveAndLaneSeparated(t *testing.T) {
	for _, want := range []string{
		"objetivo y su criterio de éxito",
		"plan como carril",
		"criterios de aceptación",
		"verificación",
		"create_objective",
		"task_id",
		"preguntá",
		"explicá",
	} {
		if !strings.Contains(planSupportRules, want) {
			t.Fatalf("planSupportRules no contiene %q:\n%s", want, planSupportRules)
		}
	}
	for _, bad := range []string{"manda sobre", "plan genérico", "priorizá el objetivo"} {
		if strings.Contains(planSupportRules, bad) {
			t.Fatalf("planSupportRules conserva una jerarquía vieja: %q", bad)
		}
	}
}

func TestGlobalPromptTextKeepsActionProtocol(t *testing.T) {
	text := globalPromptText("SISTEMA", "GLOBAL", &PageContext{Route: "/plans/p1", Title: "Plan"}, "¿qué es esto?")
	for _, want := range []string{
		"Sos el asistente global de Nexus Planner",
		"SISTEMA",
		"Proyectos y contexto:",
		"GLOBAL",
		"Contexto de la página actual",
		"Acciones (siempre con project_id cuando corresponda):",
		"Cómo ayudás con objetivos y planes",
		"Proponé el plan como carril",
		"Mapa de Nexus",
		"Fuentes para hablar de un proyecto",
		`<nexus-action>{"action":"create_task"`,
		`<nexus-action>{"action":"create_plan"`,
		"Mensaje de la persona:\n¿qué es esto?",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("el prompt no contiene %q:\n%s", want, text)
		}
	}
	pageAt := strings.Index(text, "Contexto de la página actual")
	actionsAt := strings.Index(text, "Acciones (siempre con project_id")
	if pageAt < 0 || actionsAt < 0 || pageAt > actionsAt {
		t.Fatalf("el contexto de página debe ir antes de las acciones (page=%d actions=%d)", pageAt, actionsAt)
	}
	if !strings.HasSuffix(text, "Mensaje de la persona:\n¿qué es esto?") {
		t.Fatal("el mensaje de la persona debe cerrar el prompt")
	}
}

// jsonObjectFromPrompt returns the single JSON object that pageContextPrompt
// writes on its own line, so the tests can assert its exact shape.
func jsonObjectFromPrompt(t *testing.T, prompt string) string {
	t.Helper()
	for _, line := range strings.Split(prompt, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") {
			return line
		}
	}
	t.Fatalf("no encontré un objeto JSON en el prompt:\n%s", prompt)
	return ""
}

type fakeRunner struct {
	runID     string
	startAt   int
	cancelled string
}

func (f *fakeRunner) Start(context.Context, string) {}
func (f *fakeRunner) StartAt(_ context.Context, runID string, startAt int) {
	f.runID, f.startAt = runID, startAt
}
func (f *fakeRunner) Cancel(runID string)               { f.cancelled = runID }
func (f *fakeRunner) Approve(string, string, bool) bool { return false }

func TestRetryRunActionStartsAtFailedStep(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: "/tmp/demo"})
	plan, _ := store.CreatePlan(ctx, planner.Plan{
		ProjectID: project.ID, Name: "Plan", Enabled: true,
		Steps: []planner.Step{
			{Title: "Uno", Prompt: "uno"},
			{Title: "Dos", Prompt: "dos"},
		},
	})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	run.Status = planner.RunFailed
	_ = store.UpdateRun(ctx, run)
	steps, _ := store.ListRunSteps(ctx, run.ID)
	steps[0].Status = planner.StepCompleted
	steps[1].Status = planner.StepFailed
	steps[1].Error = "boom"
	for _, step := range steps {
		_ = store.UpdateRunStep(ctx, step)
	}

	fake := &fakeRunner{}
	svc := New(store, nil, fake, nil)
	result := svc.execute(ctx, project, action{Action: "retry_run", RunID: run.ID, StepID: steps[1].ID})
	if !result.OK {
		t.Fatalf("result = %+v", result)
	}
	if fake.runID != run.ID || fake.startAt != 1 {
		t.Fatalf("runner = %+v", fake)
	}
	updated, _ := store.GetRun(ctx, run.ID)
	if updated.Status != planner.RunQueued {
		t.Fatalf("status = %q", updated.Status)
	}
}

func TestGlobalContextIncludesFailedRunDetails(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "nexus", Path: "/tmp/nexus"})
	plan, _ := store.CreatePlan(ctx, planner.Plan{
		ProjectID: project.ID, Name: "Fix bugs UI", Enabled: true,
		Steps: []planner.Step{{Title: "UI", Prompt: "arreglar"}},
	})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	steps, _ := store.ListRunSteps(ctx, run.ID)
	steps[0].Status = planner.StepFailed
	steps[0].Error = "boom de UI"
	_ = store.UpdateRunStep(ctx, steps[0])
	_ = store.FinishRun(ctx, run.ID, planner.RunFailed, "falló la UI")
	_ = store.SetToolPolicy(ctx, project.ID, "shell", "allow")
	_, _ = store.SetSecret(ctx, project.ID, "NEXUS_DEPLOY_TOKEN", "project", "enc")
	_, _ = store.CreateTrigger(ctx, planner.Trigger{ProjectID: project.ID, Name: "Cada día", Kind: "interval", PlanID: &plan.ID, IntervalSeconds: 86400, Enabled: true})
	_ = store.SetProjectTelegram(ctx, planner.ProjectTelegram{ProjectID: project.ID, Enabled: true, ChatID: "123", NotifySuccess: true})

	svc := New(store, nil, &fakeRunner{}, nil)
	got := svc.globalContext(ctx, &PageContext{ProjectID: project.ID})
	for _, want := range []string{run.ID, "Fix bugs UI", "run_error", "failed_step", "boom de UI", "secret_names", "NEXUS_DEPLOY_TOKEN", "triggers", "tool_policies", "shell", "telegram", "123"} {
		if !strings.Contains(got, want) {
			t.Fatalf("globalContext no contiene %q: %s", want, got)
		}
	}
}

func TestUpdateProjectAction(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	project, err := store.CreateProject(ctx, planner.Project{Name: "STRIX", Path: "/tmp/strix", Description: "viejo"})
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	svc := New(store, nil, &fakeRunner{}, nil)
	result := svc.execute(ctx, project, action{
		Action: "update_project", ProjectID: project.ID,
		Description: "STRIX — ERP empresarial con variantes por cliente.",
	})
	if !result.OK {
		t.Fatalf("result = %+v", result)
	}
	updated, err := store.GetProject(ctx, project.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !strings.Contains(updated.Description, "ERP empresarial") {
		t.Fatalf("description = %q", updated.Description)
	}
	tooLong := svc.execute(ctx, project, action{
		Action: "update_project", ProjectID: project.ID,
		Description: strings.Repeat("x", planner.MaxProjectDescription+1),
	})
	if tooLong.OK {
		t.Fatal("esperaba error para una descripción demasiado larga")
	}
}

type fakeMCP struct {
	upserted mcpconfig.Config
	removed  string
}

func (f *fakeMCP) ListGlobal() ([]mcpconfig.Config, error) { return nil, nil }
func (f *fakeMCP) UpsertGlobal(cfg mcpconfig.Config) error {
	f.upserted = cfg
	return nil
}
func (f *fakeMCP) RemoveGlobal(name string) error {
	f.removed = name
	return nil
}

func TestMCPActionsAreGlobal(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	svc := New(store, nil, &fakeRunner{}, nil)
	fake := &fakeMCP{}
	svc.SetMCPManager(fake)
	enabled := true
	result := svc.executeMCP(ctx, action{
		Action: "mcp_upsert", Name: "gitlab", MCPType: "remote",
		URL: "https://example.com/mcp", Headers: map[string]string{"Authorization": "Bearer x"}, Enabled: &enabled,
	})
	if !result.OK || fake.upserted.Name != "gitlab" || fake.upserted.URL == "" {
		t.Fatalf("result=%+v cfg=%+v", result, fake.upserted)
	}

	// The global action path must not demand a project_id for MCP actions.
	raw := `<nexus-action>{"action":"mcp_remove","name":"gitlab"}</nexus-action>`
	results := svc.runGlobalActions(ctx, raw)
	if len(results) != 1 || !results[0].OK || fake.removed != "gitlab" {
		t.Fatalf("results=%+v removed=%q", results, fake.removed)
	}
}

func TestSkillActionsAvoidDuplicatesAndUpdate(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	project := planner.Project{ID: "p1", Name: "Demo", Path: root}
	existing := filepath.Join(root, ".opencode", "skills", "duplicada")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `---
name: duplicada
description: vieja
---

vieja
`
	if err := os.WriteFile(filepath.Join(existing, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/skill") {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
				"name": "Duplicada", "description": "existente", "path": "/global/duplicada/SKILL.md",
			}}})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	svc := New(store, opencode.NewClient(srv.URL, ""), &fakeRunner{}, nil)
	res := svc.execute(ctx, project, action{Action: "create_skill", Name: "Duplicada", Description: "nueva", Instructions: "no"})
	if res.OK {
		t.Fatalf("create_skill duplicada = %+v", res)
	}
	res = svc.execute(ctx, project, action{Action: "update_skill", Name: "Duplicada", Description: "nueva", Instructions: "actualizada"})
	if !res.OK {
		t.Fatalf("update_skill = %+v", res)
	}
	data, err := os.ReadFile(filepath.Join(existing, "SKILL.md"))
	if err != nil || !strings.Contains(string(data), "actualizada") {
		t.Fatalf("skill no actualizada: %v %s", err, data)
	}
}

func TestCreateObjectiveCreatesTaskAndLinkedPlan(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	svc := New(store, nil, &fakeRunner{}, nil)
	res := svc.execute(ctx, project, action{
		Action: "create_objective", Title: "Conector de progreso", Description: "la línea tacha el icono",
		PlanName: "Plan conector", PlanDescription: "cómo arreglar el conector", Priority: intPtr(2),
		Steps: []planner.Step{{Title: "Paso uno", Prompt: "arreglar"}},
	})
	if !res.OK || res.TaskID == "" || res.PlanID == "" {
		t.Fatalf("result = %+v", res)
	}
	task, err := store.GetTask(ctx, res.TaskID)
	if err != nil || task.PlanID == nil || *task.PlanID != res.PlanID {
		t.Fatalf("task = %+v err=%v", task, err)
	}
	plan, err := store.GetPlan(ctx, res.PlanID)
	if err != nil || plan.Name != "Plan conector" || plan.Description != "cómo arreglar el conector" {
		t.Fatalf("plan = %+v err=%v", plan, err)
	}
}

func TestCreatePlanLinksExistingTask(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	task, _ := store.CreateTask(ctx, planner.Task{ProjectID: project.ID, Title: "Objetivo", Status: planner.TaskTodo})
	svc := New(store, nil, &fakeRunner{}, nil)
	res := svc.execute(ctx, project, action{
		Action: "create_plan", Name: "Cómo", Description: "guía", TaskID: task.ID,
		Steps: []planner.Step{{Title: "Paso", Prompt: "hacer"}},
	})
	if !res.OK || res.PlanID == "" {
		t.Fatalf("result = %+v", res)
	}
	linked, _ := store.GetTask(ctx, task.ID)
	if linked.PlanID == nil || *linked.PlanID != res.PlanID {
		t.Fatalf("task no vinculada: %+v", linked)
	}
}

func intPtr(v int) *int { return &v }

func stringPtr(v string) *string { return &v }

func TestNexusEcosystemRulesCoverUIAndRelations(t *testing.T) {
	for _, want := range []string{
		"Proyecto → Tareas",
		"Proyecto → Planes",
		"Proyecto → Permisos",
		"Automatizaciones",
		"Disparadores",
		"Alertas",
		"Analizar carpeta",
		"Permitir siempre",
		"Tarea 0..1 plan",
		"cada paso abre una sesión opencode",
		"secretos (solo nombres)",
		"read, grep, glob y bash",
	} {
		if !strings.Contains(nexusEcosystemRules, want) {
			t.Fatalf("nexusEcosystemRules no contiene %q:\n%s", want, nexusEcosystemRules)
		}
	}
}

func TestCreateTaskWithFullFields(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	svc := New(store, nil, &fakeRunner{}, nil)
	res := svc.execute(ctx, project, action{
		Action: "create_task", Title: "Revisar deploy", Description: "criterios", Priority: intPtr(2),
		DueAt: stringPtr("2026-12-31"), RepeatSeconds: intPtr(3600), Mode: planner.TaskModeDirect,
		DirectPrompt: "revisá el deploy", Directory: "apps/api", Model: "p/m", Effort: "high",
		Skills: []string{"s1"}, Secrets: []string{"NEXUS_TOKEN"},
	})
	if !res.OK || res.TaskID == "" {
		t.Fatalf("result = %+v", res)
	}
	task, err := store.GetTask(ctx, res.TaskID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if task.Priority != 2 || task.Mode != planner.TaskModeDirect || task.RepeatSeconds != 3600 ||
		task.DirectPrompt != "revisá el deploy" || task.Directory != "apps/api" || task.Model != "p/m" ||
		task.Effort != "high" || len(task.Skills) != 1 || len(task.Secrets) != 1 || task.DueAt == nil {
		t.Fatalf("task = %+v", task)
	}
}

func TestUpdateTaskWithFullFields(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, planner.Plan{ProjectID: project.ID, Name: "Carril", Enabled: true})
	task, _ := store.CreateTask(ctx, planner.Task{ProjectID: project.ID, Title: "Objetivo", Status: planner.TaskTodo})
	svc := New(store, nil, &fakeRunner{}, nil)
	res := svc.execute(ctx, project, action{
		Action: "update_task", TaskID: task.ID, Status: planner.TaskDone, Priority: intPtr(0),
		Description: "detalle", DirectPrompt: "hacer", Directory: "apps/api",
		PlanID: plan.ID, DueAt: stringPtr("2026-12-30"), RepeatSeconds: intPtr(86400),
		Mode: planner.TaskModePlan, Model: "p/m", Effort: "low", Skills: []string{"s"}, Secrets: []string{"NEXUS_X"},
	})
	if !res.OK {
		t.Fatalf("result = %+v", res)
	}
	updated, _ := store.GetTask(ctx, task.ID)
	if updated.Status != planner.TaskDone || updated.Priority != 0 || updated.PlanID == nil || *updated.PlanID != plan.ID ||
		updated.RepeatSeconds != 86400 || updated.Model != "p/m" || updated.Effort != "low" ||
		len(updated.Skills) != 1 || len(updated.Secrets) != 1 || updated.DueAt == nil ||
		updated.Description != "detalle" || updated.DirectPrompt != "hacer" || updated.Directory != "apps/api" {
		t.Fatalf("task = %+v", updated)
	}
	res = svc.execute(ctx, project, action{
		Action: "update_task", TaskID: task.ID, UnlinkPlan: true, DueAt: stringPtr(""),
		Clear: []string{"description", "direct_prompt", "directory", "model", "effort"},
	})
	if !res.OK {
		t.Fatalf("unlink result = %+v", res)
	}
	updated, _ = store.GetTask(ctx, task.ID)
	if updated.PlanID != nil || updated.DueAt != nil || updated.Description != "" || updated.DirectPrompt != "" ||
		updated.Directory != "" || updated.Model != "" || updated.Effort != "" {
		t.Fatalf("no se limpiaron plan/due/campos: %+v", updated)
	}
}

func TestCreateProjectAction(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	svc := New(store, nil, &fakeRunner{}, nil)
	path := filepath.Join(t.TempDir(), "proyecto")
	res := svc.execute(ctx, planner.Project{}, action{
		Action: "create_project", Name: "Nuevo", Path: path, Description: "brief",
	})
	if !res.OK || res.ProjectID == "" {
		t.Fatalf("result = %+v", res)
	}
	project, err := store.GetProject(ctx, res.ProjectID)
	if err != nil || project.Name != "Nuevo" || project.Description != "brief" {
		t.Fatalf("project = %+v err=%v", project, err)
	}
}

func TestTriggerActions(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, planner.Plan{ProjectID: project.ID, Name: "Carril", Enabled: true})
	svc := New(store, nil, &fakeRunner{}, nil)
	res := svc.execute(ctx, project, action{
		Action: "create_trigger", Name: "Cada día", Kind: "interval", PlanID: plan.ID,
		IntervalSeconds: 86400, Enabled: boolPtr(true),
	})
	if !res.OK {
		t.Fatalf("create trigger = %+v", res)
	}
	triggers, _ := store.ListTriggers(ctx, project.ID)
	if len(triggers) != 1 || !triggers[0].Enabled {
		t.Fatalf("triggers = %+v", triggers)
	}
	res = svc.execute(ctx, project, action{
		Action: "set_trigger_enabled", TriggerID: triggers[0].ID, Enabled: boolPtr(false),
	})
	if !res.OK {
		t.Fatalf("disable = %+v", res)
	}
	triggers, _ = store.ListTriggers(ctx, project.ID)
	if triggers[0].Enabled {
		t.Fatal("el disparador no se pausó")
	}
	res = svc.execute(ctx, project, action{Action: "delete_trigger", TriggerID: triggers[0].ID})
	if !res.OK || !res.Handoff || res.Link == "" {
		t.Fatalf("delete trigger handoff = %+v", res)
	}
	triggers, _ = store.ListTriggers(ctx, project.ID)
	if len(triggers) != 1 {
		t.Fatalf("el handoff no debe borrar el disparador: %+v", triggers)
	}
}

func TestDeletionActionsOnlyReturnHandoffLinks(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, planner.Plan{ProjectID: project.ID, Name: "Carril", Enabled: true, Steps: []planner.Step{{Title: "Paso", Prompt: "hacer"}}})
	task, _ := store.CreateTask(ctx, planner.Task{ProjectID: project.ID, Title: "Objetivo", Status: planner.TaskTodo, PlanID: &plan.ID})
	run, _ := store.CreateRun(ctx, plan.ID, task.ID, "assistant")
	trigger, _ := store.CreateTrigger(ctx, planner.Trigger{ProjectID: project.ID, Name: "Cada día", Kind: "interval", PlanID: &plan.ID, IntervalSeconds: 86400, Enabled: true})
	svc := New(store, nil, &fakeRunner{}, nil)
	cases := []struct {
		action string
		a      action
	}{
		{"delete_task", action{Action: "delete_task", TaskID: task.ID}},
		{"delete_plan", action{Action: "delete_plan", PlanID: plan.ID}},
		{"delete_run", action{Action: "delete_run", RunID: run.ID}},
		{"delete_trigger", action{Action: "delete_trigger", TriggerID: trigger.ID}},
		{"delete_project", action{Action: "delete_project"}},
	}
	for _, tc := range cases {
		res := svc.execute(ctx, project, tc.a)
		if !res.OK || !res.Handoff || res.Link == "" {
			t.Fatalf("%s = %+v", tc.action, res)
		}
	}
	if _, err := store.GetProject(ctx, project.ID); err != nil {
		t.Fatalf("el proyecto se borró: %v", err)
	}
	if _, err := store.GetTask(ctx, task.ID); err != nil {
		t.Fatalf("la tarea se borró: %v", err)
	}
	if _, err := store.GetPlan(ctx, plan.ID); err != nil {
		t.Fatalf("el plan se borró: %v", err)
	}
	if _, err := store.GetRun(ctx, run.ID); err != nil {
		t.Fatalf("el run se borró: %v", err)
	}
	if _, err := store.GetTrigger(ctx, trigger.ID); err != nil {
		t.Fatalf("el disparador se borró: %v", err)
	}
}

func boolPtr(v bool) *bool { return &v }

func TestUpdateProjectTelegramAction(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	svc := New(store, nil, &fakeRunner{}, nil)
	res := svc.execute(ctx, project, action{
		Action: "update_project_telegram",
		Telegram: &telegramAction{
			Enabled: boolPtr(true), ChatID: stringPtr("-100123"), UseGlobalChat: boolPtr(false),
			NotifySuccess: boolPtr(true), NotifyFailure: boolPtr(true), NotifyApproval: boolPtr(true),
			NotifyProgress: boolPtr(false),
		},
	})
	if !res.OK {
		t.Fatalf("result = %+v", res)
	}
	settings, _ := store.ProjectTelegram(ctx, project.ID)
	if !settings.Enabled || settings.ChatID != "-100123" || settings.UseGlobalChat || !settings.NotifyApproval || settings.NotifyProgress {
		t.Fatalf("settings = %+v", settings)
	}
}

func TestGlobalPermissionsAndReply(t *testing.T) {
	ctx := context.Background()
	replied := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/permission/request" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.PermissionRequest{
				{ID: "req1", SessionID: "ses1", Action: "bash", Resources: []string{"echo hola"}},
				{ID: "req2", SessionID: "otra", Action: "edit"},
			}})
		case strings.HasSuffix(r.URL.Path, "/permission/req1/reply") && r.Method == http.MethodPost:
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			replied = body["decision"]
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	if err := store.SetGlobalAssistantSession(ctx, "ses1"); err != nil {
		t.Fatalf("session: %v", err)
	}
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	items, err := svc.GlobalPermissions(ctx)
	if err != nil {
		t.Fatalf("permissions: %v", err)
	}
	if len(items) != 1 || items[0].ID != "req1" {
		t.Fatalf("items = %+v", items)
	}
	if err := svc.ReplyGlobalPermission(ctx, "req1", "always", ""); err != nil {
		t.Fatalf("reply: %v", err)
	}
	if replied != "always" {
		t.Fatalf("decision enviada = %q", replied)
	}
	policies, _ := store.ToolPolicies(ctx, "")
	if policies["bash"] != "allow" {
		t.Fatalf("política global = %+v", policies)
	}
}
