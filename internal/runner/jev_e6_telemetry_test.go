package runner

import (
	"context"
	"fmt"
	"sync"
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
	if attempts, _ := store.StepAttempts(ctx, run.ID); len(attempts) != 0 {
		t.Fatalf("la fila de intento se escribió antes del gate humano: %+v", attempts)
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

type varyingAttemptOC struct{ *scriptedOC }

func (f *varyingAttemptOC) Session(ctx context.Context, id string) (opencode.Session, error) {
	base, err := f.scriptedOC.Session(ctx, id)
	if err != nil {
		return base, err
	}
	if id == "ses_1" {
		base.Tokens = opencode.Tokens{Input: 100, Output: 20, Reasoning: 7, Cache: opencode.TokensCache{Read: 30, Write: 5}}
		base.Cost = 0.001
	} else {
		base.Tokens = opencode.Tokens{Input: 200, Output: 40, Reasoning: 14, Cache: opencode.TokensCache{Read: 60, Write: 10}}
		base.Cost = 0.002
	}
	return base, nil
}

type timingJudge struct {
	*featureJudge
	store  *planner.Store
	runID  string
	mu     sync.Mutex
	counts []int
}

func (j *timingJudge) JudgeStep(ctx context.Context, input jev.StepInput) (jev.Decision, error) {
	attempts, _ := j.store.StepAttempts(ctx, j.runID)
	j.mu.Lock()
	j.counts = append(j.counts, len(attempts))
	j.mu.Unlock()
	return j.featureJudge.scriptedJudge.JudgeStep(ctx, input)
}

func TestRunnerAttemptRowAfterJudgeAndPerAttemptMetrics(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &timingJudge{
		featureJudge: &featureJudge{scriptedJudge: &scriptedJudge{decisions: []jev.Decision{
			decisionWithFailure(jev.StepActionRetry, 0.96, jev.FailureClassTransient, 0.97),
			e3Decision(jev.StepActionContinue, 0.95),
		}}},
		store: store, runID: run.ID,
	}
	oc := &varyingAttemptOC{scriptedOC: &scriptedOC{failMessages: 1}}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	if len(judge.counts) != 2 || judge.counts[0] != 0 || judge.counts[1] != 1 {
		t.Fatalf("fila de intento visible durante el juicio: %v", judge.counts)
	}
	attempts, err := store.StepAttempts(ctx, run.ID)
	if err != nil || len(attempts) != 2 {
		t.Fatalf("attempts = %+v, %v", attempts, err)
	}
	if attempts[0].Attempt != 1 || attempts[0].InputTokens != 100 || attempts[0].CostUSD != 0.001 || attempts[0].Status != planner.StepFailed {
		t.Fatalf("attempt 1 = %+v", attempts[0])
	}
	if attempts[1].Attempt != 2 || attempts[1].InputTokens != 200 || attempts[1].CostUSD != 0.002 || attempts[1].Status != planner.StepCompleted {
		t.Fatalf("attempt 2 = %+v", attempts[1])
	}
	plan, _ := store.GetPlan(ctx, run.PlanID)
	rows, err := store.ListLearningDecisions(ctx, plan.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	byAttempt := map[int]planner.LearningDecision{}
	for _, row := range rows {
		if row.Type == "step" {
			byAttempt[row.Attempt] = row
		}
	}
	if byAttempt[1].StepInputTokens != 100 || byAttempt[1].StepCostUSD != 0.001 ||
		byAttempt[2].StepInputTokens != 200 || byAttempt[2].StepCostUSD != 0.002 {
		t.Fatalf("decisiones no enlazadas a su intento concreto: %+v", byAttempt)
	}
	if got.Steps[0].InputTokens != 200 {
		t.Fatalf("estado final del paso = %+v", got.Steps[0])
	}
}

func TestRunnerShadowTelemetryOffDoesNotCallJevForPermissions(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeShadow, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	if _, err := store.SetTelemetryPreference(ctx, false); err != nil {
		t.Fatal(err)
	}
	judge := &featureJudge{
		scriptedJudge: &scriptedJudge{},
		permDecision:  permissionDecision(jev.PermissionRiskLow, 0.96),
	}
	oc := &permissionOC{scriptedOC: &scriptedOC{}}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	rs := run.Steps[0]
	plan, _ := store.GetPlan(ctx, run.PlanID)
	item := opencode.PermissionRequest{ID: "perm-shadow-off", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if r.autoApprovePermission(ctx, plan.ProjectID, run.ID, &rs, item) {
		t.Fatal("sombra apagada no debe aplicar nada")
	}
	if judge.permCallCount() != 0 || oc.replyCount() != 0 {
		t.Fatalf("sombra con telemetría apagada llamó a Jev/respondió: calls=%d replies=%d", judge.permCallCount(), oc.replyCount())
	}
	sec, _ := store.SecurityPermissionAudits(ctx, plan.ProjectID)
	if len(sec) != 1 || sec[0].Action != "" || len(sec[0].Resources) != 0 || sec[0].AutoApproved {
		t.Fatalf("auditoría mínima sombra = %+v", sec)
	}
	if rows, _ := store.ListLearningDecisions(ctx, plan.ProjectID); len(rows) != 0 {
		t.Fatalf("sombra apagada no debe aprender: %+v", rows)
	}
}

type auditCheckPermissionOC struct {
	*scriptedOC
	store     *planner.Store
	projectID string
	checked   bool
	replyErr  error
}

func (o *auditCheckPermissionOC) ReplyPermission(ctx context.Context, _, _, _, _ string) error {
	if o.replyErr != nil {
		return o.replyErr
	}
	sec, err := o.store.SecurityPermissionAudits(ctx, o.projectID)
	if err != nil || len(sec) == 0 || !sec[0].AutoApproved {
		return fmt.Errorf("auditoría no persistida antes de responder: %+v %v", sec, err)
	}
	o.checked = true
	return nil
}

func TestRunnerAutoApprovalAuditsBeforeReplyAndRollsBackOnFailure(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	plan, _ := store.GetPlan(ctx, run.PlanID)
	judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.96)}
	oc := &auditCheckPermissionOC{scriptedOC: &scriptedOC{}, store: store, projectID: plan.ProjectID}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	rs := run.Steps[0]
	item := opencode.PermissionRequest{ID: "perm-audit-first", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if !r.autoApprovePermission(ctx, plan.ProjectID, run.ID, &rs, item) {
		t.Fatal("debería auto-aprobar")
	}
	if !oc.checked {
		t.Fatal("ReplyPermission no vio la auditoría persistida")
	}

	ctx2, store2, run2 := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	plan2, _ := store2.GetPlan(ctx2, run2.PlanID)
	judge2 := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.96)}
	oc2 := &auditCheckPermissionOC{scriptedOC: &scriptedOC{}, store: store2, projectID: plan2.ProjectID, replyErr: &opencode.HTTPError{Method: "POST", Path: "/reply", StatusCode: 400, Detail: "permiso inválido"}}
	r2 := New(store2, oc2, "", time.Minute, nil)
	r2.SetJev(judge2)
	rs2 := run2.Steps[0]
	item2 := opencode.PermissionRequest{ID: "perm-audit-fail", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if r2.autoApprovePermission(ctx2, plan2.ProjectID, run2.ID, &rs2, item2) {
		t.Fatal("si el reply falla no debe quedar auto-aprobado")
	}
	sec2, _ := store2.SecurityPermissionAudits(ctx2, plan2.ProjectID)
	if len(sec2) != 1 || sec2[0].AutoApproved || sec2[0].HumanDecision != "" {
		t.Fatalf("auditoría tras error de reply = %+v", sec2)
	}
	got2, _ := store2.GetRun(ctx2, run2.ID)
	if len(got2.Steps[0].JevPermissions) != 1 || got2.Steps[0].JevPermissions[0].AutoApproved {
		t.Fatalf("permiso embebido tras error = %+v", got2.Steps[0].JevPermissions)
	}
}

type waitPermissionOC struct {
	*permissionOC
	mu    sync.Mutex
	calls int
	item  opencode.PermissionRequest
	done  chan struct{}
}

func (o *waitPermissionOC) Permissions(context.Context, string) ([]opencode.PermissionRequest, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.calls++
	if o.calls == 1 {
		return []opencode.PermissionRequest{o.item}, nil
	}
	return nil, nil
}

func (o *waitPermissionOC) ReplyPermission(_ context.Context, _, _, _, _ string) error {
	select {
	case <-o.done:
	default:
		close(o.done)
	}
	return nil
}

func (o *waitPermissionOC) Wait(ctx context.Context, _ string) error {
	select {
	case <-o.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestWaitStepAutoApprovedPermissionHasNoPollingTickSpuriousWait(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	plan, _ := store.GetPlan(ctx, run.PlanID)
	judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.96)}
	oc := &waitPermissionOC{
		permissionOC: &permissionOC{scriptedOC: &scriptedOC{}},
		item:         opencode.PermissionRequest{ID: "perm-tick", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}},
		done:         make(chan struct{}),
	}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	oldInterval := permissionPollInterval
	permissionPollInterval = 10 * time.Millisecond
	defer func() { permissionPollInterval = oldInterval }()
	rs := run.Steps[0]
	rs.Attempt = 1
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := r.waitStep(waitCtx, "ses_1", plan.ProjectID, plan.ProjectID, run.ID, &rs); err != nil {
		t.Fatalf("waitStep: %v", err)
	}
	if rs.PermissionWaitMS != 0 {
		t.Fatalf("espera de permiso espuria por tick: %d ms", rs.PermissionWaitMS)
	}
	if !rs.JevPermissions[0].AutoApproved {
		t.Fatalf("permiso no auto-aprobado = %+v", rs.JevPermissions)
	}
}

type blockingWaitOC struct {
	*scriptedOC
	started chan struct{}
	once    sync.Once
}

func (f *blockingWaitOC) Wait(ctx context.Context, _ string) error {
	f.once.Do(func() { close(f.started) })
	<-ctx.Done()
	return ctx.Err()
}

func TestRunnerCancelPersistsAttemptAndDoesNotCountStepFailedInBaseline(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOff, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	oc := &blockingWaitOC{scriptedOC: &scriptedOC{}, started: make(chan struct{})}
	r := New(store, oc, "", time.Minute, nil)
	r.Start(ctx, run.ID)
	select {
	case <-oc.started:
	case <-time.After(3 * time.Second):
		t.Fatal("el run no llegó a esperar a opencode")
	}
	r.Cancel(run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCanceled)
	if got.Steps[0].Status != planner.StepFailed || got.Steps[0].Error != "cancelado" {
		t.Fatalf("paso cancelado = %+v", got.Steps[0])
	}
	attempts, err := store.StepAttempts(ctx, run.ID)
	if err != nil || len(attempts) != 1 {
		t.Fatalf("cancelar perdió la fila de intento: %+v, %v", attempts, err)
	}
	plan, _ := store.GetPlan(ctx, run.PlanID)
	data, err := store.GetCalibrationData(ctx, plan.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	if data.Baseline == nil || data.Baseline.RunsCanceled != 1 || data.Baseline.StepsFailed != 0 || data.Baseline.StepsTotal != 1 {
		t.Fatalf("baseline contó mal un run cancelado: %+v", data.Baseline)
	}
}

type releasableWaitOC struct {
	*scriptedOC
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (f *releasableWaitOC) Wait(ctx context.Context, _ string) error {
	f.once.Do(func() { close(f.started) })
	select {
	case <-f.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestRunnerInFlightClearLearningLearnsNewDecisionFull(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}}
	oc := &releasableWaitOC{scriptedOC: &scriptedOC{}, started: make(chan struct{}), release: make(chan struct{})}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	select {
	case <-oc.started:
	case <-time.After(3 * time.Second):
		t.Fatal("el run no llegó a esperar a opencode")
	}
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	close(oc.release)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	if len(got.Steps[0].JevDecisions) != 1 || got.Steps[0].JevDecision == nil {
		t.Fatalf("decisión nueva post-vaciado debía persistir una vez: %+v", got.Steps[0])
	}
	plan, _ := store.GetPlan(ctx, run.PlanID)
	rows, _ := store.ListLearningDecisions(ctx, plan.ProjectID)
	data, _ := store.GetCalibrationData(ctx, plan.ProjectID)
	foundFull := false
	for _, row := range rows {
		if row.Type == "step" && row.RunID == run.ID && row.StepID == got.Steps[0].ID && row.PlanID != "" && row.StepInputTokens == 12 && row.StepCacheReadTokens == 5 {
			foundFull = true
		}
	}
	if !foundFull {
		t.Fatalf("decisión nueva post-vaciado aprendió degradada: rows=%+v", rows)
	}
	if len(data.Aggregates) == 0 || data.Baseline != nil {
		t.Fatalf("aprendizaje nuevo/baseline tras vaciado = aggregates=%+v baseline=%+v", data.Aggregates, data.Baseline)
	}
	if attempts, _ := store.StepAttempts(ctx, run.ID); len(attempts) == 0 {
		t.Fatal("el intento del run post-vaciado debe seguir en registros simples")
	}
}

type blockingPermJudge struct {
	*scriptedJudge
	decision jev.PermissionDecision
	entered  chan struct{}
	release  chan struct{}
	once     sync.Once
}

func (j *blockingPermJudge) JudgePermission(context.Context, jev.PermissionInput) (jev.PermissionDecision, error) {
	j.once.Do(func() { close(j.entered) })
	<-j.release
	return j.decision, nil
}

func TestRunnerAutoApprovalFailsClosedWhenLearningBarrierRejectsAudit(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	plan, _ := store.GetPlan(ctx, run.PlanID)
	judge := &blockingPermJudge{
		scriptedJudge: &scriptedJudge{},
		decision:      permissionDecision(jev.PermissionRiskLow, 0.96),
		entered:       make(chan struct{}),
		release:       make(chan struct{}),
	}
	oc := &permissionOC{scriptedOC: &scriptedOC{}}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	rs := run.Steps[0]
	item := opencode.PermissionRequest{ID: "perm-clear-during-judge", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	result := make(chan bool, 1)
	go func() { result <- r.autoApprovePermission(ctx, plan.ProjectID, run.ID, &rs, item) }()
	select {
	case <-judge.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("el juicio no empezó")
	}
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	close(judge.release)
	approved := <-result
	if approved {
		t.Fatal("no debe auto-aprobar si la auditoría no se pudo persistir")
	}
	if oc.replyCount() != 0 {
		t.Fatalf("respondió opencode sin auditoría: %d", oc.replyCount())
	}
	sec, _ := store.SecurityPermissionAudits(ctx, plan.ProjectID)
	if len(sec) != 0 {
		t.Fatalf("auditoría no debía persistir tras barrera: %+v", sec)
	}
	if got, _ := store.GetRun(ctx, run.ID); len(got.Steps[0].JevPermissions) != 0 {
		t.Fatalf("quedó aprobación fantasma embebida: %+v", got.Steps[0].JevPermissions)
	}
}

func TestRunnerAutoApprovalClaimPreventsDoubleReply(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	plan, _ := store.GetPlan(ctx, run.PlanID)
	judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.96)}
	oc := &permissionOC{scriptedOC: &scriptedOC{}}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	rs := run.Steps[0]
	item := opencode.PermissionRequest{ID: "perm-claim-once", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		step := rs
		go func() {
			defer wg.Done()
			r.autoApprovePermission(ctx, plan.ProjectID, run.ID, &step, item)
		}()
	}
	wg.Wait()
	if oc.replyCount() != 1 {
		t.Fatalf("doble respuesta sin claim: replies=%d", oc.replyCount())
	}
	sec, _ := store.SecurityPermissionAudits(ctx, plan.ProjectID)
	approved := 0
	for _, rec := range sec {
		if rec.AutoApproved {
			approved++
		}
	}
	if approved != 1 {
		t.Fatalf("auditorías auto-aprobadas = %d: %+v", approved, sec)
	}
}

func TestRunnerHumanGateCancelRecordsEventAndNotRejection(t *testing.T) {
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
	r.Cancel(run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCanceled)
	if got.Steps[0].JevDecision == nil || got.Steps[0].JevDecision.HumanDecision == "rejected" || got.Steps[0].JevDecision.Outcome != "" {
		t.Fatalf("cancelación marcada como rechazo/incorrecta: %+v", got.Steps[0].JevDecision)
	}
	plan, _ := store.GetPlan(ctx, run.PlanID)
	events, err := store.TelemetryEvents(ctx, plan.ProjectID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundCanceled := false
	for _, ev := range events {
		if ev.Kind == "jev_human" && ev.Decision == "rejected" {
			t.Fatalf("evento de gate cancelado marcado rechazado: %+v", ev)
		}
		if ev.Kind == "jev_human" && ev.Decision == "canceled" {
			foundCanceled = true
		}
	}
	if !foundCanceled {
		t.Fatalf("cancelación en gate perdió evento: %+v", events)
	}
}

type clearDuringReplyOC struct {
	*permissionOC
	store *planner.Store
	err   error
}

func (o *clearDuringReplyOC) ReplyPermission(ctx context.Context, sessionID, requestID, decision, message string) error {
	_ = o.permissionOC.ReplyPermission(ctx, sessionID, requestID, decision, message)
	if clearErr := o.store.ClearLearning(ctx); clearErr != nil {
		return clearErr
	}
	return o.err
}

func TestRunnerClearLearningDuringReplyKeepsAutoApprovalAudit(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	plan, _ := store.GetPlan(ctx, run.PlanID)
	judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.96)}
	oc := &clearDuringReplyOC{permissionOC: &permissionOC{scriptedOC: &scriptedOC{}}, store: store}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	rs := run.Steps[0]
	item := opencode.PermissionRequest{ID: "perm-clear-reply", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if !r.autoApprovePermission(ctx, plan.ProjectID, run.ID, &rs, item) {
		t.Fatal("debería auto-aprobar con reply exitoso")
	}
	sec, _ := store.SecurityPermissionAudits(ctx, plan.ProjectID)
	found := false
	for _, rec := range sec {
		if rec.ID != "" && rec.RequestID == item.ID && rec.AutoApproved {
			found = true
		}
	}
	if !found {
		t.Fatalf("vaciado entre auditoría y reply dejó auto-aprobación sin rastro: %+v", sec)
	}
	// Claim should be completed, so a later wipe can delete the audit.
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	if sec, _ := store.SecurityPermissionAudits(ctx, plan.ProjectID); len(sec) != 0 {
		t.Fatalf("claim completado debía permitir borrar auditoría: %+v", sec)
	}
}

func TestRunnerClearLearningDuringFailedReplyRollsBackGhostAudit(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	plan, _ := store.GetPlan(ctx, run.PlanID)
	judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.96)}
	oc := &clearDuringReplyOC{permissionOC: &permissionOC{scriptedOC: &scriptedOC{}}, store: store, err: &opencode.HTTPError{Method: "POST", Path: "/reply", StatusCode: 400, Detail: "permiso inválido"}}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	rs := run.Steps[0]
	item := opencode.PermissionRequest{ID: "perm-clear-reply-fail", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if r.autoApprovePermission(ctx, plan.ProjectID, run.ID, &rs, item) {
		t.Fatal("reply fallido no debe quedar aprobado")
	}
	sec, _ := store.SecurityPermissionAudits(ctx, plan.ProjectID)
	for _, rec := range sec {
		if rec.RequestID == item.ID && rec.AutoApproved {
			t.Fatalf("quedó auditoría fantasma AutoApproved: %+v", rec)
		}
	}
	// Claim was released; a human can resolve it now.
	ok, err := store.ClaimPermissionReply(ctx, item.SessionID, item.ID, "human")
	if err != nil || !ok {
		t.Fatalf("claim huérfano tras reply fallido = %v %v", ok, err)
	}
}

func TestRunnerAmbiguousPermissionReplyKeepsTraceAndClaim(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	plan, _ := store.GetPlan(ctx, run.PlanID)
	judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.96)}
	oc := &permissionOC{scriptedOC: &scriptedOC{}, replyErr: &opencode.HTTPError{Method: "POST", Path: "/reply", StatusCode: 503, Detail: "no disponible"}}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	rs := run.Steps[0]
	item := opencode.PermissionRequest{ID: "perm-ambiguous", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if r.autoApprovePermission(ctx, plan.ProjectID, run.ID, &rs, item) {
		t.Fatal("reply ambiguo no debe reportar auto-aprobado")
	}
	sec, _ := store.SecurityPermissionAudits(ctx, plan.ProjectID)
	if len(sec) != 1 || !sec[0].AutoApproved || sec[0].HumanDecision != "" {
		t.Fatalf("reply ambiguo borró la traza de auto-aprobación: %+v", sec)
	}
	got, _ := store.GetRun(ctx, run.ID)
	if len(got.Steps[0].JevPermissions) != 1 || !got.Steps[0].JevPermissions[0].AutoApproved {
		t.Fatalf("permiso embebido perdió la traza: %+v", got.Steps[0].JevPermissions)
	}
	owner, active, expired, err := store.PermissionClaimState(ctx, item.SessionID, item.ID)
	if err != nil || !active || expired || owner == "" {
		t.Fatalf("claim ambiguo liberado antes del lease: owner=%q active=%v expired=%v err=%v", owner, active, expired, err)
	}
	if ok, _ := store.ClaimPermissionReply(ctx, item.SessionID, item.ID, planner.NewPermissionClaimOwner("human")); ok {
		t.Fatal("un humano pudo reclamar mientras el reply ambiguo seguía incierto")
	}
}

