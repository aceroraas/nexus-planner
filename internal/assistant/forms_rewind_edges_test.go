package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

// promptRejectServer answers session/form probes and rejects the prompt with
// the given status, counting interrupts.
func promptRejectServer(t *testing.T, status int, interrupts *int, mu *sync.Mutex) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/form"):
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/prompt"):
			http.Error(w, "rechazado", status)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/interrupt"):
			mu.Lock()
			*interrupts++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
}

// (a) Definitive prompt 4xx must not interrupt on any surface; ambiguous
// failures still do.
func TestDefinitivePromptRejectionDoesNotInterruptAnySurface(t *testing.T) {
	ctx := context.Background()

	// Project chat, every definitive status.
	for _, status := range []int{400, 401, 403, 404, 409, 422, 429} {
		store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
		if err != nil {
			t.Fatal(err)
		}
		project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
		_ = store.SetAssistantSession(ctx, project.ID, "ses_1")
		var mu sync.Mutex
		interrupts := 0
		server := promptRejectServer(t, status, &interrupts, &mu)
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if _, _, err := svc.ReplyWithFiles(ctx, project.ID, "hola", nil); err == nil {
			t.Fatalf("HTTP %d: el prompt rechazado debía fallar", status)
		}
		mu.Lock()
		got := interrupts
		mu.Unlock()
		if got != 0 {
			t.Fatalf("HTTP %d definitivo interrumpió la sesión %d veces", status, got)
		}
		server.Close()
		store.Close()
	}

	// Global chat (403), run chat (409) and analysis (429).
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, planner.Plan{ProjectID: project.ID, Name: "Plan", Enabled: true,
		Steps: []planner.Step{{Title: "Uno", Prompt: "uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	_ = store.SetRunSession(ctx, run.ID, "ses_1")
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")

	for _, tc := range []struct {
		name   string
		status int
		call   func(svc *Service) error
	}{
		{"global", 403, func(svc *Service) error {
			_, _, err := svc.GlobalReplyWithFiles(ctx, "hola", nil)
			return err
		}},
		{"run", 409, func(svc *Service) error {
			_, _, err := svc.DiscussRunWithFiles(ctx, run.ID, "hola", nil)
			return err
		}},
		{"análisis", 429, func(svc *Service) error {
			return svc.AnalyzeRun(ctx, run.ID)
		}},
	} {
		var mu sync.Mutex
		interrupts := 0
		server := promptRejectServer(t, tc.status, &interrupts, &mu)
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if err := tc.call(svc); err == nil {
			t.Fatalf("%s HTTP %d: debía fallar", tc.name, tc.status)
		}
		mu.Lock()
		got := interrupts
		mu.Unlock()
		server.Close()
		if got != 0 {
			t.Fatalf("%s HTTP %d definitivo interrumpió %d veces", tc.name, tc.status, got)
		}
	}
}

// (b) Cancelling a turn whose question was never polled still captures it.
func TestCancelCapturesUnpolledQuestion(t *testing.T) {
	oldInterval := sessionFormPollInterval
	sessionFormPollInterval = 10 * time.Second // the poll timer never fires
	defer func() { sessionFormPollInterval = oldInterval }()

	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	_ = store.SetAssistantSession(ctx, project.ID, "ses_1")

	var mu sync.Mutex
	formCalls := 0
	prompted := make(chan struct{})
	var promptOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			mu.Lock()
			formCalls++
			n := formCalls
			mu.Unlock()
			if n == 1 { // warmup: nothing yet
				_, _ = w.Write([]byte(`{"data":[]}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Form{{
				ID: "frm_1", SessionID: "ses_1", Title: "Questions",
				Fields: []opencode.FormField{{Key: "q0", Description: "¿Pregunta sin pollear?"}},
			}}})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/session/ses_1/form/"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			promptOnce.Do(func() { close(prompted) })
			_, _ = w.Write([]byte(`{"data":{"id":"msg_user"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			<-r.Context().Done()
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/interrupt":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)

	turnCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, _, err := svc.ReplyWithFiles(turnCtx, project.ID, "hola", nil)
		done <- err
	}()
	<-prompted
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "¿Pregunta sin pollear?") {
			t.Fatalf("cancelación perdió la pregunta: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("el turno cancelado no terminó")
	}
	msgs, _ := store.ListAssistantMessages(ctx, project.ID, 10)
	found := false
	for _, msg := range msgs {
		if strings.Contains(msg.Content, "¿Pregunta sin pollear?") {
			found = true
		}
	}
	if !found {
		t.Fatalf("la pregunta no quedó registrada en el chat: %+v", msgs)
	}
}

// (c) A second question appearing ~300ms after the re-wait reported idle is
// captured by the bounded final-poll grace.
func TestSecondLateQuestionAfterRewaitIsCaptured(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	_ = store.SetAssistantSession(ctx, project.ID, "ses_1")

	var mu sync.Mutex
	promptedFlag := false
	firstCanceledAt := time.Time{}
	secondCanceled := false
	form := func(id, question string) []opencode.Form {
		return []opencode.Form{{ID: id, SessionID: "ses_1", Title: "Questions",
			Fields: []opencode.FormField{{Key: "q0", Description: question}}}}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			mu.Lock()
			canceledAt, doneSecond := firstCanceledAt, secondCanceled
			mu.Unlock()
			switch {
			case canceledAt.IsZero():
				// Warmup and the first final poll see the first question;
				// warmup must not see it or it would be ignored as
				// pre-existing, so only serve it after the prompt. The
				// prompt handler flips the flag below via formCalls.
				mu.Lock()
				serveFirst := promptedFlag
				mu.Unlock()
				if serveFirst {
					_ = json.NewEncoder(w).Encode(map[string]any{"data": form("frm_1", "¿Primera pregunta?")})
				} else {
					_, _ = w.Write([]byte(`{"data":[]}`))
				}
			case doneSecond:
				_, _ = w.Write([]byte(`{"data":[]}`))
			case time.Since(canceledAt) >= 300*time.Millisecond:
				_ = json.NewEncoder(w).Encode(map[string]any{"data": form("frm_2", "¿Segunda tardía?")})
			default:
				_, _ = w.Write([]byte(`{"data":[]}`))
			}
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/session/ses_1/form/"):
			mu.Lock()
			if strings.Contains(r.URL.Path, "frm_1") {
				firstCanceledAt = time.Now()
			}
			if strings.Contains(r.URL.Path, "frm_2") {
				secondCanceled = true
			}
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			mu.Lock()
			promptedFlag = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"id":"msg_user"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			w.WriteHeader(http.StatusNoContent) // idle immediately, every time
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_a", Type: "assistant", Finish: "stop",
					Content: []opencode.Part{{Type: "text", Text: "Listo."}}},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	_, reply, err := svc.ReplyWithFiles(ctx, project.ID, "hola", nil)
	if err != nil {
		t.Fatalf("ReplyWithFiles: %v", err)
	}
	for _, question := range []string{"¿Primera pregunta?", "¿Segunda tardía?"} {
		if !strings.Contains(reply.Content, question) {
			t.Fatalf("se perdió %q: %q", question, reply.Content)
		}
	}
}

// rewindFake serves the idle probes plus a stateful revert for ses_1 whose
// newest user turn is msg_u2 with prior msg_u1.
type rewindFake struct {
	mu              sync.Mutex
	committed       bool
	commits         int
	stages          int
	clears          int
	failActiveOnce  bool
	priorCreated    float64
	stagedBoundary  string
	boundaryCreated float64
}

func (f *rewindFake) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/active":
			if f.failActiveOnce && f.committed {
				f.failActiveOnce = false
				http.Error(w, "active down", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"data":{}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/permission/request":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			staged := f.stagedBoundary
			if staged == "" {
				_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
					"id": "ses_1", "revert": map[string]any{"messageID": staged},
				}})
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			msgs := []opencode.Message{
				{ID: "msg_u1", Type: "user", Text: "prompt previo"},
			}
			msgs[0].Time.Created = f.priorCreated
			if !f.committed {
				boundary := opencode.Message{ID: "msg_u2", Type: "user", Text: "prompt\nMensaje de la persona:\nhola"}
				boundary.Time.Created = f.boundaryCreated
				msgs = append([]opencode.Message{boundary}, msgs...)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": msgs})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/session/ses_1/message/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/session/ses_1/message/")
			if id == "msg_u2" && f.committed {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": opencode.Message{ID: id, Type: "user", Text: "prompt"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/stage":
			f.stages++
			f.stagedBoundary = "msg_u2"
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_u2","files":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/commit":
			f.commits++
			f.committed = true
			f.stagedBoundary = ""
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/revert":
			f.clears++
			f.stagedBoundary = ""
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}
}

func rewindFixture(t *testing.T, fake *rewindFake) (*planner.Store, *Service, planner.AssistantMessage, planner.AssistantMessage) {
	t.Helper()
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	prior, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "previo"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, prior.ID, "msg_u1")
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta previa"})
	target, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, target.ID, "msg_u2")
	reply, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta"})
	server := httptest.NewServer(fake.handler())
	t.Cleanup(server.Close)
	return store, New(store, opencode.NewClient(server.URL, ""), nil, nil), target, reply
}

// (d)+(e) Post-commit transient verification failure preserves the intent;
// the retry finalizes even though the prior turn is in the same second.
func TestPostCommitTransientVerifyPreservesIntentAndPriorSameSecond(t *testing.T) {
	ctx := context.Background()
	fake := &rewindFake{failActiveOnce: true}
	store, svc, target, _ := rewindFixture(t, fake)
	// Prior turn created in the same second as the target (timestamps are
	// second-resolution in opencode): identity must carry the finalize.
	fake.mu.Lock()
	fake.priorCreated = float64(target.CreatedAt.Unix())
	fake.boundaryCreated = float64(target.CreatedAt.Unix())
	fake.mu.Unlock()

	if err := svc.UndoGlobalMessagesFrom(ctx, target.ID); err == nil {
		t.Fatal("la verificación transitoria debía fallar el primer undo")
	}
	if _, ok, _ := store.GetGlobalAssistantRewind(ctx, target.ID); !ok {
		t.Fatal("el intent se borró tras un 500 transitorio post-commit; el reintento es imposible")
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 4 {
		t.Fatalf("historial local alterado antes de finalizar: %+v", msgs)
	}
	// Retry reconciles and finalizes locally.
	if err := svc.UndoGlobalMessagesFrom(ctx, target.ID); err != nil {
		t.Fatalf("reintento de undo: %v", err)
	}
	msgs, _ = store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[1].Content != "respuesta previa" {
		t.Fatalf("undo no finalizó en el reintento: %+v", msgs)
	}
	if _, ok, _ := store.GetGlobalAssistantRewind(ctx, target.ID); ok {
		t.Fatal("intent quedó tras finalizar")
	}
}

// (f) A transient session read must not create a session or overwrite the
// stored pointer; only a real 404 replaces it.
func TestEnsureSessionOnlyCreatesOnReal404(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name       string
		status     int
		wantCreate bool
	}{
		{"transitorio 500", 500, false},
		{"404 real", 404, true},
	} {
		store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
		if err != nil {
			t.Fatal(err)
		}
		_ = store.SetGlobalAssistantSession(ctx, "ses_vieja")
		creates := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_vieja":
				http.Error(w, "boom", tc.status)
			case r.Method == http.MethodPost && r.URL.Path == "/api/session":
				creates++
				_, _ = w.Write([]byte(`{"data":{"id":"ses_nueva"}}`))
			default:
				http.NotFound(w, r)
			}
		}))
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		id, err := svc.ensureGlobalSession(ctx)
		pointer, _ := store.GlobalAssistantSession(ctx)
		if tc.wantCreate {
			if err != nil || id != "ses_nueva" || creates != 1 || pointer != "ses_nueva" {
				t.Fatalf("%s: id=%q err=%v creates=%d pointer=%q", tc.name, id, err, creates, pointer)
			}
		} else {
			if err == nil || creates != 0 || pointer != "ses_vieja" {
				t.Fatalf("%s: id=%q err=%v creates=%d pointer=%q; no debía crear ni pisar", tc.name, id, err, creates, pointer)
			}
		}
		server.Close()
		store.Close()
	}
}

