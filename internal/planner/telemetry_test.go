package planner

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTelemetrySwitchDefaultExplicitClearAndRetention(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	state, err := store.TelemetryState(ctx)
	if err != nil || state.Enabled || state.Explicit != "" || state.DerivedFromJev {
		t.Fatalf("default sin key = %+v, %v", state, err)
	}
	if err := store.SaveJevConfig(ctx, JevConfig{Provider: "openrouter", Model: "typesafe/jev-1.14", KeyEnc: "cipher", Threshold: 0.9}); err != nil {
		t.Fatal(err)
	}
	state, _ = store.TelemetryState(ctx)
	if !state.Enabled || !state.DerivedFromJev || state.WindowStart != nil {
		t.Fatalf("default derivado con key = %+v", state)
	}
	if _, err := store.SetTelemetryPreference(ctx, false); err != nil {
		t.Fatal(err)
	}
	state, _ = store.TelemetryState(ctx)
	if state.Enabled || state.Explicit != "off" {
		t.Fatalf("preferencia off = %+v", state)
	}
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteJevConfig(ctx); err != nil {
		t.Fatal(err)
	}
	state, _ = store.TelemetryState(ctx)
	if !state.Enabled || state.Explicit != "on" || state.DerivedFromJev {
		t.Fatalf("preferencia explícita on manda sin key = %+v", state)
	}

	// Seed simple, learned and security layers.
	nowTime := time.Now().UTC()
	if err := store.RecordStepAttempt(ctx, TelemetryStepAttempt{RunID: "r1", StepID: "s1", ProjectID: "p1", Attempt: 1, Status: StepCompleted, InputTokens: 10, CacheReadTokens: 4, OutputTokens: 2, CostUSD: 0.01, DurationMS: 12}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenTelemetryEventID(ctx, TelemetryEvent{ProjectID: "p1", RunID: "r1", Kind: "permission", RefID: "req1"}); err != nil {
		t.Fatal(err)
	}
	rec := JevPlanReview{PlanID: "pl1", ProjectID: "p1", Question: "q", Choice: "adjust", Probability: 0.95, Threshold: 0.9, ThresholdMet: true}
	if _, err := store.SavePlanReview(ctx, rec); err != nil {
		t.Fatal(err)
	}
	perm := JevPermissionDecision{ID: "d1", RequestID: "req1", Mode: JevModeOn, Action: "bash", Risk: "low", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Allowlisted: true, AutoApproved: true}
	if err := store.SaveSecurityPermissionAudit(ctx, perm, "r1", "s1", "p1"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertLearningDecision(ctx, LearningDecision{DecisionID: "learn1", Type: "step", ProjectID: "p1", Probability: 0.96, Outcome: JevOutcomeCorrect, Applied: true, CostUSD: 0.1}); err != nil {
		t.Fatal(err)
	}

	cleared, err := store.ClearTelemetryRecords(ctx)
	if err != nil || cleared < 2 {
		t.Fatalf("clear simple = %d, %v", cleared, err)
	}
	data, _ := store.GetCalibrationData(ctx, "p1")
	if len(data.Aggregates) == 0 || len(data.Fallbacks) != 0 {
		t.Fatalf("agregados deben sobrevivir clear telemetry: %+v", data.Aggregates)
	}
	var secCount int
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_permission_audits`).Scan(&secCount)
	if secCount != 1 {
		t.Fatalf("seguridad debe sobrevivir clear telemetry: %d", secCount)
	}

	// Retention: old simple and old learning detail rows are deleted, aggregates stay.
	old := nowTime.Add(-400 * 24 * time.Hour)
	if err := store.RecordStepAttempt(ctx, TelemetryStepAttempt{RunID: "old", StepID: "sold", ProjectID: "p1", Attempt: 1, Status: StepCompleted, CreatedAt: old}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertLearningDecision(ctx, LearningDecision{DecisionID: "learn-old", Type: "step", ProjectID: "p1", Probability: 0.96, Outcome: JevOutcomeCorrect, Applied: true, CreatedAt: old}); err != nil {
		t.Fatal(err)
	}
	purged, err := store.PurgeOldTelemetry(ctx, nowTime)
	if err != nil || purged.StepAttempts != 1 || purged.OldLearning != 1 {
		t.Fatalf("purge = %+v, %v", purged, err)
	}
	data, _ = store.GetCalibrationData(ctx, "p1")
	if len(data.Aggregates) == 0 {
		t.Fatalf("agregados no pueden quedar vacíos tras compactar")
	}
	// Recent detail remains, old detail gone.
	rows, _ := store.ListLearningDecisions(ctx, "p1")
	foundOld := false
	for _, row := range rows {
		if row.DecisionID == "learn-old" {
			foundOld = true
		}
	}
	if foundOld {
		t.Fatal("detalle viejo ya compactado debe purgarse")
	}
	// A late relabel of a compacted decision must not double-count aggregates.
	beforeTotal := 0
	for _, a := range data.Aggregates {
		beforeTotal += a.Total
	}
	if err := store.UpsertLearningDecision(ctx, LearningDecision{DecisionID: "learn-old", Type: "step", ProjectID: "p1", Probability: 0.96, Outcome: JevOutcomeIncorrect, Applied: true}); err != nil {
		t.Fatal(err)
	}
	data, _ = store.GetCalibrationData(ctx, "p1")
	afterTotal := 0
	for _, a := range data.Aggregates {
		afterTotal += a.Total
	}
	if afterTotal != beforeTotal {
		t.Fatalf("relabel compactado duplicó agregados: antes=%d después=%d", beforeTotal, afterTotal)
	}
	if err := store.SetTelemetryRetention(ctx, 10); err != nil {
		t.Fatal(err)
	}
	state, _ = store.TelemetryState(ctx)
	if state.RetentionDays != 10 {
		t.Fatalf("retención configurable = %+v", state)
	}
	if err := store.SetTelemetryRetention(ctx, 0); err == nil {
		t.Fatal("retención 0 debe fallar")
	}

	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	data, _ = store.GetCalibrationData(ctx, "p1")
	if len(data.Aggregates) != 0 || len(data.Fallbacks) != 0 {
		t.Fatalf("clear learning debe vaciar agregados: %+v", data)
	}
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_permission_audits`).Scan(&secCount)
	if secCount != 0 {
		t.Fatalf("clear learning debe vaciar seguridad: %d", secCount)
	}
}

func TestLearningOutcomeRulesAggregatesAndStableIdentity(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	rows := []LearningDecision{
		{DecisionID: "low-approve", Type: "permission", ProjectID: "p1", Probability: 0.95, Risk: "low", Outcome: JevOutcomeCorrect, OutcomeSource: JevOutcomeSourceHuman, Applied: false, HumanDecision: "once", CostUSD: 0.001, LatencyMS: 100},
		{DecisionID: "low-reject", Type: "permission", ProjectID: "p1", Probability: 0.95, Risk: "low", Outcome: JevOutcomeHumanGateHit, OutcomeSource: JevOutcomeSourceHuman, Applied: false, HumanDecision: "reject", CostUSD: 0.001, LatencyMS: 200},
		{DecisionID: "high-approve", Type: "permission", ProjectID: "p1", Probability: 0.95, Risk: "high", Outcome: JevOutcomeIncorrect, OutcomeSource: JevOutcomeSourceHuman, Applied: false, HumanDecision: "once", CostUSD: 0.001},
		{DecisionID: "auto-ok", Type: "permission", ProjectID: "p1", Probability: 0.99, Risk: "low", Outcome: JevOutcomeCorrect, OutcomeSource: JevOutcomeSourceRunResult, Applied: true, AutoApproved: true, Allowlisted: true, CostUSD: 0.002, LatencyMS: 50},
	}
	for _, row := range rows {
		if err := store.UpsertLearningDecision(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	// Upserting the same identity changes its outcome without duplicating it.
	if err := store.UpsertLearningDecision(ctx, LearningDecision{DecisionID: "auto-ok", Type: "permission", ProjectID: "p1", Probability: 0.99, Risk: "low", Outcome: JevOutcomeIncorrect, OutcomeSource: JevOutcomeSourcePostHoc, Applied: true, AutoApproved: true, Damaging: true}); err != nil {
		t.Fatal(err)
	}
	data, err := store.GetCalibrationData(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	var perm CalibrationBucketAggregate
	total := 0
	for _, a := range data.Aggregates {
		if a.DecisionType == "permission" {
			total += a.Total
			perm.Total += a.Total
			perm.Labeled += a.Labeled
			perm.Hits += a.Hits
			perm.FalsePositives += a.FalsePositives
			perm.FalseNegatives += a.FalseNegatives
			perm.HumanGateHits += a.HumanGateHits
			perm.DamagingFalsePositives += a.DamagingFalsePositives
		}
	}
	if total != 4 || perm.Labeled != 4 || perm.Hits != 0 || perm.FalsePositives != 2 || perm.FalseNegatives != 1 || perm.HumanGateHits != 1 || perm.DamagingFalsePositives != 1 {
		t.Fatalf("permisos agregados = %+v total=%d", perm, total)
	}
	// The auto-ok row replaced cost/latency with zero (new row), total stays 4.
	if len(data.Aggregates) != 2 {
		t.Fatalf("buckets esperados 2 (0.95-0.99 y 0.99+): %+v", data.Aggregates)
	}
}

func TestHumanPermissionResolutionAndRetryOutcomes(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, err := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	if err != nil {
		t.Fatal(err)
	}
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	step := run.Steps[0]
	step.Status = StepCompleted
	step.Attempt = 2
	step.JevDecisions = []JevDecision{
		{ID: "dec-step", Mode: JevModeOn, Choice: "retry", Probability: 0.96, Threshold: 0.9, ThresholdMet: true, Applied: true, Attempt: 1, CostUSD: 0.001},
		{ID: "dec-ok", Mode: JevModeOn, Choice: "continue", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Applied: true, Attempt: 2},
	}
	step.JevPermissions = []JevPermissionDecision{{ID: "perm-1", RequestID: "req-1", Mode: JevModeOn, Risk: "low", Probability: 0.96, Threshold: 0.9, ThresholdMet: true, Allowlisted: true, AutoApproved: false}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSecurityPermissionAudit(ctx, step.JevPermissions[0], run.ID, step.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	for _, a := range []TelemetryStepAttempt{
		{RunID: run.ID, StepID: step.ID, ProjectID: project.ID, PlanID: plan.ID, Attempt: 1, Status: StepFailed},
		{RunID: run.ID, StepID: step.ID, ProjectID: project.ID, PlanID: plan.ID, Attempt: 2, Status: StepCompleted},
	} {
		if err := store.RecordStepAttempt(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, "", "req-1", "reject", true); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(ctx, run.ID, RunCompleted, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyRunOutcomes(ctx, run.ID, RunCompleted); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetRun(ctx, run.ID)
	p := got.Steps[0].JevPermissions[0]
	if p.HumanDecision != "reject" || p.Outcome != JevOutcomeHumanGateHit || p.OutcomeSource != JevOutcomeSourceHuman {
		t.Fatalf("permiso humano = %+v", p)
	}
	if got.Steps[0].JevDecisions[0].RetryOutcome != "worked" {
		t.Fatalf("retry outcome = %+v", got.Steps[0].JevDecisions[0])
	}
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, got); err != nil {
		t.Fatal(err)
	}
	rows, _ := store.ListLearningDecisions(ctx, project.ID)
	foundPerm := false
	for _, row := range rows {
		if row.DecisionID == "perm-1" && row.Outcome == JevOutcomeHumanGateHit && row.HumanDecision == "reject" {
			foundPerm = true
		}
	}
	if !foundPerm {
		t.Fatalf("learning no incluyó permiso humano: %+v", rows)
	}
}

func TestLearnedLayerSurvivesRunAndPlanDeletion(t *testing.T) {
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
	step.JevDecisions = []JevDecision{{ID: "dec-survive", Mode: JevModeOn, Choice: "continue", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Applied: true, CostUSD: 0.001}}
	step.JevPermissions = []JevPermissionDecision{{ID: "perm-survive", RequestID: "req-survive", Mode: JevModeOn, Risk: "low", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Allowlisted: true, AutoApproved: true}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSecurityPermissionAudit(ctx, step.JevPermissions[0], run.ID, step.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	_ = store.FinishRun(ctx, run.ID, RunCompleted, "")
	_ = store.ApplyRunOutcomes(ctx, run.ID, RunCompleted)
	got, _ := store.GetRun(ctx, run.ID)
	_ = store.RecordRunLearning(ctx, project.ID, plan.ID, got)
	_ = store.RecordRunBaseline(ctx, project.ID, got)
	if err := store.DeletePlan(ctx, plan.ID); err != nil {
		t.Fatal(err)
	}
	data, err := store.GetCalibrationData(ctx, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Aggregates) == 0 || data.Baseline == nil || data.Baseline.RunsCompleted != 1 {
		t.Fatalf("aprendido borrado con el plan: %+v", data)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].RequestID != "req-survive" {
		t.Fatalf("seguridad borrada con el plan: %+v", sec)
	}
	rows, _ := store.ListLearningDecisions(ctx, project.ID)
	if len(rows) < 2 {
		t.Fatalf("detalle aprendido borrado con el plan: %+v", rows)
	}
}

func TestHumanPermissionOutcomeRulesLowApproveHighApprove(t *testing.T) {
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
	step.JevPermissions = []JevPermissionDecision{
		{ID: "perm-low-approve", RequestID: "req-low-approve", Mode: JevModeOn, Risk: "low", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Allowlisted: true},
		{ID: "perm-high-approve", RequestID: "req-high-approve", Mode: JevModeOn, Risk: "high", Probability: 0.95, Threshold: 0.9, ThresholdMet: true},
	}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	for _, p := range step.JevPermissions {
		if err := store.SaveSecurityPermissionAudit(ctx, p, run.ID, step.ID, project.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, "", "req-low-approve", "once", true); err != nil {
		t.Fatal(err)
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, "", "req-high-approve", "always", true); err != nil {
		t.Fatal(err)
	}
	_ = store.FinishRun(ctx, run.ID, RunCompleted, "")
	_ = store.ApplyRunOutcomes(ctx, run.ID, RunCompleted)
	got, _ := store.GetRun(ctx, run.ID)
	_ = store.RecordRunLearning(ctx, project.ID, plan.ID, got)
	data, _ := store.GetCalibrationData(ctx, project.ID)
	var fn, fp int
	for _, a := range data.Aggregates {
		if a.DecisionType == "permission" {
			fn += a.FalseNegatives
			fp += a.FalsePositives
		}
	}
	if fn != 1 || fp != 1 {
		t.Fatalf("reglas humanas: FN=%d FP=%d aggregates=%+v", fn, fp, data.Aggregates)
	}
	rows, _ := store.ListLearningDecisions(ctx, project.ID)
	for _, row := range rows {
		if row.DecisionID == "perm-low-approve" && (row.Outcome != JevOutcomeCorrect || row.Applied || row.HumanDecision != "once") {
			t.Fatalf("low aprobado = %+v", row)
		}
		if row.DecisionID == "perm-high-approve" && (row.Outcome != JevOutcomeIncorrect || row.HumanDecision != "always") {
			t.Fatalf("high aprobado = %+v", row)
		}
	}
}

func TestPermissionWithoutVerdictDoesNotPolluteBucketsOrFPFN(t *testing.T) {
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
	step.JevPermissions = []JevPermissionDecision{
		{ID: "perm-manual", RequestID: "req-manual", Mode: JevModeOn, Risk: "dubious", Probability: 0, Allowlisted: false},
		{ID: "perm-destructive", RequestID: "req-destructive", Mode: JevModeOn, Risk: "high", Probability: 0, Destructive: true, Allowlisted: false},
		{ID: "perm-fallback", RequestID: "req-fallback", Mode: JevModeOn, Probability: 0, Fallback: true, FallbackReason: "api_key=secreto-123"},
		{ID: "perm-low-manual", RequestID: "req-low-manual", Mode: JevModeOn, Risk: "low", Probability: 0, Allowlisted: false},
	}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	for _, p := range step.JevPermissions {
		if err := store.SaveSecurityPermissionAudit(ctx, p, run.ID, step.ID, project.ID); err != nil {
			t.Fatal(err)
		}
		if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, "", p.RequestID, "once", true); err != nil {
			t.Fatal(err)
		}
	}
	_ = store.FinishRun(ctx, run.ID, RunCompleted, "")
	_ = store.ApplyRunOutcomes(ctx, run.ID, RunCompleted)
	got, _ := store.GetRun(ctx, run.ID)
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, got); err != nil {
		t.Fatal(err)
	}
	data, _ := store.GetCalibrationData(ctx, project.ID)
	for _, a := range data.Aggregates {
		if a.DecisionType == "permission" && (a.Total != 0 || a.Labeled != 0 || a.FalsePositives != 0 || a.FalseNegatives != 0 || a.Hits != 0) {
			t.Fatalf("permisos sin veredicto contaminaron calibración: %+v", a)
		}
	}
	for _, f := range data.Fallbacks {
		if strings.Contains(f.Reason, "secreto-123") {
			t.Fatalf("fallback_reason sin sanitizar en agregados: %+v", f)
		}
	}
}

func TestClearLearningErasesEmbeddedRunsAndDoesNotResurrect(t *testing.T) {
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
	step.JevDecisions = []JevDecision{{ID: "dec-old", Mode: JevModeOn, Choice: "continue", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Applied: true}}
	step.JevRouting = &JevRouting{ID: "route-old", Mode: JevModeOn, Choice: "economic", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Applied: false}
	step.JevPermissions = []JevPermissionDecision{{ID: "perm-old", RequestID: "req-old", Mode: JevModeOn, Risk: "low", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Allowlisted: true, AutoApproved: true}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveRunAnalysis(ctx, run.ID, &JevAnalysis{ID: "analysis-old", Mode: JevModeOn, PlanAdjustment: "keep", PlanAdjustProbability: 0.95, Threshold: 0.9, ThresholdMet: true}); err != nil {
		t.Fatal(err)
	}
	_ = store.SaveSecurityPermissionAudit(ctx, step.JevPermissions[0], run.ID, step.ID, project.ID)
	_ = store.FinishRun(ctx, run.ID, RunCompleted, "")
	_ = store.ApplyRunOutcomes(ctx, run.ID, RunCompleted)
	got, _ := store.GetRun(ctx, run.ID)
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, got); err != nil {
		t.Fatal(err)
	}
	data, _ := store.GetCalibrationData(ctx, project.ID)
	if len(data.Aggregates) == 0 {
		t.Fatal("se esperaba aprendizaje antes de vaciar")
	}
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ = store.GetRun(ctx, run.ID)
	if len(got.Steps[0].JevDecisions) != 0 || got.Steps[0].JevDecision != nil ||
		got.Steps[0].JevRouting != nil || len(got.Steps[0].JevPermissions) != 0 || got.JevAnalysis != nil {
		t.Fatalf("run conserva decisiones embebidas tras vaciar: %+v step=%+v", got, got.Steps[0])
	}
	if _, err := store.LabelJevDecision(ctx, "dec-old", JevOutcomeCorrect, JevOutcomeSourcePostHoc, "", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("etiquetar decisión vaciada debe dar ErrNotFound, dio %v", err)
	}
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, got); err != nil {
		t.Fatal(err)
	}
	data, _ = store.GetCalibrationData(ctx, project.ID)
	if len(data.Aggregates) != 0 || len(data.Fallbacks) != 0 || data.Baseline != nil {
		t.Fatalf("aprendizaje resucitó tras vaciar: %+v", data)
	}
}

func TestCalibrationWindowResetsAndFiltersOldRows(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	state1, _ := store.SetTelemetryPreference(ctx, true)
	if state1.WindowStart == nil {
		t.Fatal("ventana sin start")
	}
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	if err := store.UpsertLearningDecision(ctx, LearningDecision{DecisionID: "win1", Type: "step", ProjectID: project.ID, Probability: 0.95, Outcome: JevOutcomeCorrect, Applied: true}); err != nil {
		t.Fatal(err)
	}
	_ = store.FinishRun(ctx, run.ID, RunCompleted, "")
	got, _ := store.GetRun(ctx, run.ID)
	if err := store.RecordRunBaseline(ctx, project.ID, got); err != nil {
		t.Fatal(err)
	}
	data, _ := store.GetCalibrationData(ctx, project.ID)
	if len(data.Aggregates) == 0 || data.Baseline == nil {
		t.Fatalf("ventana inicial vacía: %+v", data)
	}
	if _, err := store.SetTelemetryPreference(ctx, false); err != nil {
		t.Fatal(err)
	}
	state2, err := store.SetTelemetryPreference(ctx, true)
	if err != nil || state2.WindowStart == nil || !state2.WindowStart.After(*state1.WindowStart) {
		t.Fatalf("ventana nueva no avanzó: %+v %v", state2, err)
	}
	data, _ = store.GetCalibrationData(ctx, project.ID)
	if len(data.Aggregates) != 0 || len(data.Fallbacks) != 0 || data.Baseline != nil {
		t.Fatalf("ventana nueva no reanudó desde cero: %+v", data)
	}
	if rows, _ := store.ListLearningDecisions(ctx, project.ID); len(rows) != 0 {
		t.Fatalf("detalle de ventana vieja salió en export/listado: %+v", rows)
	}
	oldCreated := state2.WindowStart.Add(-time.Hour)
	if err := store.UpsertLearningDecision(ctx, LearningDecision{DecisionID: "win-old-relabel", Type: "step", ProjectID: project.ID, Probability: 0.95, Outcome: JevOutcomeCorrect, Applied: true, CreatedAt: oldCreated}); err != nil {
		t.Fatal(err)
	}
	data, _ = store.GetCalibrationData(ctx, project.ID)
	if len(data.Aggregates) != 0 {
		t.Fatalf("fila previa a la ventana entró en agregados: %+v", data)
	}
	if err := store.UpsertLearningDecision(ctx, LearningDecision{DecisionID: "win2", Type: "step", ProjectID: project.ID, Probability: 0.95, Outcome: JevOutcomeCorrect, Applied: true}); err != nil {
		t.Fatal(err)
	}
	data, _ = store.GetCalibrationData(ctx, project.ID)
	if len(data.Aggregates) == 0 {
		t.Fatal("fila de la ventana nueva no se registró")
	}
}

func TestBackfillRespectsTelemetrySwitchAndWindow(t *testing.T) {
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
	step.JevDecisions = []JevDecision{{ID: "legacy-dec", Mode: JevModeOn, Choice: "continue", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Applied: true, CreatedAt: time.Now().UTC().Add(-2 * time.Hour)}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	_ = store.FinishRun(ctx, run.ID, RunCompleted, "")
	if _, err := store.SetTelemetryPreference(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := store.backfillTelemetryLearning(ctx); err != nil {
		t.Fatal(err)
	}
	if store.Setting(ctx, "telemetry_backfill_v1", "") != "" {
		t.Fatal("backfill no debe marcar hecho con telemetría apagada")
	}
	data, _ := store.GetCalibrationData(ctx, project.ID)
	if len(data.Aggregates) != 0 || len(data.Fallbacks) != 0 {
		t.Fatalf("backfill con telemetría apagada escribió datos: %+v", data)
	}
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := store.backfillTelemetryLearning(ctx); err != nil {
		t.Fatal(err)
	}
	data, _ = store.GetCalibrationData(ctx, project.ID)
	if len(data.Aggregates) != 0 || data.Baseline != nil {
		t.Fatalf("backfill de ventana previa contaminó calibración: %+v", data)
	}
}

func TestSecurityPermissionAuditIsMinimal(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	nowTime := time.Now().UTC()
	rec := JevPermissionDecision{
		ID: "sec1", RequestID: "req1", SessionID: "ses1", Mode: JevModeOn,
		Question: "pregunta", Options: map[string]string{"low": "opcion"}, Action: "bash",
		Resources: []string{"rm -rf /secreto"}, Risk: "high", Probability: 0.93,
		Probabilities: map[string]float64{"high": 0.93}, Threshold: 0.9, ThresholdMet: true,
		Allowlisted: false, Destructive: true, AutoApproved: false, SkippedReason: "motivo",
		Fallback: true, FallbackReason: "api_key=secreto", Model: "m", ModelUsed: "mu",
		InputTokens: 10, OutputTokens: 2, CacheReadTokens: 1, CacheWriteTokens: 1, CostUSD: 0.01,
		LatencyMS: 5, Outcome: JevOutcomeIncorrect, OutcomeNote: "nota", Damaging: true,
		HumanDecision: "once", ResolvedAt: &nowTime, WaitMS: 10, CreatedAt: nowTime,
	}
	if err := store.SaveSecurityPermissionAudit(ctx, rec, "r1", "s1", "p1"); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := store.db.QueryRowContext(ctx, `SELECT record FROM security_permission_audits WHERE id='sec1'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"secreto", "rm -rf", "bash", "pregunta", "opcion", "model_used", "cost_usd", "outcome", "fallback_reason", "threshold"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("auditoría de seguridad conserva %q: %s", forbidden, raw)
		}
	}
	for _, want := range []string{`"risk":"high"`, `"probability":0.93`, `"destructive":true`, `"allowlisted":false`, `"auto_approved":false`, `"human_decision":"once"`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("auditoría mínima perdió %s: %s", want, raw)
		}
	}
}
