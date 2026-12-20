package runner

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

type lateFormOC struct {
	*scriptedOC
	mu         sync.Mutex
	formsCalls int
	canceled   bool
	waitDone   atomic.Bool
}

func (f *lateFormOC) Prompt(ctx context.Context, sessionID, text string, skills []string, files []opencode.PromptFile) error {
	return f.scriptedOC.Prompt(ctx, sessionID, text, skills, files)
}

func (f *lateFormOC) Wait(context.Context, string) error {
	time.Sleep(10 * time.Millisecond)
	f.waitDone.Store(true)
	return nil
}

func (f *lateFormOC) Forms(context.Context, string) ([]opencode.Form, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.formsCalls++
	if !f.waitDone.Load() || f.canceled {
		return nil, nil
	}
	return []opencode.Form{{
		ID: "frm_late", SessionID: "ses_1", Title: "Questions",
		Fields: []opencode.FormField{{Key: "q0", Description: "¿Pregunta al final?"}},
	}}, nil
}

func (f *lateFormOC) CancelForm(context.Context, string, string, string) error {
	f.mu.Lock()
	f.canceled = true
	f.mu.Unlock()
	return nil
}

func TestRunnerFinalPollFailsOnFormAfterWaitCompletion(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOff, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	oc := &lateFormOC{scriptedOC: &scriptedOC{}}
	oldInterval := permissionPollInterval
	permissionPollInterval = time.Second
	defer func() { permissionPollInterval = oldInterval }()
	r := New(store, oc, "", time.Minute, nil)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
	if got.Steps[0].Status != planner.StepFailed || !strings.Contains(got.Steps[0].Error, "¿Pregunta al final?") {
		t.Fatalf("poll final no falló con la pregunta tardía: %+v", got.Steps[0])
	}
	oc.mu.Lock()
	defer oc.mu.Unlock()
	if !oc.canceled {
		t.Fatal("formulario tardío no cancelado")
	}
}

type cancelFormErrorOC struct {
	*scriptedOC
	captured chan struct{}
	once     sync.Once
	mu       sync.Mutex
	prompted bool
}

func (f *cancelFormErrorOC) Prompt(ctx context.Context, sessionID, text string, skills []string, files []opencode.PromptFile) error {
	f.mu.Lock()
	f.prompted = true
	f.mu.Unlock()
	return f.scriptedOC.Prompt(ctx, sessionID, text, skills, files)
}

func (f *cancelFormErrorOC) Forms(context.Context, string) ([]opencode.Form, error) {
	f.mu.Lock()
	prompted := f.prompted
	f.mu.Unlock()
	if !prompted {
		return nil, nil
	}
	return []opencode.Form{{
		ID: "frm_cancel", SessionID: "ses_1", Title: "Questions",
		Fields: []opencode.FormField{{Key: "q0", Description: "¿Sigo al cancelar?"}},
	}}, nil
}

func (f *cancelFormErrorOC) CancelForm(context.Context, string, string, string) error {
	f.once.Do(func() { close(f.captured) })
	return fmt.Errorf("cancel endpoint caído")
}

func (f *cancelFormErrorOC) Wait(ctx context.Context, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestRunnerCancellationPreservesCapturedFormQuestion(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOff, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	oc := &cancelFormErrorOC{scriptedOC: &scriptedOC{}, captured: make(chan struct{})}
	oldBase, oldMax := runnerFormBaseBackoff, runnerFormMaxFailures
	runnerFormBaseBackoff = 50 * time.Millisecond
	runnerFormMaxFailures = 3
	defer func() {
		runnerFormBaseBackoff, runnerFormMaxFailures = oldBase, oldMax
	}()
	r := New(store, oc, "", time.Minute, nil)
	r.Start(ctx, run.ID)
	select {
	case <-oc.captured:
	case <-time.After(2 * time.Second):
		t.Fatal("el poller no capturó el formulario")
	}
	r.Cancel(run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCanceled)
	if got.Steps[0].Status != planner.StepFailed || !strings.HasPrefix(got.Steps[0].Error, "cancelado") ||
		!strings.Contains(got.Steps[0].Error, "¿Sigo al cancelar?") {
		t.Fatalf("cancelación descartó la pregunta capturada: %+v", got.Steps[0])
	}
}

type promptErrorOC struct {
	*scriptedOC
	mu          sync.Mutex
	interrupts  int
	promptCalls int
}

func (f *promptErrorOC) Prompt(context.Context, string, string, []string, []opencode.PromptFile) error {
	f.mu.Lock()
	f.promptCalls++
	f.mu.Unlock()
	return fmt.Errorf("response lost")
}

func (f *promptErrorOC) Interrupt(context.Context, string) error {
	f.mu.Lock()
	f.interrupts++
	f.mu.Unlock()
	return nil
}

func TestRunnerPromptErrorInterruptsSession(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOff, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	oc := &promptErrorOC{scriptedOC: &scriptedOC{}}
	r := New(store, oc, "", time.Minute, nil)
	r.Start(ctx, run.ID)
	waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
	oc.mu.Lock()
	defer oc.mu.Unlock()
	if oc.promptCalls != 1 || oc.interrupts == 0 {
		t.Fatalf("prompt con respuesta perdida no interrumpió: prompts=%d interrupts=%d", oc.promptCalls, oc.interrupts)
	}
}
