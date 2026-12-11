package telegram

import (
	"context"
	"encoding/json"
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

func TestNotifyPermissionIncludesCommand(t *testing.T) {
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
	bot.NotifyPermission(ctx, "project-1", "run-1", "step-1", "Paso uno", opencode.PermissionRequest{
		ID: "req-1", Action: "shell", Resources: []string{"npm test"},
	})
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 || !strings.Contains(sent[0], "/permitir run-1 req-1 once") {
		t.Fatalf("sent = %v", sent)
	}
}
