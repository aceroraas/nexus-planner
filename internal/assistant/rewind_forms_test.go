package assistant

import (
	"context"
	"encoding/base64"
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

func serveIdleRewindEndpoints(w http.ResponseWriter, r *http.Request, active interface{}) bool {
	if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": active})
		return true
	}
	if serveIdleProbe(w, r) {
		return true
	}
	return false
}

func TestLocalOnlyReconcileFailsClosedWithLaterExternalTurn(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.MarkGlobalAssistantLocalOnly(ctx, user.ID)
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "vieja"})
	created := user.CreatedAt
	var mu sync.Mutex
	prompts, stages, commits := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveIdleRewindEndpoints(w, r, map[string]any{}) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_external", Type: "user", Text: "otro turno", Time: struct {
					Created float64 `json:"created"`
				}{Created: float64(created.Add(30 * time.Second).Unix())}},
				{ID: "msg_applied", Type: "user", Text: "prompt\nMensaje de la persona:\nhola", Time: struct {
					Created float64 `json:"created"`
				}{Created: float64(created.Add(time.Second).Unix())}},
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_applied":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_applied","type":"user","text":"prompt\nMensaje de la persona:\nhola"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_external":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_external","type":"user","text":"otro turno"}}`))
		case strings.HasSuffix(r.URL.Path, "/revert/stage"):
			mu.Lock()
			stages++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_applied","files":[]}}`))
		case strings.HasSuffix(r.URL.Path, "/revert/commit"):
			mu.Lock()
			commits++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/revert") && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/prompt"):
			mu.Lock()
			prompts++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"id":"msg_dup"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	_, _, err = svc.ResendGlobalMessage(ctx, user.ID, nil)
	if !errors.Is(err, ErrRewindBoundary) {
		t.Fatalf("resend local-only con turno externo posterior = %v, quiero ErrRewindBoundary", err)
	}
	mu.Lock()
	gotPrompts, gotStages, gotCommits := prompts, stages, commits
	mu.Unlock()
	if gotPrompts != 0 || gotStages != 0 || gotCommits != 0 {
		t.Fatalf("duplicó o revirtió pese al turno externo: prompts=%d stages=%d commits=%d", gotPrompts, gotStages, gotCommits)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[0].ID != user.ID || msgs[1].Content != "vieja" {
		t.Fatalf("historial local alterado: %+v", msgs)
	}
	if svc.GlobalJobRunning() {
		t.Fatal("quedó turno ocupado")
	}
}

