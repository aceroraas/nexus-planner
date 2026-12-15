package jev

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nexus/internal/planner"
	"nexus/internal/vault"
)

type decisionProvider struct {
	mu      sync.Mutex
	calls   int
	status  int
	answers map[string]any
	lastReq map[string]any
}

func (p *decisionProvider) set(status int, answers map[string]any) {
	p.mu.Lock()
	p.status, p.answers = status, answers
	p.mu.Unlock()
}

func (p *decisionProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *decisionProvider) handler(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	p.mu.Lock()
	p.calls++
	status, answers := p.status, p.answers
	qs, _ := body["questions"].(map[string]any)
	_, connectivity := qs["connectivity"]
	if !connectivity {
		p.lastReq = body
	}
	p.mu.Unlock()
	if connectivity {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "typesafe/jev-1.14-20261014", "provider": "TypeSafe",
			"answers": map[string]any{"connectivity": map[string]any{"type": "noul", "noul": 0.99}},
			"usage":   map[string]any{"input_tokens": 10, "output_tokens": 0, "cost": 0.0000004},
		})
		return
	}
	if status != 0 && status != http.StatusOK {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "provider error"}})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": "gen-dec-feature", "model": "typesafe/jev-1.14-20261014", "provider": "TypeSafe",
		"answers": answers,
		"usage":   map[string]any{"input_tokens": 100, "output_tokens": 0, "cost": 0.0000042},
	})
}

func newFeatureEnv(t *testing.T, p *decisionProvider, opts Options) testEnv {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(p.handler))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	store, err := planner.Open(filepath.Join(dir, "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	v, err := vault.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient()
	client.Endpoint = server.URL
	client.Timeout = time.Second
	opts.Client = client
	if opts.Logger == nil {
		opts.Logger = nil
	}
	svc := NewService(store, v, opts)
	p.set(http.StatusOK, nil)
	if _, err := svc.Activate(context.Background(), ProviderOpenRouter, "sk-or-feature"); err != nil {
		t.Fatalf("activate: %v", err)
	}
	return testEnv{svc: svc, store: store, vault: v}
}

func choiceAnswer(choice string, p float64) map[string]any {
	return map[string]any{
		"type":          "choice",
		"choice":        choice,
		"probabilities": map[string]float64{choice: p},
		"confidence":    0.8,
	}
}

func TestJudgeStepClassifiesTransientAndPermanentFailure(t *testing.T) {
	p := &decisionProvider{}
	env := newFeatureEnv(t, p, Options{})
	cases := []struct {
		name      string
		noul      any
		wantClass string
		wantMet   bool
	}{
		{"transitorio", 0.97, FailureClassTransient, true},
		{"permanente", 0.25, FailureClassPermanent, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p.set(http.StatusOK, map[string]any{
				StepQuestionKey:    choiceAnswer(StepActionRetry, 0.96),
				FailureQuestionKey: map[string]any{"type": "noul", "noul": tc.noul},
			})
			dec, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "algo", Error: "falló"})
			if err != nil {
				t.Fatal(err)
			}
			if dec.FailureClass != tc.wantClass || dec.FailureThresholdMet != tc.wantMet {
				t.Fatalf("failure = %q met=%v prob=%v", dec.FailureClass, dec.FailureThresholdMet, dec.FailureProbability)
			}
			p.mu.Lock()
			qs, _ := p.lastReq["questions"].(map[string]any)
			_, hasFailure := qs[FailureQuestionKey]
			p.mu.Unlock()
			if !hasFailure {
				t.Fatal("con error debe preguntar failure_transient")
			}
		})
	}
	// Sin error no se pregunta clasificación de fallo.
	p.set(http.StatusOK, map[string]any{StepQuestionKey: choiceAnswer(StepActionContinue, 0.95)})
	if _, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "algo"}); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	qs, _ := p.lastReq["questions"].(map[string]any)
	_, hasFailure := qs[FailureQuestionKey]
	p.mu.Unlock()
	if hasFailure {
		t.Fatal("sin error no debe preguntar failure_transient")
	}
}