// (g) Corrupt intents fail closed without touching opencode and do not block
// forever; a foreign staged revert is never cleared.
func TestCorruptRewindIntentDroppedWithoutTouchingOpencode(t *testing.T) {
	ctx := context.Background()

	// Bogus action.
	fake := &rewindFake{stagedBoundary: "msg_ajeno"}
	store, svc, target, _ := rewindFixture(t, fake)
	_ = store.SaveGlobalAssistantRewind(ctx, planner.GlobalAssistantRewind{
		TargetID: target.ID, Action: "bogus", SessionID: "ses_1", BoundaryID: "msg_u2",
	})
	if err := svc.UndoGlobalMessagesFrom(ctx, target.ID); !errors.Is(err, ErrRewindBoundary) {
		t.Fatalf("action bogus = %v, quiero ErrRewindBoundary", err)
	}
	if _, ok, _ := store.GetGlobalAssistantRewind(ctx, target.ID); ok {
		t.Fatal("intent bogus quedó bloqueando para siempre")
	}
	fake.mu.Lock()
	commits, clears := fake.commits, fake.clears
	fake.mu.Unlock()
	if commits != 0 || clears != 0 {
		t.Fatalf("intent bogus tocó opencode: commits=%d clears=%d", commits, clears)
	}
	// Next attempt proceeds normally.
	fake.mu.Lock()
	fake.stagedBoundary = ""
	fake.mu.Unlock()
	if err := svc.UndoGlobalMessagesFrom(ctx, target.ID); err != nil {
		t.Fatalf("undo tras descartar intent corrupto: %v", err)
	}

	// Replacement id colliding with an existing message: rejected before
	// any external stage/commit.
	fake2 := &rewindFake{}
	store2, svc2, target2, reply2 := rewindFixture(t, fake2)
	_ = store2.SaveGlobalAssistantRewind(ctx, planner.GlobalAssistantRewind{
		TargetID: target2.ID, Action: "resend", SessionID: "ses_1", BoundaryID: "msg_u2",
		ReplacementID: reply2.ID, ReplacementText: "hola",
	})
	if _, _, err := svc2.ResendGlobalMessage(ctx, target2.ID, nil); !errors.Is(err, ErrRewindBoundary) {
		t.Fatalf("replacement en colisión = %v, quiero ErrRewindBoundary", err)
	}
	fake2.mu.Lock()
	stages, commits := fake2.stages, fake2.commits
	fake2.mu.Unlock()
	if stages != 0 || commits != 0 {
		t.Fatalf("colisión commiteó antes de validar: stages=%d commits=%d", stages, commits)
	}
	if _, ok, _ := store2.GetGlobalAssistantRewind(ctx, target2.ID); ok {
		t.Fatal("intent en colisión quedó bloqueando")
	}

	// Foreign boundary: never commits, never clears the foreign staged revert.
	fake3 := &rewindFake{stagedBoundary: "msg_ajeno"}
	store3, svc3, target3, _ := rewindFixture(t, fake3)
	_ = store3.SaveGlobalAssistantRewind(ctx, planner.GlobalAssistantRewind{
		TargetID: target3.ID, Action: "undo", SessionID: "ses_1", BoundaryID: "msg_ajeno",
	})
	if err := svc3.UndoGlobalMessagesFrom(ctx, target3.ID); !errors.Is(err, ErrRewindBoundary) {
		t.Fatalf("boundary ajeno = %v, quiero ErrRewindBoundary", err)
	}
	fake3.mu.Lock()
	commits, clears, staged := fake3.commits, fake3.clears, fake3.stagedBoundary
	fake3.mu.Unlock()
	if commits != 0 || clears != 0 || staged != "msg_ajeno" {
		t.Fatalf("boundary ajeno tocó opencode: commits=%d clears=%d staged=%q", commits, clears, staged)
	}
	if _, ok, _ := store3.GetGlobalAssistantRewind(ctx, target3.ID); ok {
		t.Fatal("intent ajeno quedó bloqueando")
	}

	// Sibling: bogus action whose boundary is the foreign staged one must
	// not clear it either.
	_ = store3.SaveGlobalAssistantRewind(ctx, planner.GlobalAssistantRewind{
		TargetID: target3.ID, Action: "bogus", SessionID: "ses_1", BoundaryID: "msg_ajeno",
	})
	if err := svc3.UndoGlobalMessagesFrom(ctx, target3.ID); !errors.Is(err, ErrRewindBoundary) {
		t.Fatalf("bogus con boundary ajeno = %v, quiero ErrRewindBoundary", err)
	}
	fake3.mu.Lock()
	commits, clears, staged = fake3.commits, fake3.clears, fake3.stagedBoundary
	fake3.mu.Unlock()
	if commits != 0 || clears != 0 || staged != "msg_ajeno" {
		t.Fatalf("bogus ajeno tocó opencode: commits=%d clears=%d staged=%q", commits, clears, staged)
	}
	if _, ok, _ := store3.GetGlobalAssistantRewind(ctx, target3.ID); ok {
		t.Fatal("intent bogus ajeno quedó bloqueando")
	}
}
