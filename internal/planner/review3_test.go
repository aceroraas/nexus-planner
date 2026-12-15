package planner

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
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

func TestClearLearningPreservesAuditForActiveClaimAndDeletesAfterCompletion(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	claimed, err := store.ClaimPermissionReply(ctx, "ses_1", "req_active", "runner")
	if err != nil || !claimed {
		t.Fatalf("claim inicial = %v, %v", claimed, err)
	}
	sec := JevPermissionDecision{
		ID: "sec-active", RequestID: "req_active", SessionID: "ses_1", Mode: JevModeOn,
		Risk: "low", Probability: 0.96, Threshold: 0.9, ThresholdMet: true,
		Allowlisted: true, AutoApproved: true, CreatedAt: time.Now().UTC(),
	}
	if err := store.SaveSecurityPermissionAudit(ctx, sec, "r", "s", "p1"); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAssistantPermissionAudit(ctx, "p1", sec); err != nil {
		t.Fatal(err)
	}
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	var secCount, assistCount int
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_permission_audits WHERE id='sec-active'`).Scan(&secCount)
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM assistant_permission_audits WHERE id='sec-active'`).Scan(&assistCount)
	if secCount != 1 || assistCount != 1 {
		t.Fatalf("vaciado borró auditoría de claim activo: sec=%d assist=%d", secCount, assistCount)
	}
	// Rollback update of the preserved row must still work after the barrier.
	sec.AutoApproved = false
	if err := store.SaveSecurityPermissionAudit(ctx, sec, "r", "s", "p1"); err != nil {
		t.Fatalf("rollback sobre auditoría preservada: %v", err)
	}
	if err := store.MarkPermissionReplyCompleted(ctx, "ses_1", "req_active"); err != nil {
		t.Fatal(err)
	}
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_permission_audits WHERE id='sec-active'`).Scan(&secCount)
	_ = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM assistant_permission_audits WHERE id='sec-active'`).Scan(&assistCount)
	if secCount != 0 || assistCount != 0 {
		t.Fatalf("vaciado no borró auditorías completadas: sec=%d assist=%d", secCount, assistCount)
	}
}

func TestPermissionClaimExpiresForTakeoverAndOrphanOpenFrees(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := store.ClaimPermissionReply(ctx, "ses", "req", "runner")
	if err != nil || !ok {
		t.Fatalf("claim = %v %v", ok, err)
	}
	ok, err = store.ClaimPermissionReply(ctx, "ses", "req", "human")
	if err != nil || ok {
		t.Fatalf("claim concurrente = %v %v", ok, err)
	}
	// Simulate expiry of the orphan in-flight claim.
	old := time.Now().UTC().Add(-2 * PermissionClaimTTL)
	if _, err := store.db.ExecContext(ctx, `UPDATE permission_reply_claims SET claimed_at=? WHERE claim_key=?`, stamp(old), permissionClaimKey("ses", "req")); err != nil {
		t.Fatal(err)
	}
	ok, err = store.ClaimPermissionReply(ctx, "ses", "req", "human")
	if err != nil || !ok {
		t.Fatalf("takeover tras expiración = %v %v", ok, err)
	}
	if err := store.MarkPermissionReplyCompleted(ctx, "ses", "req"); err != nil {
		t.Fatal(err)
	}
	ok, err = store.ClaimPermissionReply(ctx, "ses", "req", "human")
	if err != nil || ok {
		t.Fatalf("claim completado no debe reclamarse = %v %v", ok, err)
	}
	// An active claim orphaned by a process crash is freed on reopen, while a
	// completed claim still blocks duplicates.
	ok, err = store.ClaimPermissionReply(ctx, "ses", "req_orphan", "assistant")
	if err != nil || !ok {
		t.Fatalf("claim orphan = %v %v", ok, err)
	}
	_ = store.Close()
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ok, err = store.ClaimPermissionReply(ctx, "ses", "req_orphan", "human")
	if err != nil || !ok {
		t.Fatalf("claim orphan tras reopen = %v %v", ok, err)
	}
}

func TestDestructiveAutoApprovalAtProbabilityZeroCountsInAggregate(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	if err := store.UpsertLearningDecision(ctx, LearningDecision{
		DecisionID: "destructive-p0", Type: "permission", ProjectID: "p1",
		Risk: "high", Destructive: true, AutoApproved: true, Applied: true,
		Probability: 0, Threshold: 0.9,
	}); err != nil {
		t.Fatal(err)
	}
	data, _ := store.GetCalibrationData(ctx, "p1")
	found := false
	for _, a := range data.Aggregates {
		if a.DecisionType == "permission" && a.DestructiveAutoApproved == 1 && a.Total == 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("destructivo auto-aprobado p=0 no contó: %+v", data.Aggregates)
	}
	// Updating it to not auto-approved removes the count via sign -1.
	if err := store.UpsertLearningDecision(ctx, LearningDecision{
		DecisionID: "destructive-p0", Type: "permission", ProjectID: "p1",
		Risk: "high", Destructive: true, AutoApproved: false, Probability: 0, Threshold: 0.9,
	}); err != nil {
		t.Fatal(err)
	}
	data, _ = store.GetCalibrationData(ctx, "p1")
	for _, a := range data.Aggregates {
		if a.DecisionType == "permission" && a.DestructiveAutoApproved != 0 {
			t.Fatalf("contador destructivo no volvió a cero: %+v", a)
		}
	}
}