func TestLocalOnlyReconcileRequiresUniqueBoundedAttachmentMatch(t *testing.T) {
	ctx := context.Background()
	makeStore := func(t *testing.T, withAttachment bool) (*planner.Store, planner.AssistantMessage, []byte) {
		t.Helper()
		store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
		if err != nil {
			t.Fatal(err)
		}
		_ = store.SetGlobalAssistantSession(ctx, "ses_1")
		user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
		_ = store.MarkGlobalAssistantLocalOnly(ctx, user.ID)
		var data []byte
		if withAttachment {
			data = []byte("\x89PNG\r\n\x1a\nfoto")
			att, err := store.SaveAttachment(ctx, "foto.png", "image/png", data)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.LinkMessageAttachments(ctx, user.ID, []planner.Attachment{att}); err != nil {
				t.Fatal(err)
			}
			user, _ = store.GetGlobalAssistantMessage(ctx, user.ID)
		}
		return store, user, data
	}
	targetCreated := func(user planner.AssistantMessage) time.Time { return user.CreatedAt }
	t.Run("una hora despues", func(t *testing.T) {
		store, user, _ := makeStore(t, false)
		defer store.Close()
		created := targetCreated(user)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if serveIdleRewindEndpoints(w, r, map[string]any{}) {
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_late", Type: "user", Text: "prompt\nMensaje de la persona:\nhola", Time: struct {
					Created float64 `json:"created"`
				}{Created: float64(created.Add(time.Hour).Unix())}},
			}})
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if _, err := svc.reconcileLocalOnlyExternal(ctx, user); !errors.Is(err, ErrRewindBoundary) {
			t.Fatalf("coincidencia una hora después = %v, quiero fail-closed", err)
		}
		got, _ := store.GetGlobalAssistantMessage(ctx, user.ID)
		if got.OpencodeMessageID != "" {
			t.Fatalf("enlazó turno fuera de ventana: %+v", got)
		}
	})
	t.Run("cinco segundos antes", func(t *testing.T) {
		store, user, _ := makeStore(t, false)
		defer store.Close()
		created := targetCreated(user)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if serveIdleRewindEndpoints(w, r, map[string]any{}) {
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_early", Type: "user", Text: "prompt\nMensaje de la persona:\nhola", Time: struct {
					Created float64 `json:"created"`
				}{Created: float64(created.Add(-5 * time.Second).Unix())}},
			}})
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if _, err := svc.reconcileLocalOnlyExternal(ctx, user); !errors.Is(err, ErrRewindBoundary) {
			t.Fatalf("coincidencia 5s antes = %v, quiero fail-closed", err)
		}
		got, _ := store.GetGlobalAssistantMessage(ctx, user.ID)
		if got.OpencodeMessageID != "" {
			t.Fatalf("enlazó turno previo: %+v", got)
		}
	})
	t.Run("dos coincidencias", func(t *testing.T) {
		store, user, _ := makeStore(t, false)
		defer store.Close()
		created := targetCreated(user)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if serveIdleRewindEndpoints(w, r, map[string]any{}) {
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_one", Type: "user", Text: "prompt\nMensaje de la persona:\nhola", Time: struct {
					Created float64 `json:"created"`
				}{Created: float64(created.Add(time.Second).Unix())}},
				{ID: "msg_two", Type: "user", Text: "prompt\nMensaje de la persona:\nhola", Time: struct {
					Created float64 `json:"created"`
				}{Created: float64(created.Add(2 * time.Second).Unix())}},
			}})
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if _, err := svc.reconcileLocalOnlyExternal(ctx, user); !errors.Is(err, ErrRewindBoundary) {
			t.Fatalf("dos coincidencias = %v, quiero fail-closed", err)
		}
		got, _ := store.GetGlobalAssistantMessage(ctx, user.ID)
		if got.OpencodeMessageID != "" {
			t.Fatalf("enlazó coincidencia ambigua: %+v", got)
		}
	})
	t.Run("adjunto distinto", func(t *testing.T) {
		store, user, _ := makeStore(t, true)
		defer store.Close()
		created := targetCreated(user)
		wrong := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\notra"))
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if serveIdleRewindEndpoints(w, r, map[string]any{}) {
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_wrong_att", Type: "user", Text: "prompt\nMensaje de la persona:\nhola",
					Time: struct {
						Created float64 `json:"created"`
					}{Created: float64(created.Add(time.Second).Unix())},
					Files: []opencode.MessageFile{{Data: wrong, MIME: "image/png", Name: "otra.png"}}},
			}})
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if _, err := svc.reconcileLocalOnlyExternal(ctx, user); !errors.Is(err, ErrRewindBoundary) {
			t.Fatalf("adjunto distinto = %v, quiero fail-closed", err)
		}
		got, _ := store.GetGlobalAssistantMessage(ctx, user.ID)
		if got.OpencodeMessageID != "" {
			t.Fatalf("enlazó turno con otro adjunto: %+v", got)
		}
	})
	t.Run("adjunto coincide", func(t *testing.T) {
		store, user, data := makeStore(t, true)
		defer store.Close()
		created := targetCreated(user)
		encoded := base64.StdEncoding.EncodeToString(data)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if serveIdleRewindEndpoints(w, r, map[string]any{}) {
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_good_att", Type: "user", Text: "prompt\nMensaje de la persona:\nhola",
					Time: struct {
						Created float64 `json:"created"`
					}{Created: float64(created.Add(time.Second).Unix())},
					Files: []opencode.MessageFile{{Data: encoded, MIME: "image/png", Name: "foto.png"}}},
			}})
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		got, err := svc.reconcileLocalOnlyExternal(ctx, user)
		if err != nil || got.OpencodeMessageID != "msg_good_att" {
			t.Fatalf("reconcile válido = %+v, %v", got, err)
		}
	})
}