func TestJudgePermissionLowDubiousAndInvalid(t *testing.T) {
	p := &decisionProvider{}
	env := newFeatureEnv(t, p, Options{})
	in := PermissionInput{StepTitle: "Paso", Action: "bash", Resources: []string{"go test ./..."}, Message: "correr tests"}
	for _, risk := range []string{PermissionRiskLow, PermissionRiskDubious, PermissionRiskHigh} {
		p.set(http.StatusOK, map[string]any{PermissionQuestionKey: choiceAnswer(risk, 0.95)})
		dec, err := env.svc.JudgePermission(context.Background(), in)
		if err != nil {
			t.Fatalf("%s: %v", risk, err)
		}
		if dec.Risk != risk || dec.Probability != 0.95 || !dec.ThresholdMet || dec.Threshold != 0.90 {
			t.Fatalf("decision %s = %+v", risk, dec)
		}
	}
	p.set(http.StatusOK, map[string]any{PermissionQuestionKey: choiceAnswer("inventado", 0.95)})
	if _, err := env.svc.JudgePermission(context.Background(), in); StatusOf(err) != StatusBadResponse {
		t.Fatalf("risk inválido = %v", err)
	}
	p.set(http.StatusOK, map[string]any{PermissionQuestionKey: choiceAnswer(PermissionRiskLow, 0.50)})
	dec, err := env.svc.JudgePermission(context.Background(), in)
	if err != nil || dec.ThresholdMet {
		t.Fatalf("debajo umbral = %+v, %v", dec, err)
	}
}

func TestJudgeRouteSuggestionsAndStateBounded(t *testing.T) {
	p := &decisionProvider{}
	env := newFeatureEnv(t, p, Options{})
	p.set(http.StatusOK, map[string]any{RouteQuestionKey: choiceAnswer(RouteEconomic, 0.93)})
	dec, err := env.svc.JudgeRoute(context.Background(), RouteInput{
		PlanName: "Plan", PlanDescription: "estrategia", Stage: "Uno",
		Title: "Paso simple", Objective: strings.Repeat("objetivo ", 1000),
	})
	if err != nil {
		t.Fatal(err)
	}
	if dec.Choice != RouteEconomic || dec.Probability != 0.93 || !dec.ThresholdMet {
		t.Fatalf("route = %+v", dec)
	}
	p.mu.Lock()
	state, _ := p.lastReq["state"].(string)
	p.mu.Unlock()
	if !strings.Contains(state, "Plan") || !strings.Contains(state, "Paso simple") || len([]rune(state)) > 6000 {
		t.Fatalf("state inesperado (%d runas): %.120s", len([]rune(state)), state)
	}
	p.set(http.StatusOK, map[string]any{RouteQuestionKey: choiceAnswer(RouteStrong, 0.40)})
	dec, err = env.svc.JudgeRoute(context.Background(), RouteInput{PlanName: "Plan", Title: "Paso", Objective: "x"})
	if err != nil || dec.Choice != RouteStrong || dec.ThresholdMet {
		t.Fatalf("debajo umbral = %+v, %v", dec, err)
	}
}

func TestReviewPlanSuggestionsAndStateBounded(t *testing.T) {
	p := &decisionProvider{}
	env := newFeatureEnv(t, p, Options{})
	p.set(http.StatusOK, map[string]any{PlanReviewQuestionKey: choiceAnswer(PlanReviewAdjust, 0.94)})
	dec, err := env.svc.ReviewPlan(context.Background(), PlanReviewInput{
		PlanName: "Plan", PlanDescription: "Un plan", TotalRuns: 4, CompletedRuns: 1, FailedRuns: 3,
		TotalCostUSD: 1.25, AvgCostCompleted: 1.25, JevCostUSD: 0.0001,
		Steps: []PlanReviewStep{{
			Title: "Paso que falla", Model: "m", Runs: 4, Completed: 1, Failed: 3,
			Decisions: map[string]int{"retry": 2, "continue": 1}, Retries: 2, Fallbacks: 1,
			Routing: map[string]int{"strong": 1}, LastChoice: "retry", LastProbability: 0.92,
		}},
		Signals: []string{"El paso «Paso que falla» falla en 3 de 4 ejecuciones."},
	})
	if err != nil {
		t.Fatal(err)
	}
	if dec.Choice != PlanReviewAdjust || dec.Probability != 0.94 || !dec.ThresholdMet {
		t.Fatalf("review = %+v", dec)
	}
	p.mu.Lock()
	state, _ := p.lastReq["state"].(string)
	p.mu.Unlock()
	for _, want := range []string{"Plan", "Runs: 4", "US$ 1.250000", "Paso que falla", "retry", "Señales detectadas"} {
		if !strings.Contains(state, want) {
			t.Fatalf("state no contiene %q:\n%s", want, state)
		}
	}
	if len([]rune(state)) > 13000 {
		t.Fatalf("state no acotado: %d", len([]rune(state)))
	}
}

