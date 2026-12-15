package runner

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"nexus/internal/jev"
	"nexus/internal/opencode"
	"nexus/internal/planner"
)

type featureJudge struct {
	*scriptedJudge

	auxMu         sync.Mutex
	routeDecision jev.RouteDecision
	routeErr      error
	routeCalls    int
	permDecision  jev.PermissionDecision
	permErr       error
	permCalls     int
}

func (f *featureJudge) JudgeRoute(_ context.Context, _ jev.RouteInput) (jev.RouteDecision, error) {
	f.auxMu.Lock()
	defer f.auxMu.Unlock()
	f.routeCalls++
	return f.routeDecision, f.routeErr
}

func (f *featureJudge) JudgePermission(_ context.Context, _ jev.PermissionInput) (jev.PermissionDecision, error) {
	f.auxMu.Lock()
	defer f.auxMu.Unlock()
	f.permCalls++
	return f.permDecision, f.permErr
}

func (f *featureJudge) routeCallCount() int {
	f.auxMu.Lock()
	defer f.auxMu.Unlock()
	return f.routeCalls
}

func (f *featureJudge) permCallCount() int {
	f.auxMu.Lock()
	defer f.auxMu.Unlock()
	return f.permCalls
}

type permissionOC struct {
	*scriptedOC
	mu       sync.Mutex
	replies  []string
	replyErr error
}

func (p *permissionOC) ReplyPermission(_ context.Context, sessionID, requestID, decision, _ string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.replies = append(p.replies, sessionID+":"+requestID+":"+decision)
	return p.replyErr
}

func (p *permissionOC) replyCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.replies)
}

func routeDecision(choice string, probability float64) jev.RouteDecision {
	return jev.RouteDecision{
		Question: jev.RouteQuestion, Options: jev.RouteCriteria(),
		Choice: choice, Probability: probability,
		Probabilities: map[string]float64{choice: probability},
		Threshold:     0.90, ThresholdMet: probability >= 0.90,
		Model: jev.ModelOpenRouterJev, ModelUsed: "typesafe/jev-1.14-20261014",
		Usage: jev.Usage{InputTokens: 80, Cost: 0.000005}, LatencyMS: 6,
	}
}

func permissionDecision(risk string, probability float64) jev.PermissionDecision {
	return jev.PermissionDecision{
		Question: jev.PermissionQuestion, Options: jev.PermissionCriteria(),
		Risk: risk, Probability: probability,
		Probabilities: map[string]float64{risk: probability},
		Threshold:     0.90, ThresholdMet: probability >= 0.90,
		Model: jev.ModelOpenRouterJev, ModelUsed: "typesafe/jev-1.14-20261014",
		Usage: jev.Usage{InputTokens: 50, Cost: 0.000003}, LatencyMS: 4,
	}
}

func decisionWithFailure(choice string, probability float64, failureClass string, failureProb float64) jev.Decision {
	d := e3Decision(choice, probability)
	d.FailureClass = failureClass
	d.FailureProbability = failureProb
	d.FailureThresholdMet = failureClass == jev.FailureClassTransient
	return d
}

func TestRunnerOnRetriesTransientFailureAndCompletes(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &featureJudge{scriptedJudge: &scriptedJudge{decisions: []jev.Decision{
		decisionWithFailure(jev.StepActionRetry, 0.96, jev.FailureClassTransient, 0.97),
		e3Decision(jev.StepActionContinue, 0.95),
	}}}
	oc := &scriptedOC{failMessages: 1}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	if len(oc.modelCalls()) != 2 {
		t.Fatalf("intentos = %d, quiero 2", len(oc.modelCalls()))
	}
	if len(got.Steps[0].JevDecisions) != 2 {
		t.Fatalf("decisiones = %+v", got.Steps[0].JevDecisions)
	}
	d := got.Steps[0].JevDecisions[0]
	if !d.Applied || d.Choice != jev.StepActionRetry || d.FailureClass != jev.FailureClassTransient || !d.FailureThresholdMet {
		t.Fatalf("decisión transitoria = %+v", d)
	}
	if !got.Steps[0].JevDecisions[1].Applied {
		t.Fatalf("continuación = %+v", got.Steps[0].JevDecisions[1])
	}
}

func TestRunnerOnBlocksRetryOnPermanentFailure(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &featureJudge{scriptedJudge: &scriptedJudge{decisions: []jev.Decision{
		decisionWithFailure(jev.StepActionRetry, 0.96, jev.FailureClassPermanent, 0.20),
	}}}
	oc := &scriptedOC{failMessage: true}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
	if len(oc.modelCalls()) != 1 {
		t.Fatalf("fallo permanente no debe reintentar: %v", oc.modelCalls())
	}
	d := got.Steps[0].JevDecision
	if d == nil || d.Applied || d.FailureClass != jev.FailureClassPermanent || !strings.Contains(d.SkippedReason, "permanente") {
		t.Fatalf("decisión = %+v", d)
	}
}

