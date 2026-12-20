package runner

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nexus/internal/jev"
	"nexus/internal/opencode"
	"nexus/internal/planner"
)

type scriptedJudge struct {
	mu        sync.Mutex
	decisions []jev.Decision
	errs      []error
	calls     int
	inputs    []jev.StepInput
}

func (j *scriptedJudge) JudgeStep(_ context.Context, input jev.StepInput) (jev.Decision, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	idx := j.calls
	j.calls++
	j.inputs = append(j.inputs, input)
	if idx < len(j.errs) && j.errs[idx] != nil {
		return jev.Decision{}, j.errs[idx]
	}
	if len(j.decisions) == 0 {
		return jev.Decision{}, jev.ErrNotConfigured
	}
	if idx >= len(j.decisions) {
		return j.decisions[len(j.decisions)-1], nil
	}
	return j.decisions[idx], nil
}

func (j *scriptedJudge) Threshold() float64 { return 0.90 }

func (j *scriptedJudge) callCount() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.calls
}

type scriptedOC struct {
	mu           sync.Mutex
	seq          int
	models       []string
	failMessage  bool
	failMessages int
	failCreate   bool
}

func (f *scriptedOC) CreateSession(_ context.Context, title, directory, model, effort string, _ map[string]string) (opencode.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failCreate {
		return opencode.Session{}, fmt.Errorf("opencode no disponible")
	}
	f.seq++
	f.models = append(f.models, model)
	return opencode.Session{ID: fmt.Sprintf("ses_%d", f.seq), Title: title, Tokens: opencode.Tokens{Input: 10, Output: 5}}, nil
}

func (f *scriptedOC) Prompt(context.Context, string, string, []string, []opencode.PromptFile) error {
	return nil
}
func (f *scriptedOC) Wait(context.Context, string) error { return nil }
func (f *scriptedOC) Session(_ context.Context, id string) (opencode.Session, error) {
	return opencode.Session{ID: id, Outcome: "succeeded", Tokens: opencode.Tokens{Input: 12, Output: 7, Reasoning: 3, Cache: opencode.TokensCache{Read: 5, Write: 2}}, Model: &opencode.ModelRef{ProviderID: "test", ID: "modelo"}}, nil
}
func (f *scriptedOC) Messages(_ context.Context, id string) ([]opencode.Message, error) {
	f.mu.Lock()
	fail := f.failMessage
	if f.failMessages > 0 {
		f.failMessages--
		fail = true
	}
	f.mu.Unlock()
	if fail {
		return []opencode.Message{{
			ID: "m1", Type: "assistant", Finish: "error",
			Error: &struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			}{Type: "error", Message: "falló opencode"},
		}}, nil
	}
	return []opencode.Message{{ID: "m1", Type: "assistant", Content: []opencode.Part{{Type: "text", Text: "hecho " + id}}}}, nil
}
func (f *scriptedOC) Interrupt(context.Context, string) error { return nil }

func (f *scriptedOC) modelCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.models...)
}

func e3Decision(choice string, probability float64) jev.Decision {
	failureClass := jev.FailureClassPermanent
	if probability >= 0.90 {
		failureClass = jev.FailureClassTransient
	}
	return jev.Decision{
		Question:            jev.StepQuestion,
		Options:             jev.StepCriteria(),
		Choice:              choice,
		Probability:         probability,
		Probabilities:       map[string]float64{choice: probability},
		Threshold:           0.90,
		ThresholdMet:        probability >= 0.90,
		Model:               jev.ModelOpenRouterJev,
		ModelUsed:           "typesafe/jev-1.14-20261014",
		Usage:               jev.Usage{InputTokens: 120, Cost: 0.00002},
		LatencyMS:           9,
		FailureClass:        failureClass,
		FailureProbability:  probability,
		FailureThresholdMet: probability >= 0.90,
	}
}

func e3Fixture(t *testing.T, projectMode, planModel string, steps []planner.Step) (context.Context, *planner.Store, planner.Run) {
	t.Helper()
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	project, err := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir(), JevMode: projectMode})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.CreatePlan(ctx, planner.Plan{
		ProjectID: project.ID, Name: "Plan", Enabled: true, Model: planModel, Steps: steps,
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateRun(ctx, plan.ID, "", "manual")
	if err != nil {
		t.Fatal(err)
	}
	return ctx, store, run
}

func TestRunnerOnContinueAppliesDecision(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "hacé uno"}})
	judge := &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.94)}}
	oc := &scriptedOC{}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	if judge.callCount() != 1 {
		t.Fatalf("calls = %d", judge.callCount())
	}
	if got.Steps[0].Status != planner.StepCompleted || len(got.Steps[0].JevDecisions) != 1 {
		t.Fatalf("step = %+v", got.Steps[0])
	}
	d := got.Steps[0].JevDecision
	if d == nil || !d.Applied || d.Mode != planner.JevModeOn || d.Choice != jev.StepActionContinue || d.SkippedReason != "" {
		t.Fatalf("decisión = %+v", d)
	}
}

