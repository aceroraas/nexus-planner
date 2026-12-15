package planner

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestClearLearningBarrierFencesInFlightRunAndSnapshots(t *testing.T) {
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
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	preClear := time.Now().UTC().Add(-time.Second)
	step := run.Steps[0]
	step.Status = StepCompleted
	step.JevDecisions = []JevDecision{{
		ID: "dec-pre-clear", Mode: JevModeOn, Choice: "continue", Probability: 0.95,
		Threshold: 0.9, ThresholdMet: true, Applied: true, CreatedAt: preClear,
	}}
	step.JevRouting = &JevRouting{ID: "route-pre-clear", Mode: JevModeOn, Choice: "economic", Probability: 0.94, Threshold: 0.9, ThresholdMet: true, CreatedAt: preClear}
	step.JevPermissions = []JevPermissionDecision{{
		ID: "perm-pre-clear", RequestID: "req-old", Mode: JevModeOn, Risk: "low", Probability: 0.96,
		Threshold: 0.9, ThresholdMet: true, Allowlisted: true, AutoApproved: true, CreatedAt: preClear,
	}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveRunAnalysis(ctx, run.ID, &JevAnalysis{ID: "analysis-pre-clear", Mode: JevModeOn, Cause: "success", CreatedAt: preClear}); err != nil {
		t.Fatal(err)
	}
	oldRun, err := store.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}

	// A stale in-memory step snapshot from before the wipe must not re-embed
	// pre-clear decisions for an old run.
	staleStep := oldRun.Steps[0]
	if err := store.UpdateRunStep(ctx, staleStep); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetRun(ctx, run.ID)
	if len(got.Steps[0].JevDecisions) != 0 || got.Steps[0].JevDecision != nil || got.Steps[0].JevRouting != nil || len(got.Steps[0].JevPermissions) != 0 {
		t.Fatalf("run viejo re-embebió decisiones tras vaciar: %+v", got.Steps[0])
	}
	if err := store.SaveRunAnalysis(ctx, run.ID, &JevAnalysis{ID: "analysis-stale", Mode: JevModeOn, Cause: "success", CreatedAt: preClear}); err != nil {
		t.Fatal(err)
	}
	got, _ = store.GetRun(ctx, run.ID)
	if got.JevAnalysis != nil {
		t.Fatalf("análisis viejo resucitó: %+v", got.JevAnalysis)
	}
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, oldRun); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordRunBaseline(ctx, project.ID, oldRun); err != nil {
		t.Fatal(err)
	}
	rows, _ := store.ListLearningDecisions(ctx, project.ID)
	data, _ := store.GetCalibrationData(ctx, project.ID)
	if len(rows) != 0 || len(data.Aggregates) != 0 || len(data.Fallbacks) != 0 || data.Baseline != nil {
		t.Fatalf("aprendizaje resucitó con snapshot viejo: rows=%+v data=%+v", rows, data)
	}

	// Stale in-memory plan review and audit snapshots must not be written.
	review, err := store.SavePlanReview(ctx, JevPlanReview{
		ID: "review-stale", PlanID: plan.ID, ProjectID: project.ID, Question: "q", Choice: "keep",
		Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Fallback: true, CreatedAt: preClear,
	})
	if err != nil || review.ID != "review-stale" {
		t.Fatalf("save stale review = %+v, %v", review, err)
	}
	if _, ok, _ := store.LookupLearningDecision(ctx, "review-stale"); ok {
		t.Fatal("review vieja entró a aprendizaje")
	}
	var reviewCount int
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM telemetry_plan_reviews WHERE id='review-stale'`).Scan(&reviewCount)
	if reviewCount != 0 {
		t.Fatal("review vieja quedó en registros simples")
	}
	if err := store.SaveSecurityPermissionAudit(ctx, JevPermissionDecision{ID: "sec-stale", RequestID: "r", Risk: "low", Probability: 0.95, CreatedAt: preClear}, run.ID, step.ID, project.ID); !errors.Is(err, ErrLearningBarrier) {
		t.Fatalf("auditoría de seguridad vieja debía rechazarse por barrera: %v", err)
	}
	if err := store.SaveAssistantPermissionAudit(ctx, project.ID, JevPermissionDecision{ID: "assist-stale", RequestID: "a", Risk: "low", Probability: 0.95, CreatedAt: preClear}); !errors.Is(err, ErrLearningBarrier) {
		t.Fatalf("auditoría legacy vieja debía rechazarse por barrera: %v", err)
	}
	var secCount, assistantCount int
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_permission_audits WHERE id='sec-stale'`).Scan(&secCount)
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM assistant_permission_audits WHERE id='assist-stale'`).Scan(&assistantCount)
	if secCount != 0 || assistantCount != 0 {
		t.Fatalf("auditorías viejas resucitaron: sec=%d assistant=%d", secCount, assistantCount)
	}

	// A new run after the barrier still records learning and baseline normally.
	newRun, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	newStep := newRun.Steps[0]
	newStep.Status = StepCompleted
	newStep.JevDecisions = []JevDecision{{
		ID: "dec-new", Mode: JevModeOn, Choice: "continue", Probability: 0.95,
		Threshold: 0.9, ThresholdMet: true, Applied: true, CreatedAt: time.Now().UTC(),
	}}
	if err := store.UpdateRunStep(ctx, newStep); err != nil {
		t.Fatal(err)
	}
	newRun, _ = store.GetRun(ctx, newRun.ID)
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, newRun); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordRunBaseline(ctx, project.ID, newRun); err != nil {
		t.Fatal(err)
	}
	rows, _ = store.ListLearningDecisions(ctx, project.ID)
	data, _ = store.GetCalibrationData(ctx, project.ID)
	if len(rows) == 0 || data.Baseline == nil || data.Baseline.RunsTotal != 1 {
		t.Fatalf("run nuevo no aprendió: rows=%+v baseline=%+v", rows, data.Baseline)
	}
}

func TestLabelUsesLearnedRowAndPreservesMetricsAfterTelemetryClear(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	step := run.Steps[0]
	step.Status = StepCompleted
	step.JevDecisions = []JevDecision{{
		ID: "dec-label", Mode: JevModeOn, Choice: "continue", Probability: 0.95,
		Threshold: 0.9, ThresholdMet: true, Applied: true, CreatedAt: time.Now().UTC(),
	}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordStepAttempt(ctx, TelemetryStepAttempt{
		RunID: run.ID, StepID: step.ID, ProjectID: project.ID, PlanID: plan.ID, Attempt: 1,
		Status: StepCompleted, InputTokens: 12, CacheReadTokens: 5, CacheWriteTokens: 2,
		OutputTokens: 7, ReasoningTokens: 3, CostUSD: 0.05, DurationMS: 123, HumanWaitMS: 7, PermissionWaitMS: 3,
	}); err != nil {
		t.Fatal(err)
	}
	_ = store.FinishRun(ctx, run.ID, RunCompleted, "")
	_ = store.ApplyRunOutcomes(ctx, run.ID, RunCompleted)
	got, _ := store.GetRun(ctx, run.ID)
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, got); err != nil {
		t.Fatal(err)
	}
	before, ok, _ := store.LookupLearningDecision(ctx, "dec-label")
	if !ok || before.StepInputTokens != 12 || before.StepCostUSD != 0.05 {
		t.Fatalf("fila aprendida inicial = %+v ok=%v", before, ok)
	}
	if _, err := store.ClearTelemetryRecords(ctx); err != nil {
		t.Fatal(err)
	}
	if attempts, _ := store.StepAttempts(ctx, run.ID); len(attempts) != 0 {
		t.Fatalf("intentos debían borrarse: %+v", attempts)
	}
	kind, err := store.LabelJevDecision(ctx, "dec-label", JevOutcomeIncorrect, JevOutcomeSourcePostHoc, "nota", true)
	if err != nil || kind != "step" {
		t.Fatalf("label = %q, %v", kind, err)
	}
	after, ok, _ := store.LookupLearningDecision(ctx, "dec-label")
	if !ok || after.Outcome != JevOutcomeIncorrect || after.OutcomeSource != JevOutcomeSourcePostHoc || !after.Damaging || after.OutcomeNote != "nota" {
		t.Fatalf("label no actualizó capa aprendida: %+v", after)
	}
	if after.StepInputTokens != 12 || after.StepCacheReadTokens != 5 || after.StepCacheWriteTokens != 2 ||
		after.StepOutputTokens != 7 || after.StepReasoningTokens != 3 || after.StepCostUSD != 0.05 ||
		after.StepDurationMS != 123 || after.HumanWaitMS != 7 || after.PermissionWaitMS != 3 {
		t.Fatalf("etiquetar degradó métricas aprendidas: %+v", after)
	}
	data, _ := store.GetCalibrationData(ctx, project.ID)
	var total, labeled, fp int
	for _, a := range data.Aggregates {
		if a.DecisionType == "step" {
			total += a.Total
			labeled += a.Labeled
			fp += a.FalsePositives
		}
	}
	if total != 1 || labeled != 1 || fp != 1 {
		t.Fatalf("agregados tras etiquetar = total=%d labeled=%d fp=%d (%+v)", total, labeled, fp, data.Aggregates)
	}
}

func TestLabelReviewFallbackAfterClearTelemetry(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	review, err := store.SavePlanReview(ctx, JevPlanReview{
		PlanID: plan.ID, ProjectID: project.ID, Question: "¿Ajustar?", Fallback: true,
		FallbackReason: "timeout de Jev", CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClearTelemetryRecords(ctx); err != nil {
		t.Fatal(err)
	}
	kind, err := store.LabelJevDecision(ctx, review.ID, JevOutcomeCorrect, JevOutcomeSourcePostHoc, "ok", false)
	if err != nil || kind != "review" {
		t.Fatalf("label review fallback tras limpiar telemetría = %q, %v", kind, err)
	}
	row, ok, _ := store.LookupLearningDecision(ctx, review.ID)
	if !ok || row.Outcome != JevOutcomeCorrect || !row.Fallback || row.FallbackReason != "timeout de Jev" || row.Question != "¿Ajustar?" {
		t.Fatalf("review aprendida = %+v ok=%v", row, ok)
	}
}

func TestLabelWorksAfterRunAndPlanDeleted(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	step := run.Steps[0]
	step.Status = StepCompleted
	step.JevDecisions = []JevDecision{{ID: "dec-survive", Mode: JevModeOn, Choice: "continue", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Applied: true}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	_ = store.FinishRun(ctx, run.ID, RunCompleted, "")
	_ = store.ApplyRunOutcomes(ctx, run.ID, RunCompleted)
	got, _ := store.GetRun(ctx, run.ID)
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, got); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteRuns(ctx, []string{run.ID}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeletePlan(ctx, plan.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.LookupLearningDecision(ctx, "dec-survive"); !ok {
		t.Fatal("lo aprendido debía sobrevivir al borrar run y plan")
	}
	kind, err := store.LabelJevDecision(ctx, "dec-survive", JevOutcomeIncorrect, JevOutcomeSourceHuman, "revisión", true)
	if err != nil || kind != "step" {
		t.Fatalf("re-etiquetar sin run/plan = %q, %v", kind, err)
	}
	row, ok, _ := store.LookupLearningDecision(ctx, "dec-survive")
	if !ok || row.Outcome != JevOutcomeIncorrect || row.OutcomeSource != JevOutcomeSourceHuman || !row.Damaging {
		t.Fatalf("fila re-etiquetada = %+v ok=%v", row, ok)
	}
}

func TestFirstDerivedActivationPreservesPriorCalibrationAndBackfill(t *testing.T) {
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
	oldCreated := time.Now().UTC().Add(-2 * time.Hour)
	step.JevDecisions = []JevDecision{{
		ID: "legacy-pr34-dec", Mode: JevModeOn, Choice: "continue", Probability: 0.95,
		Threshold: 0.9, ThresholdMet: true, Applied: true, CreatedAt: oldCreated,
	}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	_ = store.FinishRun(ctx, run.ID, RunCompleted, "")
	// Existing calibration-style learned row before any key/switch exists.
	if err := store.UpsertLearningDecision(ctx, LearningDecision{
		DecisionID: "prior-pr34", Type: "step", ProjectID: project.ID, Probability: 0.95,
		Outcome: JevOutcomeCorrect, Applied: true, CreatedAt: oldCreated,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveJevConfig(ctx, JevConfig{Provider: "openrouter", Model: "typesafe/jev-1.14", KeyEnc: "cipher", Threshold: 0.9}); err != nil {
		t.Fatal(err)
	}
	state, err := store.TelemetryState(ctx)
	if err != nil || !state.Enabled || !state.DerivedFromJev || state.WindowStart != nil {
		t.Fatalf("primer encendido derivado = %+v, %v", state, err)
	}
	data, _ := store.GetCalibrationData(ctx, project.ID)
	if len(data.Aggregates) == 0 {
		t.Fatalf("primer encendido derivado descartó calibración previa: %+v", data)
	}
	if err := store.backfillTelemetryLearning(ctx); err != nil {
		t.Fatal(err)
	}
	data, _ = store.GetCalibrationData(ctx, project.ID)
	rows, _ := store.ListLearningDecisions(ctx, project.ID)
	found := false
	for _, row := range rows {
		if row.DecisionID == "legacy-pr34-dec" {
			found = true
		}
	}
	if !found || data.Baseline == nil || data.Baseline.RunsCompleted != 1 {
		t.Fatalf("backfill de calibración previa quedó invisible: rows=%+v baseline=%+v aggregates=%+v", rows, data.Baseline, data.Aggregates)
	}
}

func TestAssistantPermissionAuditsClearedAndRetained(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	nowTime := time.Now().UTC()
	if err := store.SaveAssistantPermissionAudit(ctx, "p1", JevPermissionDecision{ID: "a1", RequestID: "r1", Risk: "low", Probability: 0.95, CreatedAt: nowTime}); err != nil {
		t.Fatal(err)
	}
	state, _ := store.TelemetryState(ctx)
	if state.SimpleRecords != 1 {
		t.Fatalf("auditoría legacy debe contar como registro simple: %+v", state)
	}
	if _, err := store.ClearTelemetryRecords(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM assistant_permission_audits`).Scan(&count)
	if count != 0 {
		t.Fatalf("borrar telemetría no borró assistant_permission_audits: %d", count)
	}
	old := nowTime.Add(-400 * 24 * time.Hour)
	if err := store.SaveAssistantPermissionAudit(ctx, "p1", JevPermissionDecision{ID: "old", RequestID: "r-old", CreatedAt: old}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAssistantPermissionAudit(ctx, "p1", JevPermissionDecision{ID: "new", RequestID: "r-new", CreatedAt: nowTime}); err != nil {
		t.Fatal(err)
	}
	purged, err := store.PurgeOldTelemetry(ctx, nowTime)
	if err != nil || purged.AssistantAudits != 1 {
		t.Fatalf("purga assistant audits = %+v, %v", purged, err)
	}
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM assistant_permission_audits`).Scan(&count)
	if count != 1 {
		t.Fatalf("retención dejó %d auditorías legacy, quería 1", count)
	}
}

func TestLabelMissingDecisionStillNotFound(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	if _, err := store.LabelJevDecision(ctx, "nope", JevOutcomeCorrect, JevOutcomeSourcePostHoc, "", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("decisión inexistente = %v", err)
	}
}

func TestCalibrationLowRiskCountersExcludeDubious(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	for _, risk := range []string{"low", "dubious", "high"} {
		if err := store.UpsertLearningDecision(ctx, LearningDecision{
			DecisionID: "perm-" + risk, Type: "permission", ProjectID: "p1", Risk: risk,
			Probability: 0.95, Outcome: JevOutcomeHumanGateHit, HumanDecision: "reject",
		}); err != nil {
			t.Fatal(err)
		}
	}
	data, err := store.GetCalibrationData(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	var lowTotal, lowLabeled, lowNear int
	for _, a := range data.Aggregates {
		if a.DecisionType == "permission" {
			lowTotal += a.LowTotal
			lowLabeled += a.LowLabeled
			lowNear += a.LowNearThresholdLabeled
		}
	}
	if lowTotal != 1 || lowLabeled != 0 || lowNear != 0 {
		t.Fatalf("low rechazado por humano no debe ser muestra válida: total=%d labeled=%d near=%d (%+v)", lowTotal, lowLabeled, lowNear, data.Aggregates)
	}
	if err := store.UpsertLearningDecision(ctx, LearningDecision{
		DecisionID: "perm-low-auto-ok", Type: "permission", ProjectID: "p1", Risk: "low",
		Probability: 0.95, Applied: true, AutoApproved: true,
		Outcome: JevOutcomeCorrect, OutcomeSource: JevOutcomeSourceRunResult,
	}); err != nil {
		t.Fatal(err)
	}
	data, _ = store.GetCalibrationData(ctx, "p1")
	lowLabeled, lowNear = 0, 0
	for _, a := range data.Aggregates {
		if a.DecisionType == "permission" {
			lowLabeled += a.LowLabeled
			lowNear += a.LowNearThresholdLabeled
		}
	}
	if lowLabeled != 1 || lowNear != 1 {
		t.Fatalf("low aplicado concluyente = labeled=%d near=%d (%+v)", lowLabeled, lowNear, data.Aggregates)
	}
}