func TestStaleSnapshotDoesNotEraseExplicitLabelOrMetrics(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	row := LearningDecision{
		DecisionID: "dec-labeled", Type: "step", ProjectID: "p1",
		Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Applied: true,
		Outcome: JevOutcomeIncorrect, OutcomeSource: JevOutcomeSourcePostHoc, OutcomeNote: "nota humana",
		LabeledAt: &[]time.Time{time.Now().UTC()}[0], Damaging: true,
		StepInputTokens: 12, StepCacheReadTokens: 5, StepCostUSD: 0.05,
	}
	if err := store.UpsertLearningDecision(ctx, row); err != nil {
		t.Fatal(err)
	}
	// A stale snapshot for the same identity arrives with no label/metrics.
	stale := LearningDecision{
		DecisionID: "dec-labeled", Type: "step", ProjectID: "p1",
		Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Applied: true,
	}
	if err := store.UpsertLearningDecision(ctx, stale); err != nil {
		t.Fatal(err)
	}
	got, ok, _ := store.LookupLearningDecision(ctx, "dec-labeled")
	if !ok || got.Outcome != JevOutcomeIncorrect || got.OutcomeSource != JevOutcomeSourcePostHoc || got.OutcomeNote != "nota humana" || !got.Damaging {
		t.Fatalf("snapshot stale borró etiqueta: %+v", got)
	}
	if got.StepInputTokens != 12 || got.StepCacheReadTokens != 5 || got.StepCostUSD != 0.05 {
		t.Fatalf("snapshot stale borró métricas: %+v", got)
	}
}

