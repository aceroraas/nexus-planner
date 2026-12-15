package app

import (
	"testing"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

func TestProjectJevModeControlSaves(t *testing.T) {
	var recorded []recordedRequest
	server := editorNexusd(t, &recorded)
	defer server.Close()
	_, tt := openProjectInTester(t, server)
	waitText(t, tt, "Decisiones con Jev del proyecto")

	if err := tt.Click("Modo Jev del proyecto"); err != nil {
		t.Fatalf("abrir selector Jev: %v", err)
	}
	if err := tt.Click("Sombra (registra, no actúa)"); err != nil {
		t.Fatalf("elegir sombra: %v", err)
	}
	waitText(t, tt, "Decisiones con Jev del proyecto: Sombra.")
	body, ok := findRequest(recorded, "PATCH", "/api/projects/p1")
	if !ok || body["jev_mode"] != "shadow" {
		t.Fatalf("PATCH proyecto jev_mode = %v, ok=%v (requests %+v)", body, ok, recorded)
	}
}

func TestJevDecisionViewInRun(t *testing.T) {
	a := New(nexusapi.New("http://127.0.0.1:1", "nexus", ""))
	tt := ui.NewTester(func() {
		a.jevDecisionView(&nexusapi.JevDecision{
			Mode: "shadow", Question: "¿Cumplió el objetivo del paso?",
			Choice: "continue", Probability: 0.93, Threshold: 0.90, ThresholdMet: true,
			WouldAction: "continue", Applied: false, Fallback: false,
			ModelUsed: "typesafe/jev-1.14-20261014", LatencyMS: 17, CostUSD: 0.00002,
		}, 1, 1)
	}, 800, 300)
	waitText(t, tt, "Decisión de Jev")
	waitText(t, tt, "probabilidad 93% · supera umbral 0.90")
	waitText(t, tt, "habría elegido: Continuar")
	waitText(t, tt, "modo Sombra · no aplicada")

	ttOn := ui.NewTester(func() {
		a.jevDecisionView(&nexusapi.JevDecision{
			Mode: "on", Question: "¿Cumplió el objetivo del paso?",
			Choice: "retry", Probability: 0.97, Threshold: 0.90, ThresholdMet: true,
			WouldAction: "retry", Applied: true, Fallback: false, LatencyMS: 8,
		}, 1, 2)
	}, 800, 300)
	waitText(t, ttOn, "intento 1 de 2")
	waitText(t, ttOn, "eligió y se aplicó: Reintentar")
	waitText(t, ttOn, "modo Activo · aplicada")

	ttSkipped := ui.NewTester(func() {
		a.jevDecisionView(&nexusapi.JevDecision{
			Mode: "on", Question: "¿Cumplió el objetivo del paso?",
			Choice: "continue", Probability: 0.40, Threshold: 0.90, ThresholdMet: false,
			WouldAction: "continue", Applied: false, SkippedReason: "probabilidad debajo del umbral 0.90",
		}, 1, 1)
	}, 800, 300)
	waitText(t, ttSkipped, "No aplicada: probabilidad debajo del umbral 0.90.")

	ttFallback := ui.NewTester(func() {
		a.jevDecisionView(&nexusapi.JevDecision{
			Mode: "shadow", Question: "¿Cumplió el objetivo del paso?",
			Threshold: 0.90, Fallback: true, FallbackReason: "No se pudo conectar con Jev",
		}, 1, 1)
	}, 800, 300)
	waitText(t, ttFallback, "Jev no disponible (fallback)")
	waitText(t, ttFallback, "No se pudo conectar con Jev")
}
