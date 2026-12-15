package nexusapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestJevModeFieldsInAPIClient(t *testing.T) {
	bodies := map[string]map[string]any{}
	seen := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body != nil {
			bodies[r.Method+" "+r.URL.Path] = body
		}
		encode := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.Method + " " + r.URL.Path {
		case "PATCH /api/projects/p1":
			encode(map[string]any{"id": "p1", "name": "Demo", "path": "/tmp/demo", "jev_mode": body["jev_mode"]})
		case "POST /api/plans":
			encode(map[string]any{
				"id": "pl1", "project_id": "p1", "name": "Plan", "enabled": true,
				"jev_mode": body["jev_mode"],
				"steps":    []map[string]any{{"id": "s1", "position": 0, "title": "Uno", "jev_mode": "on"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	project, err := client.UpdateProjectJevMode(ctx, "p1", " shadow ")
	if err != nil {
		t.Fatal(err)
	}
	if project.JevMode != "shadow" {
		t.Fatalf("project = %+v", project)
	}
	if got := bodies["PATCH /api/projects/p1"]; got["jev_mode"] != "shadow" {
		t.Fatalf("body PATCH = %v", got)
	}

	enabled := true
	model, effort, mode := "m", "high", "shadow"
	plan, err := client.CreatePlan(ctx, PlanInput{
		ProjectID: "p1", Name: "Plan", Enabled: &enabled, Model: &model, Effort: &effort, JevMode: &mode,
		Steps: []StepInput{{Title: "Uno", JevMode: "on"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.JevMode != "shadow" || len(plan.Steps) != 1 || plan.Steps[0].JevMode != "on" {
		t.Fatalf("plan = %+v", plan)
	}
	got := bodies["POST /api/plans"]
	if got["jev_mode"] != "shadow" {
		t.Fatalf("plan body jev_mode = %v", got["jev_mode"])
	}
	steps := got["steps"].([]any)
	if steps[0].(map[string]any)["jev_mode"] != "on" {
		t.Fatalf("step body = %v", steps[0])
	}
}
