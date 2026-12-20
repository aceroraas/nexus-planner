package planner

import (
	"context"
	"path/filepath"
	"testing"
)

func TestJevOutcomesIDsCalibrationProjectionAndAssistantAudit(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno", Prompt: "uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	step := run.Steps[0]
	step.Status = StepCompleted
	step.JevDecisions = []JevDecision{{
		Mode: JevModeOn, Question: "¿Cumplió?", Choice: "continue", Probability: 0.95,
		Threshold: 0.90, ThresholdMet: true, Applied: true, CostUSD: 0.001,
		FailureClass: "transient", FailureProbability: 0.93, FailureThresholdMet: true,
	}}
	step.JevRouting = &JevRouting{Mode: JevModeOn, Choice: "economic", Probability: 0.94, Threshold: 0.90, ThresholdMet: true, Applied: true, CostUSD: 0.002}
	step.JevPermissions = []JevPermissionDecision{{
		Mode: JevModeOn, RequestID: "req1", Action: "bash", Resources: []string{"go test ./..."},
		Risk: "low", Probability: 0.97, Threshold: 0.90, ThresholdMet: true,
		Allowlisted: true, AutoApproved: true, CostUSD: 0.003,
	}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(ctx, run.ID, RunCompleted, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyRunOutcomes(ctx, run.ID, RunCompleted); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	d := got.Steps[0].JevDecision
	if d == nil || d.ID == "" || d.Outcome != JevOutcomeCorrect || d.OutcomeSource != JevOutcomeSourceRunResult || d.LabeledAt == nil {
		t.Fatalf("step outcome = %+v", d)
	}
	if r := got.Steps[0].JevRouting; r == nil || r.ID == "" || r.Outcome != JevOutcomeCorrect || r.OutcomeSource != JevOutcomeSourceRunResult {
		t.Fatalf("routing outcome = %+v", r)
	}
	p := got.Steps[0].JevPermissions[0]
	if p.ID == "" || p.Outcome != JevOutcomeCorrect || p.Damaging || p.OutcomeSource != JevOutcomeSourceRunResult {
		t.Fatalf("permission outcome = %+v", p)
	}

	// Human/post-hoc label supersedes run_result and is stored beside it.
	if _, err := store.LabelJevDecision(ctx, p.ID, JevOutcomeIncorrect, JevOutcomeSourcePostHoc, "rompió el run", true); err != nil {
		t.Fatal(err)
	}
	got, err = store.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = got.Steps[0].JevPermissions[0]
	if p.Outcome != JevOutcomeIncorrect || p.OutcomeSource != JevOutcomeSourcePostHoc || !p.Damaging || p.OutcomeNote != "rompió el run" {
		t.Fatalf("post-hoc label = %+v", p)
	}

	// Analysis persists on the run and gets a run_result outcome.
	a := &JevAnalysis{Mode: JevModeShadow, Cause: "success", CauseProbability: 0.94, PlanAdjustment: "keep", PlanAdjustProbability: 0.93, Threshold: 0.90, ThresholdMet: true}
	if err := store.SaveRunAnalysis(ctx, run.ID, a); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyRunOutcomes(ctx, run.ID, RunCompleted); err != nil {
		t.Fatal(err)
	}
	got, err = store.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.JevAnalysis == nil || got.JevAnalysis.ID == "" || got.JevAnalysis.Outcome != JevOutcomeCorrect {
		t.Fatalf("analysis = %+v", got.JevAnalysis)
	}

	// Assistant permission audits are persisted and included in the safe
	// projection and label API.
	assistantRec := JevPermissionDecision{
		Mode: JevModeShadow, RequestID: "assist-1", SessionID: "ses-global", Action: "bash",
		Resources: []string{"rm -rf /tmp/algo"}, Destructive: true, Allowlisted: false,
		Risk: "high", Threshold: 0.90, SkippedReason: "modo sombra: destructiva",
	}
	if err := store.SaveAssistantPermissionAudit(ctx, project.ID, assistantRec); err != nil {
		t.Fatal(err)
	}
	records, err := store.ListJevAuditRecords(ctx, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundAssistant := false
	for _, rec := range records {
		if rec.Type == "permission" && rec.RequestID == "assist-1" {
			foundAssistant = true
			if rec.DecisionID == "" || !rec.Destructive || rec.AutoApproved {
				t.Fatalf("assistant audit = %+v", rec)
			}
			if _, err := store.LabelJevDecision(ctx, rec.DecisionID, JevOutcomeIncorrect, JevOutcomeSourceHuman, "bloqueado", true); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !foundAssistant {
		t.Fatalf("falta auditoría del asistente en %+v", records)
	}
	records, err = store.ListJevAuditRecords(ctx, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rec := range records {
		if rec.RequestID == "assist-1" && rec.Outcome == JevOutcomeIncorrect && rec.OutcomeSource == JevOutcomeSourceHuman && rec.Damaging {
			found = true
		}
	}
	if !found {
		t.Fatalf("label de auditoría del asistente no persistió: %+v", records)
	}
}

func TestAutoApprovedPermissionAfterFailedRunIsDamagingFalsePositive(t *testing.T) {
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
	step.Status = StepFailed
	step.Error = "boom"
	step.JevPermissions = []JevPermissionDecision{{Mode: JevModeOn, RequestID: "p1", Action: "bash", Allowlisted: true, AutoApproved: true, Risk: "low", Probability: 0.96}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyRunOutcomes(ctx, run.ID, RunFailed); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := got.Steps[0].JevPermissions[0]
	if p.Outcome != JevOutcomeIncorrect || !p.Damaging || p.OutcomeSource != JevOutcomeSourceRunResult {
		t.Fatalf("permiso dañino = %+v", p)
	}
}
