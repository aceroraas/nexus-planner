package runner

import (
	"testing"
	"time"

	"nexus/internal/jev"
	"nexus/internal/planner"
)

func runAnalysisDecision(cause, adjust, retry string, probability float64) *jev.RunAnalysisDecision {
	return &jev.RunAnalysisDecision{
		Cause: cause, CauseProbability: probability, CauseProbabilities: map[string]float64{cause: probability},
		PlanAdjustment: adjust, PlanAdjustmentProbability: probability, PlanAdjustmentProbabilities: map[string]float64{adjust: probability},
		RetryRecommendation: retry, RetryProbability: probability, RetryProbabilities: map[string]float64{retry: probability},
		WeakStep: jev.AnalysisWeakNone, WeakStepProbability: probability, WeakStepProbabilities: map[string]float64{jev.AnalysisWeakNone: probability},
		WeakStepIndex: -1, WeakStepTitle: "Ninguno", Threshold: 0.90, ThresholdMet: probability >= 0.90,
		Model: jev.ModelOpenRouterJev, ModelUsed: "typesafe/jev-1.14-20261014",
		Usage: jev.Usage{InputTokens: 100, Cost: 0.00002}, LatencyMS: 5,
	}
}

func TestRunnerFinalizesOutcomesAndReplacesLLMAnalysisInOn(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &featureJudge{
		scriptedJudge:    &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}},
		routeDecision:    routeDecision(jev.RouteEconomic, 0.93),
		analysisDecision: runAnalysisDecision("success", "keep", "skip", 0.94),
	}
	r := New(store, &scriptedOC{}, "base/model", time.Minute, nil)
	r.SetJev(judge)
	r.SetEconomicModel("economic/model")
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	d := got.Steps[0].JevDecision
	if d == nil || d.ID == "" || d.Outcome != planner.JevOutcomeCorrect || d.OutcomeSource != planner.JevOutcomeSourceRunResult || d.LabeledAt == nil {
		t.Fatalf("outcome de paso = %+v", d)
	}
	if got.Steps[0].JevRouting == nil || got.Steps[0].JevRouting.Outcome != planner.JevOutcomeCorrect {
		t.Fatalf("outcome de ruteo = %+v", got.Steps[0].JevRouting)
	}
	a := got.JevAnalysis
	if a == nil || a.ID == "" || !a.ReplacedLLM || !a.ThresholdMet || a.Cause != "success" || a.PlanAdjustment != "keep" ||
		a.Outcome != planner.JevOutcomeCorrect || a.OutcomeSource != planner.JevOutcomeSourceRunResult || a.CostUSD == 0 {
		t.Fatalf("análisis tipado = %+v", a)
	}
	if judge.analysisCallCount() != 1 {
		t.Fatalf("llamadas de análisis = %d", judge.analysisCallCount())
	}
}

func TestRunnerShadowAnalysisStaysForComparison(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeShadow, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	judge := &featureJudge{
		scriptedJudge:    &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}},
		analysisDecision: runAnalysisDecision("success", "keep", "skip", 0.94),
	}
	r := New(store, &scriptedOC{}, "", time.Minute, nil)
	r.SetJev(judge)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
	a := got.JevAnalysis
	if a == nil || a.ReplacedLLM || a.SkippedReason == "" || a.Mode != planner.JevModeShadow || !a.ThresholdMet {
		t.Fatalf("análisis sombra = %+v", a)
	}
	if got.Steps[0].JevDecision == nil || got.Steps[0].JevDecision.Outcome != planner.JevOutcomeCorrect {
		t.Fatalf("outcome sombra = %+v", got.Steps[0].JevDecision)
	}
}

func TestRunnerAnalysisFallsBackToLLMWhenLowOrComplex(t *testing.T) {
	t.Run("debajo umbral", func(t *testing.T) {
		ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
		judge := &featureJudge{
			scriptedJudge:    &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}},
			analysisDecision: runAnalysisDecision("success", "keep", "skip", 0.55),
		}
		r := New(store, &scriptedOC{}, "", time.Minute, nil)
		r.SetJev(judge)
		r.Start(ctx, run.ID)
		got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
		if got.JevAnalysis == nil || got.JevAnalysis.ReplacedLLM || got.JevAnalysis.SkippedReason == "" {
			t.Fatalf("análisis bajo umbral = %+v", got.JevAnalysis)
		}
	})
	t.Run("run no simple", func(t *testing.T) {
		steps := []planner.Step{{Title: "1"}, {Title: "2"}, {Title: "3"}, {Title: "4"}, {Title: "5"}}
		ctx, store, run := e3Fixture(t, planner.JevModeOn, "", steps)
		judge := &featureJudge{
			scriptedJudge:    &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95), e3Decision(jev.StepActionContinue, 0.95), e3Decision(jev.StepActionContinue, 0.95), e3Decision(jev.StepActionContinue, 0.95), e3Decision(jev.StepActionContinue, 0.95)}},
			analysisDecision: runAnalysisDecision("success", "keep", "skip", 0.95),
		}
		r := New(store, &scriptedOC{}, "", time.Minute, nil)
		r.SetJev(judge)
		r.Start(ctx, run.ID)
		got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
		if got.JevAnalysis == nil || got.JevAnalysis.ReplacedLLM || got.JevAnalysis.SimpleRun || got.JevAnalysis.SkippedReason == "" {
			t.Fatalf("análisis no simple = %+v", got.JevAnalysis)
		}
	})
	t.Run("fallback", func(t *testing.T) {
		ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
		judge := &featureJudge{
			scriptedJudge: &scriptedJudge{decisions: []jev.Decision{e3Decision(jev.StepActionContinue, 0.95)}},
			analysisErr:   &jev.ProviderError{Kind: jev.StatusUnreachable, Detail: "timeout de 2s"},
		}
		r := New(store, &scriptedOC{}, "", time.Minute, nil)
		r.SetJev(judge)
		r.Start(ctx, run.ID)
		got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
		if got.JevAnalysis == nil || !got.JevAnalysis.Fallback || got.JevAnalysis.ReplacedLLM {
			t.Fatalf("análisis fallback = %+v", got.JevAnalysis)
		}
	})
	t.Run("sin key no deja rastro", func(t *testing.T) {
		ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
		judge := &featureJudge{scriptedJudge: &scriptedJudge{}}
		r := New(store, &scriptedOC{}, "", time.Minute, nil)
		r.SetJev(judge)
		r.Start(ctx, run.ID)
		got := waitRunStatus(t, ctx, store, run.ID, planner.RunCompleted)
		if got.JevAnalysis != nil {
			t.Fatalf("sin key no debe haber análisis: %+v", got.JevAnalysis)
		}
	})
}
