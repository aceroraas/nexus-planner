package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

func TestResendUndoRejectNonLatestTargetAndKeepHistory(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SetGlobalAssistantSession(ctx, "ses_1"); err != nil {
		t.Fatal(err)
	}
	mustAdd := func(role, content string) planner.AssistantMessage {
		msg, err := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: role, Content: content})
		if err != nil {
			t.Fatal(err)
		}
		return msg
	}
	user1 := mustAdd("user", "uno")
	mustAdd("assistant", "respuesta uno")
	user2 := mustAdd("user", "dos")
	mustAdd("assistant", "respuesta dos")
	if err := store.SetGlobalAssistantOpencodeMessageID(ctx, user1.ID, "msg_u1"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetGlobalAssistantOpencodeMessageID(ctx, user2.ID, "msg_u2"); err != nil {
		t.Fatal(err)
	}
	stageCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/revert/stage") {
			stageCalls++
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user1.ID); !errors.Is(err, ErrNotLatestMessage) {
		t.Fatalf("undo no-último err = %v", err)
	}
	if _, _, err := svc.ResendGlobalMessage(ctx, user1.ID, nil); !errors.Is(err, ErrNotLatestMessage) {
		t.Fatalf("resend no-último err = %v", err)
	}
	if stageCalls != 0 {
		t.Fatalf("objetivo no-último tocó opencode: %d stages", stageCalls)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 200)
	if len(msgs) != 4 || msgs[0].ID != user1.ID || msgs[2].ID != user2.ID {
		t.Fatalf("historial alterado: %+v", msgs)
	}
}

func TestRewindFailsWhenBoundaryMissingAndKeepsNexusHistory(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	att, _ := store.SaveAttachment(ctx, "foto.png", "image/png", []byte("\x89PNG\r\n\x1a\npng-data"))
	user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.LinkMessageAttachments(ctx, user.ID, []planner.Attachment{att})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, user.ID, "msg_missing")
	if _, err := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta"}); err != nil {
		t.Fatal(err)
	}
	stageCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/revert/stage") {
			stageCalls++
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) {
		t.Fatalf("undo sin boundary err = %v", err)
	}
	if stageCalls != 0 {
		t.Fatal("no debía stagear sin boundary")
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || len(msgs[0].Attachments) != 1 {
		t.Fatalf("Nexus perdió historial/adjunto: %+v", msgs)
	}
	if _, err := os.Stat(store.AttachmentPath(att.ID)); err != nil {
		t.Fatalf("archivo de adjunto perdido: %v", err)
	}
}

