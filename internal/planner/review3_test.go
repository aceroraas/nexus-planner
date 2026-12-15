package planner

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestBarrierWritersAreAtomicUnderHammer(t *testing.T) {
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
	step := run.Steps[0]
	old := time.Now().UTC().Add(-time.Hour)
	var wg sync.WaitGroup
	for i := 0; i < 25; i++ {
		wg.Add(3)
		go func(i int) {
			defer wg.Done()
			_, _ = store.SavePlanReview(ctx, JevPlanReview{
				ID: "review-hammer", PlanID: plan.ID, ProjectID: project.ID,
				Question: "q", Choice: "keep", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, CreatedAt: old,
			})
		}(i)
		go func(i int) {
			defer wg.Done()
			_ = store.SaveSecurityPermissionAudit(ctx, JevPermissionDecision{
				ID: string(rune('a'+i%26)) + "-sec-hammer", RequestID: "r", Risk: "low", Probability: 0.95, CreatedAt: old,
			}, run.ID, step.ID, project.ID)
		}(i)
		go func(i int) {
			defer wg.Done()
			_ = store.SaveAssistantPermissionAudit(ctx, project.ID, JevPermissionDecision{
				ID: string(rune('a'+i%26)) + "-assist-hammer", RequestID: "a", Risk: "low", Probability: 0.95, CreatedAt: old,
			})
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = store.ClearLearning(ctx)
	}()
	wg.Wait()
	var reviews, security, assistant, learned int
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM telemetry_plan_reviews`).Scan(&reviews)
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_permission_audits WHERE id LIKE '%-sec-hammer'`).Scan(&security)
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM assistant_permission_audits WHERE id LIKE '%-assist-hammer'`).Scan(&assistant)
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jev_learning_outcomes`).Scan(&learned)
	if reviews != 0 || security != 0 || assistant != 0 || learned != 0 {
		t.Fatalf("filas viejas tras hammer/barrera: reviews=%d security=%d assistant=%d learned=%d", reviews, security, assistant, learned)
	}
}

func TestNewPermissionAfterClearOnOldRunLearnsFullNotDegraded(t *testing.T) {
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
	pre := time.Now().UTC().Add(-time.Second)
	step := run.Steps[0]
	step.Status = StepCompleted
	step.InputTokens, step.OutputTokens, step.CostUSD = 12, 7, 0.05
	step.JevDecisions = []JevDecision{{ID: "dec-old", Mode: JevModeOn, Choice: "continue", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Applied: true, CreatedAt: pre}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	newPerm := JevPermissionDecision{
		ID: "perm-new-after-clear", RequestID: "req-new", Mode: JevModeOn, Risk: "low",
		Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Allowlisted: true,
		CreatedAt: time.Now().UTC().Add(time.Millisecond),
	}
	step.JevDecisions = append(step.JevDecisions, JevDecision{ID: "dec-new", Mode: JevModeOn, Choice: "continue", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Applied: true, CreatedAt: time.Now().UTC().Add(time.Millisecond)})
	step.JevPermissions = []JevPermissionDecision{newPerm}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetRun(ctx, run.ID)
	if len(got.Steps[0].JevPermissions) != 1 || got.Steps[0].JevPermissions[0].ID != newPerm.ID {
		t.Fatalf("permiso nuevo post-vaciado no quedó embebido o resucitó el viejo: %+v", got.Steps[0])
	}
	for _, d := range got.Steps[0].JevDecisions {
		if d.ID == "dec-old" {
			t.Fatalf("decisión vieja resucitó: %+v", got.Steps[0].JevDecisions)
		}
	}
	if err := store.SaveSecurityPermissionAudit(ctx, newPerm, run.ID, step.ID, project.ID); err != nil {
		t.Fatalf("auditoría nueva post-vaciado: %v", err)
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, "", newPerm.RequestID, "once", true); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordStepAttempt(ctx, TelemetryStepAttempt{
		RunID: run.ID, StepID: step.ID, ProjectID: project.ID, PlanID: plan.ID, Attempt: 1,
		Status: StepCompleted, InputTokens: 12, CacheReadTokens: 5, OutputTokens: 7, CostUSD: 0.05, DurationMS: 100,
	}); err != nil {
		t.Fatal(err)
	}
	got, _ = store.GetRun(ctx, run.ID)
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, got); err != nil {
		t.Fatal(err)
	}
	row, ok, _ := store.LookupLearningDecision(ctx, newPerm.ID)
	if !ok {
		t.Fatal("permiso nuevo post-vaciado no se aprendió")
	}
	if row.RunID != run.ID || row.StepID != step.ID || row.PlanID != plan.ID || row.HumanDecision != "once" || row.StepInputTokens != 12 || row.StepCacheReadTokens != 5 || row.StepCostUSD == 0 {
		t.Fatalf("permiso nuevo aprendió degradado: %+v", row)
	}
	if _, oldOK, _ := store.LookupLearningDecision(ctx, "dec-old"); oldOK {
		t.Fatal("decisión vieja reaprendió")
	}
}

