// Package scheduler triggers recurring planner tasks. A recurring task is a
// normal task with repeat_seconds > 0; each due tick launches its plan (or its
// direct instruction) and keeps only the newest three runs as activity.
package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

type Runner interface {
	Start(ctx context.Context, runID string)
}

type Scheduler struct {
	store    *planner.Store
	runner   Runner
	client   *opencode.Client
	logger   *slog.Logger
	interval time.Duration
}

func New(store *planner.Store, runner Runner, client *opencode.Client, logger *slog.Logger) *Scheduler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{store: store, runner: runner, client: client, logger: logger, interval: 15 * time.Second}
}

func (s *Scheduler) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	s.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			s.tick(ctx)
		}
	}
}

func (s *Scheduler) tick(ctx context.Context) {
	now := time.Now().UTC()
	tasks, err := s.store.DueTasks(ctx, now, 50)
	if err != nil {
		s.logger.Warn("scheduler.due", "err", err)
	} else {
		for _, task := range tasks {
			s.fire(ctx, task)
		}
	}
	triggers, err := s.store.DueTriggers(ctx, now)
	if err != nil {
		s.logger.Warn("scheduler.triggers", "err", err)
		return
	}
	for _, trigger := range triggers {
		s.fireTrigger(ctx, trigger)
	}
}

func (s *Scheduler) fireTrigger(ctx context.Context, trigger planner.Trigger) {
	next := time.Now().UTC().Add(time.Duration(trigger.IntervalSeconds) * time.Second)
	project, err := s.store.GetProject(ctx, trigger.ProjectID)
	if err != nil {
		_ = s.store.TouchTrigger(ctx, trigger.ID, next)
		return
	}
	var run planner.Run
	switch {
	case trigger.PlanID != nil && *trigger.PlanID != "":
		run, err = s.store.CreateRun(ctx, *trigger.PlanID, "", "trigger")
	case trigger.TaskID != nil && *trigger.TaskID != "":
		task, terr := s.store.GetTask(ctx, *trigger.TaskID)
		if terr != nil {
			err = terr
			break
		}
		dir, derr := resolveDir(project.Path, task.Directory)
		if derr != nil {
			err = derr
			break
		}
		run, err = s.store.CreateDirectRun(ctx, project.ID, task.ID, task.Title, task.DirectPrompt, dir, task.Model, task.Effort, task.Skills, task.Secrets)
	default:
		err = fmt.Errorf("trigger sin plan ni tarea")
	}
	if err != nil {
		s.logger.Warn("scheduler.trigger", "trigger", trigger.ID, "err", err)
		_ = s.store.TouchTrigger(ctx, trigger.ID, next)
		return
	}
	s.runner.Start(context.Background(), run.ID)
	_ = s.store.TouchTrigger(ctx, trigger.ID, next)
	s.logger.Info("scheduler.trigger_fired", "trigger", trigger.ID, "run", run.ID)
}

func (s *Scheduler) fire(ctx context.Context, task planner.Task) {
	next := time.Now().UTC().Add(time.Duration(task.RepeatSeconds) * time.Second)
	active, err := s.store.ActiveRunForTask(ctx, task.ID)
	if err != nil {
		s.logger.Warn("scheduler.active", "task", task.ID, "err", err)
		return
	}
	if active {
		_ = s.store.TouchTaskSchedule(ctx, task.ID, next)
		return
	}
	project, err := s.store.GetProject(ctx, task.ProjectID)
	if err != nil {
		s.logger.Warn("scheduler.project", "task", task.ID, "err", err)
		_ = s.store.TouchTaskSchedule(ctx, task.ID, next)
		return
	}

	var run planner.Run
	if task.Mode == planner.TaskModeDirect || task.PlanID == nil || *task.PlanID == "" {
		if strings.TrimSpace(task.DirectPrompt) == "" {
			_ = s.store.TouchTaskSchedule(ctx, task.ID, next)
			return
		}
		dir, derr := resolveDir(project.Path, task.Directory)
		if derr != nil {
			s.logger.Warn("scheduler.dir", "task", task.ID, "err", derr)
			_ = s.store.TouchTaskSchedule(ctx, task.ID, next)
			return
		}
		run, err = s.store.CreateDirectRun(ctx, project.ID, task.ID, task.Title, task.DirectPrompt, dir, task.Model, task.Effort, task.Skills, task.Secrets)
	} else {
		run, err = s.store.CreateRun(ctx, *task.PlanID, task.ID, "schedule")
	}
	if err != nil {
		s.logger.Warn("scheduler.run", "task", task.ID, "err", err)
		_ = s.store.TouchTaskSchedule(ctx, task.ID, next)
		return
	}
	s.runner.Start(context.Background(), run.ID)
	_ = s.store.TouchTaskSchedule(ctx, task.ID, next)
	s.logger.Info("scheduler.fired", "task", task.ID, "run", run.ID, "next", next)
	s.prune(ctx, task.ID)
}

// prune keeps the newest three runs (the just-created one included) and deletes
// the sessions of the older ones.
func (s *Scheduler) prune(ctx context.Context, taskID string) {
	ids, err := s.store.RunIDsByTask(ctx, taskID)
	if err != nil || len(ids) <= 3 {
		return
	}
	old := ids[3:]
	if s.client != nil {
		sessions, _ := s.store.SessionIDsForRuns(ctx, old)
		for _, id := range sessions {
			callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			_ = s.client.DeleteSession(callCtx, id)
			cancel()
		}
	}
	if err := s.store.DeleteRuns(ctx, old); err != nil {
		s.logger.Warn("scheduler.prune", "task", taskID, "err", err)
	}
}

func resolveDir(projectPath, sub string) (string, error) {
	sub = strings.TrimSpace(sub)
	if sub == "" {
		return projectPath, nil
	}
	if !filepath.IsAbs(sub) {
		sub = filepath.Join(projectPath, sub)
	}
	sub = filepath.Clean(sub)
	info, err := os.Stat(sub)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("la carpeta %q no existe", sub)
	}
	return sub, nil
}
