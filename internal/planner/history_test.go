package planner

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanHistoryAggregatesRunsCostsAndJevDecisions(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{
		ProjectID: project.ID, Name: "Plan", Enabled: true, Description: "estrategia",
		Steps: []Step{
			{Title: "Uno", Prompt: "uno", Model: "base/model"},
			{Title: "Dos", Prompt: "dos"},
		},
	})
	// Run 1 completed with two steps, decisions and routing.
	run1, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	run1.Status = RunCompleted
	_ = store.UpdateRun(ctx, run1)
	run1, _ = store.GetRun(ctx, run1.ID)
	run1.Steps[0].Status = StepCompleted
	run1.Steps[0].InputTokens = 100
	run1.Steps[0].OutputTokens = 20
	run1.Steps[0].CostUSD = 0.10
	run1.Steps[0].JevDecisions = []JevDecision{
		{Mode: JevModeOn, Choice: "retry", Probability: 0.95, Threshold: 0.90, ThresholdMet: true, Applied: true, CostUSD: 0.00001},
		{Mode: JevModeOn, Choice: "continue", Probability: 0.94, Threshold: 0.90, ThresholdMet: true, Applied: true, CostUSD: 0.00002},
	}
	run1.Steps[0].JevRouting = &JevRouting{Mode: JevModeOn, Choice: "strong", Probability: 0.93, Threshold: 0.90, ThresholdMet: true, Applied: true, CostUSD: 0.00004}
	run1.Steps[0].JevPermissions = []JevPermissionDecision{{Mode: JevModeOn, RequestID: "p1", Action: "bash", Allowlisted: true, AutoApproved: true, CostUSD: 0.00002}}
	if err := store.UpdateRunStep(ctx, run1.Steps[0]); err != nil {
		t.Fatal(err)
	}
	run1.Steps[1].Status = StepCompleted
	run1.Steps[1].InputTokens = 200
	run1.Steps[1].OutputTokens = 50
	run1.Steps[1].CostUSD = 0.20
	run1.Steps[1].JevDecisions = []JevDecision{
		{Mode: JevModeOn, Choice: "continue", Probability: 0.92, Threshold: 0.90, ThresholdMet: true, Applied: true},
	}
	if err := store.UpdateRunStep(ctx, run1.Steps[1]); err != nil {
		t.Fatal(err)
	}
	// Run 2 failed on step 1.
	run2, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	run2.Status = RunFailed
	_ = store.UpdateRun(ctx, run2)
	run2, _ = store.GetRun(ctx, run2.ID)
	run2.Steps[0].Status = StepFailed
	run2.Steps[0].Error = "boom"
	run2.Steps[0].InputTokens = 300
	run2.Steps[0].OutputTokens = 10
	run2.Steps[0].CostUSD = 0.30
	run2.Steps[0].JevDecisions = []JevDecision{
		{Mode: JevModeOn, Choice: "retry", Probability: 0.96, Threshold: 0.90, ThresholdMet: true, Applied: true, FailureClass: "permanent", FailureProbability: 0.2},
	}
	run2.Steps[0].JevRouting = &JevRouting{Mode: JevModeOn, Fallback: true, FallbackReason: "No se pudo conectar con Jev"}
	if err := store.UpdateRunStep(ctx, run2.Steps[0]); err != nil {
		t.Fatal(err)
	}
	run2.Steps[1].Status = StepPending
	_ = store.UpdateRunStep(ctx, run2.Steps[1])

	h, err := store.PlanHistory(ctx, plan.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	if h.TotalRuns != 2 || h.CompletedRuns != 1 || h.FailedRuns != 1 {
		t.Fatalf("runs = %+v", h)
	}
	if math.Abs(h.TotalCostUSD-0.60) > 1e-9 || math.Abs(h.AvgCostCompleted-0.30) > 1e-9 {
		t.Fatalf("costos = total %.4f avg %.4f (solo run completado)", h.TotalCostUSD, h.AvgCostCompleted)
	}
	// decisiones 0.00001+0.00002 + ruteo 0.00004 + permiso 0.00002
	if math.Abs(h.TotalJevCostUSD-0.00009) > 1e-9 {
		t.Fatalf("jev cost = %f", h.TotalJevCostUSD)
	}
	if h.TotalInputTokens != 600 || h.TotalOutputTokens != 80 {
		t.Fatalf("tokens = %d/%d", h.TotalInputTokens, h.TotalOutputTokens)
	}
	if len(h.Steps) != 2 {
		t.Fatalf("steps = %+v", h.Steps)
	}
	s0 := h.Steps[0]
	if s0.Runs != 2 || s0.Completed != 1 || s0.Failed != 1 || s0.Decisions["retry"] != 2 || s0.Decisions["continue"] != 1 ||
		s0.Retries != 2 || s0.Escalations != 0 || s0.Routing["strong"] != 1 || s0.Fallbacks != 1 ||
		s0.LastChoice == "" || s0.AvgInputTokens != 200 || math.Abs(s0.AvgCostUSD-0.20) > 1e-9 {
		t.Fatalf("step 0 = %+v", s0)
	}
	foundFailSignal := false
	for _, sig := range h.Signals {
		if len(sig) > 0 && strings.Contains(sig, "falla en 1 de 2") {
			foundFailSignal = true
		}
		if strings.Contains(sig, "reintentar") || strings.Contains(sig, "escalar") || strings.Contains(sig, "fallback") {
			// signals may exist; just ensure format does not panic
		}
	}
	if !foundFailSignal {
		t.Fatalf("señales = %v", h.Signals)
	}
	// El historial no modifica los runs pasados.
	again, _ := store.GetRun(ctx, run1.ID)
	if again.Steps[0].CostUSD != 0.10 || len(again.Steps[0].JevDecisions) != 2 {
		t.Fatalf("run histórico mutado: %+v", again.Steps[0])
	}
}
