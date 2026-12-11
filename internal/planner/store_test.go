package planner

import (
	"context"
	"path/filepath"
	"testing"
)

func TestStorePlanSnapshotAndTaskCRUD(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()

	project, err := store.CreateProject(ctx, Project{Name: "Demo", Path: "/tmp/demo", Description: "test"})
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	plan, err := store.CreatePlan(ctx, Plan{
		ProjectID: project.ID, Name: "Plan", Enabled: true,
		Steps: []Step{
			{Stage: "Uno", Title: "Primero", Prompt: "haz uno"},
			{Stage: "Dos", Title: "Segundo", Prompt: "haz dos"},
		},
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(plan.Steps) != 2 || plan.Steps[0].Position != 0 || plan.Steps[1].Position != 1 {
		t.Fatalf("steps = %+v", plan.Steps)
	}

	// Editing the plan must not rewrite an existing run's snapshot.
	run, err := store.CreateRun(ctx, plan.ID, "", "manual")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	plan.Name = "Plan editado"
	plan.Steps = []Step{{Stage: "Uno", Title: "Primero", Prompt: "haz uno"}}
	if _, err := store.SavePlan(ctx, plan); err != nil {
		t.Fatalf("save plan: %v", err)
	}
	snapshot, err := store.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if len(snapshot.Steps) != 2 || snapshot.Steps[1].Title != "Segundo" {
		t.Fatalf("run snapshot changed: %+v", snapshot.Steps)
	}

	task, err := store.CreateTask(ctx, Task{ProjectID: project.ID, Title: "Tarea", Status: TaskTodo, PlanID: &plan.ID})
	if err != nil {
		t.Fatalf("task: %v", err)
	}
	task.Status = TaskDone
	updated, err := store.UpdateTask(ctx, task)
	if err != nil {
		t.Fatalf("update task: %v", err)
	}
	if updated.Status != TaskDone {
		t.Fatalf("status = %s", updated.Status)
	}
	if err := store.DeleteTask(ctx, task.ID); err != nil {
		t.Fatalf("delete task: %v", err)
	}
	if _, err := store.GetTask(ctx, task.ID); err != ErrNotFound {
		t.Fatalf("deleted task = %v", err)
	}
}

func TestStoreFailsInterruptedRuns(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: "/tmp/demo"})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true,
		Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	if err := store.UpdateRun(ctx, Run{ID: run.ID, Status: RunRunning}); err != nil {
		t.Fatalf("running: %v", err)
	}
	n, err := store.FailInterruptedRuns(ctx)
	if err != nil || n != 1 {
		t.Fatalf("recovery = %d, %v", n, err)
	}
	got, _ := store.GetRun(ctx, run.ID)
	if got.Status != RunFailed || got.FinishedAt == nil {
		t.Fatalf("run = %+v", got)
	}
}

func TestClearGlobalAssistantMessages(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()

	for _, msg := range []AssistantMessage{
		{Role: "user", Content: "hola"},
		{Role: "assistant", Content: "ok"},
	} {
		if _, err := store.AddGlobalAssistantMessage(ctx, msg); err != nil {
			t.Fatalf("add: %v", err)
		}
	}
	if err := store.ClearGlobalAssistantMessages(ctx); err != nil {
		t.Fatalf("clear: %v", err)
	}
	items, err := store.ListGlobalAssistantMessages(ctx, 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("messages = %+v", items)
	}
}