func TestUndoRollsBackDbWhenRevertCommitFails(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	att, _ := store.SaveAttachment(ctx, "foto.png", "image/png", []byte("\x89PNG\r\n\x1a\npng-data"))
	user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.LinkMessageAttachments(ctx, user.ID, []planner.Attachment{att})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, user.ID, "msg_u1")
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta"})
	var mu sync.Mutex
	stageCalls, commitCalls, clearCalls := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		if serveIdleProbe(w, r) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_u1":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_u1","type":"user","text":"prompt"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			_, _ = w.Write([]byte(`{"data":[{"id":"msg_u1","type":"user","text":"prompt"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/stage":
			mu.Lock()
			stageCalls++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_u1","files":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/commit":
			mu.Lock()
			commitCalls++
			mu.Unlock()
			http.Error(w, "commit failed", http.StatusInternalServerError)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1","revert":{"messageID":"msg_u1"}}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/revert":
			mu.Lock()
			clearCalls++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); err == nil {
		t.Fatal("undo debía fallar si falla el commit")
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[0].ID != user.ID || len(msgs[0].Attachments) != 1 {
		t.Fatalf("DB no volvió atrás: %+v", msgs)
	}
	if _, err := os.Stat(store.AttachmentPath(att.ID)); err != nil {
		t.Fatalf("archivo de adjunto borrado en rollback: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if stageCalls != 1 || commitCalls != 1 || clearCalls == 0 {
		t.Fatalf("llamadas stage=%d commit=%d clear=%d", stageCalls, commitCalls, clearCalls)
	}
}

func TestResendRollsBackOnCommitFailureAndValidatesBeforeDestroying(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	att, _ := store.SaveAttachment(ctx, "foto.png", "image/png", []byte("\x89PNG\r\n\x1a\npng-data"))
	user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.LinkMessageAttachments(ctx, user.ID, []planner.Attachment{att})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, user.ID, "msg_u1")
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta"})
	stageCalls, commitCalls, clearCalls := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		if serveIdleProbe(w, r) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_u1":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_u1","type":"user","text":"prompt"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			_, _ = w.Write([]byte(`{"data":[{"id":"msg_u1","type":"user","text":"prompt"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/stage":
			stageCalls++
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_u1","files":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/commit":
			commitCalls++
			http.Error(w, "commit failed", http.StatusInternalServerError)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1","revert":{"messageID":"msg_u1"}}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/revert":
			clearCalls++
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if _, _, err := svc.ResendGlobalMessage(ctx, user.ID, nil); err == nil {
		t.Fatal("resend debía fallar si falla commit")
	}
	if svc.GlobalJobRunning() {
		t.Fatal("quedó turno ocupado tras fallo")
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[0].ID != user.ID || len(msgs[0].Attachments) != 1 {
		t.Fatalf("DB no volvió atrás tras fallo resend: %+v", msgs)
	}
	if _, err := os.Stat(store.AttachmentPath(att.ID)); err != nil {
		t.Fatalf("archivo perdido: %v", err)
	}
	if stageCalls != 1 || commitCalls != 1 || clearCalls == 0 {
		t.Fatalf("llamadas stage=%d commit=%d clear=%d", stageCalls, commitCalls, clearCalls)
	}

	// Corrupt/missing attachment must abort before any stage/delete.
	if err := os.Remove(store.AttachmentPath(att.ID)); err != nil {
		t.Fatal(err)
	}
	stageCalls = 0
	if _, _, err := svc.ResendGlobalMessage(ctx, user.ID, nil); err == nil || !strings.Contains(err.Error(), "adjunto") && !strings.Contains(err.Error(), "imagen") {
		t.Fatalf("adjunto faltante debía abortar: %v", err)
	}
	if stageCalls != 0 {
		t.Fatalf("adjunto inválido llegó a stage: %d", stageCalls)
	}
	msgs, _ = store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[0].ID != user.ID {
		t.Fatalf("historial destruido por adjunto inválido: %+v", msgs)
	}
}

func TestLegacyAmbiguousRepeatedPromptFailsWithoutDeleting(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "repetida"})
	stageCalls := 0
	turnTime := struct {
		Created float64 `json:"created"`
	}{Created: float64(user.CreatedAt.Add(time.Second).Unix())}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		if serveIdleProbe(w, r) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_new", Type: "user", Text: "prompt\nMensaje de la persona:\nrepetida", Time: turnTime},
				{ID: "msg_old", Type: "user", Text: "prompt\nMensaje de la persona:\nrepetida", Time: turnTime},
			}})
		case strings.HasSuffix(r.URL.Path, "/revert/stage"):
			stageCalls++
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), "repite") {
		t.Fatalf("legacy repetido err = %v", err)
	}
	if stageCalls != 0 {
		t.Fatal("legacy ambiguo hizo stage")
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 1 {
		t.Fatalf("mensaje perdido en legacy ambiguo: %+v", msgs)
	}
}

