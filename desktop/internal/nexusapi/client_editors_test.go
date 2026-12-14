package nexusapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// editorDaemon serves the exact shapes the task/plan handlers and the
// model/skill/secret catalogs return, and records every request body.
func editorDaemon(t *testing.T, bodies *map[string]map[string]any, seen *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.Method+" "+r.URL.RequestURI())
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			var body map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("body inválido en %s %s: %v", r.Method, r.URL.Path, err)
			}
			(*bodies)[r.Method+" "+r.URL.Path] = body
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/models":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "modelo-fuerte", "model_id": "modelo-fuerte", "provider_id": "opencode",
					"name": "Modelo Fuerte", "variants": []map[string]any{{"id": "high"}, {"id": "low"}},
					"context": 200000, "input": []string{"text"}, "enabled": true},
			}})
		case "GET /api/skills":
			if r.URL.Query().Get("project_id") != "p1" {
				t.Errorf("skills project_id = %q", r.URL.Query().Get("project_id"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "go-review", "name": "Go review", "description": "Revisa Go", "path": "/skills/go-review"},
			}})
		case "GET /api/secrets":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "sec1", "project_id": "", "name": "NEXUS_GLOBAL_TOKEN", "scope": "global"},
			}})
		case "GET /api/projects/p1/secrets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "sec1", "project_id": "", "name": "NEXUS_GLOBAL_TOKEN", "scope": "global"},
					{"id": "sec2", "project_id": "p1", "name": "NEXUS_API_KEY", "scope": "project"},
				},
				"project_loaded": true,
			})
		case "POST /api/tasks":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "t9", "project_id": "p1", "title": "Objetivo", "status": "todo",
				"priority": 1, "mode": "direct", "direct_prompt": "Hacé X",
				"skills": []string{"go-review"}, "secrets": []string{"NEXUS_API_KEY"},
			})
		case "PATCH /api/tasks/t1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "t1", "project_id": "p1", "title": "Editada", "status": "doing", "mode": "plan",
			})
		case "DELETE /api/tasks/t1", "DELETE /api/plans/pl1":
			w.WriteHeader(http.StatusNoContent)
		case "POST /api/plans":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "pl9", "project_id": "p1", "name": "Carril nuevo", "enabled": true,
				"steps": []map[string]any{{"id": "s9", "position": 0, "title": "Paso uno"}},
			})
		case "PATCH /api/plans/pl1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "pl1", "project_id": "p1", "name": "Carril", "enabled": true,
				"steps": []map[string]any{{"id": "s1", "position": 0, "title": "Inicio"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestCatalogModelsSkillsSecrets(t *testing.T) {
	bodies := map[string]map[string]any{}
	var seen []string
	server := editorDaemon(t, &bodies, &seen)
	defer server.Close()
	client := New(server.URL, "nexus", "secreto")
	ctx := context.Background()

	models, err := client.Models(ctx)
	if err != nil || len(models) != 1 {
		t.Fatalf("Models = %+v, %v", models, err)
	}
	if got := models[0].Value(); got != "opencode/modelo-fuerte" {
		t.Fatalf("Model.Value = %q", got)
	}
	if len(models[0].Variants) != 2 || models[0].Variants[0].ID != "high" {
		t.Fatalf("Variants = %+v", models[0].Variants)
	}

	skills, err := client.Skills(ctx, "p1")
	if err != nil || len(skills) != 1 || skills[0].ID != "go-review" {
		t.Fatalf("Skills = %+v, %v", skills, err)
	}

	global, err := client.GlobalSecrets(ctx)
	if err != nil || len(global) != 1 || global[0].Name != "NEXUS_GLOBAL_TOKEN" || global[0].Scope != "global" {
		t.Fatalf("GlobalSecrets = %+v, %v", global, err)
	}
	project, err := client.ProjectSecrets(ctx, "p1")
	if err != nil || len(project) != 2 || project[1].Name != "NEXUS_API_KEY" {
		t.Fatalf("ProjectSecrets = %+v, %v", project, err)
	}
}

func TestTaskCreateUpdateDeleteShapes(t *testing.T) {
	bodies := map[string]map[string]any{}
	var seen []string
	server := editorDaemon(t, &bodies, &seen)
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	due := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	created, err := client.CreateTask(ctx, TaskInput{
		ProjectID: "p1", Title: "Objetivo", Description: "Criterios", Status: "todo",
		Priority: 1, DueAt: &due, Mode: "direct", DirectPrompt: "Hacé X",
		Model: "opencode/modelo-fuerte", Effort: "high",
		Skills: []string{"go-review"}, Secrets: []string{"NEXUS_API_KEY"},
	})
	if err != nil || created.ID != "t9" {
		t.Fatalf("CreateTask = %+v, %v", created, err)
	}
	body := bodies["POST /api/tasks"]
	for key, want := range map[string]any{
		"project_id": "p1", "title": "Objetivo", "status": "todo", "mode": "direct",
		"direct_prompt": "Hacé X", "due_at": "2026-12-20T00:00:00Z", "plan_id": "",
	} {
		if body[key] != want {
			t.Fatalf("POST /api/tasks %s = %v, quiero %v (body %v)", key, body[key], want, body)
		}
	}

	updated, err := client.UpdateTask(ctx, "t1", TaskInput{
		ProjectID: "p1", Title: "Editada", Status: "doing", Mode: "plan", PlanID: "pl1",
	})
	if err != nil || updated.Title != "Editada" {
		t.Fatalf("UpdateTask = %+v, %v", updated, err)
	}
	body = bodies["PATCH /api/tasks/t1"]
	if _, ok := body["project_id"]; ok {
		t.Fatalf("PATCH no debe mandar project_id: %v", body)
	}
	// due_at null and empty arrays, exactly like the web UI sends.
	if body["due_at"] != nil {
		t.Fatalf("due_at = %v, quiero null", body["due_at"])
	}
	if skills, ok := body["skills"].([]any); !ok || len(skills) != 0 {
		t.Fatalf("skills = %v, quiero []", body["skills"])
	}

	if err := client.DeleteTask(ctx, "t1"); err != nil {
		t.Fatalf("DeleteTask: %v", err)
	}
}

func TestPlanCreateUpdateDeleteShapes(t *testing.T) {
	bodies := map[string]map[string]any{}
	var seen []string
	server := editorDaemon(t, &bodies, &seen)
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	enabled := true
	model, effort := "opencode/modelo-fuerte", "high"
	created, err := client.CreatePlan(ctx, PlanInput{
		ProjectID: "p1", Name: "Carril nuevo", Description: "Estrategia",
		Enabled: &enabled, Model: &model, Effort: &effort,
		Steps: []StepInput{{Stage: "Etapa 1", Title: "Paso uno", Prompt: "Hacé X", Approval: true}},
	})
	if err != nil || created.ID != "pl9" || len(created.Steps) != 1 {
		t.Fatalf("CreatePlan = %+v, %v", created, err)
	}
	body := bodies["POST /api/plans"]
	if body["project_id"] != "p1" || body["model"] != model || body["effort"] != effort || body["enabled"] != true {
		t.Fatalf("POST /api/plans body = %v", body)
	}
	steps, ok := body["steps"].([]any)
	if !ok || len(steps) != 1 {
		t.Fatalf("steps = %v", body["steps"])
	}
	step := steps[0].(map[string]any)
	if step["id"] != "" || step["title"] != "Paso uno" || step["approval"] != true {
		t.Fatalf("step = %v", step)
	}
	if skills, ok := step["skills"].([]any); !ok || len(skills) != 0 {
		t.Fatalf("step skills = %v, quiero []", step["skills"])
	}

	emptyModel, emptyEffort := "", ""
	updated, err := client.UpdatePlan(ctx, "pl1", PlanInput{
		Name: "Carril", Enabled: &enabled, Model: &emptyModel, Effort: &emptyEffort,
		Steps: []StepInput{{ID: "s1", Title: "Inicio"}},
	})
	if err != nil || updated.ID != "pl1" {
		t.Fatalf("UpdatePlan = %+v, %v", updated, err)
	}
	body = bodies["PATCH /api/plans/pl1"]
	// Clearing the plan default must send "" (pointer), not omit the field.
	if body["model"] != "" || body["effort"] != "" {
		t.Fatalf("PATCH model/effort = %v/%v, quiero \"\" explícito", body["model"], body["effort"])
	}

	if err := client.DeletePlan(ctx, "pl1"); err != nil {
		t.Fatalf("DeletePlan: %v", err)
	}
}

func TestEditorErrorsInSpanish(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": "invalid step directory", "detail": "el paso \"X\" apunta a \"nope\", que no existe",
		})
	}))
	defer server.Close()
	client := New(server.URL, "nexus", "")
	_, err := client.UpdatePlan(context.Background(), "pl1", PlanInput{Name: "Carril"})
	if err == nil || !strings.Contains(err.Error(), "nexusd respondió 400") ||
		!strings.Contains(err.Error(), "no existe") {
		t.Fatalf("error = %v", err)
	}
}
