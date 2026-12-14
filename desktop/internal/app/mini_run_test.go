package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/nexusapi"
)

func TestMiniCurrentStepPriority(t *testing.T) {
	run := nexusapi.Run{Steps: []nexusapi.RunStep{
		{Position: 0, Title: "pending", Status: "pending"},
		{Position: 1, Title: "failed", Status: "failed"},
		{Position: 2, Title: "approval", Status: "waiting_approval"},
		{Position: 3, Title: "running", Status: "running"},
	}}
	step, ok := miniCurrentStep(run)
	if !ok || step.Title != "running" {
		t.Fatalf("miniCurrentStep = %+v, %v; quiero running", step, ok)
	}
	run.Steps[3].Status = "completed"
	step, _ = miniCurrentStep(run)
	if step.Title != "approval" {
		t.Fatalf("sin running, quiero approval; got %+v", step)
	}
	run.Steps[2].Status = "completed"
	step, _ = miniCurrentStep(run)
	if step.Title != "failed" {
		t.Fatalf("sin approval, quiero failed; got %+v", step)
	}
}

func TestMiniRunViewShowsActions(t *testing.T) {
	a := New(nexusapi.New("http://127.0.0.1:1", "nexus", ""))
	a.miniState.Set(miniRunState{runID: "r1", run: nexusapi.Run{
		ID: "r1", Title: "Carril desktop", Status: "waiting_approval",
		Steps: []nexusapi.RunStep{
			{ID: "s1", Position: 0, Stage: "diagnosticar", Title: "Inicio", Status: "waiting_approval", Approval: true, InputTokens: 1234, OutputTokens: 567, CostUSD: 0.0123},
		},
	}})
	tt := ui.NewTester(a.miniRunView, 380, 280)
	tt.Frame()
	for _, want := range []string{"Carril desktop", "Paso 1/1", "Aprobar paso", "Rechazar paso", "Cancelar", "Abrir run completo"} {
		if !tt.HasText(want) {
			t.Fatalf("la mini ventana no muestra %q: %q", want, tt.Texts())
		}
	}
	if got := miniMetrics(a.miniState.Peek().run); got == "" {
		t.Fatal("miniMetrics vacío")
	}
}
