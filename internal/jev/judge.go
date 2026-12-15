package jev

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"nexus/internal/planner"
)

const (
	// StepQuestion is the audited question asked when a step finishes.
	StepQuestion = "¿Cumplió el objetivo del paso?"
	// StepQuestionKey is the question key inside the Decisions request.
	StepQuestionKey = "step_result"

	StepActionContinue = "continue"
	StepActionRetry    = "retry"
	StepActionEscalate = "escalate"
	StepActionHuman    = "human"
)

// StepCriteria returns a fresh copy of the four options with their meanings.
func StepCriteria() map[string]string {
	return map[string]string{
		StepActionContinue: "El paso cumplió su objetivo; continuar con el siguiente paso.",
		StepActionRetry:    "El paso no cumplió por un fallo recuperable; reintentar este paso.",
		StepActionEscalate: "El paso no cumplió y necesita un modelo más fuerte.",
		StepActionHuman:    "Pedir intervención humana antes de seguir.",
	}
}

// StepInput is the minimal, bounded state sent to Jev. It never includes
// secret values, secret names, local paths or the repository.
type StepInput struct {
	Title        string
	Objective    string
	Output       string
	Error        string
	InputTokens  int
	OutputTokens int
	CostUSD      float64
}

// Decision is a typed judgment about one finished step.
type Decision struct {
	Question      string
	Options       map[string]string
	Choice        string
	Probability   float64
	Probabilities map[string]float64
	Threshold     float64
	ThresholdMet  bool
	Model         string
	ModelUsed     string
	Provider      string
	Usage         Usage
	LatencyMS     int
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func buildStepState(in StepInput) string {
	status := "completado"
	if strings.TrimSpace(in.Error) != "" {
		status = "falló"
	}
	var b strings.Builder
	b.WriteString("Paso de Nexus Planner\n")
	fmt.Fprintf(&b, "Estado: %s\n", status)
	fmt.Fprintf(&b, "Título: %s\n", truncateRunes(strings.TrimSpace(in.Title), 300))
	fmt.Fprintf(&b, "Objetivo: %s\n", truncateRunes(strings.TrimSpace(in.Objective), 2000))
	if errText := strings.TrimSpace(in.Error); errText != "" {
		fmt.Fprintf(&b, "Error: %s\n", truncateRunes(errText, 800))
	}
	if out := strings.TrimSpace(in.Output); out != "" {
		fmt.Fprintf(&b, "Resumen de salida:\n%s\n", truncateRunes(out, 4000))
	} else {
		b.WriteString("Resumen de salida: (vacío)\n")
	}
	fmt.Fprintf(&b, "Tokens: %d entrada / %d salida\nCosto del paso (USD): %.6f\n", in.InputTokens, in.OutputTokens, in.CostUSD)
	return strings.TrimSpace(b.String())
}

func (s *Service) cacheConfig(cfg *planner.JevConfig) {
	s.mu.Lock()
	copyCfg := *cfg
	s.cfg = &copyCfg
	s.loaded = true
	s.mu.Unlock()
}

func (s *Service) failJudge(ctx context.Context, cfg *planner.JevConfig, err error, elapsed int) error {
	status := StatusOf(err)
	now := time.Now().UTC()
	cfg.Status = string(status)
	cfg.Error = providerDetailString(err)
	cfg.LatencyMS = elapsed
	cfg.LastCheckAt = &now
	cfg.UpdatedAt = now
	if saveErr := s.store.SaveJevConfig(ctx, *cfg); saveErr != nil {
		s.logger.Warn("jev.judge_status_save", "err", saveErr)
	}
	s.cacheConfig(cfg)
	s.logger.Warn("jev.judge_failed", "provider", cfg.Provider, "status", status, "err", err)
	return err
}

// JudgeStep asks Jev whether a finished step met its objective and which
// action it would take. It does one bounded provider call with the same 2 s
// timeout as the rest of the package and updates the cached detection status
// when the real call fails. ErrNotConfigured means there is no key at all:
// callers must leave no trace in that case.
func (s *Service) JudgeStep(ctx context.Context, in StepInput) (Decision, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	cfg, err := s.snapshot(ctx)
	if err != nil {
		return Decision{}, err
	}
	if cfg == nil || strings.TrimSpace(cfg.KeyEnc) == "" {
		return Decision{}, ErrNotConfigured
	}
	apiKey, err := s.vault.Decrypt(cfg.KeyEnc)
	if err != nil {
		return Decision{}, err
	}
	criteria := StepCriteria()
	threshold := cfg.Threshold
	if threshold <= 0 {
		threshold = DefaultThreshold
	}
	requestModel := strings.TrimSpace(cfg.Model)
	if requestModel == "" {
		requestModel = ModelOpenRouterJev
	}
	start := time.Now()
	resp, callErr := s.client.Call(ctx, apiKey, Request{
		Model: requestModel,
		State: buildStepState(in),
		Questions: map[string]Question{
			StepQuestionKey: {
				Type:         "choice",
				Instructions: StepQuestion + " Elegí la acción que corresponde según el resultado, el error (si lo hubo), los tokens y el costo del paso.",
				Criteria:     criteria,
			},
		},
	})
	elapsed := int(time.Since(start).Milliseconds())
	if callErr != nil {
		return Decision{}, s.failJudge(ctx, cfg, callErr, elapsed)
	}
	answer, ok := resp.Answers[StepQuestionKey]
	if !ok || answer.Type != "choice" || strings.TrimSpace(answer.Choice) == "" {
		return Decision{}, s.failJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: "respuesta sin choice para step_result"}, elapsed)
	}
	if _, valid := criteria[answer.Choice]; !valid {
		return Decision{}, s.failJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: "choice fuera de las opciones pedidas: " + answer.Choice}, elapsed)
	}
	probability, ok := answer.Probabilities[answer.Choice]
	if !ok || probability < 0 || probability > 1 {
		return Decision{}, s.failJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: "respuesta sin probabilities[choice] válida"}, elapsed)
	}
	now := time.Now().UTC()
	cfg.Status = string(StatusOK)
	cfg.Error = ""
	cfg.LatencyMS = elapsed
	cfg.LastCheckAt = &now
	cfg.UpdatedAt = now
	if saveErr := s.store.SaveJevConfig(ctx, *cfg); saveErr != nil {
		return Decision{}, saveErr
	}
	s.cacheConfig(cfg)
	s.logger.Info("jev.judged", "provider", cfg.Provider, "choice", answer.Choice, "probability", probability, "threshold_met", probability >= threshold, "latency_ms", elapsed)
	return Decision{
		Question:      StepQuestion,
		Options:       criteria,
		Choice:        answer.Choice,
		Probability:   probability,
		Probabilities: answer.Probabilities,
		Threshold:     threshold,
		ThresholdMet:  probability >= threshold,
		Model:         requestModel,
		ModelUsed:     resp.Model,
		Provider:      resp.Provider,
		Usage:         resp.Usage,
		LatencyMS:     elapsed,
	}, nil
}

// IsNotConfigured reports whether JudgeStep found no configured key at all.
func IsNotConfigured(err error) bool { return errors.Is(err, ErrNotConfigured) }
