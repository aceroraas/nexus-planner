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

func TestUndoGlobalMessagesUsesOpencodeRevert(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SetGlobalAssistantSession(ctx, "ses_1"); err != nil {
		t.Fatal(err)
	}
	add := func(role, content string) planner.AssistantMessage {
		msg, err := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: role, Content: content})
		if err != nil {
			t.Fatal(err)
		}
		return msg
	}
	user1 := add("user", "hola 1")
	add("assistant", "uno")
	user2 := add("user", "hola 2")
	add("assistant", "dos")
	if err := store.SetGlobalAssistantOpencodeMessageID(ctx, user1.ID, "msg_u1"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetGlobalAssistantOpencodeMessageID(ctx, user2.ID, "msg_u2"); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	stageID, stageFiles := "", true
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
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_u2":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_u2","type":"user","text":"prompt\nMensaje de la persona:\nhola 2"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			mu.Lock()
			done := committed
			mu.Unlock()
			if done {
				_, _ = w.Write([]byte(`{"data":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"msg_u2","type":"user","text":"prompt\nMensaje de la persona:\nhola 2"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/stage":
			var body struct {
				MessageID string `json:"messageID"`
				Files     bool   `json:"files"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			stageID, stageFiles = body.MessageID, body.Files
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_u2","files":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/commit":
			mu.Lock()
			committed = true
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user2.ID); err != nil {
		t.Fatalf("undo: %v", err)
	}
	mu.Lock()
	gotID, gotFiles, gotCommitted := stageID, stageFiles, committed
	mu.Unlock()
	if gotID != "msg_u2" || gotFiles || !gotCommitted {
		t.Fatalf("revert stage=%q files=%v committed=%v", gotID, gotFiles, gotCommitted)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 200)
	if len(msgs) != 2 || msgs[0].ID != user1.ID || msgs[1].Role != "assistant" || msgs[1].Content != "uno" {
		t.Fatalf("mensajes tras undo = %+v", msgs)
	}
}

func TestUndoGlobalLegacyMessageMatchesPromptSuffix(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SetGlobalAssistantSession(ctx, "ses_1"); err != nil {
		t.Fatal(err)
	}
	user, err := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "pregunta vieja"})
	if err != nil {
		t.Fatal(err)
	}
	stageID := ""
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
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			if committed {
				_, _ = w.Write([]byte(`{"data":[]}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_old", Type: "user", Text: "bloque enorme\nMensaje de la persona:\npregunta vieja",
					Time: struct {
						Created float64 `json:"created"`
					}{Created: float64(user.CreatedAt.Add(time.Second).Unix())}},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/stage":
			var body struct {
				MessageID string `json:"messageID"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			stageID = body.MessageID
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_old","files":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/commit":
			committed = true
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); err != nil {
		t.Fatalf("undo legacy: %v", err)
	}
	if stageID != "msg_old" {
		t.Fatalf("boundary legacy = %q", stageID)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 0 {
		t.Fatalf("mensajes = %+v", msgs)
	}
}

func TestResendGlobalMessageRewindsAndRerunsWithAttachment(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SetGlobalAssistantSession(ctx, "ses_1"); err != nil {
		t.Fatal(err)
	}
	att, err := store.SaveAttachment(ctx, "foto.png", "image/png", []byte("\x89PNG\r\n\x1a\npng-data"))
	if err != nil {
		t.Fatal(err)
	}
	oldUser, err := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "reenviar con foto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.LinkMessageAttachments(ctx, oldUser.ID, []planner.Attachment{att}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetGlobalAssistantOpencodeMessageID(ctx, oldUser.ID, "msg_orig"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta vieja"}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	stageID := ""
	committed := false
	promptText := ""
	promptFiles := []opencode.PromptFile{}
	sessionMessages := []opencode.Message{
		{ID: "msg_orig", Type: "user", Text: "prompt\nMensaje de la persona:\nreenviar con foto"},
		{ID: "msg_old_a", Type: "assistant", Content: []opencode.Part{{Type: "text", Text: "respuesta vieja"}}},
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
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_orig":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_orig","type":"user","text":"prompt\nMensaje de la persona:\nreenviar con foto"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			mu.Lock()
			msgs := append([]opencode.Message{}, sessionMessages...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": msgs})
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/stage":
			var body struct {
				MessageID string `json:"messageID"`
				Files     bool   `json:"files"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			stageID = body.MessageID
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_orig","files":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/commit":
			mu.Lock()
			committed = true
			sessionMessages = nil
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			var body struct {
				Text  string                `json:"text"`
				Files []opencode.PromptFile `json:"files"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			promptText = body.Text
			promptFiles = body.Files
			sessionMessages = append(sessionMessages,
				opencode.Message{ID: "msg_new", Type: "user", Text: body.Text},
				opencode.Message{ID: "msg_new_a", Type: "assistant", Content: []opencode.Part{{Type: "text", Text: "respuesta nueva"}}},
			)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"id":"msg_new"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	newUser, job, err := svc.ResendGlobalMessage(ctx, oldUser.ID, nil)
	if err != nil {
		t.Fatalf("resend: %v", err)
	}
	if job.Status != "running" || newUser.ID == oldUser.ID || newUser.Content != "reenviar con foto" || len(newUser.Attachments) != 1 {
		t.Fatalf("resend user=%+v job=%+v", newUser, job)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		status := svc.GlobalJobStatus()
		if status.Status == "completed" && !svc.GlobalJobRunning() {
			break
		}
		if status.Status == "failed" {
			t.Fatalf("job falló: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	gotStage, gotCommitted, gotText, gotFiles := stageID, committed, promptText, append([]opencode.PromptFile{}, promptFiles...)
	mu.Unlock()
	if gotStage != "msg_orig" || !gotCommitted {
		t.Fatalf("rewind stage=%q committed=%v", gotStage, gotCommitted)
	}
	if !strings.Contains(gotText, "Mensaje de la persona:\nreenviar con foto") {
		t.Fatalf("prompt reenviado = %q", gotText)
	}
	if len(gotFiles) != 1 || gotFiles[0].Name != "foto.png" || !strings.HasPrefix(gotFiles[0].URI, "data:image/png;base64,") {
		t.Fatalf("adjuntos reenviados = %+v", gotFiles)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 200)
	if len(msgs) != 2 || msgs[0].ID != newUser.ID || msgs[1].Role != "assistant" || msgs[1].Content != "respuesta nueva" {
		t.Fatalf("mensajes tras resend = %+v", msgs)
	}
	if msgs[0].OpencodeMessageID != "msg_new" {
		t.Fatalf("id opencode enlazado = %q", msgs[0].OpencodeMessageID)
	}
}

func TestResendGlobalRejectsAssistantTarget(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	assistantMsg, err := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "hola"})
	if err != nil {
		t.Fatal(err)
	}
	svc := New(store, opencode.NewClient("http://127.0.0.1:1", ""), nil, nil)
	_, _, err = svc.ResendGlobalMessage(ctx, assistantMsg.ID, nil)
	if !errors.Is(err, ErrNotUserMessage) {
		t.Fatalf("err = %v", err)
	}
	if svc.GlobalJobRunning() {
		t.Fatal("el turno quedó ocupado tras error")
	}
}
