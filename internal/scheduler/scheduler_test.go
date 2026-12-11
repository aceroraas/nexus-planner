package scheduler

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"nexus/internal/planner"
)

type fakeRunner struct{ starts int }

func (f *fakeRunner) Start(context.Context, string) { f.starts++ }

func TestRecurringTaskFiresAndKeepsThreeRuns(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, planner.Plan{ProjectID: project.ID, Name: "Plan", Enabled: true,
		Steps: []planner.Step{{Title: "Uno", Prompt: "haz"}}})
	task, _ := store.CreateTask(ctx, planner.Task{ProjectID: project.ID, Title: "Rutina",
		Status: planner.TaskTodo, Mode: planner.TaskModePlan, PlanID: &plan.ID, RepeatSeconds: 3600})

	runner := &fakeRunner{}
	s := New(store, runner, nil, nil)
	s.tick(ctx)
	if runner.starts != 1 {
		t.Fatalf("starts = %d", runner.starts)
	}
	updated, _ := store.GetTask(ctx, task.ID)
	if updated.NextRunAt == nil || updated.NextRunAt.Before(time.Now().Add(30*time.Minute)) {
		t.Fatalf("next run = %v", updated.NextRunAt)
	}

	for i := 0; i < 4; i++ {
		if _, err := store.CreateRun(ctx, plan.ID, task.ID, "task"); err != nil {
			t.Fatalf("extra run: %v", err)
		}
	}
	s.prune(ctx, task.ID)
	ids, _ := store.RunIDsByTask(ctx, task.ID)
	if len(ids) != 3 {
		t.Fatalf("retained %d runs, want 3", len(ids))
	}
	if _, err := store.GetPlan(ctx, plan.ID); err != nil {
		t.Fatalf("pruning deleted the plan: %v", err)
	}
	if _, err := store.GetTask(ctx, task.ID); err != nil {
		t.Fatalf("pruning deleted the task: %v", err)
	}
}
