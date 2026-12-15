package nexusapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReviewPlanClientUsesRealShape(t *testing.T) {
	var seen string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Method + " " + r.URL.Path
		_, _ = w.Write([]byte(`{
			"history": {"plan_id":"pl1","plan_name":"Plan","total_runs":1,"completed_runs":0,"failed_runs":1,
				"total_cost_usd":0.25,"avg_cost_completed_usd":0,"total_jev_cost_usd":0.00001,
				"steps":[{"step_id":"s1","title":"Uno","runs":1,"completed":0,"failed":1,
					"avg_cost_usd":0.25,"decisions":{"retry":1},"routing":{"strong":1}}],
				"signals":["El paso «Uno» falla en 1 de 1 ejecuciones."]},
			"issues": ["El paso «Uno» falla en 1 de 1 ejecuciones."],
			"suggestion": {"available":true,"question":"¿Conviene ajustar este plan?","choice":"adjust",
				"probability":0.94,"threshold":0.9,"threshold_met":true,"model_used":"typesafe/jev-1.14-20261014",
				"cost_usd":0.0000126,"latency_ms":8}
		}`))
	}))
	defer server.Close()
	review, err := New(server.URL, "nexus", "").ReviewPlan(context.Background(), "pl1")
	if err != nil {
		t.Fatal(err)
	}
	if seen != "POST /api/plans/pl1/review" {
		t.Fatalf("request = %q", seen)
	}
	if review.History.TotalRuns != 1 || len(review.History.Steps) != 1 || review.History.Steps[0].Routing["strong"] != 1 {
		t.Fatalf("history = %+v", review.History)
	}
	if len(review.Issues) != 1 || !strings.Contains(review.Issues[0], "falla") {
		t.Fatalf("issues = %v", review.Issues)
	}
	if review.Suggestion == nil || review.Suggestion.Choice != "adjust" || review.Suggestion.Probability != 0.94 || review.Suggestion.CostUSD != 0.0000126 {
		t.Fatalf("suggestion = %+v", review.Suggestion)
	}
}
