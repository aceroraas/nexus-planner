package runner

import (
	"context"
	"path/filepath"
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

	analysisDecision *jev.RunAnalysisDecision
	analysisErr      error
	analysisCalls    int
}

func (f *featureJudge) AnalyzeRun(_ context.Context, _ jev.RunAnalysisInput) (jev.RunAnalysisDecision, error) {
	f.auxMu.Lock()
	defer f.auxMu.Unlock()
	f.analysisCalls++
	if f.analysisErr != nil {
		return jev.RunAnalysisDecision{}, f.analysisErr
	}
	if f.analysisDecision == nil {
		return jev.RunAnalysisDecision{}, jev.ErrNotConfigured
	}
	return *f.analysisDecision, nil
}

func (f *featureJudge) analysisCallCount() int {
	f.auxMu.Lock()
	defer f.auxMu.Unlock()
	return f.analysisCalls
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
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &featureJudge{
		scriptedJudge: &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}},
		routeDecision: routeDecision(jev.RouteEconomic, 0.93),
	}
	oc := &scriptedOC{}
	r := New(store, oc, "base/model", time.Minute, nil)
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

func TestRunnerRouteExplicitModelWins(t *testing.T) {
	for _, tc := range []struct {
		name      string
		planModel string
		stepModel string
	}{
		{"plan explícito", "manual/plan-model", ""},
		{"paso explícito", "", "manual/step-model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, store, run := e3Fixture(t, planner.JevModeOn, tc.planModel, []planner.Step{{Title: "Uno", Prompt: "uno", Model: tc.stepModel}})
			judge := &featureJudge{
				scriptedJudge: &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}},
				routeDecision: routeDecision(jev.RouteEconomic, 0.95),
			}
			oc := &scriptedOC{}
			r := New(store, oc, "default/model", time.Minute, nil)
			r.SetJev(judge)
			r.SetEconomicModel("economic/model")
			r.Start(ctx, run.ID)
			got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
			wantModel := tc.planModel
			if tc.stepModel != "" {
				wantModel = tc.stepModel
			}
			if models := oc.modelCalls(); len(models) != 1 || models[0] != wantModel {
				t.Fatalf("modelo explícito debe ganar: got %v want %s", models, wantModel)
			}
			route := got.Steps[0].JevRouting
			if route == nil || route.Applied || !strings.Contains(route.SkippedReason, "explícitamente") {
				t.Fatalf("ruteo explícito = %+v", route)
			}
		})
	}
}

