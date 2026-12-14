package nexusapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeDaemon serves the exact JSON shapes nexusd serves today.
func fakeDaemon(t *testing.T, seen *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.Method+" "+r.URL.RequestURI())
		switch r.Method + " " + r.URL.Path {
		case "GET /api/opencode/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"running": true, "url": "http://127.0.0.1:4096", "version": "1.2.3",
			})
		case "GET /api/projects/p1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"project": map[string]any{"id": "p1", "name": "Nexus", "path": "/home/raas/nexus"},
				"tasks": []map[string]any{
					{"id": "t1", "project_id": "p1", "title": "Desktop P0", "status": "doing", "plan_id": "pl1", "mode": "plan"},
				},
				"plans": []map[string]any{
					{"id": "pl1", "project_id": "p1", "name": "Carril", "model": "modelo-base", "steps": []map[string]any{}},
				},
			})
		case "GET /api/tasks":
			if r.URL.Query().Get("project_id") != "p1" {
				t.Errorf("project_id = %q", r.URL.Query().Get("project_id"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "t1", "project_id": "p1", "title": "Desktop P0", "status": "doing"},
			}})
		case "GET /api/projects/p1/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "r1", "plan_id": "pl1", "title": "Carril", "status": "waiting_approval", "steps": []map[string]any{}},
			}})
		case "GET /api/plans/pl1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "pl1", "project_id": "p1", "name": "Carril", "model": "modelo-base",
				"steps": []map[string]any{
					{"id": "s1", "position": 0, "stage": "diagnosticar", "title": "Mirar", "approval": true, "skills": []string{"go"}},
				},
			})
		case "GET /api/runs/r1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "r1", "plan_id": "pl1", "title": "Carril", "status": "waiting_approval",
				"steps": []map[string]any{
					{"id": "rs1", "position": 0, "title": "Mirar", "status": "waiting_approval", "approval": true},
				},
			})
		case "POST /api/plans/pl1/run", "POST /api/tasks/t1/run", "POST /api/runs/r1/retry":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "r2", "plan_id": "pl1", "title": "Carril", "status": "queued", "steps": []map[string]any{},
			})
		case "POST /api/runs/r1/cancel":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "r1", "status": "canceling"})
		case "POST /api/runs/r1/steps/rs1/approval":
			var in struct {
				Approved bool `json:"approved"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if !in.Approved {
				t.Error("approved debería ser true")
			}
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"approved": true})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "no hay una aprobación pendiente para ese paso"})
		}
	}))
}

func TestClientReadsAndActions(t *testing.T) {
	var seen []string
	server := fakeDaemon(t, &seen)
	defer server.Close()
	client := New(server.URL, "nexus", "secret")
	ctx := context.Background()

	oc, err := client.OpenCodeStatus(ctx)
	if err != nil || !oc.Running || oc.Version != "1.2.3" {
		t.Fatalf("opencode status = %+v, %v", oc, err)
	}
	detail, err := client.Project(ctx, "p1")
	if err != nil || detail.Project.Name != "Nexus" || len(detail.Tasks) != 1 || len(detail.Plans) != 1 {
		t.Fatalf("project = %+v, %v", detail, err)
	}
	if detail.Tasks[0].PlanID == nil || *detail.Tasks[0].PlanID != "pl1" {
		t.Fatalf("task plan_id = %v", detail.Tasks[0].PlanID)
	}
	tasks, err := client.Tasks(ctx, "p1")
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	runs, err := client.ProjectRuns(ctx, "p1")
	if err != nil || len(runs) != 1 || runs[0].Status != "waiting_approval" {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	plan, err := client.Plan(ctx, "pl1")
	if err != nil || len(plan.Steps) != 1 || !plan.Steps[0].Approval {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	run, err := client.Run(ctx, "r1")
	if err != nil || len(run.Steps) != 1 || run.Steps[0].Status != "waiting_approval" {
		t.Fatalf("run = %+v, %v", run, err)
	}
	if started, err := client.RunPlan(ctx, "pl1", ""); err != nil || started.ID != "r2" {
		t.Fatalf("run plan = %+v, %v", started, err)
	}
	if started, err := client.RunTask(ctx, "t1"); err != nil || started.Status != "queued" {
		t.Fatalf("run task = %+v, %v", started, err)
	}
	if err := client.CancelRun(ctx, "r1"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if retried, err := client.RetryRun(ctx, "r1", "rs1"); err != nil || retried.ID != "r2" {
		t.Fatalf("retry = %+v, %v", retried, err)
	}
	if err := client.ApproveStep(ctx, "r1", "rs1", true); err != nil {
		t.Fatalf("approve: %v", err)
	}
}

func TestClientErrorDetailInSpanish(t *testing.T) {
	var seen []string
	server := fakeDaemon(t, &seen)
	defer server.Close()
	err := New(server.URL, "nexus", "secret").ApproveStep(
		context.Background(), "r1", "no-existe", true)
	if err == nil || !strings.Contains(err.Error(), "no encontrado") {
		t.Fatalf("error = %v", err)
	}
}

func TestClientUnreachableDaemon(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()
	_, err := New(url, "nexus", "").Health(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no pude conectar con nexusd") {
		t.Fatalf("error = %v", err)
	}
}
