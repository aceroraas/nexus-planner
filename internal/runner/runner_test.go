package runner

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

type fakeOC struct {
	mu       sync.Mutex
	seq      int
	sessions map[string]string
	last     map[string]string
}

func (f *fakeOC) CreateSession(_ context.Context, title, directory, model, effort string, _ map[string]string) (opencode.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	id := fmt.Sprintf("ses_%d", f.seq)
	f.sessions[id] = directory
	f.last[title] = id
	return opencode.Session{ID: id, Title: title, Tokens: opencode.Tokens{Input: 10, Output: 5}}, nil
}
func (f *fakeOC) Prompt(_ context.Context, sessionID, text string, skills []string, files []opencode.PromptFile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.last["prompt:"+sessionID] = text
	return nil
}
func (f *fakeOC) Wait(context.Context, string) error { return nil }
func (f *fakeOC) Session(_ context.Context, id string) (opencode.Session, error) {
	return opencode.Session{ID: id, Outcome: "succeeded", Tokens: opencode.Tokens{Input: 10, Output: 5}, Model: &opencode.ModelRef{ProviderID: "opencode", ID: "test"}}, nil
}
func (f *fakeOC) Messages(_ context.Context, id string) ([]opencode.Message, error) {
	return []opencode.Message{{Type: "assistant", Content: []opencode.Part{{Type: "text", Text: "hecho " + id}}}}, nil
}
func (f *fakeOC) Interrupt(context.Context, string) error { return nil }

func TestRunnerExecutesStepsSequentially(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	dir := t.TempDir()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: dir})
	plan, _ := store.CreatePlan(ctx, planner.Plan{
		ProjectID: project.ID, Name: "Plan", Enabled: true,
		Steps: []planner.Step{
			{Stage: "Uno", Title: "Primero", Prompt: "haz uno"},
			{Stage: "Dos", Title: "Segundo", Prompt: "haz dos"},
		},
	})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")

	fake := &fakeOC{sessions: map[string]string{}, last: map[string]string{}}
	r := New(store, fake, "", time.Minute, nil)
	r.Start(ctx, run.ID)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, err := store.GetRun(ctx, run.ID)
		if err != nil {
			t.Fatalf("get run: %v", err)
		}
		if got.Status == planner.RunCompleted {
			if len(got.Steps) != 2 || got.Steps[0].Status != planner.StepCompleted || got.Steps[1].Status != planner.StepCompleted {
				t.Fatalf("steps = %+v", got.Steps)
			}
			if got.Steps[1].Output != "hecho "+got.Steps[1].SessionID {
				t.Fatalf("output = %q", got.Steps[1].Output)
			}
			prompt := fake.last["prompt:"+got.Steps[1].SessionID]
			if !strings.Contains(prompt, "hecho "+got.Steps[0].SessionID) {
				t.Fatalf("second prompt did not carry the previous output: %q", prompt)
			}
			return
		}
		if got.Status == planner.RunFailed {
			t.Fatalf("run failed: %s", got.Error)
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("run did not finish")
}

func TestValidateSecretName(t *testing.T) {
	valid := []string{
		"NEXUS_DEPLOY_TOKEN",
		"NEXUS_GLOBAL_DEPLOY_TOKEN",
		"NEXUS_123",
		"NEXUS_A_B",
	}
	for _, name := range valid {
		if err := validateSecretName(name); err != nil {
			t.Fatalf("%q: %v", name, err)
		}
	}
	invalid := []string{
		"",
		"DEPLOY_TOKEN",
		"nexus_lower",
		"NEXUS_",
		"NEXUS_GLOBAL_",
		"NEXUS_../X",
		"NEXUS_A B",
		"NEXUS_A/B",
		"NEXUS_A$B",
		"NEXUS_" + strings.Repeat("A", 130),
	}
	for _, name := range invalid {
		if err := validateSecretName(name); err == nil {
			t.Fatalf("%q: expected an error", name)
		}
	}
}

func TestComposePromptIncludesTaskDetail(t *testing.T) {
	plan := planner.Plan{Name: "Fix bugs UI", Description: "revisar cada pantalla y corregir"}
	project := planner.Project{Name: "nexus", Path: "/tmp/nexus", Description: "ERP con variantes por cliente"}
	step := planner.RunStep{Title: "Paso", Prompt: "arreglar la UI"}
	task := &planner.Task{
		Title:       "Conector de progreso",
		Description: "la línea entre pasos tacha el icono de completado",
	}
	got := composePrompt(plan, project, step, 0, 1, "", nil, task)
	for _, want := range []string{
		"Contexto del proyecto",
		"ERP con variantes por cliente",
		"Plan (carril para cumplir el objetivo): Fix bugs UI",
		"Estrategia y criterios de aceptación del plan",
		"revisar cada pantalla y corregir",
		"Objetivo de la tarea: Conector de progreso",
		"Detalle y criterios de aceptación del objetivo",
		"la línea entre pasos tacha el icono",
		"tienen el mismo peso",
		"resolvela de forma explícita",
		"Alcance: ejecutá solo este paso",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("el prompt no contiene %q:\n%s", want, got)
		}
	}
}