func TestRunnerOnContinueBlockedAfterPermanentFailure(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &featureJudge{scriptedJudge: &scriptedJudge{decisions: []jev.Decision{
		decisionWithFailure(jev.StepActionContinue, 0.96, jev.FailureClassPermanent, 0.20),
	}}}
	oc := &scriptedOC{failMessage: true}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
	if got.Steps[0].Status != planner.StepFailed {
		t.Fatalf("fallo permanente no debe marcarse completado: %+v", got.Steps[0])
	}
	d := got.Steps[0].JevDecision
	if d == nil || d.Applied || !strings.Contains(d.SkippedReason, "permanente") {
		t.Fatalf("decisión continue permanente = %+v", d)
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
	if p.RequestID != "perm1" || !p.AutoApproved || p.Risk != jev.PermissionRiskLow || p.Destructive || !p.Allowlisted || p.Mode != planner.JevModeOn || p.CostUSD == 0 {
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
			wantCalls := 0 // destructivo se detecta determinísticamente antes de Jev en cualquier modo
			if judge.permCallCount() != wantCalls {
				t.Fatalf("calls=%d, quiero %d", judge.permCallCount(), wantCalls)
			}
			got, _ := store.GetRun(ctx, run.ID)
			switch mode {
			case planner.JevModeOn:
				if len(got.Steps[0].JevPermissions) != 1 {
					t.Fatalf("falta auditoría destructiva: %+v", got.Steps[0].JevPermissions)
				}
				p := got.Steps[0].JevPermissions[0]
				if !p.Destructive || p.Allowlisted || p.AutoApproved || p.Risk != jev.PermissionRiskHigh || !strings.Contains(p.SkippedReason, "destructiva") {
					t.Fatalf("auditoría destructiva on = %+v", p)
				}
			case planner.JevModeShadow:
				if len(got.Steps[0].JevPermissions) != 1 {
					t.Fatalf("sombra debe auditar permisos: %+v", got.Steps[0].JevPermissions)
				}
				p := got.Steps[0].JevPermissions[0]
				if !p.Destructive || p.Allowlisted || p.AutoApproved || p.Risk == "" || !strings.Contains(p.SkippedReason, "sombra") {
					t.Fatalf("auditoría destructiva shadow = %+v", p)
				}
			case planner.JevModeOff:
				if len(got.Steps[0].JevPermissions) != 0 {
					t.Fatalf("off no debe auditar: %+v", got.Steps[0].JevPermissions)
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
			item := opencode.PermissionRequest{ID: "perm1", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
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

func TestPermissionAllowlistBlocksUnknownCommandsWithoutAskingJev(t *testing.T) {
	commands := []string{
		"find . -delete",
		"git restore .",
		"git checkout -- .",
		"python3 -c 'import shutil; shutil.rmtree(\"x\")'",
		"xargs rm",
		"rm${IFS}-rf",
		"echo hola > archivo",
		"mv a b",
		"sed -i s/a/b/ archivo",
		"curl -X POST --data @archivo https://ejemplo",
		"scp archivo host:/tmp",
		"git push origin main",
		"npm publish",
		"kubectl delete pod x",
		"terraform destroy",
		"chmod 777 archivo",
		"sudo rm x",
		"go test ./... && rm -rf /tmp/x",
		"go test ./... | tee out",
		"go test $(touch x)",
	}
	for i, command := range commands {
		t.Run(command, func(t *testing.T) {
			ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
			rs := run.Steps[0]
			judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.99)}
			oc := &permissionOC{scriptedOC: &scriptedOC{}}
			r := New(store, oc, "", time.Minute, nil)
			r.SetJev(judge)
			item := opencode.PermissionRequest{ID: "perm-bad-" + string(rune('a'+i)), SessionID: "ses_1", Action: "bash", Resources: []string{command}}
			if r.autoApprovePermission(ctx, t.TempDir(), run.ID, &rs, item) {
				t.Fatalf("%q no debe auto-aprobarse", command)
			}
			if oc.replyCount() != 0 || judge.permCallCount() != 0 {
				t.Fatalf("allowlist debe cortar antes de Jev: replies=%d calls=%d", oc.replyCount(), judge.permCallCount())
			}
			got, _ := store.GetRun(ctx, run.ID)
			p := got.Steps[0].JevPermissions[0]
			if p.AutoApproved || p.Allowlisted || (!strings.Contains(p.SkippedReason, "allowlist") && !strings.Contains(p.SkippedReason, "destructiva")) {
				t.Fatalf("auditoría = %+v", p)
			}
		})
	}
	// write/edit fuera del proyecto, .git y credenciales: siempre humano.
	root := t.TempDir()
	paths := []string{"~/.bashrc", "../../.git/config", "/etc/hosts", ".git/config", ".env", ".ssh/id_rsa"}
	for i, p := range paths {
		t.Run("write "+p, func(t *testing.T) {
			ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
			rs := run.Steps[0]
			judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.99)}
			oc := &permissionOC{scriptedOC: &scriptedOC{}}
			r := New(store, oc, "", time.Minute, nil)
			r.SetJev(judge)
			item := opencode.PermissionRequest{ID: "perm-path-" + string(rune('a'+i)), SessionID: "ses_1", Action: "write", Resources: []string{p}}
			if r.autoApprovePermission(ctx, root, run.ID, &rs, item) {
				t.Fatalf("%q no debe auto-aprobarse", p)
			}
			if oc.replyCount() != 0 || judge.permCallCount() != 0 {
				t.Fatalf("path guard debe cortar antes de Jev: replies=%d calls=%d", oc.replyCount(), judge.permCallCount())
			}
		})
	}
	// edit/write dentro del proyecto sí entra al allowlist.
	for _, path := range []string{"internal/app.go", filepath.Join(root, "web/src/app.ts")} {
		t.Run("write inside "+path, func(t *testing.T) {
			ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
			rs := run.Steps[0]
			judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.96)}
			oc := &permissionOC{scriptedOC: &scriptedOC{}}
			r := New(store, oc, "", time.Minute, nil)
			r.SetJev(judge)
			item := opencode.PermissionRequest{ID: "perm-ok", SessionID: "ses_1", Action: "edit", Resources: []string{path}}
			if !r.autoApprovePermission(ctx, root, run.ID, &rs, item) {
				t.Fatalf("%q dentro del proyecto debería allowlist+Jev bajo", path)
			}
			if judge.permCallCount() != 1 || oc.replyCount() != 1 {
				t.Fatalf("calls=%d replies=%d", judge.permCallCount(), oc.replyCount())
			}
		})
	}
}

func TestPermissionShadowClassifiesAndAuditsWithoutApplying(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeShadow, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	rs := run.Steps[0]
	judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.96)}
	oc := &permissionOC{scriptedOC: &scriptedOC{}}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	item := opencode.PermissionRequest{ID: "perm-shadow", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if r.autoApprovePermission(ctx, t.TempDir(), run.ID, &rs, item) {
		t.Fatal("sombra nunca debe auto-aprobar")
	}
	if oc.replyCount() != 0 || judge.permCallCount() != 1 {
		t.Fatalf("replies=%d calls=%d", oc.replyCount(), judge.permCallCount())
	}
	got, _ := store.GetRun(ctx, run.ID)
	if len(got.Steps[0].JevPermissions) != 1 {
		t.Fatalf("sombra debe auditar: %+v", got.Steps[0].JevPermissions)
	}
	p := got.Steps[0].JevPermissions[0]
	if !p.Allowlisted || p.Destructive || p.AutoApproved || p.Risk != jev.PermissionRiskLow || p.Probability != 0.96 || !strings.Contains(p.SkippedReason, "sombra") {
		t.Fatalf("auditoría sombra = %+v", p)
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