func TestAssistantCancelsFormAndPreservesQuestionDeterministically(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SetGlobalAssistantSession(ctx, "ses_1"); err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	if err := store.SetAssistantSession(ctx, project.ID, "ses_1"); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	promptPosted, formCanceled := false, false
	cancelCh := make(chan struct{})
	deleteCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			mu.Lock()
			show := promptPosted && !formCanceled
			mu.Unlock()
			if show {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
					"id": "frm_1", "sessionID": "ses_1", "title": "Questions",
					"fields": []map[string]any{{
						"key": "q0", "title": "Rama", "description": "¿Qué rama querés usar?",
						"options": []map[string]any{
							{"value": "main", "label": "main", "description": "rama principal"},
							{"value": "feature", "label": "feature", "description": "rama nueva"},
						},
					}},
				}}})
				return
			}
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/form/frm_1":
			mu.Lock()
			formCanceled = true
			deleteCalls++
			if deleteCalls == 1 {
				close(cancelCh)
			}
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			mu.Lock()
			promptPosted = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"id":"msg_user"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			select {
			case <-cancelCh:
				w.WriteHeader(http.StatusNoContent)
			case <-r.Context().Done():
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_user", Type: "user", Text: "prompt"},
				{ID: "msg_a", Type: "assistant", Content: []opencode.Part{{Type: "text", Text: "Listo, seguí adelante."}}},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	oldInterval := sessionFormPollInterval
	sessionFormPollInterval = 10 * time.Millisecond
	defer func() { sessionFormPollInterval = oldInterval }()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	_, reply, err := svc.ReplyWithFiles(ctx, project.ID, "hola", nil)
	if err != nil {
		t.Fatalf("ReplyWithFiles: %v", err)
	}
	if !strings.Contains(reply.Content, "¿Qué rama querés usar?") || !strings.Contains(reply.Content, "feature") {
		t.Fatalf("la pregunta del formulario no quedó preservada: %q", reply.Content)
	}
	mu.Lock()
	defer mu.Unlock()
	if !formCanceled || deleteCalls != 1 {
		t.Fatalf("formulario no cancelado: canceled=%v calls=%d", formCanceled, deleteCalls)
	}
}

func TestAssistantPersistentFormErrorBacksOffAndFailsFast(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	_ = store.SetAssistantSession(ctx, project.ID, "ses_1")
	var mu sync.Mutex
	formCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			mu.Lock()
			formCalls++
			mu.Unlock()
			http.Error(w, "forms down", http.StatusInternalServerError)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_user"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	oldInterval, oldBase, oldMaxFailures := sessionFormPollInterval, formPollBaseBackoff, formPollMaxFailures
	sessionFormPollInterval = 5 * time.Millisecond
	formPollBaseBackoff = 5 * time.Millisecond
	formPollMaxFailures = 3
	defer func() {
		sessionFormPollInterval, formPollBaseBackoff, formPollMaxFailures = oldInterval, oldBase, oldMaxFailures
	}()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	_, _, err = svc.ReplyWithFiles(callCtx, project.ID, "hola", nil)
	if err == nil || !strings.Contains(err.Error(), "formularios") {
		t.Fatalf("error persistente de formularios = %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("tardó demasiado en fallar: %v", elapsed)
	}
	mu.Lock()
	calls := formCalls
	mu.Unlock()
	if calls != 3 {
		t.Fatalf("reintentos de formularios sin backoff esperado: calls=%d", calls)
	}
}

func TestUndoIsIdempotentAndDoesNotDeleteNewerTurnsOnRetry(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, user.ID, "msg_u1")
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta"})
	commitCalls, clearCalls := 0, 0
	committed := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		if serveIdleProbe(w, r) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_u1":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_u1","type":"user","text":"prompt"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			if committed {
				_, _ = w.Write([]byte(`{"data":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"msg_u1","type":"user","text":"prompt"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/stage":
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_u1","files":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/commit":
			commitCalls++
			committed = true
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1","revert":{"messageID":"msg_u1"}}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/revert":
			clearCalls++
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); err != nil {
		t.Fatalf("undo inicial: %v", err)
	}
	// Retry with the same target after a lost response is a no-op success.
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); err != nil {
		t.Fatalf("undo reintento: %v", err)
	}
	if commitCalls != 1 || clearCalls != 0 {
		t.Fatalf("reintento tocó opencode: commit=%d clear=%d", commitCalls, clearCalls)
	}
	// Newer turns must survive a stale retry of the old target id.
	newer, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "nuevo turno"})
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); err != nil {
		t.Fatalf("undo stale retry: %v", err)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 1 || msgs[0].ID != newer.ID {
		t.Fatalf("retry stale borró turnos nuevos: %+v", msgs)
	}
}
