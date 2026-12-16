package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"nexus/internal/planner"
)

func TestTelemetrySwitchEndpointsAndLayerClears(t *testing.T) {
	srv, store := jevTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("los endpoints de telemetría no deben llamar al proveedor")
	})
	ctx := t.Context()
	rec := doJevRequest(srv, http.MethodGet, "/api/telemetry", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get telemetry = %d %s", rec.Code, rec.Body.String())
	}
	var state planner.TelemetryState
	_ = json.Unmarshal(rec.Body.Bytes(), &state)
	if state.Enabled || state.Explicit != "" || state.DerivedFromJev || state.RetentionDays != planner.TelemetryRetentionDays {
		t.Fatalf("default = %+v", state)
	}
	rec = doJevRequest(srv, http.MethodPut, "/api/telemetry", `{"enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("put on = %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &state)
	if !state.Enabled || state.Explicit != "on" || state.WindowStart == nil {
		t.Fatalf("put on state = %+v", state)
	}
	rec = doJevRequest(srv, http.MethodPut, "/api/telemetry", `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("put sin enabled = %d", rec.Code)
	}

	// Seed simple, learned and security layers.
	if err := store.RecordStepAttempt(ctx, planner.TelemetryStepAttempt{RunID: "r1", StepID: "s1", ProjectID: "p1", Attempt: 1, Status: planner.StepCompleted}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenTelemetryEventID(ctx, planner.TelemetryEvent{ProjectID: "p1", RunID: "r1", Kind: "permission", RefID: "req"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSecurityPermissionAudit(ctx, planner.JevPermissionDecision{ID: "sec1", RequestID: "req", Mode: planner.JevModeOn, Risk: "low", Probability: 0.95, Allowlisted: true, AutoApproved: true}, "r1", "s1", "p1"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertLearningDecision(ctx, planner.LearningDecision{DecisionID: "l1", Type: "step", ProjectID: "p1", Probability: 0.96, Outcome: planner.JevOutcomeCorrect, Applied: true}); err != nil {
		t.Fatal(err)
	}
	rec = doJevRequest(srv, http.MethodGet, "/api/telemetry", "")
	_ = json.Unmarshal(rec.Body.Bytes(), &state)
	if state.SimpleRecords != 2 || state.LearnedOutcomes != 1 || state.SecurityRecords != 1 {
		t.Fatalf("counts = %+v", state)
	}

	// Clear simple records: learned + security survive.
	rec = doJevRequest(srv, http.MethodDelete, "/api/telemetry", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("clear telemetry = %d %s", rec.Code, rec.Body.String())
	}
	var clearResp struct {
		Cleared int64                  `json:"cleared"`
		State   planner.TelemetryState `json:"state"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &clearResp)
	if clearResp.Cleared < 2 || clearResp.State.SimpleRecords != 0 || clearResp.State.LearnedOutcomes != 1 || clearResp.State.SecurityRecords != 1 {
		t.Fatalf("clear simple = %+v", clearResp)
	}
	rec = doJevRequest(srv, http.MethodGet, "/api/jev/calibration", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"records":1`) {
		t.Fatalf("calibración debe sobrevivir = %d %s", rec.Code, rec.Body.String())
	}

	// Clear learning requires explicit confirm and clears everything.
	if err := store.RecordStepAttempt(ctx, planner.TelemetryStepAttempt{RunID: "r2", StepID: "s2", Attempt: 1, Status: planner.StepCompleted}); err != nil {
		t.Fatal(err)
	}
	rec = doJevRequest(srv, http.MethodDelete, "/api/telemetry/learning", `{"confirm":false}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("clear learning sin confirm = %d", rec.Code)
	}
	rec = doJevRequest(srv, http.MethodDelete, "/api/telemetry/learning", `{"confirm":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear learning = %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &clearResp)
	if clearResp.State.SimpleRecords != 0 || clearResp.State.LearnedOutcomes != 0 || clearResp.State.SecurityRecords != 0 {
		t.Fatalf("clear total = %+v", clearResp)
	}
	rec = doJevRequest(srv, http.MethodPut, "/api/telemetry", `{"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("put off = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJevRequest(srv, http.MethodGet, "/api/jev/calibration/export", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("export con telemetría apagada = %d %s", rec.Code, rec.Body.String())
	}
}

func TestTelemetryDefaultFromJevKeyAndPlanReviewOff(t *testing.T) {
	reviewCalls := int32(0)
	srv, store := jevTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		qs, _ := body["questions"].(map[string]any)
		if _, ok := qs["connectivity"]; ok {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "typesafe/jev-1.14-20261014", "provider": "TypeSafe",
				"answers": map[string]any{"connectivity": map[string]any{"type": "noul", "noul": 0.99}},
			})
			return
		}
		if _, ok := qs["plan_review"]; ok {
			reviewCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "typesafe/jev-1.14-20261014", "provider": "TypeSafe",
				"answers": map[string]any{"plan_review": map[string]any{
					"type": "choice", "choice": "keep", "probabilities": map[string]float64{"keep": 0.95},
				}},
				"usage": map[string]any{"input_tokens": 100, "output_tokens": 0, "cost": 0.00001},
			})
			return
		}
		http.NotFound(w, r)
	})
	ctx := t.Context()
	rec := doJevRequest(srv, http.MethodPost, "/api/projects", `{"name":"Demo","path":`+jsonString(t, t.TempDir())+`}`)
	var project planner.Project
	_ = json.Unmarshal(rec.Body.Bytes(), &project)
	rec = doJevRequest(srv, http.MethodPost, "/api/plans", `{"project_id":`+jsonString(t, project.ID)+`,"name":"Plan","steps":[{"title":"Uno"}]}`)
	var plan planner.Plan
	_ = json.Unmarshal(rec.Body.Bytes(), &plan)

	// Without key telemetry is off by default and review does not call Jev.
	rec = doJevRequest(srv, http.MethodGet, "/api/telemetry", "")
	var state planner.TelemetryState
	_ = json.Unmarshal(rec.Body.Bytes(), &state)
	if state.Enabled || state.DerivedFromJev || state.Explicit != "" {
		t.Fatalf("sin key = %+v", state)
	}
	rec = doJevRequest(srv, http.MethodPost, "/api/plans/"+plan.ID+"/review", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Telemetría apagada") || reviewCalls != 0 {
		t.Fatalf("review sin telemetría = %d %s calls=%d", rec.Code, rec.Body.String(), reviewCalls)
	}
	rec = doJevRequest(srv, http.MethodPost, "/api/jev/decisions/x/outcome", `{"outcome":"correct"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("label sin telemetría = %d %s", rec.Code, rec.Body.String())
	}
	// Activating the key turns the derived default on (no explicit preference).
	rec = doJevRequest(srv, http.MethodPost, "/api/jev/activate", `{"provider":"openrouter","api_key":"sk-buena"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("activate = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJevRequest(srv, http.MethodGet, "/api/telemetry", "")
	_ = json.Unmarshal(rec.Body.Bytes(), &state)
	if !state.Enabled || !state.DerivedFromJev || state.Explicit != "" || state.WindowStart != nil {
		t.Fatalf("derived on = %+v", state)
	}
	rec = doJevRequest(srv, http.MethodPost, "/api/plans/"+plan.ID+"/review", "")
	if rec.Code != http.StatusOK || reviewCalls != 1 || !strings.Contains(rec.Body.String(), `"choice":"keep"`) {
		t.Fatalf("review con key = %d %s calls=%d", rec.Code, rec.Body.String(), reviewCalls)
	}
	reviews, _ := store.ListPlanReviews(ctx, plan.ID, 10)
	if len(reviews) != 1 || reviews[0].Choice != "keep" {
		t.Fatalf("reviews = %+v", reviews)
	}
	// Removing the key returns the derived default to off; no explicit pref.
	rec = doJevRequest(srv, http.MethodDelete, "/api/jev/config", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("remove key = %d", rec.Code)
	}
	rec = doJevRequest(srv, http.MethodGet, "/api/telemetry", "")
	_ = json.Unmarshal(rec.Body.Bytes(), &state)
	if state.Enabled || state.DerivedFromJev {
		t.Fatalf("sin key tras quitar = %+v", state)
	}
}
