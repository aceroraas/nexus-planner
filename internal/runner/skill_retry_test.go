package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

// Regression: opencode answers 400 "Skill not found" when a prompt carries a
// skill it has not registered yet (the skill was installed minutes before).
// That killed the whole run with a raw HTTP error.
func TestRunnerRetriesPromptWhileSkillIsNotRegistered(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	home := t.TempDir()
	t.Setenv("HOME", home)
	writeSkill(t, filepath.Join(home, ".agents", "skills", "short-editing"))
	restore := skillRetryDelay
	skillRetryDelay = time.Millisecond
	t.Cleanup(func() { skillRetryDelay = restore })

	dir := t.TempDir()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: dir})
	plan, _ := store.CreatePlan(ctx, planner.Plan{
		ProjectID: project.ID, Name: "Plan", Enabled: true,
		Steps: []planner.Step{{
			Stage: "Uno", Title: "Renderizar", Prompt: "renderiza",
			Skills: []string{"short-editing"},
		}},
	})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")

	fake := &fakeOC{
		sessions:   map[string]string{},
		last:       map[string]string{},
		promptErrs: []error{&opencode.SkillNotFoundError{Skill: "short-editing"}},
	}
	r := New(store, fake, "", time.Minute, nil)
	r.Start(ctx, run.ID)

	got := waitRun(t, store, run.ID)
	if got.Status != planner.RunCompleted {
		t.Fatalf("run = %s, error = %s", got.Status, got.Error)
	}
	if len(got.Steps) != 1 || got.Steps[0].Status != planner.StepCompleted {
		t.Fatalf("steps = %+v", got.Steps)
	}
	fake.mu.Lock()
	calls := fake.prompts
	fake.mu.Unlock()
	if calls != 2 {
		t.Fatalf("prompt calls = %d, want 2 (one rejection, one retry)", calls)
	}
}

// A skill that is not installed anywhere fails right away, with a message
// that says which skill and why.
func TestRunnerFailsFastWhenSkillIsNotInstalled(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	t.Setenv("HOME", t.TempDir())
	restore := skillRetryDelay
	skillRetryDelay = time.Millisecond
	t.Cleanup(func() { skillRetryDelay = restore })

	dir := t.TempDir()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: dir})
	plan, _ := store.CreatePlan(ctx, planner.Plan{
		ProjectID: project.ID, Name: "Plan", Enabled: true,
		Steps: []planner.Step{{
			Stage: "Uno", Title: "Renderizar", Prompt: "renderiza",
			Skills: []string{"skill-fantasma"},
		}},
	})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")

	fake := &fakeOC{
		sessions:   map[string]string{},
		last:       map[string]string{},
		promptErrs: []error{&opencode.SkillNotFoundError{Skill: "skill-fantasma"}},
	}
	r := New(store, fake, "", time.Minute, nil)
	r.Start(ctx, run.ID)

	got := waitRun(t, store, run.ID)
	if got.Status != planner.RunFailed {
		t.Fatalf("run = %s, error = %s", got.Status, got.Error)
	}
	if !strings.Contains(got.Error, "skill-fantasma") {
		t.Fatalf("error does not name the skill: %s", got.Error)
	}
	if !strings.Contains(got.Error, "no está instalada") {
		t.Fatalf("error does not explain the cause: %s", got.Error)
	}
	fake.mu.Lock()
	calls := fake.prompts
	fake.mu.Unlock()
	if calls != 1 {
		t.Fatalf("prompt calls = %d, want 1 (no retry for a missing skill)", calls)
	}
}

func writeSkill(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: x\ndescription: y\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func waitRun(t *testing.T, store *planner.Store, runID string) planner.Run {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, err := store.GetRun(context.Background(), runID)
		if err != nil {
			t.Fatalf("get run: %v", err)
		}
		if got.Status == planner.RunCompleted || got.Status == planner.RunFailed {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("run did not finish")
	return planner.Run{}
}
