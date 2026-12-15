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
		})
	}, 800, 300)
	waitText(t, tt, "Decisión de Jev")
	waitText(t, tt, "probabilidad 93% · supera umbral 0.90")
	waitText(t, tt, "habría elegido: Continuar")
	waitText(t, tt, "modo Sombra · no aplicada")

	ttFallback := ui.NewTester(func() {
		a.jevDecisionView(&nexusapi.JevDecision{
			Mode: "shadow", Question: "¿Cumplió el objetivo del paso?",
			Threshold: 0.90, Fallback: true, FallbackReason: "No se pudo conectar con Jev",
		})
	}, 800, 300)
	waitText(t, ttFallback, "Jev no disponible (fallback)")
	waitText(t, ttFallback, "No se pudo conectar con Jev")
}