func TestLabelBeforeFinalizeAndDeletePreservesStepMetrics(t *testing.T) {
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
	step.InputTokens, step.OutputTokens, step.CacheReadTokens, step.CacheWriteTokens, step.ReasoningTokens = 12, 7, 5, 2, 3
	step.CostUSD = 0.05
	step.JevDecisions = []JevDecision{{ID: "dec-before-finish", Mode: JevModeOn, Choice: "continue", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Applied: true, CreatedAt: time.Now().UTC()}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	kind, err := store.LabelJevDecision(ctx, "dec-before-finish", JevOutcomeIncorrect, JevOutcomeSourcePostHoc, "nota", true)
	if err != nil || kind != "step" {
		t.Fatalf("label antes de finalizar = %q, %v", kind, err)
	}
	row, ok, _ := store.LookupLearningDecision(ctx, "dec-before-finish")
	if !ok || row.StepInputTokens != 12 || row.StepOutputTokens != 7 || row.StepCacheReadTokens != 5 || row.StepCacheWriteTokens != 2 || row.StepReasoningTokens != 3 || row.StepCostUSD != 0.05 {
		t.Fatalf("label antes de finalizar perdió métricas: %+v", row)
	}
	_ = store.FinishRun(ctx, run.ID, RunCompleted, "")
	got, _ := store.GetRun(ctx, run.ID)
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, got); err != nil {
		t.Fatal(err)
	}
	row, ok, _ = store.LookupLearningDecision(ctx, "dec-before-finish")
	if !ok || row.StepInputTokens != 12 || row.StepCacheReadTokens != 5 || row.StepCostUSD != 0.05 {
		t.Fatalf("finalizar degradó métricas: %+v", row)
	}
	if err := store.DeleteRuns(ctx, []string{run.ID}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeletePlan(ctx, plan.ID); err != nil {
		t.Fatal(err)
	}
	row, ok, _ = store.LookupLearningDecision(ctx, "dec-before-finish")
	if !ok || row.StepInputTokens != 12 || row.StepOutputTokens != 7 || row.StepCacheReadTokens != 5 || row.StepCostUSD != 0.05 || row.Outcome != JevOutcomeIncorrect {
		t.Fatalf("borrar run/plan degradó métricas: %+v", row)
	}
}

func TestUnlabeledPlanReviewSurvivesClearTelemetryAndCanBeLabeled(t *testing.T) {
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
		PlanID: plan.ID, ProjectID: project.ID, Question: "¿Ajustar?", Choice: "keep",
		Probability: 0.94, Threshold: 0.9, ThresholdMet: true, CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := store.GetCalibrationData(ctx, project.ID)
	for _, a := range data.Aggregates {
		if a.DecisionType == "review" {
			t.Fatalf("review sin etiquetar no debe entrar en buckets: %+v", a)
		}
	}
	if _, err := store.ClearTelemetryRecords(ctx); err != nil {
		t.Fatal(err)
	}
	row, ok, _ := store.LookupLearningDecision(ctx, review.ID)
	if !ok || row.Type != "review" || row.Outcome != "" {
		t.Fatalf("review no-fallback se perdió al borrar telemetría: %+v ok=%v", row, ok)
	}
	if kind, err := store.LabelJevDecision(ctx, review.ID, JevOutcomeCorrect, JevOutcomeSourcePostHoc, "útil", false); err != nil || kind != "review" {
		t.Fatalf("etiquetar review tras borrar = %q, %v", kind, err)
	}
	data, _ = store.GetCalibrationData(ctx, project.ID)
	found := false
	for _, a := range data.Aggregates {
		if a.DecisionType == "review" && a.Labeled == 1 && a.Total == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("review etiquetada no entró en calibración: %+v", data.Aggregates)
	}
}

func TestSecurityPermissionAuditsRetention(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	nowTime := time.Now().UTC()
	old := nowTime.Add(-400 * 24 * time.Hour)
	if err := store.SaveSecurityPermissionAudit(ctx, JevPermissionDecision{ID: "sec-old", RequestID: "old", Risk: "low", Probability: 0.95, CreatedAt: old}, "r", "s", "p1"); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSecurityPermissionAudit(ctx, JevPermissionDecision{ID: "sec-new", RequestID: "new", Risk: "low", Probability: 0.95, CreatedAt: nowTime}, "r", "s", "p1"); err != nil {
		t.Fatal(err)
	}
	purged, err := store.PurgeOldTelemetry(ctx, nowTime)
	if err != nil || purged.SecurityAudits != 1 {
		t.Fatalf("purga auditorías seguridad = %+v, %v", purged, err)
	}
	var count int
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_permission_audits`).Scan(&count)
	if count != 1 {
		t.Fatalf("retención dejó %d auditorías de seguridad", count)
	}
	var still string
	if err := store.db.QueryRowContext(ctx, `SELECT id FROM security_permission_audits`).Scan(&still); err != nil || still != "sec-new" {
		t.Fatalf("quedó %q, err=%v", still, err)
	}
}

func TestPermissionReplyClaimIsSingleUse(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const workers = 8
	var wg sync.WaitGroup
	results := make(chan bool, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := store.ClaimPermissionReply(ctx, "ses", "req", "worker")
			if err != nil {
				t.Errorf("claim: %v", err)
				return
			}
			results <- ok
		}()
	}
	wg.Wait()
	close(results)
	wins := 0
	for ok := range results {
		if ok {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("claims ganadores = %d, quería 1", wins)
	}
	if err := store.ReleasePermissionReply(ctx, "ses", "req"); err != nil {
		t.Fatal(err)
	}
	ok, err := store.ClaimPermissionReply(ctx, "ses", "req", "human")
	if err != nil || !ok {
		t.Fatalf("reclamo tras release = %v, %v", ok, err)
	}
}

func TestOldSnapshotWritersStillRejectAfterBarrier(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-time.Second)
	if err := store.SaveSecurityPermissionAudit(ctx, JevPermissionDecision{ID: "old", CreatedAt: old}, "r", "s", "p"); !errors.Is(err, ErrLearningBarrier) {
		t.Fatalf("security stale err = %v", err)
	}
	if err := store.SaveAssistantPermissionAudit(ctx, "p", JevPermissionDecision{ID: "old", CreatedAt: old}); !errors.Is(err, ErrLearningBarrier) {
		t.Fatalf("assistant stale err = %v", err)
	}
	if _, err := store.SavePlanReview(ctx, JevPlanReview{ID: "old", PlanID: "pl", ProjectID: "p", Question: "q", CreatedAt: old}); err != nil {
		t.Fatalf("review stale err = %v", err)
	}
}