func TestRunnerOnBlocksRetryWithoutFailureClassification(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	unknown := e3Decision(jev.StepActionRetry, 0.96)
	unknown.FailureClass = ""
	unknown.FailureThresholdMet = false
	judge := &featureJudge{scriptedJudge: &scriptedJudge{decisions: []jev.Decision{unknown}}}
	oc := &scriptedOC{failMessage: true}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
	if len(oc.modelCalls()) != 1 || len(got.Steps[0].JevDecisions) != 1 {
		t.Fatalf("sin clasificación no debe reintentar: models=%v decisions=%+v", oc.modelCalls(), got.Steps[0].JevDecisions)
	}
	if !strings.Contains(got.Steps[0].JevDecision.SkippedReason, "sin clasificación") {
		t.Fatalf("reason = %q", got.Steps[0].JevDecision.SkippedReason)
	}
}

func TestRunnerOnRoutesToEconomicModel(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "base/model", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &featureJudge{
		scriptedJudge: &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}},
		routeDecision: routeDecision(jev.RouteEconomic, 0.93),
	}
	oc := &scriptedOC{}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.SetEconomicModel("economic/model")
	r.SetStrongModel("strong/model")
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	models := oc.modelCalls()
	if len(models) != 1 || models[0] != "economic/model" {
		t.Fatalf("modelos usados = %v", models)
	}
	route := got.Steps[0].JevRouting
	if route == nil || !route.Applied || route.Choice != jev.RouteEconomic || route.RoutedModel != "economic/model" ||
		route.PreviousModel != "base/model" || !route.ThresholdMet || route.Mode != planner.JevModeOn {
		t.Fatalf("ruteo = %+v", route)
	}
}

func TestRunnerShadowRouteOnlySuggestsWithoutChangingModel(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeShadow, "base/model", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &featureJudge{
		scriptedJudge: &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}},
		routeDecision: routeDecision(jev.RouteStrong, 0.94),
	}
	oc := &scriptedOC{}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.SetStrongModel("strong/model")
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	models := oc.modelCalls()
	if len(models) != 1 || models[0] != "base/model" {
		t.Fatalf("sombra no debe cambiar modelo: %v", models)
	}
	route := got.Steps[0].JevRouting
	if route == nil || route.Applied || route.Choice != jev.RouteStrong || route.RoutedModel != "strong/model" ||
		!strings.Contains(route.SkippedReason, "sombra") {
		t.Fatalf("ruteo sombra = %+v", route)
	}
}

func TestRunnerRouteBelowThresholdAndFallback(t *testing.T) {
	t.Run("debajo umbral", func(t *testing.T) {
		ctx, store, run := e3Fixture(t, planner.JevModeOn, "base/model", []planner.Step{{Title: "Uno", Prompt: "uno"}})
		judge := &featureJudge{
			scriptedJudge: &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}},
			routeDecision: routeDecision(jev.RouteStrong, 0.40),
		}
		oc := &scriptedOC{}
		r := New(store, oc, "", time.Minute, nil)
		r.SetJev(judge)
		r.SetStrongModel("strong/model")
		r.Start(ctx, run.ID)
		got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
		if models := oc.modelCalls(); len(models) != 1 || models[0] != "base/model" {
			t.Fatalf("modelo debajo umbral = %v", models)
		}
		route := got.Steps[0].JevRouting
		if route == nil || route.Applied || !strings.Contains(route.SkippedReason, "debajo del umbral") {
			t.Fatalf("ruteo debajo umbral = %+v", route)
		}
	})
	t.Run("fallback", func(t *testing.T) {
		ctx, store, run := e3Fixture(t, planner.JevModeOn, "base/model", []planner.Step{{Title: "Uno", Prompt: "uno"}})
		judge := &featureJudge{
			scriptedJudge: &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}},
			routeErr:      &jev.ProviderError{Kind: jev.StatusUnreachable, Detail: "timeout de 2s"},
		}
		oc := &scriptedOC{}
		r := New(store, oc, "", time.Minute, nil)
		r.SetJev(judge)
		r.SetStrongModel("strong/model")
		r.Start(ctx, run.ID)
		got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
		if models := oc.modelCalls(); len(models) != 1 || models[0] != "base/model" {
			t.Fatalf("modelo fallback = %v", models)
		}
		route := got.Steps[0].JevRouting
		if route == nil || route.Applied || !route.Fallback || route.FallbackReason != "No se pudo conectar con Jev" {
			t.Fatalf("ruteo fallback = %+v", route)
		}
	})
}