func TestRunnerDefinitivePermissionReplyRollsBackAndReleasesClaim(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	plan, _ := store.GetPlan(ctx, run.PlanID)
	judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.96)}
	oc := &permissionOC{scriptedOC: &scriptedOC{}, replyErr: &opencode.HTTPError{Method: "POST", Path: "/reply", StatusCode: 400, Detail: "inválido"}}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	rs := run.Steps[0]
	item := opencode.PermissionRequest{ID: "perm-definitive", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if r.autoApprovePermission(ctx, plan.ProjectID, run.ID, &rs, item) {
		t.Fatal("reply 400 no debe auto-aprobar")
	}
	sec, _ := store.SecurityPermissionAudits(ctx, plan.ProjectID)
	if len(sec) != 1 || sec[0].AutoApproved || sec[0].HumanDecision != "" {
		t.Fatalf("auditoría tras 400 = %+v", sec)
	}
	got, _ := store.GetRun(ctx, run.ID)
	if len(got.Steps[0].JevPermissions) != 1 || got.Steps[0].JevPermissions[0].AutoApproved {
		t.Fatalf("permiso embebido tras 400 = %+v", got.Steps[0].JevPermissions)
	}
	if ok, err := store.ClaimPermissionReply(ctx, item.SessionID, item.ID, planner.NewPermissionClaimOwner("human")); err != nil || !ok {
		t.Fatalf("claim no liberado tras 400: %v %v", ok, err)
	}
}
