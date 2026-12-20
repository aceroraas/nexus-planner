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

func TestRetryRunFromResetsOnlyTheChosenTail(t *testing.T) {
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
			{Stage: "Uno", Title: "Primero", Prompt: "uno"},
			{Stage: "Dos", Title: "Segundo", Prompt: "dos"},
			{Stage: "Tres", Title: "Tercero", Prompt: "tres"},
		},
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	run, err := store.CreateRun(ctx, plan.ID, "", "manual")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	run.Status = RunFailed
	run.Error = "falló"
	if err := store.UpdateRun(ctx, run); err != nil {
		t.Fatalf("update run: %v", err)
	}
	steps, err := store.ListRunSteps(ctx, run.ID)
	if err != nil {
		t.Fatalf("steps: %v", err)
	}
	steps[0].Status = StepCompleted
	steps[0].Output = "hecho"
	steps[1].Status = StepFailed
	steps[1].Error = "boom"
	steps[1].InputTokens = 100
	steps[1].OutputTokens = 50
	steps[1].CostUSD = 0.12
	steps[1].SessionID = "ses-old"
	steps[2].Status = StepPending
	steps[2].SessionID = "ses-pending"
	for _, step := range steps {
		if err := store.UpdateRunStep(ctx, step); err != nil {
			t.Fatalf("update step: %v", err)
		}
	}

	retried, start, oldSessions, err := store.RetryRunFrom(ctx, run.ID, "")
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if start != 1 {
		t.Fatalf("start = %d, quiero 1", start)
	}
	_ = oldSessions
	if retried.Status != RunQueued {
		t.Fatalf("status = %q, quiero %q", retried.Status, RunQueued)
	}
	if retried.Steps[0].Status != StepCompleted || retried.Steps[0].Output != "hecho" {
		t.Fatalf("step 0 changed: %+v", retried.Steps[0])
	}
	if retried.Steps[1].Status != StepPending || retried.Steps[1].Error != "" {
		t.Fatalf("step 1 not reset: %+v", retried.Steps[1])
	}
	if retried.Steps[2].Status != StepPending {
		t.Fatalf("step 2 not reset: %+v", retried.Steps[2])
	}

}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func TestCreateRunUsesTaskTitle(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: "/tmp/demo"})
	plan, _ := store.CreatePlan(ctx, Plan{
		ProjectID: project.ID, Name: "Plan genérico", Enabled: true,
		Steps: []Step{{Title: "Uno", Prompt: "uno"}},
	})
	task, _ := store.CreateTask(ctx, Task{ProjectID: project.ID, Title: "Conector específico", Status: TaskTodo, PlanID: &plan.ID})
	run, err := store.CreateRun(ctx, plan.ID, task.ID, "task")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if run.Title != "Conector específico" {
		t.Fatalf("title = %q", run.Title)
	}
}

func TestToolPolicies(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	if err := store.SetToolPolicy(ctx, "project-1", "shell", "allow"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := store.SetToolPolicy(ctx, "project-1", "edit", "allow"); err != nil {
		t.Fatalf("set: %v", err)
	}
	policies, err := store.ToolPolicies(ctx, "project-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if policies["shell"] != "allow" || policies["edit"] != "allow" {
		t.Fatalf("policies = %+v", policies)
	}
	if err := store.SetToolPolicy(ctx, "project-1", "edit", "deny"); err != nil {
		t.Fatalf("set deny: %v", err)
	}
	policies, _ = store.ToolPolicies(ctx, "project-1")
	if policies["edit"] != "deny" {
		t.Fatalf("edit policy = %q", policies["edit"])
	}
	if err := store.DeleteToolPolicy(ctx, "project-1", "edit"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	policies, _ = store.ToolPolicies(ctx, "project-1")
	if _, ok := policies["edit"]; ok {
		t.Fatal("edit policy no se borró")
	}
}

func TestGlobalAssistantMessagesOrderByRowIDWithinSameTimestamp(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	// Simulate rows created in the same second: text timestamps are identical
	// and must not reorder insertion semantics used by Replace/Delete.
	same := stamp(now())
	for _, id := range []string{"a", "b", "c"} {
		if _, err := store.db.ExecContext(ctx, `INSERT INTO global_assistant_messages(id,role,content,actions,created_at) VALUES(?,?,?,?,?)`,
			id, "user", id, "[]", same); err != nil {
			t.Fatal(err)
		}
	}
	items, err := store.ListGlobalAssistantMessages(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[0].ID != "a" || items[1].ID != "b" || items[2].ID != "c" {
		t.Fatalf("orden por rowid = %+v", items)
	}
	if _, _, err := store.ReplaceGlobalAssistantFrom(ctx, "b", nil, nil); err != nil {
		t.Fatal(err)
	}
	items, err = store.ListGlobalAssistantMessages(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "a" {
		t.Fatalf("borrado desde rowid dejó %+v", items)
	}
}