func TestPermissionLowRiskAutoApprovesOnce(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	rs := run.Steps[0]
	judge := &featureJudge{
		scriptedJudge: &scriptedJudge{},
		permDecision:  permissionDecision(jev.PermissionRiskLow, 0.96),
	}
	oc := &permissionOC{scriptedOC: &scriptedOC{}}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	item := opencode.PermissionRequest{ID: "perm1", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if !r.autoApprovePermission(ctx, "p", run.ID, &rs, item) {
		t.Fatal("riesgo bajo debería auto-aprobarse")
	}
	if oc.replyCount() != 1 || oc.replies[0] != "ses_1:perm1:once" || judge.permCallCount() != 1 {
		t.Fatalf("replies=%v calls=%d", oc.replies, judge.permCallCount())
	}
	got, err := store.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Steps[0].JevPermissions) != 1 {
		t.Fatalf("auditoría permisos = %+v", got.Steps[0].JevPermissions)
	}
	p := got.Steps[0].JevPermissions[0]
	if p.RequestID != "perm1" || !p.AutoApproved || p.Risk != jev.PermissionRiskLow || p.Destructive || p.Mode != planner.JevModeOn || p.CostUSD == 0 {
		t.Fatalf("permiso auditado = %+v", p)
	}
}

func TestPermissionDestructiveNeverAutoApprovedInAnyMode(t *testing.T) {
	for _, mode := range []string{planner.JevModeOn, planner.JevModeShadow, planner.JevModeOff} {
		t.Run("modo "+mode, func(t *testing.T) {
			ctx, store, run := e3Fixture(t, mode, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
			rs := run.Steps[0]
			judge := &featureJudge{
				scriptedJudge: &scriptedJudge{},
				permDecision:  permissionDecision(jev.PermissionRiskLow, 0.99),
			}
			oc := &permissionOC{scriptedOC: &scriptedOC{}}
			r := New(store, oc, "", time.Minute, nil)
			r.SetJev(judge)
			item := opencode.PermissionRequest{ID: "perm-d", SessionID: "ses_1", Action: "bash", Resources: []string{"rm -rf /tmp/datos"}}
			if r.autoApprovePermission(ctx, "p", run.ID, &rs, item) {
				t.Fatal("un permiso destructivo nunca debe auto-aprobarse")
			}
			if oc.replyCount() != 0 {
				t.Fatalf("respondió opencode con %v", oc.replies)
			}
			if judge.permCallCount() != 0 {
				t.Fatalf("el guard destructivo no debe depender de Jev: calls=%d", judge.permCallCount())
			}
			got, _ := store.GetRun(ctx, run.ID)
			if mode == planner.JevModeOn {
				if len(got.Steps[0].JevPermissions) != 1 {
					t.Fatalf("falta auditoría destructiva: %+v", got.Steps[0].JevPermissions)
				}
				p := got.Steps[0].JevPermissions[0]
				if !p.Destructive || p.AutoApproved || p.Risk != jev.PermissionRiskHigh || !strings.Contains(p.SkippedReason, "destructiva") {
					t.Fatalf("auditoría destructiva = %+v", p)
				}
			}
		})
	}
}

func TestPermissionDubiousHighAndBelowThresholdGoToHuman(t *testing.T) {
	cases := []struct {
		name string
		risk string
		prob float64
		want string
	}{
		{"dudoso", jev.PermissionRiskDubious, 0.96, "dudoso"},
		{"alto", jev.PermissionRiskHigh, 0.96, "alto"},
		{"bajo umbral", jev.PermissionRiskLow, 0.40, "debajo del umbral"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
			rs := run.Steps[0]
			judge := &featureJudge{
				scriptedJudge: &scriptedJudge{},
				permDecision:  permissionDecision(tc.risk, tc.prob),
			}
			oc := &permissionOC{scriptedOC: &scriptedOC{}}
			r := New(store, oc, "", time.Minute, nil)
			r.SetJev(judge)
			item := opencode.PermissionRequest{ID: "perm1", SessionID: "ses_1", Action: "bash", Resources: []string{"docker build ."}}
			if r.autoApprovePermission(ctx, "p", run.ID, &rs, item) {
				t.Fatal("debía quedar para humano")
			}
			if oc.replyCount() != 0 || judge.permCallCount() != 1 {
				t.Fatalf("replies=%d calls=%d", oc.replyCount(), judge.permCallCount())
			}
			got, _ := store.GetRun(ctx, run.ID)
			p := got.Steps[0].JevPermissions[0]
			if p.AutoApproved || !strings.Contains(p.SkippedReason, tc.want) {
				t.Fatalf("auditoría = %+v", p)
			}
		})
	}
}

func TestPermissionJevFallbackGoesToHuman(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	rs := run.Steps[0]
	judge := &featureJudge{
		scriptedJudge: &scriptedJudge{},
		permErr:       &jev.ProviderError{Kind: jev.StatusUnreachable, Detail: "timeout de 2s"},
	}
	oc := &permissionOC{scriptedOC: &scriptedOC{}}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	item := opencode.PermissionRequest{ID: "perm1", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if r.autoApprovePermission(ctx, "p", run.ID, &rs, item) {
		t.Fatal("fallback debe ir a humano")
	}
	if oc.replyCount() != 0 {
		t.Fatalf("replies = %v", oc.replies)
	}
	got, _ := store.GetRun(ctx, run.ID)
	p := got.Steps[0].JevPermissions[0]
	if p.AutoApproved || !p.Fallback || p.FallbackReason != "No se pudo conectar con Jev" {
		t.Fatalf("auditoría fallback = %+v", p)
	}
}
