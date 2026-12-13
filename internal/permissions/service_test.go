package permissions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

func TestReplyPermissionMatchesRunSession(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	project, err := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: "/tmp/demo"})
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	plan, err := store.CreatePlan(ctx, planner.Plan{
		ProjectID: project.ID, Name: "Plan", Enabled: true,
		Steps: []planner.Step{{Title: "Uno", Prompt: "uno"}},
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	run, err := store.CreateRun(ctx, plan.ID, "", "manual")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	steps, err := store.ListRunSteps(ctx, run.ID)
	if err != nil {
		t.Fatalf("steps: %v", err)
	}
	steps[0].SessionID = "ses-1"
	steps[0].Status = planner.StepRunning
	if err := store.UpdateRunStep(ctx, steps[0]); err != nil {
		t.Fatalf("update step: %v", err)
	}

	replied := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/permission/request"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
				"id": "req-1", "sessionID": "ses-1", "action": "shell", "resources": []string{"npm test"},
			}}})
		case strings.HasSuffix(r.URL.Path, "/permission/req-1/reply"):
			replied = true
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := New(store, opencode.NewClient(srv.URL, ""))
	if err := svc.ReplyPermission(ctx, run.ID, "req-1", "always"); err != nil {
		t.Fatalf("reply: %v", err)
	}
	if !replied {
		t.Fatal("no se envió la respuesta de permiso a opencode")
	}
	policies, err := store.ToolPolicies(ctx, project.ID)
	if err != nil || policies["shell"] != "allow" {
		t.Fatalf("tool policy no persistida: %v %+v", err, policies)
	}
}

func TestReplyPermissionRejectsUnknownRequest(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: "/tmp/demo"})
	plan, _ := store.CreatePlan(ctx, planner.Plan{
		ProjectID: project.ID, Name: "Plan", Enabled: true,
		Steps: []planner.Step{{Title: "Uno", Prompt: "uno"}},
	})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
	}))
	defer srv.Close()

	svc := New(store, opencode.NewClient(srv.URL, ""))
	if err := svc.ReplyPermission(ctx, run.ID, "req-x", "once"); err == nil {
		t.Fatal("esperaba error para un permiso desconocido")
	}
}