func TestRewindRevalidatesBeforeCommitWhenExternalTurnAppears(t *testing.T) {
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
	var mu sync.Mutex
	external := false
	stages, commits, clears := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveIdleRewindEndpoints(w, r, map[string]any{}) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			mu.Lock()
			ext := external
			mu.Unlock()
			if ext {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
					{ID: "msg_external", Type: "user", Text: "turno externo"},
					{ID: "msg_u1", Type: "user", Text: "prompt"},
				}})
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"msg_u1","type":"user","text":"prompt"}]}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/stage"):
			mu.Lock()
			stages++
			external = true // external turn appears while staged, before commit
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_u1","files":[]}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/commit"):
			mu.Lock()
			commits++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1","revert":{"messageID":"msg_u1"}}}`))
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/revert"):
			mu.Lock()
			clears++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) {
		t.Fatalf("undo con turno externo antes de commit = %v", err)
	}
	mu.Lock()
	gotStages, gotCommits, gotClears := stages, commits, clears
	mu.Unlock()
	if gotStages != 1 || gotCommits != 0 || gotClears == 0 {
		t.Fatalf("debía stagear y abortar antes de commit: stages=%d commits=%d clears=%d", gotStages, gotCommits, gotClears)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 {
		t.Fatalf("historial alterado tras TOCTOU: %+v", msgs)
	}
	if _, ok, _ := store.GetGlobalAssistantRewind(ctx, user.ID); ok {
		t.Fatal("intento inválido debía limpiarse")
	}
}

func TestRecoveredLinkedResponseRequiresIdleLatestAndFinished(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, user.ID, "msg_new")
	user, _ = store.GetGlobalAssistantMessage(ctx, user.ID)
	actionText := "Respuesta parcial <nexus-action>{\"action\":\"create_project\",\"name\":\"Fantasma\",\"path\":\"/tmp/fantasma\"}</nexus-action>"
	cases := []struct {
		name     string
		active   map[string]any
		messages []opencode.Message
		users    []opencode.Message
		wantErr  string
	}{
		{
			name:   "parcial sin finish",
			active: map[string]any{},
			messages: []opencode.Message{
				{ID: "msg_new", Type: "user", Text: "prompt"},
				{ID: "msg_new_a", Type: "assistant", Content: []opencode.Part{{Type: "text", Text: actionText}}},
			},
			users:   []opencode.Message{{ID: "msg_new", Type: "user", Text: "prompt"}},
			wantErr: "incompleta",
		},
		{
			name:   "turno externo posterior",
			active: map[string]any{},
			messages: []opencode.Message{
				{ID: "msg_external", Type: "user", Text: "otro"},
				{ID: "msg_new", Type: "user", Text: "prompt"},
			},
			users: []opencode.Message{
				{ID: "msg_external", Type: "user", Text: "otro"},
				{ID: "msg_new", Type: "user", Text: "prompt"},
			},
			wantErr: "último turno",
		},
		{
			name:   "ocupada sigue activa",
			active: map[string]any{"ses_1": map[string]string{"type": "running"}},
			messages: []opencode.Message{
				{ID: "msg_new", Type: "user", Text: "prompt"},
				{ID: "msg_new_a", Type: "assistant", Content: []opencode.Part{{Type: "text", Text: actionText}}},
			},
			users:   []opencode.Message{{ID: "msg_new", Type: "user", Text: "prompt"}},
			wantErr: "ocupada",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if serveIdleRewindEndpoints(w, r, tc.active) {
					return
				}
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
					_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
					msgs := tc.messages
					if r.URL.Query().Get("type") == "user" {
						msgs = tc.users
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"data": msgs})
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/wait"):
					w.WriteHeader(http.StatusNoContent)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
			if _, err := svc.finishRecoveredLinkedTurn(ctx, user, nil); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
			projects, _ := store.ListProjects(ctx)
			if len(projects) != 0 {
				t.Fatalf("ejecutó acciones de una respuesta no válida: %+v", projects)
			}
			msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
			if len(msgs) != 1 {
				t.Fatalf("guardó respuesta recuperada inválida: %+v", msgs)
			}
		})
	}
}