func TestRunnerOnBelowThresholdKeepsCurrentBehavior(t *testing.T) {
	t.Run("paso completado sigue", func(t *testing.T) {
		ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
		judge := &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionRetry, 0.50)}}
		oc := &scriptedOC{}
		r := New(store, oc, "", time.Minute, nil)
		r.SetJev(judge)
		r.Start(ctx, run.ID)
		got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
		if len(oc.modelCalls()) != 1 {
			t.Fatalf("debajo del umbral no debe reintentar: %v", oc.modelCalls())
		}
		d := got.Steps[0].JevDecision
		if d == nil || d.Applied || d.ThresholdMet || !strings.Contains(d.SkippedReason, "debajo del umbral") {
			t.Fatalf("decisión = %+v", d)
		}
	})
	t.Run("paso fallido falla", func(t *testing.T) {
		ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
		judge := &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.20)}}
		oc := &scriptedOC{failMessage: true}
		r := New(store, oc, "", time.Minute, nil)
		r.SetJev(judge)
		r.Start(ctx, run.ID)
		got := waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
		if got.Steps[0].Status != planner.StepFailed {
			t.Fatalf("step = %+v", got.Steps[0])
		}
		d := got.Steps[0].JevDecision
		if d == nil || d.Applied || !strings.Contains(d.SkippedReason, "debajo del umbral") {
			t.Fatalf("decisión = %+v", d)
		}
	})
}

func TestRunnerOnRetryStopsAtPerStepCap(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionRetry, 0.96)}}
	oc := &scriptedOC{failMessage: true}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
	attempts := 1 + MaxJevRetriesPerStep
	if len(oc.modelCalls()) != attempts {
		t.Fatalf("intentos = %d, quiero %d", len(oc.modelCalls()), attempts)
	}
	if len(got.Steps[0].JevDecisions) != attempts {
		t.Fatalf("decisiones = %d, quiero %d", len(got.Steps[0].JevDecisions), attempts)
	}
	for i := 0; i < attempts-1; i++ {
		if !got.Steps[0].JevDecisions[i].Applied {
			t.Fatalf("decisión %d debía aplicar retry: %+v", i, got.Steps[0].JevDecisions[i])
		}
	}
	last := got.Steps[0].JevDecisions[attempts-1]
	if last.Applied || !strings.Contains(last.SkippedReason, "2 reintentos por paso") {
		t.Fatalf("última decisión = %+v", last)
	}
	if got.Steps[0].PriorInputTokens == 0 || len(got.Steps[0].PriorSessionIDs) != attempts-1 {
		t.Fatalf("intentos previos no acumulados: prior_tokens=%d sesiones=%v", got.Steps[0].PriorInputTokens, got.Steps[0].PriorSessionIDs)
	}
}

func TestRunnerOnRetryStopsAtPerRunCap(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{
		{Title: "Uno", Prompt: "uno"},
		{Title: "Dos", Prompt: "dos"},
		{Title: "Tres", Prompt: "tres"},
	})
	judge := &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionRetry, 0.96)}}
	oc := &scriptedOC{}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	wantAttempts := 3 + MaxJevRetriesPerRun // each step at least one + 5 total reruns
	if len(oc.modelCalls()) != wantAttempts {
		t.Fatalf("intentos = %d, quiero %d", len(oc.modelCalls()), wantAttempts)
	}
	foundCap := false
	for _, step := range got.Steps {
		for _, d := range step.JevDecisions {
			if !d.Applied && strings.Contains(d.SkippedReason, "5 reintentos por run") {
				foundCap = true
			}
		}
	}
	if !foundCap {
		t.Fatalf("no se registró el tope por run: %+v", got.Steps)
	}
}

func TestRunnerOnEscalateUsesStrongModel(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "cheap/model", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &scriptedJudge{decisions: []jev.Decision{
		e3Decision(jev.StepActionEscalate, 0.97),
		e3Decision(jev.StepActionContinue, 0.95),
	}}
	oc := &scriptedOC{}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.SetStrongModel("strong/model")
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	models := oc.modelCalls()
	if len(models) != 2 || models[0] != "cheap/model" || models[1] != "strong/model" {
		t.Fatalf("modelos usados = %v", models)
	}
	if len(got.Steps[0].JevDecisions) != 2 {
		t.Fatalf("decisiones = %+v", got.Steps[0].JevDecisions)
	}
	if !got.Steps[0].JevDecisions[0].Applied || got.Steps[0].JevDecisions[0].Choice != jev.StepActionEscalate {
		t.Fatalf("escalamiento = %+v", got.Steps[0].JevDecisions[0])
	}
	if !got.Steps[0].JevDecisions[1].Applied || got.Steps[0].JevDecisions[1].Choice != jev.StepActionContinue {
		t.Fatalf("continuación = %+v", got.Steps[0].JevDecisions[1])
	}
}

func TestRunnerOnEscalateWithoutStrongModelSkipsWithReason(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "cheap/model", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionEscalate, 0.97)}}
	oc := &scriptedOC{}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	if len(oc.modelCalls()) != 1 {
		t.Fatalf("no debe reintentar sin modelo fuerte: %v", oc.modelCalls())
	}
	d := got.Steps[0].JevDecision
	if d == nil || d.Applied || !strings.Contains(d.SkippedReason, "NEXUS_JEV_STRONG_MODEL") {
		t.Fatalf("decisión = %+v", d)
	}
}

