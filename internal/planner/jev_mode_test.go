package planner

import (
	"context"
	"path/filepath"
	"testing"
)

func TestJevModeInheritanceOnRunSnapshot(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, err := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeShadow})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.CreatePlan(ctx, Plan{
		ProjectID: project.ID, Name: "Plan", Enabled: true, JevMode: "",
		Steps: []Step{
			{Title: "Hereda proyecto", JevMode: ""},
			{Title: "Pisa sombra", JevMode: JevModeOff},
			{Title: "Pisa activo", JevMode: JevModeOn},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateRun(ctx, plan.ID, "", "manual")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{JevModeShadow, JevModeOff, JevModeOn}
	for i, step := range run.Steps {
		if step.JevMode != want[i] {
			t.Fatalf("step %d mode = %q, quiero %q", i, step.JevMode, want[i])
		}
	}
	// Plan override wins over project when step inherits.
	plan.JevMode = JevModeOn
	plan.Steps = []Step{
		{Title: "Hereda plan", JevMode: ""},
		{Title: "Hereda plan 2", JevMode: ""},
	}
	plan, err = store.SavePlan(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	run2, err := store.CreateRun(ctx, plan.ID, "", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if run2.Steps[0].JevMode != JevModeOn || run2.Steps[1].JevMode != JevModeOn {
		t.Fatalf("herencia plan = %+v", run2.Steps)
	}
	// Plan explicit off wins over project shadow.
	plan.JevMode = JevModeOff
	plan.Steps = []Step{{Title: "Hereda off"}}
	plan, err = store.SavePlan(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	run3, err := store.CreateRun(ctx, plan.ID, "", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if run3.Steps[0].JevMode != JevModeOff {
		t.Fatalf("plan off = %q", run3.Steps[0].JevMode)
	}
	// Proyecto off y plan vacío => off por defecto.
	projectOff, err := store.CreateProject(ctx, Project{Name: "Off", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if projectOff.JevMode != JevModeOff {
		t.Fatalf("default proyecto = %q", projectOff.JevMode)
	}
	planOff, err := store.CreatePlan(ctx, Plan{ProjectID: projectOff.ID, Name: "Off", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	if err != nil {
		t.Fatal(err)
	}
	runOff, err := store.CreateRun(ctx, planOff.ID, "", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if runOff.Steps[0].JevMode != JevModeOff {
		t.Fatalf("default run = %q", runOff.Steps[0].JevMode)
	}
	// Direct run hereda el modo del proyecto.
	direct, err := store.CreateDirectRun(ctx, project.ID, "", "Directa", "hacé algo", t.TempDir(), "", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if direct.Steps[0].JevMode != JevModeShadow {
		t.Fatalf("direct mode = %q", direct.Steps[0].JevMode)
	}
}

func TestRunStepJevDecisionPersistsAndRetryClears(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeShadow})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno", Prompt: "uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	step := run.Steps[0]
	step.Status = StepCompleted
	step.Output = "hecho"
	step.JevDecision = &JevDecision{
		Mode: JevModeShadow, Question: "¿Cumplió el objetivo del paso?",
		Options: map[string]string{"continue": "seguir"}, Choice: "continue",
		Probability: 0.92, Probabilities: map[string]float64{"continue": 0.92},
		Threshold: 0.90, ThresholdMet: true, WouldAction: "continue",
		Model: "typesafe/jev-1.14", ModelUsed: "typesafe/jev-1.14-20261014",
		InputTokens: 100, CostUSD: 0.00001,
	}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Steps[0].JevDecision == nil || got.Steps[0].JevDecision.Choice != "continue" ||
		got.Steps[0].JevDecision.Probability != 0.92 || !got.Steps[0].JevDecision.ThresholdMet ||
		got.Steps[0].JevDecision.ModelUsed != "typesafe/jev-1.14-20261014" {
		t.Fatalf("decisión persistida = %+v", got.Steps[0].JevDecision)
	}
	if got.Steps[0].JevMode != JevModeShadow {
		t.Fatalf("mode = %q", got.Steps[0].JevMode)
	}
	// Reintentar un paso limpia la decisión de ese intento.
	got.Steps[0].Status = StepFailed
	got.Steps[0].Error = "boom"
	if err := store.UpdateRunStep(ctx, got.Steps[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(ctx, run.ID, RunFailed, "boom"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.RetryRunFrom(ctx, run.ID, step.ID); err != nil {
		t.Fatal(err)
	}
	after, err := store.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Steps[0].JevDecision != nil {
		t.Fatalf("decisión tras reintento = %+v, quiero nil", after.Steps[0].JevDecision)
	}
}
