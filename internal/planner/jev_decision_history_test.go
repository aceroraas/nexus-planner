package planner

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRunStepJevDecisionHistoryPersists(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	step := run.Steps[0]
	step.Status = StepCompleted
	step.JevDecisions = []JevDecision{
		{Mode: JevModeOn, Question: "¿Cumplió?", Choice: "retry", Probability: 0.95, Threshold: 0.90, ThresholdMet: true, Applied: true},
		{Mode: JevModeOn, Question: "¿Cumplió?", Choice: "continue", Probability: 0.96, Threshold: 0.90, ThresholdMet: true, Applied: true},
	}
	step.PriorInputTokens = 12
	step.PriorOutputTokens = 7
	step.PriorCostUSD = 0.001
	step.PriorSessionIDs = []string{"ses_old"}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	s := got.Steps[0]
	if len(s.JevDecisions) != 2 || s.JevDecisions[0].Choice != "retry" || s.JevDecisions[1].Choice != "continue" {
		t.Fatalf("historial = %+v", s.JevDecisions)
	}
	if s.JevDecision == nil || s.JevDecision.Choice != "continue" || !s.JevDecision.Applied {
		t.Fatalf("última decisión = %+v", s.JevDecision)
	}
	if s.PriorInputTokens != 12 || s.PriorOutputTokens != 7 || s.PriorCostUSD != 0.001 || len(s.PriorSessionIDs) != 1 || s.PriorSessionIDs[0] != "ses_old" {
		t.Fatalf("prior = %+v", s)
	}
}
