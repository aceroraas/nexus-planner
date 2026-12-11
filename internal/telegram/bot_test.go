package telegram

import (
	"context"
	"encoding/json"
	"io"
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

type fakeApprover struct{}

func (fakeApprover) Approve(string, string, bool) bool { return false }

type fakeAssistant struct{}

func (fakeAssistant) GlobalReplyWithFiles(_ context.Context, text string, _ []opencode.PromptFile) (planner.AssistantMessage, planner.AssistantMessage, error) {
	return planner.AssistantMessage{Role: "user", Content: text},
		planner.AssistantMessage{Role: "assistant", Content: "eco: " + text, Actions: "[]"}, nil
}

func (fakeAssistant) Supports(context.Context, string) bool { return true }

func TestBotBindsChatAndReplies(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	channel, _ := store.CreateTelegramChannel(ctx, planner.TelegramChannel{Name: "Demo", Token: "test", Enabled: true})

	var mu sync.Mutex
	sent := []string{}
	updateServed := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			mu.Lock()
			first := !updateServed
			updateServed = true
			mu.Unlock()
			if first {
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": []map[string]any{{
					"update_id": 1,
					"message": map[string]any{
						"message_id": 10,
						"text":       "hola",
						"chat":       map[string]any{"id": 777, "type": "private"},
					},
				}}})
				return
			}
			time.Sleep(30 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": []any{}})
		case strings.HasSuffix(r.URL.Path, "/sendChatAction"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var body struct {
				ChatID string `json:"chat_id"`
				Text   string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sent = append(sent, body.ChatID+":"+body.Text)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	bot := New(store, fakeAssistant{}, fakeApprover{}, nil)
	bot.SetBaseURL(srv.URL)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _ = bot.Run(runCtx) }()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		if len(sent) > 0 {
			got := sent[0]
			mu.Unlock()
			if got != "777:eco: hola" {
				t.Fatalf("sent = %q", got)
			}
			stored, _ := store.GetTelegramChannel(ctx, channel.ID)
			if stored.ChatID != "777" {
				t.Fatalf("chat binding = %q", stored.ChatID)
			}
			return
		}
		mu.Unlock()
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("bot did not reply")
}

func TestNotifyRunFinishedUsesProjectAlertChat(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	_, _ = store.CreateTelegramChannel(ctx, planner.TelegramChannel{Name: "Global", Token: "test", ChatID: "777", Enabled: true})
	_ = store.SetProjectTelegram(ctx, planner.ProjectTelegram{ProjectID: project.ID, Enabled: true, UseGlobalChat: true, NotifySuccess: true, NotifyFailure: true, NotifyApproval: true})

	sent := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			var body struct {
				ChatID string `json:"chat_id"`
				Text   string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			select {
			case sent <- body.ChatID + ":" + body.Text:
			default:
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()
	bot := New(store, fakeAssistant{}, fakeApprover{}, nil)
	bot.SetBaseURL(srv.URL)
	bot.NotifyRunFinished(ctx, project.ID, "run-1", "rutina", "completed", "")
	select {
	case got := <-sent:
		if !strings.Contains(got, "777:") || !strings.Contains(got, "Proyecto: Demo") || !strings.Contains(got, "rutina") {
			t.Fatalf("notification = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no notification")
	}
}

type fakePresence struct{ active bool }

func (f fakePresence) WebActive() bool { return f.active }

func TestAssistantReadyHonorsPresence(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	if _, err := store.CreateTelegramChannel(ctx, planner.TelegramChannel{
		Name: "Demo", Token: "test", ChatID: "777", Enabled: true,
	}); err != nil {
		t.Fatalf("channel: %v", err)
	}

	var mu sync.Mutex
	sent := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sendMessage") {
			http.NotFound(w, r)
			return
		}
		var body struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		sent = append(sent, body.ChatID+":"+body.Text)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	bot := New(store, fakeAssistant{}, fakeApprover{}, nil)
	bot.SetBaseURL(srv.URL)

	bot.SetPresence(fakePresence{active: true})
	bot.AssistantReady(ctx, "respuesta")
	mu.Lock()
	if len(sent) != 0 {
		t.Fatalf("sent while web active: %v", sent)
	}
	mu.Unlock()

	bot.SetPresence(fakePresence{active: false})
	bot.AssistantReady(ctx, "respuesta")
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 || !strings.Contains(sent[0], "777:") || !strings.Contains(sent[0], "respuesta") {
		t.Fatalf("sent = %v", sent)
	}
}

func TestNotifyRunStepHonorsProgress(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	if _, err := store.CreateTelegramChannel(ctx, planner.TelegramChannel{
		Name: "Demo", Token: "test", ChatID: "777", Enabled: true,
	}); err != nil {
		t.Fatalf("channel: %v", err)
	}
	var mu sync.Mutex
	sent := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sendMessage") {
			http.NotFound(w, r)
			return
		}
		var body struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		sent = append(sent, body.ChatID+":"+body.Text)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	bot := New(store, fakeAssistant{}, fakeApprover{}, nil)
	bot.SetBaseURL(srv.URL)
	bot.NotifyRunStep(ctx, "project-1", "run-1", "Plan demo", "Paso uno", 1, 3, "running", "")
	mu.Lock()
	if len(sent) != 1 || !strings.Contains(sent[0], "Paso 1/3") || !strings.Contains(sent[0], "Paso uno") {
		t.Fatalf("sent = %v", sent)
	}
	mu.Unlock()
}

func TestNotifyPermissionSendsButtons(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	if _, err := store.CreateTelegramChannel(ctx, planner.TelegramChannel{
		Name: "Demo", Token: "test", ChatID: "777", Enabled: true,
	}); err != nil {
		t.Fatalf("channel: %v", err)
	}
	type sentMessage struct {
		ChatID   string `json:"chat_id"`
		Text     string `json:"text"`
		Keyboard struct {
			Rows [][]struct {
				Text string `json:"text"`
				Data string `json:"callback_data"`
			} `json:"inline_keyboard"`
		} `json:"reply_markup"`
	}
	var mu sync.Mutex
	sent := []sentMessage{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sendMessage") {
			http.NotFound(w, r)
			return
		}
		var body sentMessage
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		sent = append(sent, body)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	bot := New(store, fakeAssistant{}, fakeApprover{}, nil)
	bot.SetBaseURL(srv.URL)
	bot.NotifyPermission(ctx, "project-1", "run-1", "step-1", "Paso uno", opencode.PermissionRequest{
		ID: "req-1", Action: "shell", Resources: []string{"npm test"},
	})
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 || !strings.Contains(sent[0].Text, "Permiso pendiente") {
		t.Fatalf("sent = %+v", sent)
	}
	var labels []string
	for _, row := range sent[0].Keyboard.Rows {
		for _, button := range row {
			labels = append(labels, button.Text)
			if !strings.HasPrefix(button.Data, "nx:") {
				t.Fatalf("callback_data = %q", button.Data)
			}
		}
	}
	joined := strings.Join(labels, "|")
	for _, want := range []string{"Permitir una vez", "Permitir siempre", "Rechazar"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("buttons = %v", labels)
		}
	}
}

func TestNotifyApprovalSendsButtons(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	if _, err := store.CreateTelegramChannel(ctx, planner.TelegramChannel{
		Name: "Demo", Token: "test", ChatID: "777", Enabled: true,
	}); err != nil {
		t.Fatalf("channel: %v", err)
	}
	var mu sync.Mutex
	var keyboard string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sendMessage") {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Text        string `json:"text"`
			ReplyMarkup struct {
				Keyboard []any `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		keyboard = string(raw)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	bot := New(store, fakeAssistant{}, fakeApprover{}, nil)
	bot.SetBaseURL(srv.URL)
	bot.NotifyApproval(ctx, "project-1", "run-1", "step-1", "Gate de diseño")
	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{"Aprobar", "Rechazar", "nx:"} {
		if !strings.Contains(keyboard, want) {
			t.Fatalf("keyboard no contiene %q: %s", want, keyboard)
		}
	}
}

type recordingApprover struct {
	runID    string
	stepID   string
	approved bool
}

func (r *recordingApprover) Approve(runID, stepID string, approved bool) bool {
	r.runID, r.stepID, r.approved = runID, stepID, approved
	return true
}

func TestApprovalCallbackUsesToken(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	edited := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case strings.HasSuffix(r.URL.Path, "/editMessageText"):
			var body struct {
				Text string `json:"text"`
			}
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			edited = body.Text
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rec := &recordingApprover{}
	bot := New(store, fakeAssistant{}, rec, nil)
	bot.SetBaseURL(srv.URL)
	token := bot.registerCallback(callbackAction{
		Kind: "approval", RunID: "run-1", StepID: "step-1", Decision: "approve", ChatID: "777",
	})
	msg := message{MessageID: 10, Text: "Aprobación pendiente"}
	msg.Chat.ID = 777
	bot.handleCallback(ctx, planner.TelegramChannel{Token: "test"}, callbackQuery{
		ID: "cb-1", Data: "nx:" + token, Message: &msg,
	})
	if rec.runID != "run-1" || rec.stepID != "step-1" || !rec.approved {
		t.Fatalf("approver = %+v", rec)
	}
	if !strings.Contains(edited, "Aprobado") {
		t.Fatalf("edited = %q", edited)
	}
}

func TestResolveApprovalEditsPendingMessage(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	var edited string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/editMessageText") {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Text string `json:"text"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		edited = body.Text
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	bot := New(store, fakeAssistant{}, fakeApprover{}, nil)
	bot.SetBaseURL(srv.URL)
	bot.rememberPending(approvalKey("run-1", "step-1"), pendingMessage{
		Token: "test", ChatID: "777", MessageID: 10, Text: "Aprobación pendiente",
	})
	bot.ResolveApproval(ctx, "run-1", "step-1", true)
	if !strings.Contains(edited, "Aprobado desde la UI") {
		t.Fatalf("edited = %q", edited)
	}
}

func TestResolvePermissionEditsPendingMessage(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	var edited string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/editMessageText") {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Text string `json:"text"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		edited = body.Text
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	bot := New(store, fakeAssistant{}, fakeApprover{}, nil)
	bot.SetBaseURL(srv.URL)
	bot.rememberPending(permissionKey("run-1", "req-1"), pendingMessage{
		Token: "test", ChatID: "777", MessageID: 10, Text: "Permiso pendiente",
	})
	bot.ResolvePermission(ctx, "run-1", "req-1", "reject")
	if !strings.Contains(edited, "rechazado desde la UI") {
		t.Fatalf("edited = %q", edited)
	}
}
