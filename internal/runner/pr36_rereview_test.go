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

type promptStatusOC struct {
	*scriptedOC
	status     int
	mu         sync.Mutex
	interrupts int
}

func (f *promptStatusOC) Prompt(context.Context, string, string, []string, []opencode.PromptFile) error {
	return &opencode.HTTPError{Method: "POST", Path: "/api/session/ses_1/prompt", StatusCode: f.status, Detail: "rechazado"}
}

func (f *promptStatusOC) Interrupt(context.Context, string) error {
	f.mu.Lock()
	f.interrupts++
	f.mu.Unlock()
	return nil
}

// (a) Definitive prompt 4xx in a run step must not interrupt; ambiguous 5xx
// still does.
func TestRunnerDefinitivePromptRejectionDoesNotInterrupt(t *testing.T) {
	for _, tc := range []struct {
		status         int
		wantInterrupts int
	}{
		{400, 0}, {401, 0}, {403, 0}, {404, 0}, {409, 0}, {422, 0}, {429, 0},
		{500, 1}, {502, 1},
	} {
		ctx, store, run := e3Fixture(t, planner.JevModeOff, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
		oc := &promptStatusOC{scriptedOC: &scriptedOC{}, status: tc.status}
		r := New(store, oc, "", time.Minute, nil)
		r.Start(ctx, run.ID)
		waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
		oc.mu.Lock()
		got := oc.interrupts
		oc.mu.Unlock()
		if tc.wantInterrupts == 0 && got != 0 {
			t.Fatalf("HTTP %d definitivo interrumpió %d veces", tc.status, got)
		}
		if tc.wantInterrupts > 0 && got == 0 {
			t.Fatalf("HTTP %d ambiguo no interrumpió", tc.status)
		}
	}
}

type cancelFormOC struct {
	*scriptedOC
	promptedAt atomic.Int64
	canceled   atomic.Bool
}

func (f *cancelFormOC) Prompt(ctx context.Context, sessionID, text string, skills []string, files []opencode.PromptFile) error {
	f.promptedAt.Store(time.Now().UnixNano())
	return f.scriptedOC.Prompt(ctx, sessionID, text, skills, files)
}

func (f *cancelFormOC) Wait(ctx context.Context, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

func (f *cancelFormOC) Forms(context.Context, string) ([]opencode.Form, error) {
	promptedAt := f.promptedAt.Load()
	if promptedAt == 0 || f.canceled.Load() {
		return nil, nil
	}
	// The question appears 50ms after the prompt; with a long poll interval
	// it is never polled before cancellation.
	if time.Since(time.Unix(0, promptedAt)) < 50*time.Millisecond {
		return nil, nil
	}
	return []opencode.Form{{
		ID: "frm_1", SessionID: "ses_1", Title: "Questions",
		Fields: []opencode.FormField{{Key: "q0", Description: "¿Pregunta al cancelar?"}},
	}}, nil
}

func (f *cancelFormOC) CancelForm(context.Context, string, string, string) error {
	f.canceled.Store(true)
	return nil
}

// (b) Cancelling a run step captures a pending question that was never polled.
func TestRunnerCancelCapturesUnpolledQuestion(t *testing.T) {
	oldInterval := permissionPollInterval
	permissionPollInterval = 10 * time.Second
	defer func() { permissionPollInterval = oldInterval }()
	ctx, store, run := e3Fixture(t, planner.JevModeOff, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	oc := &cancelFormOC{scriptedOC: &scriptedOC{}}
	r := New(store, oc, "", time.Minute, nil)
	r.Start(ctx, run.ID)
	deadline := time.Now().Add(2 * time.Second)
	for oc.promptedAt.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	r.Cancel(run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunCanceled)
	if !strings.Contains(got.Steps[0].Error, "¿Pregunta al cancelar?") {
		t.Fatalf("cancelación perdió la pregunta: %+v", got.Steps[0])
	}
}

type lateSecondFormOC struct {
	*scriptedOC
	waitDoneAt atomic.Int64
	canceled   atomic.Bool
}

func (f *lateSecondFormOC) Wait(context.Context, string) error {
	f.waitDoneAt.Store(time.Now().UnixNano())
	return nil
}

func (f *lateSecondFormOC) Forms(context.Context, string) ([]opencode.Form, error) {
	doneAt := f.waitDoneAt.Load()
	if doneAt == 0 || f.canceled.Load() {
		return nil, nil
	}
	if time.Since(time.Unix(0, doneAt)) < 300*time.Millisecond {
		return nil, nil
	}
	return []opencode.Form{{
		ID: "frm_late", SessionID: "ses_1", Title: "Questions",
		Fields: []opencode.FormField{{Key: "q0", Description: fmt.Sprintf("¿Pregunta %s?", "tardía")}},
	}}, nil
}

func (f *lateSecondFormOC) CancelForm(context.Context, string, string, string) error {
	f.canceled.Store(true)
	return nil
}

// (c) A question appearing ~300ms after Wait reported idle is captured by the
// bounded final-poll grace and fails the step for human review.
func TestRunnerLateFormAfterWaitIdleIsCaptured(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOff, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	oc := &lateSecondFormOC{scriptedOC: &scriptedOC{}}
	r := New(store, oc, "", time.Minute, nil)
	r.Start(ctx, run.ID)
	got := waitRunStatus(t, ctx, store, run.ID, planner.RunFailed)
	if !strings.Contains(got.Steps[0].Error, "¿Pregunta tardía?") {
		t.Fatalf("pregunta tardía perdida: %+v", got.Steps[0])
	}
}
