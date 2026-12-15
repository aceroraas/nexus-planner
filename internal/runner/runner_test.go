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
	return []opencode.Form{{ID: "frm_1", SessionID: sessionID, Title: "Questions"}}, nil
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

func TestWaitStepCancelsPendingQuestionForm(t *testing.T) {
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
	r := New(store, fake, "", time.Minute, nil)
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := r.waitStep(waitCtx, "ses-form", t.TempDir(), "p1", "r1", &planner.RunStep{ID: "step1"}); err != nil {
		t.Fatalf("waitStep con formulario pendiente: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !fake.cancelled || !strings.Contains(fake.message, "formularios") {
		t.Fatalf("formulario no cancelado: cancelled=%v message=%q", fake.cancelled, fake.message)
	}
	if !strings.Contains(composePrompt(planner.Plan{Name: "P"}, planner.Project{Name: "D", Path: "/tmp"}, planner.RunStep{Title: "S"}, 0, 1, "", nil, nil), "question") {
		t.Fatal("el prompt del paso debe advertir contra herramientas de preguntas interactivas")
	}
}
