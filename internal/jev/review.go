package jev

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

const (
	PlanReviewQuestion    = "¿Conviene ajustar este plan?"
	PlanReviewQuestionKey = "plan_review"

	PlanReviewKeep   = "keep"
	PlanReviewAdjust = "adjust"
	PlanReviewHuman  = "human"
)

func PlanReviewCriteria() map[string]string {
	return map[string]string{
		PlanReviewKeep:   "El plan funciona y el historial no muestra fallos repetidos; no hace falta cambiarlo.",
		PlanReviewAdjust: "El plan necesita ajustes concretos en pasos, prompts, modelos o reintentos según el historial.",
		PlanReviewHuman:  "El historial es insuficiente o conflictivo; hace falta revisión humana detallada.",
	}
}

type PlanReviewStep struct {
	Title           string
	Model           string
	Runs            int
	Completed       int
	Failed          int
	AvgCostUSD      float64
	AvgInputTokens  int
	AvgOutputTokens int
	Decisions       map[string]int
	Fallbacks       int
	Retries         int
	Escalations     int
	Routing         map[string]int
	LastChoice      string
	LastProbability float64
}

type PlanReviewInput struct {
	PlanName         string
	PlanDescription  string
	TotalRuns        int
	CompletedRuns    int
	FailedRuns       int
	TotalCostUSD     float64
	AvgCostCompleted float64
	JevCostUSD       float64
	Steps            []PlanReviewStep
	Signals          []string
}

type PlanReviewDecision struct {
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

func sortedCounts(m map[string]int) string {
	if len(m) == 0 {
		return "—"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

func buildPlanReviewState(in PlanReviewInput) string {
	var b strings.Builder
	b.WriteString("Historial de plan de Nexus Planner (solo resumen acotado)\n")
	fmt.Fprintf(&b, "Plan: %s\n", truncateRunes(strings.TrimSpace(in.PlanName), 300))
	if desc := strings.TrimSpace(in.PlanDescription); desc != "" {
		fmt.Fprintf(&b, "Descripción/estrategia: %s\n", truncateRunes(desc, 1200))
	}
	fmt.Fprintf(&b, "Runs: %d (completados %d, fallidos %d)\n", in.TotalRuns, in.CompletedRuns, in.FailedRuns)
	fmt.Fprintf(&b, "Costo ejecución total: US$ %.6f · promedio por run completado: US$ %.6f · costo Jev: US$ %.6f\n",
		in.TotalCostUSD, in.AvgCostCompleted, in.JevCostUSD)
	if len(in.Steps) > 0 {
		b.WriteString("Pasos:\n")
		for i, st := range in.Steps {
			if i >= 16 {
				b.WriteString("- … pasos restantes omitidos\n")
				break
			}
			fmt.Fprintf(&b, "- %s (modelo %s): %d ejecuciones, %d completadas, %d fallidas, costo promedio US$ %.6f, tokens promedio %d→%d; decisiones: %s; fallbacks=%d retries=%d escalations=%d; ruteo: %s",
				truncateRunes(strings.TrimSpace(st.Title), 180), truncateRunes(defaultOr(st.Model, "heredado"), 120),
				st.Runs, st.Completed, st.Failed, st.AvgCostUSD, st.AvgInputTokens, st.AvgOutputTokens,
				sortedCounts(st.Decisions), st.Fallbacks, st.Retries, st.Escalations, sortedCounts(st.Routing))
			if st.LastChoice != "" {
				fmt.Fprintf(&b, "; última decisión=%s (%.2f)", st.LastChoice, st.LastProbability)
			}
			b.WriteString("\n")
		}
	}
	if len(in.Signals) > 0 {
		b.WriteString("Señales detectadas:\n")
		for i, signal := range in.Signals {
			if i >= 12 {
				b.WriteString("- … señales restantes omitidas\n")
				break
			}
			fmt.Fprintf(&b, "- %s\n", truncateRunes(signal, 300))
		}
	}
	return truncateRunes(strings.TrimSpace(b.String()), 12000)
}

func defaultOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// ReviewPlan asks Jev to advise whether a plan should stay as is or be
// adjusted based on the bounded run history. It never edits the plan.
func (s *Service) ReviewPlan(ctx context.Context, in PlanReviewInput) (PlanReviewDecision, error) {
	cfg, apiKey, release, err := s.beginJudge(ctx)
	if err != nil {
		return PlanReviewDecision{}, err
	}
	defer release()
	criteria := PlanReviewCriteria()
	threshold := cfg.Threshold
	if threshold <= 0 {
		threshold = DefaultThreshold
	}
	requestModel := s.judgeConfig(cfg)
	resp, elapsed, callErr := s.runJudgeRequest(ctx, cfg, apiKey, Request{
		Model: requestModel,
		State: buildPlanReviewState(in),
		Questions: map[string]Question{
			PlanReviewQuestionKey: {
				Type:         "choice",
				Instructions: PlanReviewQuestion + " Basate solo en el historial y las señales del estado.",
				Criteria:     criteria,
			},
		},
	})
	if callErr != nil {
		return PlanReviewDecision{}, callErr
	}
	answer, ok := resp.Answers[PlanReviewQuestionKey]
	if !ok || answer.Type != "choice" || strings.TrimSpace(answer.Choice) == "" {
		return PlanReviewDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: "respuesta sin choice para plan_review"}, elapsed)
	}
	if _, valid := criteria[answer.Choice]; !valid {
		return PlanReviewDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: "revisión fuera de las opciones pedidas: " + answer.Choice}, elapsed)
	}
	probability, ok := answer.Probabilities[answer.Choice]
	if !ok || probability < 0 || probability > 1 {
		return PlanReviewDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: "respuesta sin probabilities[choice] válida"}, elapsed)
	}
	if err := s.judgeSuccess(ctx, cfg, elapsed); err != nil {
		return PlanReviewDecision{}, err
	}
	s.logger.Info("jev.plan_reviewed", "choice", answer.Choice, "probability", probability, "threshold_met", probability >= threshold, "latency_ms", elapsed)
	return PlanReviewDecision{
		Question:      PlanReviewQuestion,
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