// Regression: without opencode, Manager.Client() is a typed nil handed to
// the runner. Executing a run must mark it failed with a clear
// "opencode no disponible" error instead of panicking and killing the daemon.
func TestRunnerWithoutOpenCodeFailsRunControlled(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, planner.Plan{
		ProjectID: project.ID, Name: "Plan", Enabled: true,
		Steps: []planner.Step{{Stage: "Uno", Title: "Primero", Prompt: "haz uno"}},
	})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")

	var client *opencode.Client // exactly what Manager.Client() returns without opencode
	r := New(store, client, "", time.Minute, nil)
	r.Start(ctx, run.ID)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, err := store.GetRun(ctx, run.ID)
		if err != nil {
			t.Fatalf("get run: %v", err)
		}
		if got.Status == planner.RunFailed {
			if !strings.Contains(got.Error, "opencode no disponible") {
				t.Fatalf("run error = %q, want it to mention opencode no disponible", got.Error)
			}
			if len(got.Steps) != 1 || got.Steps[0].Status != planner.StepFailed ||
				!strings.Contains(got.Steps[0].Error, "opencode no disponible") {
				t.Fatalf("steps = %+v, want one failed step mentioning opencode no disponible", got.Steps)
			}
			return
		}
		if got.Status == planner.RunCompleted {
			t.Fatal("run completed without opencode")
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("run did not finish as failed")
}

type formFakeOC struct {
	*fakeOC
	mu        sync.Mutex
	cancelled bool
	message   string
	done      chan struct{}
	form      opencode.Form
}