func TestRewindBusyFailClosedOn404UnknownActiveAnd500NotFound(t *testing.T) {
	newFixture := func(t *testing.T) (*planner.Store, planner.AssistantMessage) {
		t.Helper()
		store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
		if err != nil {
			t.Fatal(err)
		}
		_ = store.SetGlobalAssistantSession(context.Background(), "ses_1")
		user, _ := store.AddGlobalAssistantMessage(context.Background(), planner.AssistantMessage{Role: "user", Content: "hola"})
		_ = store.SetGlobalAssistantOpencodeMessageID(context.Background(), user.ID, "msg_u1")
		_, _ = store.AddGlobalAssistantMessage(context.Background(), planner.AssistantMessage{Role: "assistant", Content: "resp"})
		return store, user
	}
	t.Run("permissions 404", func(t *testing.T) {
		ctx := context.Background()
		store, user := newFixture(t)
		defer store.Close()
		stages := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/session/active" {
				_, _ = w.Write([]byte(`{"data":{}}`))
				return
			}
			if r.URL.Path == "/api/permission/request" {
				http.NotFound(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/revert/stage") {
				stages++
				w.WriteHeader(http.StatusOK)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/form") {
				_, _ = w.Write([]byte(`{"data":[]}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), "permisos") {
			t.Fatalf("permissions 404 = %v", err)
		}
		if stages != 0 {
			t.Fatal("stageó con permissions 404")
		}
		if msgs, _ := store.ListGlobalAssistantMessages(ctx, 10); len(msgs) != 2 {
			t.Fatalf("historial alterado: %+v", msgs)
		}
	})
	t.Run("forms 404", func(t *testing.T) {
		ctx := context.Background()
		store, user := newFixture(t)
		defer store.Close()
		stages := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/session/active" {
				_, _ = w.Write([]byte(`{"data":{}}`))
				return
			}
			if r.URL.Path == "/api/permission/request" {
				_, _ = w.Write([]byte(`{"data":[]}`))
				return
			}
			if strings.HasSuffix(r.URL.Path, "/form") {
				http.NotFound(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/revert/stage") {
				stages++
				w.WriteHeader(http.StatusOK)
				return
			}
			http.NotFound(w, r)
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), "formularios") {
			t.Fatalf("forms 404 = %v", err)
		}
		if stages != 0 {
			t.Fatal("stageó con forms 404")
		}
		if msgs, _ := store.ListGlobalAssistantMessages(ctx, 10); len(msgs) != 2 {
			t.Fatalf("historial alterado: %+v", msgs)
		}
	})
	t.Run("active type desconocido bloquea", func(t *testing.T) {
		ctx := context.Background()
		store, user := newFixture(t)
		defer store.Close()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/session/active" {
				_, _ = w.Write([]byte(`{"data":{"ses_1":{"type":"waiting"}}}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), "ocupada") {
			t.Fatalf("active desconocido = %v", err)
		}
	})
	t.Run("500 con texto not found no se asume aplicado", func(t *testing.T) {
		ctx := context.Background()
		store, user := newFixture(t)
		defer store.Close()
		var mu sync.Mutex
		committed := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if serveIdleRewindEndpoints(w, r, map[string]any{}) {
				return
			}
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
				_, _ = w.Write([]byte(`{"data":[{"id":"msg_u1","type":"user","text":"prompt"}]}`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_u1":
				mu.Lock()
				done := committed
				mu.Unlock()
				if done {
					http.Error(w, "not found", http.StatusInternalServerError)
					return
				}
				_, _ = w.Write([]byte(`{"data":{"id":"msg_u1","type":"user","text":"prompt"}}`))
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/stage"):
				_, _ = w.Write([]byte(`{"data":{"messageID":"msg_u1","files":[]}}`))
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/commit"):
				mu.Lock()
				committed = true
				mu.Unlock()
				http.Error(w, "commit failed", http.StatusInternalServerError)
			case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
				_, _ = w.Write([]byte(`{"data":{"id":"ses_1","revert":{"messageID":"msg_u1"}}}`))
			case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/revert"):
				w.WriteHeader(http.StatusNoContent)
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); err == nil {
			t.Fatal("commit fallido con 500 not found debía fallar")
		}
		msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
		if len(msgs) != 2 || msgs[0].ID != user.ID {
			t.Fatalf("500 not found borró historial local: %+v", msgs)
		}
		if _, ok, _ := store.GetGlobalAssistantRewind(ctx, user.ID); !ok {
			t.Fatal("estado incierto debía conservar el intento para reintento")
		}
	})
}

func TestPendingRewindBoundaryAbsentAndCorruptIntentFailClosed(t *testing.T) {
	ctx := context.Background()
	t.Run("boundary ausente con turno externo posterior", func(t *testing.T) {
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
		commits := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if serveIdleRewindEndpoints(w, r, map[string]any{}) {
				return
			}
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_old":
				http.NotFound(w, r)
			case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
					{ID: "msg_external", Type: "user", Text: "turno externo", Time: struct {
						Created float64 `json:"created"`
					}{Created: float64(user.CreatedAt.Add(time.Minute).Unix())}},
				}})
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/commit"):
				mu.Lock()
				commits++
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), "más nuevo") {
			t.Fatalf("boundary ausente con turno externo = %v", err)
		}
		mu.Lock()
		gotCommits := commits
		mu.Unlock()
		if gotCommits != 0 {
			t.Fatal("commit con boundary ausente y turno externo")
		}
		if msgs, _ := store.ListGlobalAssistantMessages(ctx, 10); len(msgs) != 2 {
			t.Fatalf("historial alterado: %+v", msgs)
		}
	})
	t.Run("intent corrupto", func(t *testing.T) {
		store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		_ = store.SetGlobalAssistantSession(ctx, "ses_1")
		user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
		_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta"})
		if err := store.SaveGlobalAssistantRewind(ctx, planner.GlobalAssistantRewind{
			TargetID: user.ID, Action: "undo", SessionID: "", BoundaryID: "msg_old",
		}); err != nil {
			t.Fatal(err)
		}
		prompts := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/prompt") {
				prompts++
			}
			http.NotFound(w, r)
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), "corrupto") {
			t.Fatalf("intent corrupto = %v", err)
		}
		if prompts != 0 {
			t.Fatal("intent corrupto finalizó/reposteó")
		}
		if msgs, _ := store.ListGlobalAssistantMessages(ctx, 10); len(msgs) != 2 {
			t.Fatalf("intent corrupto finalizó y borró historial: %+v", msgs)
		}
	})
}

