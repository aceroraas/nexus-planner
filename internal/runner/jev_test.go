package runner

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"nexus/internal/jev"
	"nexus/internal/planner"
)

type fakeJudge struct {
	mu       sync.Mutex
	inputs   []jev.StepInput
	decision jev.Decision
	err      error
	calls    int
}

func (f *fakeJudge) JudgeStep(_ context.Context, input jev.StepInput) (jev.Decision, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.inputs = append(f.inputs, input)
	if f.err != nil {
		return jev.Decision{}, f.err
	}
	return f.decision, nil
}

func (f *fakeJudge) Threshold() float64 { return 0.90 }

func (f *fakeJudge) snapshotCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeJudge) lastInput() jev.StepInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.inputs) == 0 {
		return jev.StepInput{}
	}
	return f.inputs[len(f.inputs)-1]
}

func newJevRunFixture(t *testing.T, projectMode, planMode, stepMode string) (context.Context, *planner.Store, planner.Run) {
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
	dir := t.TempDir()
	project, err := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: dir, JevMode: projectMode})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.CreatePlan(ctx, planner.Plan{
		ProjectID: project.ID, Name: "Plan", Enabled: true, JevMode: planMode,
		Steps: []planner.Step{{Stage: "Uno", Title: "Primero", Prompt: "hacé uno", JevMode: stepMode}},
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

func waitRunStatus(t *testing.T, ctx context.Context, store *planner.Store, runID, want string) planner.Run {
	t.Helper()
	// Generous deadline: under -race with several packages in parallel the
	// redaction-heavy Jev path takes several seconds per run; the assertions
	// on the final status are unchanged.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		got, err := store.GetRun(ctx, runID)
		if err != nil {
			t.Fatalf("get run: %v", err)
		}
		if got.Status == want {
			return got
		}
		if got.Status == planner.RunFailed && want != planner.RunFailed {
			t.Fatalf("run failed: %s", got.Error)
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("run no llegó a %s", want)
	return planner.Run{}
}

func startedFakeOC() *fakeOC {
	return &fakeOC{sessions: map[string]string{}, last: map[string]string{}}
}

func TestRunnerShadowJudgesWithoutChangingRunResult(t *testing.T) {
	ctx, store, run := newJevRunFixture(t, planner.JevModeShadow, "", "")
	judge := &fakeJudge{decision: jev.Decision{
		Question:      jev.StepQuestion,
		Options:       jev.StepCriteria(),
		Choice:        jev.StepActionContinue,
		Probability:   0.93,
		Probabilities: map[string]float64{"continue": 0.93, "retry": 0.07},
		Threshold:     0.90,
		ThresholdMet:  true,
		Model:         jev.ModelOpenRouterJev,
		ModelUsed:     "typesafe/jev-1.14-20261014",
		Usage:         jev.Usage{InputTokens: 420, Cost: 0.00002},
		LatencyMS:     17,
	}}
	r := New(store, startedFakeOC(), "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	if judge.snapshotCalls() != 1 {
		t.Fatalf("calls = %d, quiero 1", judge.snapshotCalls())
	}
	if got.Steps[0].Status != planner.StepCompleted || got.Steps[0].Output == "" {
		t.Fatalf("paso alterado: %+v", got.Steps[0])
	}
	d := got.Steps[0].JevDecision
	if d == nil {
		t.Fatal("falta decisión de Jev")
	}
	if d.Mode != planner.JevModeShadow || d.Applied || d.Fallback || d.Choice != jev.StepActionContinue ||
		d.Probability != 0.93 || !d.ThresholdMet || d.WouldAction != jev.StepActionContinue {
		t.Fatalf("decisión = %+v", d)
	}
	if d.ModelUsed != "typesafe/jev-1.14-20261014" || d.CostUSD != 0.00002 || d.InputTokens != 420 || d.LatencyMS != 17 {
		t.Fatalf("auditoría = %+v", d)
	}
	input := judge.lastInput()
	if input.Title != "Primero" || input.Objective != "hacé uno" || input.Output == "" || input.OutputTokens == 0 {
		t.Fatalf("estado enviado = %+v", input)
	}
}

func TestRunnerShadowFallbackStillCompletesRun(t *testing.T) {
	ctx, store, run := newJevRunFixture(t, planner.JevModeShadow, "", "")
	judge := &fakeJudge{err: &jev.ProviderError{Kind: jev.StatusUnreachable, Detail: "timeout de 2s"}}
	r := New(store, startedFakeOC(), "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	d := got.Steps[0].JevDecision
	if d == nil || !d.Fallback || d.FallbackReason != "No se pudo conectar con Jev" || d.Applied {
		t.Fatalf("fallback = %+v", d)
	}
	if d.Mode != planner.JevModeShadow || d.Threshold != 0.90 || d.Question != jev.StepQuestion || len(d.Options) != 4 {
		t.Fatalf("auditoría fallback = %+v", d)
	}
}

func TestRunnerShadowWithoutKeyLeavesNoTrace(t *testing.T) {
	ctx, store, run := newJevRunFixture(t, planner.JevModeShadow, "", "")
	judge := &fakeJudge{err: jev.ErrNotConfigured}
	r := New(store, startedFakeOC(), "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	if got.Steps[0].JevDecision != nil {
		t.Fatalf("sin key no debe haber decisión: %+v", got.Steps[0].JevDecision)
	}
}

func TestRunnerJevOffNeverCallsJudge(t *testing.T) {
	ctx, store, run := newJevRunFixture(t, planner.JevModeOff, planner.JevModeShadow, planner.JevModeOff)
	judge := &fakeJudge{}
	r := New(store, startedFakeOC(), "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	if judge.snapshotCalls() != 0 {
		t.Fatalf("modo off llamó a Jev %d veces", judge.snapshotCalls())
	}
	if got.Steps[0].JevDecision != nil {
		t.Fatalf("modo off no debe auditar: %+v", got.Steps[0].JevDecision)
	}
}

func TestRunnerFailedStepAlsoJudgedInShadow(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: dir, JevMode: planner.JevModeShadow})
	plan, _ := store.CreatePlan(ctx, planner.Plan{ProjectID: project.ID, Name: "Plan", Enabled: true,
		Steps: []planner.Step{{Title: "Uno", Prompt: "uno", Directory: "no-existe"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	judge := &fakeJudge{decision: jev.Decision{
		Question: jev.StepQuestion, Options: jev.StepCriteria(),
		Choice: jev.StepActionRetry, Probability: 0.91, Probabilities: map[string]float64{"retry": 0.91},
		Threshold: 0.90, ThresholdMet: true, Model: jev.ModelOpenRouterJev,
	}}
	r := New(store, startedFakeOC(), "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
	if got.Steps[0].Status != planner.StepFailed || judge.snapshotCalls() != 1 {
		t.Fatalf("run fallido = %+v calls=%d", got, judge.snapshotCalls())
	}
	d := got.Steps[0].JevDecision
	if d == nil || d.Choice != jev.StepActionRetry || d.Applied {
		t.Fatalf("decisión de paso fallido = %+v", d)
	}
	if judge.lastInput().Error == "" {
		t.Fatalf("el paso fallido debe enviar el error: %+v", judge.lastInput())
	}
}
