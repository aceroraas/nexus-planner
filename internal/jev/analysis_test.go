package jev

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestAnalyzeRunOneCallTypedQuestionsAndRedaction(t *testing.T) {
	p := &decisionProvider{}
	env := newFeatureEnv(t, p, Options{})
	before := p.callCount()
	p.set(http.StatusOK, map[string]any{
		AnalysisCauseKey:      choiceAnswer(AnalysisCauseFixableFailure, 0.95),
		AnalysisPlanAdjustKey: choiceAnswer(AnalysisAdjustAdjust, 0.94),
		AnalysisRetryKey:      choiceAnswer(AnalysisRetryYes, 0.92),
		AnalysisWeakStepKey:   choiceAnswer("step_2", 0.93),
	})
	dec, err := env.svc.AnalyzeRun(context.Background(), RunAnalysisInput{
		RunID: "r1", RunTitle: "Run demo", RunStatus: "failed", RunError: "falló con token=secreto123",
		PlanName: "Plan demo", PlanDescription: "estrategia con password=otraclave", ProjectName: "Demo",
		Steps: []RunAnalysisStep{
			{Position: 0, Title: "Uno", Status: "completed", Model: "m", InputTokens: 10, OutputTokens: 2, CostUSD: 0.01},
			{Position: 1, Title: "Dos", Status: "failed", Model: "m", Error: "sk-or-verysecretkey123", Output: "texto /home/alice/proyecto TOKEN=abcdef password=miclave", InputTokens: 20, OutputTokens: 5, CostUSD: 0.02},
		},
		TotalInputTokens: 30, TotalOutputTokens: 7, TotalCostUSD: 0.03,
	})
	if err != nil {
		t.Fatal(err)
	}
	if dec.Cause != AnalysisCauseFixableFailure || dec.CauseProbability != 0.95 ||
		dec.PlanAdjustment != AnalysisAdjustAdjust || dec.RetryRecommendation != AnalysisRetryYes ||
		dec.WeakStep != "step_2" || dec.WeakStepIndex != 1 || dec.WeakStepTitle != "Dos" || !dec.ThresholdMet {
		t.Fatalf("decision = %+v", dec)
	}
	if p.callCount()-before != 1 {
		t.Fatalf("llamadas de análisis = %d, quiero 1", p.callCount()-before)
	}
	p.mu.Lock()
	body := p.lastReq
	p.mu.Unlock()
	questions, _ := body["questions"].(map[string]any)
	if len(questions) != 4 {
		t.Fatalf("preguntas = %d, quiero 4 tipadas", len(questions))
	}
	for _, key := range []string{AnalysisCauseKey, AnalysisPlanAdjustKey, AnalysisRetryKey, AnalysisWeakStepKey} {
		if _, ok := questions[key]; !ok {
			t.Fatalf("falta pregunta %q: %v", key, questions)
		}
	}
	state, _ := body["state"].(string)
	for _, secret := range []string{"sk-or-verysecretkey123", "secreto123", "otraclave", "miclave", "abcdef", "/home/alice"} {
		if strings.Contains(state, secret) {
			t.Fatalf("el estado enviado filtró %q:\n%s", secret, state)
		}
	}
	if !strings.Contains(state, "[REDACTADO]") && !strings.Contains(state, "~") {
		t.Fatalf("esperaba marcas de redacción:\n%s", state)
	}
	if len([]rune(state)) > AnalysisMaxStateRunes {
		t.Fatalf("estado no acotado: %d", len([]rune(state)))
	}
	if !strings.Contains(state, "Paso posterior") && !strings.Contains(state, "Opciones de paso débil") {
		t.Fatalf("state sin opciones de paso débil: %s", state)
	}

	// Missing answer is a typed bad response and still one call.
	p.set(http.StatusOK, map[string]any{
		AnalysisCauseKey:      choiceAnswer(AnalysisCauseSuccess, 0.95),
		AnalysisPlanAdjustKey: choiceAnswer(AnalysisAdjustKeep, 0.94),
		AnalysisRetryKey:      choiceAnswer(AnalysisRetryNo, 0.93),
	})
	before = p.callCount()
	_, err = env.svc.AnalyzeRun(context.Background(), RunAnalysisInput{RunTitle: "x", RunStatus: "completed"})
	if StatusOf(err) != StatusBadResponse {
		t.Fatalf("respuesta incompleta = %v", err)
	}
	if p.callCount()-before != 1 {
		t.Fatalf("respuesta inválida llamó %d veces", p.callCount()-before)
	}
}

func TestAnalyzeRunBelowThresholdAndNotConfigured(t *testing.T) {
	p := &decisionProvider{}
	env := newFeatureEnv(t, p, Options{})
	p.set(http.StatusOK, map[string]any{
		AnalysisCauseKey:      choiceAnswer(AnalysisCauseSuccess, 0.95),
		AnalysisPlanAdjustKey: choiceAnswer(AnalysisAdjustKeep, 0.60),
		AnalysisRetryKey:      choiceAnswer(AnalysisRetryNo, 0.93),
		AnalysisWeakStepKey:   choiceAnswer(AnalysisWeakNone, 0.92),
	})
	dec, err := env.svc.AnalyzeRun(context.Background(), RunAnalysisInput{RunTitle: "x", RunStatus: "completed"})
	if err != nil || dec.ThresholdMet {
		t.Fatalf("debajo de umbral = %+v, %v", dec, err)
	}
	if err := env.svc.Remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	if env.svc.Configured(context.Background()) {
		t.Fatal("sin key Configured debe ser false")
	}
	if _, err := env.svc.AnalyzeRun(context.Background(), RunAnalysisInput{RunTitle: "x", RunStatus: "completed"}); err == nil || !strings.Contains(err.Error(), "no configurado") {
		t.Fatalf("sin key = %v", err)
	}
}