func TestFormQuestionsSurviveMessagesFailureAfterWait(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, planner.Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []planner.Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	_ = store.SetAssistantSession(ctx, project.ID, "ses_proj")
	_ = store.SetRunSession(ctx, run.ID, "ses_run")
	_ = store.SetGlobalAssistantSession(ctx, "ses_global")
	question := "¿Sobrescribo el archivo?"
	var mu sync.Mutex
	prompted := map[string]bool{}
	canceled := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/session/") && strings.HasSuffix(r.URL.Path, "/form") {
			sid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/session/"), "/form")
			mu.Lock()
			show := prompted[sid] && canceled[sid] == 0
			mu.Unlock()
			if show {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
					"id": "frm_" + sid, "sessionID": sid, "title": "Questions",
					"fields": []map[string]any{{"key": "q0", "description": question}},
				}}})
				return
			}
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		if r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/form/") {
			parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
			if len(parts) >= 3 {
				sid := parts[2]
				mu.Lock()
				canceled[sid]++
				mu.Unlock()
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/session/") {
			parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
			if len(parts) == 3 {
				_, _ = w.Write([]byte(`{"data":{"id":"` + parts[2] + `"}}`))
				return
			}
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/prompt") {
			parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
			if len(parts) >= 3 {
				sid := parts[2]
				mu.Lock()
				prompted[sid] = true
				canceled[sid] = 0
				mu.Unlock()
			}
			_, _ = w.Write([]byte(`{"data":{"id":"msg_user"}}`))
			return
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/wait") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/message") {
			http.Error(w, "messages down", http.StatusInternalServerError)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)

	if _, _, err := svc.ReplyWithFiles(ctx, project.ID, "hola", nil); err == nil || !strings.Contains(err.Error(), question) {
		t.Fatalf("ReplyWithFiles perdió pregunta en error de Messages: %v", err)
	}
	if msgs, _ := store.ListAssistantMessages(ctx, project.ID, 10); len(msgs) < 2 || !strings.Contains(msgs[len(msgs)-1].Content, question) {
		t.Fatalf("ReplyWithFiles no guardó pregunta: %+v", msgs)
	}
	if _, _, err := svc.DiscussRunWithFiles(ctx, run.ID, "hola", nil); err == nil || !strings.Contains(err.Error(), question) {
		t.Fatalf("DiscussRunWithFiles perdió pregunta en error de Messages: %v", err)
	}
	if msgs, _ := store.ListRunMessages(ctx, run.ID, 10); len(msgs) < 2 || !strings.Contains(msgs[len(msgs)-1].Content, question) {
		t.Fatalf("DiscussRunWithFiles no guardó pregunta: %+v", msgs)
	}
	if err := svc.AnalyzeRun(ctx, run.ID); err == nil || !strings.Contains(err.Error(), question) {
		t.Fatalf("AnalyzeRun perdió pregunta en error de Messages: %v", err)
	}
	if msgs, _ := store.ListRunMessages(ctx, run.ID, 10); len(msgs) == 0 || !strings.Contains(msgs[len(msgs)-1].Content, question) {
		t.Fatalf("AnalyzeRun no guardó pregunta: %+v", msgs)
	}
	if _, _, err := svc.GlobalReplyWithFiles(ctx, "hola", nil); err == nil || !strings.Contains(err.Error(), question) {
		t.Fatalf("GlobalReplyWithFiles perdió pregunta en error de Messages: %v", err)
	}
	if msgs, _ := store.ListGlobalAssistantMessages(ctx, 10); len(msgs) == 0 || !strings.Contains(msgs[len(msgs)-1].Content, question) {
		t.Fatalf("GlobalReplyWithFiles no guardó pregunta: %+v", msgs)
	}
}