func TestCircuitBreakerFailsFastAndRecovers(t *testing.T) {
	p := &decisionProvider{}
	env := newFeatureEnv(t, p, Options{BreakerThreshold: 2, BreakerCooldown: 80 * time.Millisecond})
	p.set(http.StatusInternalServerError, nil)
	startCalls := p.callCount()
	for i := 0; i < 2; i++ {
		_, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "x"})
		if StatusOf(err) != StatusBadResponse {
			t.Fatalf("fallo %d = %v", i, err)
		}
	}
	if p.callCount()-startCalls != 2 {
		t.Fatalf("calls tras abrir = %d", p.callCount()-startCalls)
	}
	// Tercera llamada: breaker abierto, no toca al proveedor y falla rápido.
	start := time.Now()
	_, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "x"})
	if StatusOf(err) != StatusUnreachable {
		t.Fatalf("breaker abierto = %v status=%s", err, StatusOf(err))
	}
	if time.Since(start) > 40*time.Millisecond {
		t.Fatalf("breaker abierto tardó demasiado: %v", time.Since(start))
	}
	if p.callCount()-startCalls != 2 {
		t.Fatalf("breaker abierto llamó al proveedor: calls=%d", p.callCount()-startCalls)
	}
	view, err := env.svc.Status(context.Background())
	if err != nil || !view.BreakerOpen || view.BreakerUntil == nil {
		t.Fatalf("status breaker = %+v, %v", view, err)
	}
	// Tras el cooldown, siguiente llamada es sonda y recupera.
	time.Sleep(90 * time.Millisecond)
	p.set(http.StatusOK, map[string]any{StepQuestionKey: choiceAnswer(StepActionContinue, 0.95)})
	dec, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "x"})
	if err != nil || dec.Choice != StepActionContinue {
		t.Fatalf("recuperación = %+v, %v", dec, err)
	}
	view, _ = env.svc.Status(context.Background())
	if view.BreakerOpen {
		t.Fatalf("breaker debía cerrarse: %+v", view)
	}
}

func TestCircuitBreakerErrorIsUnreachableWithoutConfig(t *testing.T) {
	// Sin config no hay breaker ni rastro: sigue siendo ErrNotConfigured.
	env := newTestEnv(t, "http://127.0.0.1:1", time.Second)
	_, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "x"})
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}

func TestCircuitBreakerNoKeyHasNoTraceAndFastFailsBeforeLock(t *testing.T) {
	p := &decisionProvider{}
	env := newFeatureEnv(t, p, Options{BreakerThreshold: 2, BreakerCooldown: 60 * time.Millisecond})
	p.set(http.StatusInternalServerError, nil)
	for i := 0; i < 2; i++ {
		if _, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "x"}); err == nil {
			t.Fatal("esperaba error del proveedor")
		}
	}
	// Sin key configurada el breaker abierto no debe producir fallback rastro:
	// sigue siendo ErrNotConfigured.
	if err := env.svc.Remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "x"}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("sin key = %v, quiero ErrNotConfigured", err)
	}

	// Reconfigurar y abrir el breaker de nuevo para probar fast-fail sin esperar
	// el lock en vuelo.
	p.set(http.StatusOK, nil)
	if _, err := env.svc.Activate(context.Background(), ProviderOpenRouter, "sk-or-feature-2"); err != nil {
		t.Fatal(err)
	}
	p.set(http.StatusInternalServerError, nil)
	for i := 0; i < 2; i++ {
		_, _ = env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "x"})
	}
	env.svc.opMu.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "x"})
		done <- err
	}()
	select {
	case err := <-done:
		env.svc.opMu.Unlock()
		if StatusOf(err) != StatusUnreachable {
			t.Fatalf("fast-fail = %v (%s)", err, StatusOf(err))
		}
	case <-time.After(150 * time.Millisecond):
		env.svc.opMu.Unlock()
		t.Fatal("el breaker abierto esperó el lock en vez de fallar rápido")
	}
}