func TestStorageSanitizesAllLayersAtWrite(t *testing.T) {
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
	secretCommand := "token FOO_TOKEN=supersecreto123 y corrí rm -rf /tmp/secreto"
	row := LearningDecision{
		DecisionID: "row-raw", Type: "permission", ProjectID: project.ID, RunID: run.ID, StepID: run.Steps[0].ID, PlanID: plan.ID,
		Question: "¿Usar FOO_TOKEN=supersecreto123?", Options: map[string]string{"low": "api_key=optsecret"},
		Choice: "ghp_1234567890abcdefghij", Action: "curl -H 'Authorization: Bearer actionsecret'",
		Risk: "low", Probability: 0.95, Applied: true, Outcome: JevOutcomeIncorrect,
		FallbackReason: "whsec_1234567890abcdef y 123456789:AAHabcdefghijklmnopqrstuvwxyz1234567890",
		SkippedReason:  "PEM -----BEGIN PRIVATE KEY-----abcdtruncated",
		OutcomeNote:    secretCommand,
	}
	if err := store.UpsertLearningDecision(ctx, row); err != nil {
		t.Fatal(err)
	}
	review, err := store.SavePlanReview(ctx, JevPlanReview{
		PlanID: plan.ID, ProjectID: project.ID, Question: "¿FOO_TOKEN=supersecreto123?", Choice: "ghp_1234567890abcdefghij",
		Options: map[string]string{"low": "api_key=optsecret"}, FallbackReason: secretCommand,
		SkippedReason: "whsec_1234567890abcdef", OutcomeNote: secretCommand,
		Probability: 0.95, Threshold: 0.9, ThresholdMet: true, CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	assist := JevPermissionDecision{
		ID: "assist-raw", RequestID: "req-raw", SessionID: "ses", Mode: JevModeOn,
		Question: "¿FOO_TOKEN=supersecreto123?", Options: map[string]string{"low": "api_key=optsecret"},
		Action: "bash", Resources: []string{"rm -rf /tmp/secreto", "FOO_TOKEN=supersecreto123"},
		Risk: "low", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Allowlisted: true,
		FallbackReason: secretCommand, SkippedReason: "whsec_1234567890abcdef",
		OutcomeNote: secretCommand, CreatedAt: time.Now().UTC(),
	}
	if err := store.SaveAssistantPermissionAudit(ctx, project.ID, assist); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSecurityPermissionAudit(ctx, assist, run.ID, run.Steps[0].ID, project.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveRunAnalysis(ctx, run.ID, &JevAnalysis{
		ID: "analysis-raw", Mode: JevModeOn, Cause: "success", FallbackReason: secretCommand,
		SkippedReason: "whsec_1234567890abcdef", OutcomeNote: secretCommand, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	step := run.Steps[0]
	step.JevDecisions = []JevDecision{{ID: "embedded-raw", Mode: JevModeOn, Question: "¿FOO_TOKEN=supersecreto123?", Options: map[string]string{"low": "api_key=optsecret"}, Choice: "continue", Probability: 0.95, FallbackReason: secretCommand, OutcomeNote: secretCommand, CreatedAt: time.Now().UTC()}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	// Inspect raw DB columns/JSON; none may keep the raw secret/command.
	var learnedRaw, reviewRaw, assistRaw, analysisRaw, embeddedRaw string
	_ = store.db.QueryRowContext(ctx, `SELECT question || '|' || options || '|' || choice || '|' || action || '|' || fallback_reason || '|' || skipped_reason || '|' || outcome_note FROM jev_learning_outcomes WHERE decision_id='row-raw'`).Scan(&learnedRaw)
	_ = store.db.QueryRowContext(ctx, `SELECT record FROM telemetry_plan_reviews WHERE id=?`, review.ID).Scan(&reviewRaw)
	_ = store.db.QueryRowContext(ctx, `SELECT record FROM assistant_permission_audits WHERE id='assist-raw'`).Scan(&assistRaw)
	_ = store.db.QueryRowContext(ctx, `SELECT jev_analysis FROM runs WHERE id=?`, run.ID).Scan(&analysisRaw)
	_ = store.db.QueryRowContext(ctx, `SELECT jev_decision FROM run_steps WHERE id=?`, run.Steps[0].ID).Scan(&embeddedRaw)
	for name, raw := range map[string]string{
		"learning": learnedRaw, "review": reviewRaw, "assistant": assistRaw, "analysis": analysisRaw, "embedded": embeddedRaw,
	} {
		for _, forbidden := range []string{"supersecreto123", "optsecret", "ghp_1234567890", "actionsecret", "rm -rf", "/tmp/secreto", "whsec_1234567890", "AAHabcdefghijklmnopqrstuvwxyz", "PEM -----BEGIN", "BEGIN PRIVATE KEY"} {
			if strings.Contains(raw, forbidden) {
				t.Fatalf("%s guardó crudo %q: %s", name, forbidden, raw)
			}
		}
	}
}

func TestCanceledRunGateDoesNotPunishJevDecisions(t *testing.T) {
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
	step.Status = StepFailed
	step.Error = "cancelado"
	step.JevDecisions = []JevDecision{{
		ID: "dec-canceled-gate", Mode: JevModeOn, Choice: "human", Probability: 0.95,
		Threshold: 0.9, ThresholdMet: true, Applied: true, HumanDecision: "canceled",
		FailureClass: "permanent", FailureProbability: 0.93, FailureThresholdMet: true,
		CreatedAt: time.Now().UTC(),
	}}
	step.JevRouting = &JevRouting{ID: "route-canceled", Mode: JevModeOn, Choice: "strong", Probability: 0.95, Threshold: 0.9, ThresholdMet: true, Applied: true, CreatedAt: time.Now().UTC()}
	step.JevPermissions = []JevPermissionDecision{{
		ID: "perm-canceled", RequestID: "req-canceled", Mode: JevModeOn, Risk: "low", Probability: 0.95,
		Threshold: 0.9, ThresholdMet: true, Allowlisted: true, AutoApproved: true, CreatedAt: time.Now().UTC(),
	}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	_ = store.FinishRun(ctx, run.ID, RunCanceled, "cancelado")
	if err := store.ApplyRunOutcomes(ctx, run.ID, RunCanceled); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetRun(ctx, run.ID)
	d := got.Steps[0].JevDecision
	if d == nil || d.Outcome != "" || d.FailureOutcome != "" || d.RetryOutcome != "" {
		t.Fatalf("cancelación etiquetó decisión de Jev: %+v", d)
	}
	if r := got.Steps[0].JevRouting; r == nil || r.Outcome != "" {
		t.Fatalf("cancelación etiquetó ruteo: %+v", r)
	}
	if p := got.Steps[0].JevPermissions; len(p) != 1 || p[0].Outcome != "" || p[0].Damaging {
		t.Fatalf("cancelación etiquetó permiso auto-aprobado: %+v", p)
	}
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, got); err != nil {
		t.Fatal(err)
	}
	data, _ := store.GetCalibrationData(ctx, project.ID)
	for _, a := range data.Aggregates {
		if a.DecisionType == "permission" && (a.FalsePositives != 0 || a.Labeled != 0 || a.DamagingFalsePositives != 0) {
			t.Fatalf("cancelación castigó permiso como FP: %+v", a)
		}
	}
}
