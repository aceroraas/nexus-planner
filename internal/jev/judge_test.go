package jev

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type judgeProvider struct {
	mu          sync.Mutex
	stepStatus  int
	stepChoice  string
	stepProb    float64
	connectOK   bool
	calls       atomic.Int32
	lastStepReq map[string]any
}

func (p *judgeProvider) handler(w http.ResponseWriter, r *http.Request) {
	p.calls.Add(1)
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	p.mu.Lock()
	stepStatus := p.stepStatus
	choice := p.stepChoice
	prob := p.stepProb
	connectOK := p.connectOK
	if _, isConnect := body["questions"].(map[string]any)["connectivity"]; isConnect {
		p.mu.Unlock()
		if !connectOK {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "typesafe/jev-1.14-20261014",
			"answers": map[string]any{"connectivity": map[string]any{"type": "noul", "noul": 0.99}},
		})
		return
	}
	p.lastStepReq = body
	p.mu.Unlock()
	if stepStatus != 0 && stepStatus != http.StatusOK {
		w.WriteHeader(stepStatus)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "provider says no"}})
		return
	}
	answers := map[string]any{}
	if choice != "" {
		answers["step_result"] = map[string]any{
			"type":          "choice",
			"choice":        choice,
			"probabilities": map[string]float64{"continue": prob, "retry": 1 - prob, "escalate": 0, "human": 0},
			"confidence":    0.8,
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": "gen-dec-judge", "model": "typesafe/jev-1.14-20261014", "provider": "TypeSafe",
		"answers": answers,
		"usage":   map[string]any{"input_tokens": 420, "output_tokens": 0, "cost": 0.00001764},
	})
}

func newJudgeEnv(t *testing.T, p *judgeProvider) testEnv {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(p.handler))
	t.Cleanup(server.Close)
	return newTestEnv(t, server.URL, time.Second)
}

func activateJudge(t *testing.T, env testEnv) {
	t.Helper()
	if _, err := env.svc.Activate(context.Background(), ProviderOpenRouter, "sk-or-judge"); err != nil {
		t.Fatalf("activate: %v", err)
	}
}

func TestJudgeStepNotConfiguredMakesNoCall(t *testing.T) {
	p := &judgeProvider{connectOK: true}
	env := newJudgeEnv(t, p)
	_, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "hacer algo"})
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v, quiero ErrNotConfigured", err)
	}
	if p.calls.Load() != 0 {
		t.Fatalf("calls = %d", p.calls.Load())
	}
}

func TestJudgeStepRecordsChoiceAndBoundedState(t *testing.T) {
	p := &judgeProvider{connectOK: true, stepStatus: http.StatusOK, stepChoice: StepActionContinue, stepProb: 0.92}
	env := newJudgeEnv(t, p)
	activateJudge(t, env)
	longOutput := strings.Repeat("resumen ", 1000)
	decision, err := env.svc.JudgeStep(context.Background(), StepInput{
		Title:        "Implementar parser",
		Objective:    "Parsear el archivo de entrada",
		Output:       longOutput,
		Error:        "",
		InputTokens:  1200,
		OutputTokens: 300,
		CostUSD:      0.0045,
	})
	if err != nil {
		t.Fatalf("JudgeStep: %v", err)
	}
	if decision.Choice != StepActionContinue || decision.Probability != 0.92 {
		t.Fatalf("decision = %+v", decision)
	}
	if decision.Threshold != 0.90 || !decision.ThresholdMet {
		t.Fatalf("umbral = %+v", decision)
	}
	if decision.Model != ModelOpenRouterJev || decision.ModelUsed != "typesafe/jev-1.14-20261014" {
		t.Fatalf("modelos = %+v", decision)
	}
	if decision.Usage.InputTokens != 420 || decision.Usage.Cost != 0.00001764 {
		t.Fatalf("usage = %+v", decision.Usage)
	}
	if decision.Question != StepQuestion {
		t.Fatalf("question = %q", decision.Question)
	}
	if len(decision.Options) != 4 || decision.Options[StepActionRetry] == "" {
		t.Fatalf("options = %+v", decision.Options)
	}
	req := p.lastStepReq
	if req["model"] != ModelOpenRouterJev {
		t.Fatalf("model pedido = %v", req["model"])
	}
	state, _ := req["state"].(string)
	for _, want := range []string{"Implementar parser", "Parsear el archivo de entrada", "1200 entrada / 300 salida", "0.004500"} {
		if !strings.Contains(state, want) {
			t.Fatalf("state no contiene %q:\n%s", want, state)
		}
	}
	if len([]rune(state)) > 8000 {
		t.Fatalf("el estado no está acotado: %d runas", len([]rune(state)))
	}
	questions, _ := req["questions"].(map[string]any)
	q, _ := questions[StepQuestionKey].(map[string]any)
	if q["type"] != "choice" || q["instructions"] == "" {
		t.Fatalf("question = %v", q)
	}
	criteria, _ := q["criteria"].(map[string]any)
	for _, key := range []string{StepActionContinue, StepActionRetry, StepActionEscalate, StepActionHuman} {
		if _, ok := criteria[key]; !ok {
			t.Fatalf("falta opción %q en criteria: %v", key, criteria)
		}
	}
	// La respuesta real OK actualiza la caché de detección.
	view, err := env.svc.Status(context.Background())
	if err != nil || view.Status != string(StatusOK) {
		t.Fatalf("status = %+v, %v", view, err)
	}
}

