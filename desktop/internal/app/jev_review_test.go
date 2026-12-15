package app

import (
	"testing"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

func TestPlanReviewAndRoutingViews(t *testing.T) {
	a := New(nexusapi.New("http://127.0.0.1:1", "nexus", ""))
	tt := ui.NewTester(func() {
		a.planReviewView(nexusapi.PlanReview{
			History: nexusapi.PlanHistory{
				TotalRuns: 2, CompletedRuns: 1, FailedRuns: 1,
				TotalCostUSD: 0.60, AvgCostCompleted: 0.60, TotalJevCostUSD: 0.00003,
				Steps: []nexusapi.PlanStepHistory{{
					Title: "Paso uno", Runs: 2, Completed: 1, Failed: 1, AvgCostUSD: 0.2,
					Decisions: map[string]int{"retry": 2}, Routing: map[string]int{"strong": 1},
				}},
			},
			Issues: []string{"El paso «Paso uno» falla en 1 de 2 ejecuciones."},
			Suggestion: &nexusapi.PlanReviewSuggestion{
				Available: true, Question: "¿Conviene ajustar este plan?", Choice: "adjust",
				Probability: 0.94, Threshold: 0.90, ThresholdMet: true, ModelUsed: "typesafe/jev-1.14-20261014",
			},
		})
	}, 1000, 500)
	waitText(t, tt, "Optimización con Jev")
	waitText(t, tt, "Costo total US$ 0.6000")
	waitText(t, tt, "promedio por completado US$ 0.6000")
	waitText(t, tt, "falla en 1 de 2 ejecuciones")
	waitText(t, tt, "Ajustar plan")
	waitText(t, tt, "Paso uno")

	ttRoute := ui.NewTester(func() {
		a.jevRoutingView(&nexusapi.JevRouting{
			Mode: "shadow", Question: "¿Este paso necesita el modelo fuerte o alcanza con el económico?",
			Choice: "economic", Probability: 0.93, Threshold: 0.90, ThresholdMet: true,
			PreviousModel: "base/model", RoutedModel: "economic/model",
			Applied: false, SkippedReason: "modo sombra: sugerencia registrada sin aplicar",
		})
	}, 900, 300)
	waitText(t, ttRoute, "Ruteo de modelo con Jev")
	waitText(t, ttRoute, "Modelo económico")
	waitText(t, ttRoute, "modo Sombra · no aplicado")
	waitText(t, ttRoute, "base/model → economic/model")
}