func TestRecoveredTurnMessagesFailurePreservesCapturedFormQuestion(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, user.ID, "msg_new")
	user, _ = store.GetGlobalAssistantMessage(ctx, user.ID)
	question := "¿Confirmás el deploy?"
	canceled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/active":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/permission/request":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			if canceled {
				_, _ = w.Write([]byte(`{"data":[]}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
				"id": "frm_rec", "sessionID": "ses_1", "title": "Questions",
				"fields": []map[string]any{{"key": "q0", "description": question}},
			}}})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/session/ses_1/form/"):
			canceled = true
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			if r.URL.Query().Get("type") == "user" {
				_, _ = w.Write([]byte(`{"data":[{"id":"msg_new","type":"user","text":"prompt"}]}`))
				return
			}
			http.Error(w, "messages down", http.StatusInternalServerError)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/wait"):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if _, err := svc.finishRecoveredLinkedTurn(ctx, user, nil); err == nil || !strings.Contains(err.Error(), question) || !strings.Contains(err.Error(), "messages down") {
		t.Fatalf("finishRecoveredLinkedTurn perdió pregunta: %v", err)
	}
}

func TestFinalPollCapturesFormAfterWaitCompletes(t *testing.T) {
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
	canceled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			mu.Lock()
			formCalls++
			call := formCalls
			show := call >= 2 && !canceled
			mu.Unlock()
			if show {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
					"id": "frm_final", "sessionID": "ses_1", "title": "Questions",
					"fields": []map[string]any{{"key": "q0", "description": "¿Pregunta tardía?"}},
				}}})
				return
			}
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/session/ses_1/form/"):
			mu.Lock()
			canceled = true
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_user"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_user", Type: "user", Text: "prompt"},
				{ID: "msg_a", Type: "assistant", Finish: "stop", Content: []opencode.Part{{Type: "text", Text: "Listo."}}},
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
	if !strings.Contains(reply.Content, "¿Pregunta tardía?") {
		t.Fatalf("poll final perdió la pregunta: %q", reply.Content)
	}
	mu.Lock()
	defer mu.Unlock()
	if !canceled {
		t.Fatal("formulario tardío no cancelado")
	}
}

func TestFinalPollReWaitsAndCapturesSecondForm(t *testing.T) {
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
	firstCanceled, secondCanceled := false, false
	waits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			mu.Lock()
			formCalls++
			showFirst := formCalls >= 2 && !firstCanceled
			showSecond := firstCanceled && !secondCanceled
			mu.Unlock()
			switch {
			case showSecond:
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
					"id": "frm_second", "sessionID": "ses_1", "title": "Questions",
					"fields": []map[string]any{{"key": "q0", "description": "¿Segunda pregunta?"}},
				}}})
			case showFirst:
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
					"id": "frm_first", "sessionID": "ses_1", "title": "Questions",
					"fields": []map[string]any{{"key": "q0", "description": "¿Pregunta tardía?"}},
				}}})
			default:
				_, _ = w.Write([]byte(`{"data":[]}`))
			}
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/session/ses_1/form/"):
			mu.Lock()
			if strings.HasSuffix(r.URL.Path, "frm_first") {
				firstCanceled = true
			}
			if strings.HasSuffix(r.URL.Path, "frm_second") {
				secondCanceled = true
			}
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_user"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			mu.Lock()
			waits++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_user", Type: "user", Text: "prompt"},
				{ID: "msg_a", Type: "assistant", Finish: "stop", Content: []opencode.Part{{Type: "text", Text: "Listo."}}},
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
	for _, question := range []string{"¿Pregunta tardía?", "¿Segunda pregunta?"} {
		if !strings.Contains(reply.Content, question) {
			t.Fatalf("poll final perdió %q: %q", question, reply.Content)
		}
	}
	mu.Lock()
	gotWaits, gotFirst, gotSecond := waits, firstCanceled, secondCanceled
	mu.Unlock()
	if gotWaits < 2 {
		t.Fatalf("tras cancelar el primer formulario no se volvió a esperar el turno: waits=%d", gotWaits)
	}
	if !gotFirst || !gotSecond {
		t.Fatalf("formularios cancelados first=%v second=%v", gotFirst, gotSecond)
	}
}

func TestPromptErrorInterruptsAssistantSession(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	_ = store.SetAssistantSession(ctx, project.ID, "ses_1")
	var mu sync.Mutex
	interrupts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			http.Error(w, "response lost", http.StatusBadGateway)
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
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if _, _, err := svc.ReplyWithFiles(ctx, project.ID, "hola", nil); err == nil {
		t.Fatal("prompt caído debía fallar")
	}
	mu.Lock()
	got := interrupts
	mu.Unlock()
	if got != 1 {
		t.Fatalf("prompt con respuesta perdida no interrumpió la sesión: %d", got)
	}
}

func TestProjectSessionLockSerializesConcurrentTurns(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	_ = store.SetAssistantSession(ctx, project.ID, "ses_1")
	releaseFirst := make(chan struct{})
	var mu sync.Mutex
	prompts := 0
	waits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			mu.Lock()
			prompts++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"id":"msg_user"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			mu.Lock()
			n := waits + 1
			waits = n
			mu.Unlock()
			if n == 1 {
				<-releaseFirst
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_a", Type: "assistant", Finish: "stop", Content: []opencode.Part{{Type: "text", Text: "listo"}}},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	done := make(chan error, 2)
	go func() {
		_, _, err := svc.ReplyWithFiles(ctx, project.ID, "uno", nil)
		done <- err
	}()
	deadline := time.Now().Add(time.Second)
	for {
		mu.Lock()
		n := prompts
		mu.Unlock()
		if n >= 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	go func() {
		_, _, err := svc.ReplyWithFiles(ctx, project.ID, "dos", nil)
		done <- err
	}()
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	gotPrompts := prompts
	mu.Unlock()
	if gotPrompts != 1 {
		t.Fatalf("segundo turno posteó mientras el primero usaba la sesión: %d", gotPrompts)
	}
	close(releaseFirst)
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("turno concurrente falló: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("turnos no terminaron")
		}
	}
}
