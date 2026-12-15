package runner

import (
	"context"
	"testing"
	"time"

	"nexus/internal/jev"
	"nexus/internal/opencode"
	"nexus/internal/planner"
)

func TestRunnerTelemetryCapturesCacheAttemptsAndBaseline(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &featureJudge{
		scriptedJudge: &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}},
	}
	r := New(store, &scriptedOC{}, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	step := got.Steps[0]
	if step.CacheReadTokens != 5 || step.CacheWriteTokens != 2 || step.ReasoningTokens != 3 {
		t.Fatalf("cache/reasoning = %+v", step)
	}
	if step.Attempt != 1 || step.JevDecision == nil || step.JevDecision.Outcome != planner.JevOutcomeCorrect {
		t.Fatalf("paso/auditoría = %+v", step)
	}
	attempts, err := store.StepAttempts(ctx, run.ID)
	if err != nil || len(attempts) != 1 {
		t.Fatalf("attempts = %+v, %v", attempts, err)
	}
	a := attempts[0]
	if a.Attempt != 1 || a.Status != planner.StepCompleted || a.CacheReadTokens != 5 || a.CacheWriteTokens != 2 ||
		a.ReasoningTokens != 3 || a.InputTokens != 12 || a.OutputTokens != 7 {
		t.Fatalf("attempt = %+v", a)
	}
	plan, _ := store.GetPlan(ctx, run.PlanID)
	data, err := store.GetCalibrationData(ctx, plan.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	if data.Baseline == nil || data.Baseline.RunsCompleted != 1 || data.Baseline.StepsCompleted != 1 ||
		data.Baseline.CacheReadTokens != 5 || data.Baseline.CacheWriteTokens != 2 || data.Baseline.ReasoningTokens != 3 {
		t.Fatalf("baseline = %+v", data.Baseline)
	}
	foundStep := false
	for _, agg := range data.Aggregates {
		if agg.DecisionType == "step" && agg.Hits == 1 && agg.Total == 1 {
			foundStep = true
		}
	}
	if !foundStep {
		t.Fatalf("agregados de paso = %+v", data.Aggregates)
	}
	rows, err := store.ListLearningDecisions(ctx, plan.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	foundLinked := false
	for _, row := range rows {
		if row.Type == "step" && row.StepInputTokens == 12 && row.StepCacheReadTokens == 5 &&
			row.StepCacheWriteTokens == 2 && row.StepOutputTokens == 7 && row.StepReasoningTokens == 3 {
			foundLinked = true
		}
	}
	if !foundLinked {
		t.Fatalf("decisión no enlazada a tokens/caché del paso: %+v", rows)
	}
}

func TestRunnerTelemetryOffSkipsCollectionButKeepsPermissionSecurity(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	if _, err := store.SetTelemetryPreference(ctx, false); err != nil {
		t.Fatal(err)
	}
	judge := &featureJudge{
		scriptedJudge: &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}},
		routeDecision: routeDecision(jev.RouteEconomic, 0.93),
	}
	oc := &scriptedOC{}
	r := New(store, oc, "base/model", time.Minute, nil)
	r.SetJev(judge)
	r.SetEconomicModel("economic/model")
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	if judge.callCount() != 0 || judge.routeCallCount() != 0 || judge.analysisCallCount() != 0 {
		t.Fatalf("telemetría apagada no debe llamar a Jev para juicio/ruteo/análisis: step=%d route=%d analysis=%d",
			judge.callCount(), judge.routeCallCount(), judge.analysisCallCount())
	}
	if len(got.Steps[0].JevDecisions) != 0 || got.Steps[0].JevRouting != nil || got.JevAnalysis != nil {
		t.Fatalf("telemetría apagada no debe dejar auditoría de juicio/ruteo/análisis: %+v", got)
	}
	if got.Steps[0].CacheReadTokens != 0 || got.Steps[0].CacheWriteTokens != 0 || got.Steps[0].ReasoningTokens != 0 {
		t.Fatalf("telemetría apagada no debe guardar caché/reasoning nuevos: %+v", got.Steps[0])
	}
	if attempts, _ := store.StepAttempts(ctx, run.ID); len(attempts) != 0 {
		t.Fatalf("telemetría apagada no debe escribir step attempts: %+v", attempts)
	}
	plan, _ := store.GetPlan(ctx, run.PlanID)
	project, _ := store.GetProject(ctx, plan.ProjectID)
	data, _ := store.GetCalibrationData(ctx, plan.ProjectID)
	if len(data.Aggregates) != 0 || data.Baseline != nil {
		t.Fatalf("telemetría apagada no debe aprender ni baseline: %+v", data)
	}

	// Security permission audit survives with minimal fields and no outcome/cost/tokens.
	rs := got.Steps[0]
	permJudge := &featureJudge{
		scriptedJudge: &scriptedJudge{},
		permDecision:  permissionDecision(jev.PermissionRiskLow, 0.96),
	}
	permOC := &permissionOC{scriptedOC: &scriptedOC{}}
	r2 := New(store, permOC, "", time.Minute, nil)
	r2.SetJev(permJudge)
	item := opencode.PermissionRequest{ID: "perm-off", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if !r2.autoApprovePermission(ctx, project.Path, run.ID, &rs, item) {
		t.Fatal("en modo on el permiso allowlisted low sigue auto-aprobándose por seguridad")
	}
	if permJudge.permCallCount() != 1 {
		t.Fatalf("clasificación de seguridad debe seguir consultando a Jev: %d", permJudge.permCallCount())
	}
	after, _ := store.GetRun(ctx, run.ID)
	p := after.Steps[0].JevPermissions[len(after.Steps[0].JevPermissions)-1]
	if p.AutoApproved != true || p.Risk != jev.PermissionRiskLow || p.Probability != 0.96 ||
		p.CostUSD != 0 || p.InputTokens != 0 || p.OutputTokens != 0 || p.Outcome != "" || p.Damaging {
		t.Fatalf("auditoría mínima de seguridad = %+v", p)
	}
	sec, err := store.SecurityPermissionAudits(ctx, plan.ProjectID)
	if err != nil || len(sec) != 1 || !sec[0].AutoApproved || sec[0].CostUSD != 0 || sec[0].Outcome != "" {
		t.Fatalf("security audits = %+v, %v", sec, err)
	}
}

func TestRunnerHumanGateWaitRecordedAsTelemetryEvent(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionHuman, 0.95)}}
	r := New(store, &scriptedOC{}, "", time.Minute, nil)
	r.SetJev(judge)
	notified := make(chan struct{}, 1)
	r.SetNotifier(func(context.Context, string, string, string, string) { notified <- struct{}{} })
	r.Start(ctx, run.ID)
	select {
	case <-notified:
	case <-time.After(3 * time.Second):
		t.Fatal("no se notificó el pedido humano")
	}
	time.Sleep(25 * time.Millisecond)
	if !r.Approve(run.ID, run.Steps[0].ID, true) {
		t.Fatal("no había aprobación pendiente")
	}
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	if got.Steps[0].HumanWaitMS <= 0 || got.Steps[0].JevDecision == nil ||
		got.Steps[0].JevDecision.HumanDecision != "approved" || got.Steps[0].JevDecision.WaitMS <= 0 {
		t.Fatalf("espera humana = %+v", got.Steps[0])
	}
	plan, _ := store.GetPlan(ctx, run.PlanID)
	events, err := store.TelemetryEvents(ctx, plan.ProjectID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range events {
		if ev.Kind == "jev_human" && ev.Actor == "human" && ev.Decision == "approved" && ev.WaitMS > 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("eventos = %+v", events)
	}
}
