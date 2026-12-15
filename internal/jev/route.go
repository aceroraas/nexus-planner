package jev

import (
	"context"
	"fmt"
	"strings"
)

const (
	RouteQuestion    = "¿Este paso necesita el modelo fuerte o alcanza con el económico?"
	RouteQuestionKey = "model_route"

	RouteEconomic = "economic"
	RouteStrong   = "strong"
)

func RouteCriteria() map[string]string {
	return map[string]string{
		RouteEconomic: "El paso es acotado, mecánico o de bajo riesgo; alcanza con el modelo económico.",
		RouteStrong:   "El paso requiere razonamiento complejo, diseño, debugging difícil o tiene riesgo alto; necesita el modelo fuerte.",
	}
}

type RouteInput struct {
	PlanName        string
	PlanDescription string
	Stage           string
	Title           string
	Objective       string
}

type RouteDecision struct {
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

func buildRouteState(in RouteInput) string {
	var b strings.Builder
	b.WriteString("Paso por ejecutar de Nexus Planner\n")
	fmt.Fprintf(&b, "Plan: %s\n", truncateRunes(strings.TrimSpace(in.PlanName), 300))
	if desc := strings.TrimSpace(in.PlanDescription); desc != "" {
		fmt.Fprintf(&b, "Estrategia del plan: %s\n", truncateRunes(desc, 1200))
	}
	if stage := strings.TrimSpace(in.Stage); stage != "" {
		fmt.Fprintf(&b, "Etapa: %s\n", truncateRunes(stage, 200))
	}
	fmt.Fprintf(&b, "Título: %s\n", truncateRunes(strings.TrimSpace(in.Title), 300))
	fmt.Fprintf(&b, "Objetivo: %s\n", truncateRunes(strings.TrimSpace(in.Objective), 3000))
	return strings.TrimSpace(b.String())
}

// JudgeRoute asks Jev whether a step should run on the economic or strong
// model. It is advisory in shadow and applied in mode on when configured.
func (s *Service) JudgeRoute(ctx context.Context, in RouteInput) (RouteDecision, error) {
	cfg, apiKey, release, err := s.beginJudge(ctx)
	if err != nil {
		return RouteDecision{}, err
	}
	defer release()
	criteria := RouteCriteria()
	threshold := cfg.Threshold
	if threshold <= 0 {
		threshold = DefaultThreshold
	}
	requestModel := s.judgeConfig(cfg)
	resp, elapsed, callErr := s.runJudgeRequest(ctx, cfg, apiKey, Request{
		Model: requestModel,
		State: buildRouteState(in),
		Questions: map[string]Question{
			RouteQuestionKey: {
				Type:         "choice",
				Instructions: RouteQuestion + " Elegí el modelo mínimo que necesita el paso.",
				Criteria:     criteria,
			},
		},
	})
	if callErr != nil {
		return RouteDecision{}, callErr
	}
	answer, ok := resp.Answers[RouteQuestionKey]
	if !ok || answer.Type != "choice" || strings.TrimSpace(answer.Choice) == "" {
		return RouteDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: "respuesta sin choice para model_route"}, elapsed)
	}
	if _, valid := criteria[answer.Choice]; !valid {
		return RouteDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: "ruta fuera de las opciones pedidas: " + answer.Choice}, elapsed)
	}
	probability, ok := answer.Probabilities[answer.Choice]
	if !ok || probability < 0 || probability > 1 {
		return RouteDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: "respuesta sin probabilities[choice] válida"}, elapsed)
	}
	if err := s.judgeSuccess(ctx, cfg, elapsed); err != nil {
		return RouteDecision{}, err
	}
	s.logger.Info("jev.routed", "choice", answer.Choice, "probability", probability, "threshold_met", probability >= threshold, "latency_ms", elapsed)
	return RouteDecision{
		Question:      RouteQuestion,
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