func TestRunnerPreStepApprovalRejectionIsNotOverriddenByJev(t *testing.T) {
	for _, mode := range []string{planner.JevModeOn, planner.JevModeShadow} {
		t.Run("modo "+mode, func(t *testing.T) {
			ctx, store, run := e3Fixture(t, mode, "", []planner.Step{{
				Title: "Uno", Prompt: "uno", Approval: true,
			}})
			judge := &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.99)}}
			oc := &scriptedOC{}
			r := New(store, oc, "", time.Minute, nil)
			r.SetJev(judge)
			notified := make(chan struct{}, 1)
			r.SetNotifier(func(context.Context, string, string, string, string) { notified <- struct{}{} })
			r.Start(ctx, run.ID)
			select {
			case <-notified:
			case <-time.After(3 * time.Second):
				t.Fatal("no se notificó el gate de aprobación")
			}
			if !r.Approve(run.ID, run.Steps[0].ID, false) {
				t.Fatal("no había aprobación pendiente")
			}
			got := waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
			if got.Steps[0].Status != planner.StepFailed || !strings.Contains(got.Steps[0].Error, "paso rechazado") {
				t.Fatalf("paso rechazado = %+v", got.Steps[0])
			}
			if judge.callCount() != 0 {
				t.Fatalf("un rechazo humano no debe juzgarse con Jev (calls=%d)", judge.callCount())
			}
			if len(got.Steps[0].JevDecisions) != 0 || got.Steps[0].JevDecision != nil {
				t.Fatalf("un rechazo humano no debe registrar decisión de Jev: %+v", got.Steps[0])
			}
			if len(oc.modelCalls()) != 0 {
				t.Fatalf("un paso rechazado no debe ejecutar opencode: %v", oc.modelCalls())
			}
		})
	}
}

func TestRunnerOnEscalateDoesNotDowngradeStrongerStepModel(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "weak/plan-model", []planner.Step{{
		Title: "Uno", Prompt: "uno", Model: "strong/step-model",
	}})
	judge := &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionEscalate, 0.97)}}
	oc := &scriptedOC{}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	models := oc.modelCalls()
	if len(models) != 1 || models[0] != "strong/step-model" {
		t.Fatalf("no debe caer al modelo débil del plan: %v", models)
	}
	d := got.Steps[0].JevDecision
	if d == nil || d.Applied || !strings.Contains(d.SkippedReason, "NEXUS_JEV_STRONG_MODEL") {
		t.Fatalf("decisión = %+v", d)
	}
}

func TestRunnerOnHumanGatesWaitsForApprovalAndNotifies(t *testing.T) {
	for _, approved := range []bool{true, false} {
		t.Run(fmt.Sprintf("aprobado=%v", approved), func(t *testing.T) {
			ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
			judge := &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionHuman, 0.95)}}
			oc := &scriptedOC{}
			r := New(store, oc, "", time.Minute, nil)
			r.SetJev(judge)
			notified := make(chan struct{}, 1)
			r.SetNotifier(func(context.Context, string, string, string, string) { notified <- struct{}{} })
			r.Start(ctx, run.ID)
			select {
			case <-notified:
			case <-time.After(3 * time.Second):
				t.Fatal("no se notificó el pedido humano")
			}
			// Mientras espera, run y paso quedan en waiting_approval.
			waiting, err := store.GetRun(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if waiting.Status != planner.RunWaiting || waiting.Steps[0].Status != planner.StepWaiting {
				t.Fatalf("esperando aprobación = %+v", waiting)
			}
			if !r.Approve(run.ID, run.Steps[0].ID, approved) {
				t.Fatal("no había aprobación pendiente")
			}
			want := planner.RunCompleted
			if !approved {
				want = planner.RunFailed
			}
			got := waitRunStatus(t, ctx, store, run.ID, want)
			d := got.Steps[0].JevDecision
			if d == nil || !d.Applied || d.Choice != jev.StepActionHuman {
				t.Fatalf("decisión = %+v", d)
			}
		})
	}
}

func TestRunnerOnFallbackKeepsCurrentBehavior(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &scriptedJudge{errs: []error{&jev.ProviderError{Kind: jev.StatusUnreachable, Detail: "timeout de 2s"}}}
	oc := &scriptedOC{}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	d := got.Steps[0].JevDecision
	if d == nil || !d.Fallback || d.Applied || d.FallbackReason != "No se pudo conectar con Jev" {
		t.Fatalf("fallback = %+v", d)
	}
}

func TestRunnerOnNoKeyLeavesNoTrace(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &scriptedJudge{errs: []error{jev.ErrNotConfigured}}
	oc := &scriptedOC{}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	if len(got.Steps[0].JevDecisions) != 0 || got.Steps[0].JevDecision != nil {
		t.Fatalf("sin key no debe haber rastro: %+v", got.Steps[0])
	}
}
