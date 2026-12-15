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
	"sync/atomic"
	"testing"
	"time"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

func TestAssistantFormAbortPreservesQuestionAndInterruptsSession(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	var mu sync.Mutex
	promptPosted := false
	interrupts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			mu.Lock()
			promptPosted = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"id":"msg_user"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			mu.Lock()
			show := promptPosted
			mu.Unlock()
			if show {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
					"id": "frm_1", "sessionID": "ses_1", "title": "Questions",
					"fields": []map[string]any{{
						"key": "q0", "title": "Confirmar", "description": "¿Borrar prod?",
						"options": []map[string]any{{"value": "no", "label": "no"}},
					}},
				}}})
				return
			}
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/form/frm_1":
			http.Error(w, "cancel down", http.StatusInternalServerError)
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			<-r.Context().Done()
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/interrupt":
			mu.Lock()
			interrupts++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	oldInterval, oldBase, oldMax := sessionFormPollInterval, formPollBaseBackoff, formPollMaxFailures
	sessionFormPollInterval = 5 * time.Millisecond
	formPollBaseBackoff = 5 * time.Millisecond
	formPollMaxFailures = 3
	defer func() {
		sessionFormPollInterval, formPollBaseBackoff, formPollMaxFailures = oldInterval, oldBase, oldMax
	}()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	_, _, err = svc.ReplyWithFiles(ctx, project.ID, "hola", nil)
	if err == nil {
		t.Fatal("formulario con error persistente debía abortar")
	}
	if !strings.Contains(err.Error(), "¿Borrar prod?") {
		t.Fatalf("error perdió la pregunta capturada: %v", err)
	}
	mu.Lock()
	gotPrompt, gotInterrupts := promptPosted, interrupts
	mu.Unlock()
	if !gotPrompt {
		t.Fatal("el formulario aparece después del prompt; el turno debía haberse posteado")
	}
	if gotInterrupts == 0 {
		t.Fatal("al abortar no se interrumpió la sesión de opencode")
	}
	saved, err := store.ListAssistantMessages(ctx, project.ID, 10)
	if err != nil || len(saved) < 2 || saved[len(saved)-1].Role != "assistant" || !strings.Contains(saved[len(saved)-1].Content, "¿Borrar prod?") {
		t.Fatalf("la respuesta guardada perdió la pregunta: %+v, %v", saved, err)
	}
}

func TestAssistantPersistentFormErrorBeforePromptDoesNotPost(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	var mu sync.Mutex
	promptCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
				"id": "frm_1", "sessionID": "ses_1", "title": "Questions",
				"fields": []map[string]any{{"key": "q0", "title": "Peligro", "description": "¿Borrar prod?"}},
			}}})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/form/frm_1":
			http.Error(w, "cancel down", http.StatusInternalServerError)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			mu.Lock()
			promptCalls++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"id":"msg_user"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	oldBase := formPollBaseBackoff
	formPollBaseBackoff = 5 * time.Millisecond
	defer func() { formPollBaseBackoff = oldBase }()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	_, _, err = svc.ReplyWithFiles(ctx, project.ID, "hola", nil)
	if err == nil || !strings.Contains(err.Error(), "¿Borrar prod?") {
		t.Fatalf("error persistente sin pregunta = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if promptCalls != 0 {
		t.Fatalf("se posteó el prompt antes de abortar: %d", promptCalls)
	}
}