func (f *formFakeOC) Wait(ctx context.Context, id string) error {
	select {
	case <-f.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (f *formFakeOC) Permissions(context.Context, string) ([]opencode.PermissionRequest, error) {
	return nil, nil
}
func (f *formFakeOC) Forms(_ context.Context, sessionID string) ([]opencode.Form, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cancelled {
		return nil, nil
	}
	form := f.form
	if form.ID == "" {
		form = opencode.Form{ID: "frm_1", SessionID: sessionID, Title: "Questions"}
	}
	return []opencode.Form{form}, nil
}
func (f *formFakeOC) CancelForm(_ context.Context, _ string, _ string, message string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.cancelled {
		f.cancelled = true
		f.message = message
		close(f.done)
	}
	return nil
}

func TestWaitStepCancelsPendingQuestionFormAndFailsStep(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	fake := &formFakeOC{
		fakeOC: &fakeOC{sessions: map[string]string{}, last: map[string]string{}},
		done:   make(chan struct{}),
	}
	fake.form = opencode.Form{
		ID: "frm_1", SessionID: "ses-form", Title: "Questions",
		Fields: []opencode.FormField{{Key: "q0", Description: "¿Qué rama querés usar?", Options: []opencode.FormOption{{Label: "main"}, {Label: "feature"}}}},
	}
	r := New(store, fake, "", time.Minute, nil)
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err = r.waitStep(waitCtx, "ses-form", t.TempDir(), "p1", "r1", &planner.RunStep{ID: "step1"})
	if err == nil {
		t.Fatal("waitStep con formulario pendiente debe fallar, no completar en silencio")
	}
	if !strings.Contains(err.Error(), "pregunta interactiva") || !strings.Contains(err.Error(), "¿Qué rama querés usar?") || !strings.Contains(err.Error(), "feature") {
		t.Fatalf("error sin pregunta preservada: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !fake.cancelled || !strings.Contains(fake.message, "falla para revisión humana") {
		t.Fatalf("formulario no cancelado: cancelled=%v message=%q", fake.cancelled, fake.message)
	}
	prompt := composePrompt(planner.Plan{Name: "P"}, planner.Project{Name: "D", Path: "/tmp"}, planner.RunStep{Title: "S"}, 0, 1, "", nil, nil)
	if !strings.Contains(prompt, "question") || !strings.Contains(prompt, "falla para revisión humana") {
		t.Fatal("el prompt del paso debe advertir contra herramientas de preguntas interactivas y el fallo para revisión humana")
	}
	if strings.Contains(strings.ToLower(prompt), "conservadora") {
		t.Fatal("el prompt no debe pedir continuar con una opción conservadora ante un formulario")
	}
}

type questionAfterPromptOC struct {
	*scriptedOC
	mu       sync.Mutex
	prompted bool
	canceled bool
	form     opencode.Form
	message  string
}

func (f *questionAfterPromptOC) Prompt(ctx context.Context, sessionID, text string, skills []string, files []opencode.PromptFile) error {
	f.mu.Lock()
	f.prompted = true
	f.mu.Unlock()
	return f.scriptedOC.Prompt(ctx, sessionID, text, skills, files)
}

func (f *questionAfterPromptOC) Forms(context.Context, string) ([]opencode.Form, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.prompted || f.canceled {
		return nil, nil
	}
	return []opencode.Form{f.form}, nil
}

func (f *questionAfterPromptOC) CancelForm(_ context.Context, _, _ string, message string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = true
	f.message = message
	return nil
}

func (f *questionAfterPromptOC) Wait(ctx context.Context, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestRunnerFormQuestionFailsStepInsteadOfSilentCompletion(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOff, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	oc := &questionAfterPromptOC{
		scriptedOC: &scriptedOC{},
		form: opencode.Form{
			ID: "frm_run", SessionID: "ses_1", Title: "Questions",
			Fields: []opencode.FormField{{Key: "q0", Description: "¿Sobrescribo el archivo?", Options: []opencode.FormOption{{Label: "sí"}, {Label: "no"}}}},
		},
	}
	oldInterval := permissionPollInterval
	permissionPollInterval = 10 * time.Millisecond
	defer func() { permissionPollInterval = oldInterval }()
	r := New(store, oc, "", time.Minute, nil)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
	if got.Steps[0].Status != planner.StepFailed {
		t.Fatalf("paso no falló: %+v", got.Steps[0])
	}
	if !strings.Contains(got.Steps[0].Error, "pregunta interactiva") || !strings.Contains(got.Steps[0].Error, "¿Sobrescribo el archivo?") || !strings.Contains(got.Steps[0].Error, "no") {
		t.Fatalf("error sin pregunta preservada: %q", got.Steps[0].Error)
	}
	if oc.message == "" || !strings.Contains(oc.message, "falla para revisión humana") {
		t.Fatalf("cancelación no indica fallo/gate: %q", oc.message)
	}
}

type persistentFormErrorOC struct {
	*scriptedOC
	mu          sync.Mutex
	calls       int
	promptCalls int
}

func (f *persistentFormErrorOC) Prompt(ctx context.Context, sessionID, text string, skills []string, files []opencode.PromptFile) error {
	f.mu.Lock()
	f.promptCalls++
	f.mu.Unlock()
	return f.scriptedOC.Prompt(ctx, sessionID, text, skills, files)
}

func (f *persistentFormErrorOC) Forms(context.Context, string) ([]opencode.Form, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	return nil, fmt.Errorf("opencode GET /form: HTTP 500: forms down")
}

func (f *persistentFormErrorOC) CancelForm(context.Context, string, string, string) error {
	return nil
}

func (f *persistentFormErrorOC) Wait(ctx context.Context, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestRunnerPersistentFormErrorBacksOffAndFails(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOff, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	oc := &persistentFormErrorOC{scriptedOC: &scriptedOC{}}
	oldInterval, oldBase, oldMax := permissionPollInterval, runnerFormBaseBackoff, runnerFormMaxFailures
	permissionPollInterval = 10 * time.Millisecond
	runnerFormBaseBackoff = 5 * time.Millisecond
	runnerFormMaxFailures = 3
	defer func() {
		permissionPollInterval, runnerFormBaseBackoff, runnerFormMaxFailures = oldInterval, oldBase, oldMax
	}()
	r := New(store, oc, "", time.Minute, nil)
	start := time.Now()
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("tardó demasiado en fallar: %v", elapsed)
	}
	if !strings.Contains(got.Steps[0].Error, "formularios") {
		t.Fatalf("error sin detalle de formularios: %q", got.Steps[0].Error)
	}
	oc.mu.Lock()
	calls, promptCalls := oc.calls, oc.promptCalls
	oc.mu.Unlock()
	if calls != 3 {
		t.Fatalf("llamadas a Forms esperadas 3 con backoff inicial: %d", calls)
	}
	if promptCalls != 0 {
		t.Fatalf("Forms caído no debe postear el prompt: %d", promptCalls)
	}
}

func TestWaitStepEmptyFormFailsWithMark(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	fake := &formFakeOC{
		fakeOC: &fakeOC{sessions: map[string]string{}, last: map[string]string{}},
		done:   make(chan struct{}),
		form:   opencode.Form{ID: "frm_empty", SessionID: "ses-form", Title: "", Fields: nil},
	}
	r := New(store, fake, "", time.Minute, nil)
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err = r.waitStep(waitCtx, "ses-form", t.TempDir(), "p1", "r1", &planner.RunStep{ID: "step1"})
	if err == nil {
		t.Fatal("un formulario sin texto debe fallar el paso, no completar sin marca")
	}
	if !strings.Contains(err.Error(), "formulario interactivo sin texto") {
		t.Fatalf("error sin marca de formulario vacío: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !fake.cancelled {
		t.Fatal("formulario vacío no cancelado")
	}
}

type foreignFormOC struct {
	*scriptedOC
	mu             sync.Mutex
	form           opencode.Form
	cancellations  int
	promptCalls    int
	preexistingAll bool
}

func (f *foreignFormOC) Prompt(ctx context.Context, sessionID, text string, skills []string, files []opencode.PromptFile) error {
	f.mu.Lock()
	f.promptCalls++
	f.mu.Unlock()
	return f.scriptedOC.Prompt(ctx, sessionID, text, skills, files)
}

func (f *foreignFormOC) Forms(context.Context, string) ([]opencode.Form, error) {
	return []opencode.Form{f.form}, nil
}

func (f *foreignFormOC) CancelForm(context.Context, string, string, string) error {
	f.mu.Lock()
	f.cancellations++
	f.mu.Unlock()
	return nil
}

func TestRunnerForeignOrPreexistingFormIsNotCanceledOrPasted(t *testing.T) {
	for _, tc := range []struct {
		name   string
		form   opencode.Form
		expect int
	}{
		{
			name: "preexisting-own-session",
			form: opencode.Form{
				ID: "frm_pre", SessionID: "ses_1", Title: "Questions",
				Fields: []opencode.FormField{{Key: "q0", Description: "¿Pregunta vieja?"}},
			},
		},
		{
			name: "child-session",
			form: opencode.Form{
				ID: "frm_child", SessionID: "ses_child", Title: "Questions",
				Fields: []opencode.FormField{{Key: "q0", Description: "¿Pregunta hija?"}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, store, run := e3Fixture(t, planner.JevModeOff, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
			oc := &foreignFormOC{scriptedOC: &scriptedOC{}, form: tc.form, preexistingAll: true}
			r := New(store, oc, "", time.Minute, nil)
			r.Start(ctx, run.ID)
			got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
			if got.Steps[0].Status != planner.StepCompleted {
				t.Fatalf("paso con formulario ajeno debía completar sin marca: %+v", got.Steps[0])
			}
			if len(got.Steps[0].JevDecisions) != 0 {
				t.Fatalf("formulario ajeno agregó decisión: %+v", got.Steps[0])
			}
			oc.mu.Lock()
			cancellations := oc.cancellations
			oc.mu.Unlock()
			if cancellations != 0 {
				t.Fatalf("canceló formulario ajeno/preexistente: %d", cancellations)
			}
		})
	}
}

type capturedFormTimeoutOC struct {
	*scriptedOC
	form opencode.Form
}

func (f *capturedFormTimeoutOC) Forms(context.Context, string) ([]opencode.Form, error) {
	return []opencode.Form{f.form}, nil
}

func (f *capturedFormTimeoutOC) CancelForm(context.Context, string, string, string) error {
	return fmt.Errorf("cancel endpoint caído")
}

func (f *capturedFormTimeoutOC) Wait(ctx context.Context, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestRunnerCapturedFormQuestionSurvivesTimeout(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	oc := &capturedFormTimeoutOC{
		scriptedOC: &scriptedOC{},
		form: opencode.Form{
			ID: "frm_timeout", SessionID: "ses_1", Title: "Questions",
			Fields: []opencode.FormField{{Key: "q0", Description: "¿Sigo con el deploy?"}},
		},
	}
	oldBase := runnerFormBaseBackoff
	runnerFormBaseBackoff = 20 * time.Millisecond
	defer func() { runnerFormBaseBackoff = oldBase }()
	r := New(store, oc, "", time.Minute, nil)
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	err = r.waitStep(waitCtx, "ses_1", t.TempDir(), "p1", "r1", &planner.RunStep{ID: "step1"})
	if err == nil || !strings.Contains(err.Error(), "¿Sigo con el deploy?") {
		t.Fatalf("timeout tras capturar pregunta la perdió: %v", err)
	}
}
