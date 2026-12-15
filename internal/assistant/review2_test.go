package assistant

import (
	"context"
	"encoding/base64"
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
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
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
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			http.Error(w, "forms down", http.StatusInternalServerError)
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
	if err == nil || !strings.Contains(err.Error(), "formularios") {
		t.Fatalf("Forms caído debía abortar antes del prompt = %v", err)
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
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		if serveIdleProbe(w, r) {
			return
		}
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
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		if serveIdleProbe(w, r) {
			return
		}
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
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		if serveIdleProbe(w, r) {
			return
		}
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
	failPrompt := true
	prompts := 0
	messages := []opencode.Message{{
		ID: "msg_old", Type: "user", Text: "prompt",
		Time: struct {
			Created float64 `json:"created"`
		}{Created: float64(oldUser.CreatedAt.Add(time.Second).Unix())},
	}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		if serveIdleProbe(w, r) {
			return
		}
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
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": msgs})
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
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
			fail := failPrompt
			if !fail {
				prompts++
				messages = []opencode.Message{
					{ID: "msg_new", Type: "user", Text: "prompt"},
					{ID: "msg_new_a", Type: "assistant", Content: []opencode.Part{{Type: "text", Text: "respuesta nueva"}}},
				}
			}
			mu.Unlock()
			if fail {
				http.Error(w, "prompt down", http.StatusInternalServerError)
				return
			}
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
	failPrompt = false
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
				case serveIdleProbe(w, r):
					return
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
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		if serveIdleProbe(w, r) {
			return
		}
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
				{ID: "msg_new_a", Type: "assistant", Finish: "stop", Content: []opencode.Part{{Type: "text", Text: "respuesta retomada"}}},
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
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		if serveIdleProbe(w, r) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/active":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_u1":
			http.NotFound(w, r)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			_, _ = w.Write([]byte(`{"data":[]}`))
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

func TestPendingRewindRecoveryRejectsExternalLaterTurn(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, user.ID, "msg_old")
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta"})
	if err := store.SaveGlobalAssistantRewind(ctx, planner.GlobalAssistantRewind{
		TargetID: user.ID, Action: "undo", SessionID: "ses_1", BoundaryID: "msg_old",
	}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	stageCalls, commitCalls := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/active":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case serveIdleProbe(w, r):
			return
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_external", Type: "user", Text: "turno externo nuevo"},
				{ID: "msg_old", Type: "user", Text: "turno viejo"},
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_old":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_old","type":"user","text":"turno viejo"}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/stage"):
			mu.Lock()
			stageCalls++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_old","files":[]}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/commit"):
			mu.Lock()
			commitCalls++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/revert":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), "último turno") {
		t.Fatalf("recuperación debía rechazar turno externo posterior: %v", err)
	}
	mu.Lock()
	gotStage, gotCommit := stageCalls, commitCalls
	mu.Unlock()
	if gotStage != 0 || gotCommit != 0 {
		t.Fatalf("revirtió con turno externo posterior: stage=%d commit=%d", gotStage, gotCommit)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 {
		t.Fatalf("historial alterado: %+v", msgs)
	}
	if _, ok, _ := store.GetGlobalAssistantRewind(ctx, user.ID); ok {
		t.Fatal("intento pendiente inválido debía limpiarse")
	}
}

func TestReceiptResendReconcilesAppliedPromptWithoutReposting(t *testing.T) {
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
	repl, _, err := store.ReplaceGlobalAssistantFrom(ctx, oldUser.ID, &planner.AssistantMessage{ID: "repl_nolink", Role: "user", Content: "hola"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	appliedTime := struct {
		Created float64 `json:"created"`
	}{Created: float64(repl.CreatedAt.Add(time.Second).Unix())}
	var mu sync.Mutex
	prompts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/active":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case serveIdleProbe(w, r):
			return
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			if r.URL.Query().Get("type") == "user" {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
					{ID: "msg_applied", Type: "user", Text: "prompt\nMensaje de la persona:\nhola", Time: appliedTime},
				}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_applied", Type: "user", Text: "prompt\nMensaje de la persona:\nhola", Time: appliedTime},
				{ID: "msg_applied_a", Type: "assistant", Finish: "stop", Content: []opencode.Part{{Type: "text", Text: "respuesta aplicada"}}},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			mu.Lock()
			prompts++
			mu.Unlock()
			http.Error(w, "no debía repostear", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	user, job, err := svc.ResendGlobalMessage(ctx, oldUser.ID, nil)
	if err != nil {
		t.Fatalf("retry receipt debía reconciliar prompt aplicado: %v", err)
	}
	if user.ID != "repl_nolink" || job.Status != "running" {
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
	if gotPrompts != 0 {
		t.Fatalf("reposteó prompt ya aplicado: %d", gotPrompts)
	}
	got, _ := store.GetGlobalAssistantMessage(ctx, "repl_nolink")
	if got.OpencodeMessageID != "msg_applied" {
		t.Fatalf("no se persistió el link reconciliado: %+v", got)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[1].Content != "respuesta aplicada" {
		t.Fatalf("respuesta reconciliada = %+v", msgs)
	}
}

func TestLocalOnlyUndoReconcilesAppliedPromptBeforeShortcut(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.MarkGlobalAssistantLocalOnly(ctx, user.ID)
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta"})
	var mu sync.Mutex
	staged := ""
	commits := 0
	committed := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/active":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case serveIdleProbe(w, r):
			return
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			mu.Lock()
			done := committed
			mu.Unlock()
			if done {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_applied", Type: "user", Text: "prompt\nMensaje de la persona:\nhola", Time: struct {
					Created float64 `json:"created"`
				}{Created: float64(user.CreatedAt.Add(time.Second).Unix())}},
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_applied":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_applied","type":"user","text":"prompt\nMensaje de la persona:\nhola"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/stage":
			var body struct {
				MessageID string `json:"messageID"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			staged = body.MessageID
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_applied","files":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/commit":
			mu.Lock()
			commits++
			committed = true
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/revert":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); err != nil {
		t.Fatalf("undo local-only reconciliado: %v", err)
	}
	mu.Lock()
	gotStaged, gotCommits := staged, commits
	mu.Unlock()
	if gotStaged != "msg_applied" || gotCommits != 1 {
		t.Fatalf("undo local-only no revirtió el turno externo: stage=%q commits=%d", gotStaged, gotCommits)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 0 {
		t.Fatalf("historial tras undo = %+v", msgs)
	}
}

func TestRewindBusyBlocksOnPendingPermissionFormAndActive404(t *testing.T) {
	cases := []struct {
		name   string
		serve  func(w http.ResponseWriter, r *http.Request) bool
		expect string
	}{
		{
			name: "active 404",
			serve: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path == "/api/session/active" {
					http.NotFound(w, r)
					return true
				}
				return false
			},
			expect: "ocupada",
		},
		{
			name: "pending permission",
			serve: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path == "/api/session/active" {
					_, _ = w.Write([]byte(`{"data":{}}`))
					return true
				}
				if r.URL.Path == "/api/permission/request" {
					_, _ = w.Write([]byte(`{"data":[{"id":"p1","sessionID":"ses_1","action":"bash"}]}`))
					return true
				}
				return false
			},
			expect: "permiso pendiente",
		},
		{
			name: "pending form",
			serve: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path == "/api/session/active" {
					_, _ = w.Write([]byte(`{"data":{}}`))
					return true
				}
				if r.URL.Path == "/api/permission/request" {
					_, _ = w.Write([]byte(`{"data":[]}`))
					return true
				}
				if r.URL.Path == "/api/session/ses_1/form" {
					_, _ = w.Write([]byte(`{"data":[{"id":"f1","sessionID":"ses_1","title":"Q"}]}`))
					return true
				}
				return false
			},
			expect: "formulario pendiente",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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
			stageCalls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/revert/stage") {
					stageCalls++
					w.WriteHeader(http.StatusOK)
					return
				}
				if tc.serve(w, r) {
					return
				}
				http.NotFound(w, r)
			}))
			defer server.Close()
			svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
			err = svc.UndoGlobalMessagesFrom(ctx, user.ID)
			if !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), tc.expect) {
				t.Fatalf("undo busy = %v, quería %q", err, tc.expect)
			}
			if stageCalls != 0 {
				t.Fatalf("stage con sesión ocupada: %d", stageCalls)
			}
			msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
			if len(msgs) != 2 {
				t.Fatalf("historial alterado: %+v", msgs)
			}
		})
	}
}

func TestInvalidAttachmentDoesNotLeaveOrphanMessageOrFile(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := planner.Open(filepath.Join(dataDir, "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	valid := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nvalid"))
	invalid := base64.StdEncoding.EncodeToString([]byte("no es una imagen"))
	files := []opencode.PromptFile{
		{URI: "data:image/png;base64," + valid, Name: "ok.png"},
		{URI: "data:image/png;base64," + invalid, Name: "mal.png"},
	}
	svc := New(store, opencode.NewClient("http://127.0.0.1:1", ""), nil, nil)
	if _, _, err := svc.StartGlobalReply(ctx, "hola", files, nil); err == nil {
		t.Fatal("adjunto inválido debía abortar")
	}
	globalMsgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(globalMsgs) != 0 {
		t.Fatalf("quedó mensaje global huérfano: %+v", globalMsgs)
	}
	if _, _, err := svc.ReplyWithFiles(ctx, project.ID, "hola", files); err == nil {
		t.Fatal("adjunto inválido debía abortar en ReplyWithFiles")
	}
	projectMsgs, _ := store.ListAssistantMessages(ctx, project.ID, 10)
	if len(projectMsgs) != 0 {
		t.Fatalf("quedó mensaje de proyecto huérfano: %+v", projectMsgs)
	}
	// No attachment file should have been written for either failed call.
	entries, _ := os.ReadDir(filepath.Join(dataDir, "attachments"))
	if len(entries) != 0 {
		t.Fatalf("archivos de adjunto huérfanos: %d", len(entries))
	}
}

func TestAssistantFormQuestionPreservedOnContextTimeout(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	var mu sync.Mutex
	canceled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			mu.Lock()
			done := canceled
			mu.Unlock()
			if done {
				_, _ = w.Write([]byte(`{"data":[]}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
				"id": "frm_1", "sessionID": "ses_1", "title": "Questions",
				"fields": []map[string]any{{"key": "q0", "title": "Peligro", "description": "¿Borrar prod?"}},
			}}})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/form/frm_1":
			mu.Lock()
			canceled = true
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			<-r.Context().Done()
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/interrupt":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	oldInterval, oldBase := sessionFormPollInterval, formPollBaseBackoff
	sessionFormPollInterval = 5 * time.Millisecond
	formPollBaseBackoff = 5 * time.Millisecond
	defer func() { sessionFormPollInterval, formPollBaseBackoff = oldInterval, oldBase }()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	callCtx, cancel := context.WithTimeout(ctx, 60*time.Millisecond)
	defer cancel()
	poller := svc.newFormPoller("ses_1")
	err = svc.waitTurn(callCtx, "ses_1", 5*time.Millisecond, 0, poller, nil)
	if err == nil || !strings.Contains(err.Error(), "¿Borrar prod?") {
		t.Fatalf("timeout/contexto perdió la pregunta capturada: %v", err)
	}
	mu.Lock()
	gotCanceled := canceled
	mu.Unlock()
	if !gotCanceled {
		t.Fatal("el formulario debía haberse cancelado antes del timeout")
	}
	user, _ := store.AddAssistantMessage(ctx, planner.AssistantMessage{ProjectID: project.ID, Role: "user", Content: "hola"})
	_, reply, _ := svc.saveAssistantFormFailure(callCtx, project.ID, user, err)
	if !strings.Contains(reply.Content, "¿Borrar prod?") {
		t.Fatalf("respuesta de fallo sin pregunta: %+v", reply)
	}
	saved, _ := store.ListAssistantMessages(ctx, project.ID, 10)
	if len(saved) < 2 || !strings.Contains(saved[len(saved)-1].Content, "¿Borrar prod?") {
		t.Fatalf("la respuesta guardada perdió la pregunta: %+v", saved)
	}
}

func TestAssistantEmptyFormFailsAfterSuccessfulCancel(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	var mu sync.Mutex
	prompted := false
	canceled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			mu.Lock()
			prompted = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"id":"msg_user"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			mu.Lock()
			show := prompted
			mu.Unlock()
			if show {
				_, _ = w.Write([]byte(`{"data":[{"id":"frm_empty","sessionID":"ses_1","title":"","fields":[]}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/form/frm_empty":
			mu.Lock()
			canceled = true
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			<-r.Context().Done()
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/interrupt":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	oldInterval, oldBase := sessionFormPollInterval, formPollBaseBackoff
	sessionFormPollInterval = 5 * time.Millisecond
	formPollBaseBackoff = 5 * time.Millisecond
	defer func() { sessionFormPollInterval, formPollBaseBackoff = oldInterval, oldBase }()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, _, err = svc.ReplyWithFiles(callCtx, project.ID, "hola", nil)
	if err == nil || !strings.Contains(err.Error(), "formulario interactivo sin texto") {
		t.Fatalf("formulario vacío con cancelación OK debía fallar con marca: %v", err)
	}
	mu.Lock()
	gotCanceled := canceled
	mu.Unlock()
	if !gotCanceled {
		t.Fatal("formulario vacío debía cancelarse")
	}
	saved, _ := store.ListAssistantMessages(ctx, project.ID, 10)
	if len(saved) < 2 || !strings.Contains(saved[len(saved)-1].Content, "formulario interactivo sin texto") {
		t.Fatalf("respuesta sin marca de formulario vacío: %+v", saved)
	}
}

func TestAssistantPreexistingAndChildFormsAreNotCanceledOrPasted(t *testing.T) {
	for _, tc := range []struct {
		name     string
		session  string
		question string
	}{
		{name: "preexisting", session: "ses_1", question: "¿Pregunta vieja?"},
		{name: "child-session", session: "ses_child", question: "¿Pregunta de hija?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
			_ = store.SetAssistantSession(ctx, project.ID, "ses_1")
			var mu sync.Mutex
			cancelCalls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
					_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
					_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
						"id": "frm_foreign", "sessionID": tc.session, "title": "Questions",
						"fields": []map[string]any{{"key": "q0", "description": tc.question}},
					}}})
				case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/session/ses_1/form/"):
					mu.Lock()
					cancelCalls++
					mu.Unlock()
					w.WriteHeader(http.StatusNoContent)
				case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
					_, _ = w.Write([]byte(`{"data":{"id":"msg_user"}}`))
				case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
					w.WriteHeader(http.StatusNoContent)
				case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
					_, _ = w.Write([]byte(`{"data":[]}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			oldInterval := sessionFormPollInterval
			sessionFormPollInterval = 5 * time.Millisecond
			defer func() { sessionFormPollInterval = oldInterval }()
			svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
			_, reply, err := svc.ReplyWithFiles(ctx, project.ID, "hola", nil)
			if err != nil {
				t.Fatalf("ReplyWithFiles: %v", err)
			}
			if strings.Contains(reply.Content, tc.question) {
				t.Fatalf("pegó pregunta ajena al chat propio: %q", reply.Content)
			}
			mu.Lock()
			gotCancelCalls := cancelCalls
			mu.Unlock()
			if gotCancelCalls != 0 {
				t.Fatalf("canceló formulario ajeno: %d", gotCancelCalls)
			}
		})
	}
}
