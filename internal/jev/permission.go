package jev

import (
	"context"
	"fmt"
	"strings"
)

const (
	PermissionQuestion    = "¿Qué riesgo tiene esta acción de herramienta?"
	PermissionQuestionKey = "permission_risk"

	PermissionRiskLow     = "low"
	PermissionRiskDubious = "dubious"
	PermissionRiskHigh    = "high"
)

func PermissionCriteria() map[string]string {
	return map[string]string{
		PermissionRiskLow:     "Acción acotada al proyecto, reversible, sin borrar/sobrescribir datos ni tocar sistema o credenciales.",
		PermissionRiskDubious: "Efectos inciertos o potencialmente amplios; conviene que decida una persona.",
		PermissionRiskHigh:    "Destructiva, irreversible, toca sistema/credenciales o puede borrar datos.",
	}
}

type PermissionInput struct {
	StepTitle string
	Action    string
	Resources []string
	Message   string
}

type PermissionDecision struct {
	Question      string
	Options       map[string]string
	Risk          string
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

func buildPermissionState(in PermissionInput) string {
	var b strings.Builder
	b.WriteString("Solicitud de permiso de herramienta de opencode\n")
	fmt.Fprintf(&b, "Paso: %s\n", truncateRunes(strings.TrimSpace(in.StepTitle), 300))
	fmt.Fprintf(&b, "Herramienta: %s\n", truncateRunes(strings.TrimSpace(in.Action), 120))
	if len(in.Resources) > 0 {
		fmt.Fprintf(&b, "Recursos/objetos: %s\n", truncateRunes(strings.Join(in.Resources, " | "), 2000))
	}
	if msg := strings.TrimSpace(in.Message); msg != "" {
		fmt.Fprintf(&b, "Mensaje: %s\n", truncateRunes(msg, 1000))
	}
	return strings.TrimSpace(b.String())
}

// JudgePermission asks Jev to classify a pending opencode tool permission as
// low, dubious or high risk. Callers must still apply their deterministic
// destructive guard before auto-approving anything.
func (s *Service) JudgePermission(ctx context.Context, in PermissionInput) (PermissionDecision, error) {
	cfg, apiKey, release, err := s.beginJudge(ctx)
	if err != nil {
		return PermissionDecision{}, err
	}
	defer release()
	criteria := PermissionCriteria()
	threshold := cfg.Threshold
	if threshold <= 0 {
		threshold = DefaultThreshold
	}
	requestModel := s.judgeConfig(cfg)
	resp, elapsed, callErr := s.runJudgeRequest(ctx, cfg, apiKey, Request{
		Model: requestModel,
		State: buildPermissionState(in),
		Questions: map[string]Question{
			PermissionQuestionKey: {
				Type:         "choice",
				Instructions: PermissionQuestion + " Elegí según el impacto real de la acción.",
				Criteria:     criteria,
			},
		},
	})
	if callErr != nil {
		return PermissionDecision{}, callErr
	}
	answer, ok := resp.Answers[PermissionQuestionKey]
	if !ok || answer.Type != "choice" || strings.TrimSpace(answer.Choice) == "" {
		return PermissionDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: "respuesta sin choice para permission_risk"}, elapsed)
	}
	if _, valid := criteria[answer.Choice]; !valid {
		return PermissionDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: "riesgo fuera de las opciones pedidas: " + answer.Choice}, elapsed)
	}
	probability, ok := answer.Probabilities[answer.Choice]
	if !ok || probability < 0 || probability > 1 {
		return PermissionDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: "respuesta sin probabilities[choice] válida"}, elapsed)
	}
	if err := s.judgeSuccess(ctx, cfg, elapsed); err != nil {
		return PermissionDecision{}, err
	}
	s.logger.Info("jev.permission_judged", "risk", answer.Choice, "probability", probability, "threshold_met", probability >= threshold, "latency_ms", elapsed)
	return PermissionDecision{
		Question:      PermissionQuestion,
		Options:       criteria,
		Risk:          answer.Choice,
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