func TestJudgeStepBelowThresholdIsNotMet(t *testing.T) {
	p := &judgeProvider{connectOK: true, stepStatus: http.StatusOK, stepChoice: StepActionHuman, stepProb: 0.62}
	env := newJudgeEnv(t, p)
	activateJudge(t, env)
	decision, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "algo", Error: "boom"})
	if err != nil {
		t.Fatal(err)
	}
	if decision.Choice != StepActionHuman || decision.ThresholdMet {
		t.Fatalf("decision = %+v", decision)
	}
}

func TestJudgeStepProviderFailureUpdatesCachedStatus(t *testing.T) {
	p := &judgeProvider{connectOK: true, stepStatus: http.StatusPaymentRequired}
	env := newJudgeEnv(t, p)
	activateJudge(t, env)
	_, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "algo"})
	if StatusOf(err) != StatusNoBalance {
		t.Fatalf("err = %v, status = %s", err, StatusOf(err))
	}
	stored, getErr := env.store.GetJevConfig(context.Background())
	if getErr != nil || stored.Status != string(StatusNoBalance) || stored.Error == "" {
		t.Fatalf("config persistida = %+v, %v", stored, getErr)
	}
	view, err := env.svc.Status(context.Background())
	if err != nil || view.Status != string(StatusNoBalance) || view.StatusMessage != "La cuenta de OpenRouter no tiene saldo" {
		t.Fatalf("view = %+v, %v", view, err)
	}
	// Si el proveedor vuelve a responder, la siguiente llamada real se recupera.
	p.mu.Lock()
	p.stepStatus = http.StatusOK
	p.stepChoice = StepActionContinue
	p.stepProb = 0.95
	p.mu.Unlock()
	decision, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "algo"})
	if err != nil || decision.Choice != StepActionContinue {
		t.Fatalf("recuperación = %+v, %v", decision, err)
	}
	view, _ = env.svc.Status(context.Background())
	if view.Status != string(StatusOK) || view.Detail != "" {
		t.Fatalf("status recuperado = %+v", view)
	}
}

func TestJudgeStepRejectsInvalidChoiceOrMissingProbabilities(t *testing.T) {
	cases := []struct {
		name   string
		choice string
		prob   float64
	}{
		{"choice inválido", "inventada", 0.9},
		{"sin respuesta", "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &judgeProvider{connectOK: true, stepStatus: http.StatusOK, stepChoice: tc.choice, stepProb: tc.prob}
			env := newJudgeEnv(t, p)
			activateJudge(t, env)
			_, err := env.svc.JudgeStep(context.Background(), StepInput{Title: "Paso", Objective: "algo"})
			if StatusOf(err) != StatusBadResponse {
				t.Fatalf("err = %v status = %s", err, StatusOf(err))
			}
			stored, _ := env.store.GetJevConfig(context.Background())
			if stored.Status != string(StatusBadResponse) {
				t.Fatalf("stored = %+v", stored)
			}
		})
	}
}

func TestBuildStepStateHasNoPathsOrSecretsFields(t *testing.T) {
	state := buildStepState(StepInput{
		Title:     "Título",
		Objective: "Objetivo",
		Output:    "salida",
		Error:     "error",
	})
	for _, forbidden := range []string{"NEXUS_", "Secrets:", "Directory:", "/home/"} {
		if strings.Contains(state, forbidden) {
			t.Fatalf("state no debe incluir %q:\n%s", forbidden, state)
		}
	}
	if !strings.Contains(state, "Estado: falló") {
		t.Fatalf("state = %s", state)
	}
}