func TestUndoRecoversWhenExternalCommitAppliedButResponseLost(t *testing.T) {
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
	var mu sync.Mutex
	applied := false
	stageCalls, commitCalls := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_u1":
			mu.Lock()
			gone := applied
			mu.Unlock()
			if gone {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(`{"data":{"id":"msg_u1","type":"user","text":"prompt"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			mu.Lock()
			gone := applied
			mu.Unlock()
			if gone {
				_, _ = w.Write([]byte(`{"data":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"msg_u1","type":"user","text":"prompt"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/stage":
			mu.Lock()
			stageCalls++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_u1","files":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/commit":
			mu.Lock()
			commitCalls++
			applied = true
			mu.Unlock()
			// The revert was applied in opencode, but the response is lost.
			http.Error(w, "response lost", http.StatusBadGateway)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/revert":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); err != nil {
		t.Fatalf("undo debía reconciliar el commit externo aplicado: %v", err)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 0 {
		t.Fatalf("Nexus conserva mensajes con opencode revertido: %+v", msgs)
	}
	mu.Lock()
	defer mu.Unlock()
	if stageCalls != 1 || commitCalls != 1 {
		t.Fatalf("stage=%d commit=%d", stageCalls, commitCalls)
	}
}

func TestResendPendingIntentRecoversAfterCrashBeforeSqliteCommit(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	oldUser, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, oldUser.ID, "msg_old")
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "vieja"})
	if err := store.SaveGlobalAssistantRewind(ctx, planner.GlobalAssistantRewind{
		TargetID: oldUser.ID, Action: "resend", SessionID: "ses_1", BoundaryID: "msg_old",
		ReplacementID: "repl_recovered", ReplacementText: "hola",
	}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	prompts := 0
	var messages []opencode.Message
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/active":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_old":
			// El commit externo ya se había aplicado antes del crash.
			http.NotFound(w, r)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			mu.Lock()
			prompts++
			messages = []opencode.Message{
				{ID: "msg_new", Type: "user", Text: "prompt"},
				{ID: "msg_new_a", Type: "assistant", Content: []opencode.Part{{Type: "text", Text: "respuesta recuperada"}}},
			}
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"id":"msg_new"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			mu.Lock()
			msgs := append([]opencode.Message{}, messages...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": msgs})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	user, job, err := svc.ResendGlobalMessage(ctx, oldUser.ID, nil)
	if err != nil {
		t.Fatalf("recover pending resend: %v", err)
	}
	if user.ID != "repl_recovered" || job.Status != "running" {
		t.Fatalf("user=%+v job=%+v", user, job)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st := svc.GlobalJobStatus(); st.Status == "completed" && !svc.GlobalJobRunning() {
			break
		} else if st.Status == "failed" {
			t.Fatalf("job recuperado falló: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	gotPrompts := prompts
	mu.Unlock()
	if gotPrompts != 1 {
		t.Fatalf("prompts recuperados = %d", gotPrompts)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[0].ID != "repl_recovered" || msgs[1].Content != "respuesta recuperada" {
		t.Fatalf("historial recuperado = %+v", msgs)
	}
}

func TestResendReceiptRecoversAndRerunsTurnAfterCrash(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	oldUser, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, oldUser.ID, "msg_old")
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "vieja"})
	// Simulate a daemon crash right after the SQLite replacement committed:
	// receipt + replacement exist, no background job ran.
	if _, _, err := store.ReplaceGlobalAssistantFrom(ctx, oldUser.ID, &planner.AssistantMessage{ID: "repl_crash", Role: "user", Content: "hola"}, nil); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	prompts := 0
	var messages []opencode.Message
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/active":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			mu.Lock()
			prompts++
			messages = []opencode.Message{
				{ID: "msg_new", Type: "user", Text: "prompt"},
				{ID: "msg_new_a", Type: "assistant", Content: []opencode.Part{{Type: "text", Text: "respuesta tras crash"}}},
			}
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"id":"msg_new"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			mu.Lock()
			msgs := append([]opencode.Message{}, messages...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": msgs})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	user, job, err := svc.ResendGlobalMessage(ctx, oldUser.ID, nil)
	if err != nil {
		t.Fatalf("retry receipt: %v", err)
	}
	if user.ID != "repl_crash" || job.Status != "running" {
		t.Fatalf("user=%+v job=%+v", user, job)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st := svc.GlobalJobStatus(); st.Status == "completed" && !svc.GlobalJobRunning() {
			break
		} else if st.Status == "failed" {
			t.Fatalf("job recuperado falló: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	gotPrompts := prompts
	mu.Unlock()
	if gotPrompts != 1 {
		t.Fatalf("el receipt no re-ejecutó el turno: prompts=%d", gotPrompts)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[0].ID != "repl_crash" || msgs[1].Content != "respuesta tras crash" {
		t.Fatalf("mensajes recuperados = %+v", msgs)
	}
	// A second retry sees the completed reply and does not post again.
	_, job2, err := svc.ResendGlobalMessage(ctx, oldUser.ID, nil)
	if err != nil || job2.Status != "completed" {
		t.Fatalf("retry completado = %+v, %v", job2, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if prompts != 1 {
		t.Fatalf("un reintento completado volvió a postear: %d", prompts)
	}
}

func TestResendFailedBeforePromptLeavesReplacementUndoableAndResendable(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	oldUser, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, oldUser.ID, "msg_old")
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "vieja"})
	var mu sync.Mutex
	failForms := true
	prompts := 0
	var messages []opencode.Message
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/active":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_old":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_old","type":"user","text":"prompt"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			mu.Lock()
			msgs := append([]opencode.Message{}, messages...)
			fail := failForms
			mu.Unlock()
			if r.URL.Query().Get("type") == "user" && len(msgs) == 0 {
				msgs = []opencode.Message{{ID: "msg_old", Type: "user", Text: "prompt"}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": msgs})
			_ = fail
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			mu.Lock()
			fail := failForms
			mu.Unlock()
			if fail {
				http.Error(w, "forms down", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/stage":
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_old","files":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/commit":
			mu.Lock()
			messages = nil
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			mu.Lock()
			prompts++
			messages = []opencode.Message{
				{ID: "msg_new", Type: "user", Text: "prompt"},
				{ID: "msg_new_a", Type: "assistant", Content: []opencode.Part{{Type: "text", Text: "respuesta nueva"}}},
			}
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"id":"msg_new"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	oldInterval, oldBase := sessionFormPollInterval, formPollBaseBackoff
	sessionFormPollInterval = 5 * time.Millisecond
	formPollBaseBackoff = 5 * time.Millisecond
	defer func() {
		sessionFormPollInterval, formPollBaseBackoff = oldInterval, oldBase
	}()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	replacement, _, err := svc.ResendGlobalMessage(ctx, oldUser.ID, nil)
	if err != nil {
		t.Fatalf("resend: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if svc.GlobalJobStatus().Status == "failed" && !svc.GlobalJobRunning() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	gotPrompts := prompts
	mu.Unlock()
	if gotPrompts != 0 {
		t.Fatalf("el reply falló antes del prompt, prompts=%d", gotPrompts)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[0].ID != replacement.ID {
		t.Fatalf("reemplazo tras fallo = %+v", msgs)
	}
	// The failed replacement is still a latest local-only user message and can
	// be resent (or undone) even though it never got an opencode boundary.
	mu.Lock()
	failForms = false
	mu.Unlock()
	newReplacement, job, err := svc.ResendGlobalMessage(ctx, replacement.ID, nil)
	if err != nil {
		t.Fatalf("resend del reemplazo fallido: %v", err)
	}
	if newReplacement.ID == replacement.ID || job.Status != "running" {
		t.Fatalf("nuevo reemplazo=%+v job=%+v", newReplacement, job)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if svc.GlobalJobStatus().Status == "completed" && !svc.GlobalJobRunning() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	msgs, _ = store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[0].ID != newReplacement.ID || msgs[1].Content != "respuesta nueva" {
		t.Fatalf("historial tras reenviar reemplazo fallido = %+v", msgs)
	}
}

func TestStoredIDRequiresLatestOpencodeTurnAndIdleSession(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, user.ID, "msg_u1")
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "resp"})
	for _, tc := range []struct {
		name   string
		active string
		list   string
		want   string
	}{
		{
			name:   "turno externo posterior",
			active: `{"data":{}}`,
			list:   `{"data":[{"id":"msg_external","type":"user","text":"otro"},{"id":"msg_u1","type":"user","text":"prompt"}]}`,
			want:   "último turno",
		},
		{
			name:   "sesión ocupada",
			active: `{"data":{"ses_1":{"type":"running"}}}`,
			list:   `{"data":[{"id":"msg_u1","type":"user","text":"prompt"}]}`,
			want:   "ocupada",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stageCalls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/session/active":
					_, _ = w.Write([]byte(tc.active))
				case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
					_, _ = w.Write([]byte(tc.list))
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/stage"):
					stageCalls++
					w.WriteHeader(http.StatusOK)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
			err := svc.UndoGlobalMessagesFrom(ctx, user.ID)
			if !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("undo = %v, quería ErrRewindBoundary con %q", err, tc.want)
			}
			if stageCalls != 0 {
				t.Fatalf("stage ejecutado con sesión inválida: %d", stageCalls)
			}
			msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
			if len(msgs) != 2 {
				t.Fatalf("historial alterado: %+v", msgs)
			}
		})
	}
}

func TestResendRejectsDisguisedCorruptImageBeforeDestroying(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	att, err := store.SaveAttachment(ctx, "foto.png", "image/png", []byte("esto no es png"))
	if err != nil {
		t.Fatal(err)
	}
	user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.LinkMessageAttachments(ctx, user.ID, []planner.Attachment{att})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, user.ID, "msg_u1")
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "resp"})
	var stages int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/revert/stage") {
			atomic.AddInt32(&stages, 1)
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if _, _, err := svc.ResendGlobalMessage(ctx, user.ID, nil); err == nil || !strings.Contains(err.Error(), "imagen") {
		t.Fatalf("imagen corrupta disfrazada debía abortar: %v", err)
	}
	if atomic.LoadInt32(&stages) != 0 {
		t.Fatalf("llegó a stage con imagen corrupta: %d", stages)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[0].ID != user.ID || len(msgs[0].Attachments) != 1 {
		t.Fatalf("turno destruido por imagen corrupta: %+v", msgs)
	}
	if _, err := os.Stat(store.AttachmentPath(att.ID)); err != nil {
		t.Fatalf("archivo de adjunto perdido: %v", err)
	}
}

func TestResendReceiptRecoversLinkedTurnWithoutReposting(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	oldUser, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, oldUser.ID, "msg_old")
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "vieja"})
	if _, _, err := store.ReplaceGlobalAssistantFrom(ctx, oldUser.ID, &planner.AssistantMessage{ID: "repl_linked", Role: "user", Content: "hola"}, nil); err != nil {
		t.Fatal(err)
	}
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, "repl_linked", "msg_new")
	var mu sync.Mutex
	prompts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/active":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			mu.Lock()
			prompts++
			mu.Unlock()
			http.Error(w, "no debía repostear", http.StatusInternalServerError)
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_new", Type: "user", Text: "prompt"},
				{ID: "msg_new_a", Type: "assistant", Content: []opencode.Part{{Type: "text", Text: "respuesta retomada"}}},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	user, job, err := svc.ResendGlobalMessage(ctx, oldUser.ID, nil)
	if err != nil {
		t.Fatalf("retry receipt linked: %v", err)
	}
	if user.ID != "repl_linked" || job.Status != "running" {
		t.Fatalf("user=%+v job=%+v", user, job)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st := svc.GlobalJobStatus(); st.Status == "completed" && !svc.GlobalJobRunning() {
			break
		} else if st.Status == "failed" {
			t.Fatalf("recuperación linked falló: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	gotPrompts := prompts
	mu.Unlock()
	if gotPrompts != 0 {
		t.Fatalf("la recuperación linked duplicó el prompt: %d", gotPrompts)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[1].Content != "respuesta retomada" {
		t.Fatalf("historial linked recuperado = %+v", msgs)
	}
}

func TestUndoPendingIntentRecoversAfterExternalCommit(t *testing.T) {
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
	if err := store.SaveGlobalAssistantRewind(ctx, planner.GlobalAssistantRewind{
		TargetID: user.ID, Action: "undo", SessionID: "ses_1", BoundaryID: "msg_u1",
	}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/active":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_u1":
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); err != nil {
		t.Fatalf("recuperar undo pendiente: %v", err)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 0 {
		t.Fatalf("undo pendiente no limpió Nexus: %+v", msgs)
	}
	if _, ok, _ := store.GetGlobalAssistantRewind(ctx, user.ID); ok {
		t.Fatal("intento pendiente debía borrarse al finalizar")
	}
}
