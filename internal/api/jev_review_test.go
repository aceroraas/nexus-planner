package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"nexus/internal/planner"
)

func TestPlanReviewEndpointDeterministicAndWithJev(t *testing.T) {
	var reviewCalls atomic.Int32
	srv, store := jevTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		qs, _ := body["questions"].(map[string]any)
		if _, ok := qs["connectivity"]; ok {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model":   "typesafe/jev-1.14-20261014",
				"answers": map[string]any{"connectivity": map[string]any{"type": "noul", "noul": 0.99}},
			})
			return
		}
		if _, ok := qs["plan_review"]; ok {
			reviewCalls.Add(1)
			state, _ := body["state"].(string)
			if !strings.Contains(state, "Plan demo") || !strings.Contains(state, "falla en 1 de 1") {
				t.Errorf("state de revisión inesperado: %.300s", state)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "typesafe/jev-1.14-20261014", "provider": "TypeSafe",
				"answers": map[string]any{"plan_review": map[string]any{
					"type":          "choice",
					"choice":        "adjust",
					"probabilities": map[string]float64{"keep": 0.02, "adjust": 0.94, "human": 0.04},
					"confidence":    0.91,
				}},
				"usage": map[string]any{"input_tokens": 300, "output_tokens": 0, "cost": 0.0000126},
			})
			return
		}
		http.NotFound(w, r)
	})
	ctx := t.Context()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	rec := doJevRequest(srv, http.MethodPost, "/api/projects", `{"name":"Demo","path":`+jsonString(t, t.TempDir())+`}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("project = %d %s", rec.Code, rec.Body.String())
	}
	var project planner.Project
	_ = json.Unmarshal(rec.Body.Bytes(), &project)
	rec = doJevRequest(srv, http.MethodPost, "/api/plans", `{"project_id":`+jsonString(t, project.ID)+`,"name":"Plan demo","steps":[{"title":"Paso uno","prompt":"uno"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("plan = %d %s", rec.Code, rec.Body.String())
	}
	var plan planner.Plan
	_ = json.Unmarshal(rec.Body.Bytes(), &plan)
	run, err := store.CreateRun(ctx, plan.ID, "", "manual")
	if err != nil {
		t.Fatal(err)
	}
	run, _ = store.GetRun(ctx, run.ID)
	run.Steps[0].Status = planner.StepFailed
	run.Steps[0].Error = "boom"
	run.Steps[0].CostUSD = 0.25
	if err := store.UpdateRunStep(ctx, run.Steps[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(ctx, run.ID, planner.RunFailed, "falló"); err != nil {
		t.Fatal(err)
	}

	// Sin key: historial determinístico, sin llamada al proveedor.
	rec = doJevRequest(srv, http.MethodPost, "/api/plans/"+plan.ID+"/review", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("review sin key = %d %s", rec.Code, rec.Body.String())
	}
	var first struct {
		History    planner.PlanHistory   `json:"history"`
		Issues     []string              `json:"issues"`
		Suggestion *planReviewSuggestion `json:"suggestion"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if first.History.TotalRuns != 1 || first.History.FailedRuns != 1 || first.History.TotalCostUSD != 0.25 || len(first.History.Steps) != 1 {
		t.Fatalf("historial = %+v", first.History)
	}
	if len(first.Issues) == 0 || !strings.Contains(strings.Join(first.Issues, "|"), "falla en 1 de 1") {
		t.Fatalf("issues = %v", first.Issues)
	}
	if first.Suggestion == nil || first.Suggestion.Available || first.Suggestion.Reason != "Jev no configurado" {
		t.Fatalf("sugerencia sin key = %+v", first.Suggestion)
	}
	if reviewCalls.Load() != 0 {
		t.Fatalf("sin key no debe llamar a Jev: %d", reviewCalls.Load())
	}

	// Activar y revisar con Jev.
	rec = doJevRequest(srv, http.MethodPost, "/api/jev/activate", `{"provider":"openrouter","api_key":"sk-buena"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("activar = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJevRequest(srv, http.MethodPost, "/api/plans/"+plan.ID+"/review", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("review con Jev = %d %s", rec.Code, rec.Body.String())
	}
	var second struct {
		Suggestion *planReviewSuggestion `json:"suggestion"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	sg := second.Suggestion
	if sg == nil || !sg.Available || sg.Fallback || sg.Choice != "adjust" || sg.Probability != 0.94 || sg.Threshold != 0.90 || !sg.ThresholdMet ||
		sg.CostUSD != 0.0000126 || sg.ModelUsed != "typesafe/jev-1.14-20261014" {
		t.Fatalf("sugerencia con Jev = %+v", sg)
	}
	if reviewCalls.Load() != 1 {
		t.Fatalf("review calls = %d", reviewCalls.Load())
	}
	reviews, err := store.ListPlanReviews(ctx, plan.ID, 10)
	if err != nil || len(reviews) != 1 || reviews[0].Choice != "adjust" || reviews[0].ID == "" || reviews[0].ProjectID != project.ID {
		t.Fatalf("revisiones persistidas = %+v, %v", reviews, err)
	}
	rec = doJevRequest(srv, http.MethodGet, "/api/plans/"+plan.ID+"/reviews", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"choice":"adjust"`) {
		t.Fatalf("GET reviews = %d %s", rec.Code, rec.Body.String())
	}
	// Plan inexistente.
	rec = doJevRequest(srv, http.MethodPost, "/api/plans/no-existe/review", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("plan inexistente = %d", rec.Code)
	}
}
