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
	"sync/atomic"
	"testing"
	"time"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

func serveAssistantMessageTime(created time.Time) struct {
	Created float64 `json:"created"`
} {
	return struct {
		Created float64 `json:"created"`
	}{Created: float64(created.Unix())}
}

func TestLocalOnlyReconcileFailsClosedWithoutTimestamps(t *testing.T) {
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
	var mu sync.Mutex
	prompts, stages, commits := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveIdleRewindEndpoints(w, r, map[string]any{}) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			// Matching prompt but missing timestamp: cannot prove it is the
			// local attempt, so neither link nor duplicate nor delete.
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_applied", Type: "user", Text: "prompt\nMensaje de la persona:\nhola"},
			}})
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

	if _, _, err := svc.ResendGlobalMessage(ctx, user.ID, nil); !errors.Is(err, ErrRewindBoundary) {
		t.Fatalf("resend sin timestamp = %v, quiero ErrRewindBoundary", err)
	}
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) {
		t.Fatalf("undo sin timestamp = %v, quiero ErrRewindBoundary", err)
	}
	mu.Lock()
	gotPrompts, gotStages, gotCommits := prompts, stages, commits
	mu.Unlock()
	if gotPrompts != 0 || gotStages != 0 || gotCommits != 0 {
		t.Fatalf("sin timestamp duplicó/revirtió: prompts=%d stages=%d commits=%d", gotPrompts, gotStages, gotCommits)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[0].ID != user.ID || msgs[0].OpencodeMessageID != "" {
		t.Fatalf("historial local alterado sin timestamp: %+v", msgs)
	}
}

func TestPendingRewindUsesOpencodeListOrderForNewestTurn(t *testing.T) {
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
	var mu sync.Mutex
	stages, commits := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveIdleRewindEndpoints(w, r, map[string]any{}) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_u1":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_u1","type":"user","text":"prompt"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			// External turn is first in opencode's list (newest) even though it
			// has a zero clock; the boundary has a future timestamp.
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_external", Type: "user", Text: "turno externo"},
				{ID: "msg_u1", Type: "user", Text: "prompt", Time: serveAssistantMessageTime(user.CreatedAt.Add(time.Hour))},
			}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/stage"):
			mu.Lock()
			stages++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_u1","files":[]}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/commit"):
			mu.Lock()
			commits++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/revert"):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), "último turno") {
		t.Fatalf("undo con externo primero = %v", err)
	}
	mu.Lock()
	gotStages, gotCommits := stages, commits
	mu.Unlock()
	if gotStages != 0 || gotCommits != 0 {
		t.Fatalf("revirtió ocultando turno externo: stages=%d commits=%d", gotStages, gotCommits)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[0].ID != user.ID {
		t.Fatalf("historial alterado: %+v", msgs)
	}
}

func TestPostCommitExternalTurnBlocksLocalFinalize(t *testing.T) {
	for _, action := range []string{"undo", "resend"} {
		t.Run(action, func(t *testing.T) {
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
			committed := false
			stages, commits, prompts := 0, 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if serveIdleRewindEndpoints(w, r, map[string]any{}) {
					return
				}
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_u1":
					_, _ = w.Write([]byte(`{"data":{"id":"msg_u1","type":"user","text":"prompt"}}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
					mu.Lock()
					done := committed
					mu.Unlock()
					if done {
						_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
							{ID: "msg_external", Type: "user", Text: "externo después del commit", Time: serveAssistantMessageTime(user.CreatedAt.Add(30 * time.Second))},
						}})
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
						{ID: "msg_u1", Type: "user", Text: "prompt", Time: serveAssistantMessageTime(user.CreatedAt)},
					}})
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/stage"):
					mu.Lock()
					stages++
					mu.Unlock()
					_, _ = w.Write([]byte(`{"data":{"messageID":"msg_u1","files":[]}}`))
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/commit"):
					mu.Lock()
					commits++
					committed = true
					mu.Unlock()
					w.WriteHeader(http.StatusNoContent)
				case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/revert"):
					w.WriteHeader(http.StatusNoContent)
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/prompt"):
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
			if action == "undo" {
				err = svc.UndoGlobalMessagesFrom(ctx, user.ID)
			} else {
				_, _, err = svc.ResendGlobalMessage(ctx, user.ID, nil)
			}
			if !errors.Is(err, ErrRewindBoundary) {
				t.Fatalf("%s con externo post-commit = %v, quiero ErrRewindBoundary", action, err)
			}
			mu.Lock()
			gotStages, gotCommits, gotPrompts := stages, commits, prompts
			mu.Unlock()
			if gotStages != 1 || gotCommits != 1 || gotPrompts != 0 {
				t.Fatalf("llamadas stages=%d commits=%d prompts=%d", gotStages, gotCommits, gotPrompts)
			}
			msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
			if len(msgs) != 2 || msgs[0].ID != user.ID || msgs[1].Content != "respuesta" {
				t.Fatalf("finalizó local con turno externo post-commit: %+v", msgs)
			}
			if svc.GlobalJobRunning() {
				t.Fatal("quedó turno ocupado")
			}
		})
	}
}

func TestCorruptPendingRewindIntentValidatedAgainstSessionTargetAndBoundary(t *testing.T) {
	ctx := context.Background()
	baseFixture := func(t *testing.T) (*planner.Store, planner.AssistantMessage) {
		t.Helper()
		store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
		if err != nil {
			t.Fatal(err)
		}
		_ = store.SetGlobalAssistantSession(ctx, "ses_1")
		user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
		_ = store.SetGlobalAssistantOpencodeMessageID(ctx, user.ID, "msg_u1")
		_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta"})
		return store, user
	}
	checkLocalIntact := func(t *testing.T, store *planner.Store, userID string) {
		t.Helper()
		msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
		if len(msgs) != 2 || msgs[0].ID != userID {
			t.Fatalf("historial alterado: %+v", msgs)
		}
		if _, ok, _ := store.GetGlobalAssistantRewind(ctx, userID); ok {
			t.Fatal("intento corrupto debía borrarse")
		}
	}

	t.Run("sesión extranjera", func(t *testing.T) {
		store, user := baseFixture(t)
		defer store.Close()
		if err := store.SaveGlobalAssistantRewind(ctx, planner.GlobalAssistantRewind{
			TargetID: user.ID, Action: "undo", SessionID: "ses_foreign", BoundaryID: "msg_u1",
		}); err != nil {
			t.Fatal(err)
		}
		var requests int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&requests, 1)
			http.NotFound(w, r)
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), "corrupto") {
			t.Fatalf("intento con sesión extranjera = %v", err)
		}
		if got := atomic.LoadInt32(&requests); got != 0 {
			t.Fatalf("intento corrupto tocó opencode: %d requests", got)
		}
		checkLocalIntact(t, store, user.ID)
	})

	t.Run("boundary ajeno", func(t *testing.T) {
		store, user := baseFixture(t)
		defer store.Close()
		if err := store.SaveGlobalAssistantRewind(ctx, planner.GlobalAssistantRewind{
			TargetID: user.ID, Action: "undo", SessionID: "ses_1", BoundaryID: "msg_foreign",
		}); err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		stages, commits := 0, 0
		seenForeignBoundary := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "msg_foreign") {
				mu.Lock()
				seenForeignBoundary = true
				mu.Unlock()
			}
			switch {
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/stage"):
				mu.Lock()
				stages++
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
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
		if err := svc.UndoGlobalMessagesFrom(ctx, user.ID); !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), "corrupto") {
			t.Fatalf("intento con boundary ajeno = %v", err)
		}
		mu.Lock()
		gotStages, gotCommits, sawForeign := stages, commits, seenForeignBoundary
		mu.Unlock()
		if gotStages != 0 || gotCommits != 0 || sawForeign {
			t.Fatalf("commit/uso de boundary ajeno: stages=%d commits=%d foreign=%v", gotStages, gotCommits, sawForeign)
		}
		checkLocalIntact(t, store, user.ID)
	})

	t.Run("reemplazo corrupto", func(t *testing.T) {
		store, user := baseFixture(t)
		defer store.Close()
		if err := store.SaveGlobalAssistantRewind(ctx, planner.GlobalAssistantRewind{
			TargetID: user.ID, Action: "resend", SessionID: "ses_1", BoundaryID: "msg_u1",
			ReplacementID: "repl_x", ReplacementText: "otro texto",
		}); err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		stages, commits, prompts := 0, 0, 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/stage"):
				mu.Lock()
				stages++
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/commit"):
				mu.Lock()
				commits++
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
			case strings.HasSuffix(r.URL.Path, "/prompt"):
				mu.Lock()
				prompts++
				mu.Unlock()
				_, _ = w.Write([]byte(`{"data":{"id":"msg_new"}}`))
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer server.Close()
		svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
		if _, _, err := svc.ResendGlobalMessage(ctx, user.ID, nil); !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), "corrupto") {
			t.Fatalf("intento con reemplazo corrupto = %v", err)
		}
		mu.Lock()
		gotStages, gotCommits, gotPrompts := stages, commits, prompts
		mu.Unlock()
		if gotStages != 0 || gotCommits != 0 || gotPrompts != 0 {
			t.Fatalf("intento corrupto actuó: stages=%d commits=%d prompts=%d", gotStages, gotCommits, gotPrompts)
		}
		checkLocalIntact(t, store, user.ID)
	})
}

func TestRecoveredReplyRevalidatesAfterMessageSnapshot(t *testing.T) {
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
	actionText := `Respuesta <nexus-action>{"action":"create_project","name":"Fantasma","path":"/tmp/fantasma"}</nexus-action>`
	var mu sync.Mutex
	userListCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveIdleRewindEndpoints(w, r, map[string]any{}) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			if r.URL.Query().Get("type") == "user" {
				mu.Lock()
				userListCalls++
				call := userListCalls
				mu.Unlock()
				if call == 1 {
					_, _ = w.Write([]byte(`{"data":[{"id":"msg_new","type":"user","text":"prompt"}]}`))
					return
				}
				// External turn appeared after the full message snapshot.
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
					{ID: "msg_external", Type: "user", Text: "otro", Time: serveAssistantMessageTime(user.CreatedAt.Add(time.Minute))},
				}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
				{ID: "msg_new", Type: "user", Text: "prompt"},
				{ID: "msg_new_a", Type: "assistant", Finish: "stop", Content: []opencode.Part{{Type: "text", Text: actionText}}},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if _, err := svc.finishRecoveredLinkedTurn(ctx, user, nil); !errors.Is(err, ErrRewindBoundary) || !strings.Contains(err.Error(), "último turno") {
		t.Fatalf("respuesta recuperada tras snapshot externo = %v", err)
	}
	mu.Lock()
	calls := userListCalls
	mu.Unlock()
	if calls < 2 {
		t.Fatalf("no re-verificó tras el snapshot: calls=%d", calls)
	}
	projects, _ := store.ListProjects(ctx)
	if len(projects) != 0 {
		t.Fatalf("ejecutó acción de respuesta recuperada tras snapshot externo: %+v", projects)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 1 {
		t.Fatalf("guardó respuesta recuperada tras snapshot externo: %+v", msgs)
	}
}

func TestResendReceiptRecoversAfterTransientFailure(t *testing.T) {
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
	if _, _, err := store.ReplaceGlobalAssistantFrom(ctx, oldUser.ID, &planner.AssistantMessage{ID: "repl_crash", Role: "user", Content: "hola"}, nil); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	failUserList := true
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
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			if r.URL.Query().Get("type") == "user" {
				mu.Lock()
				fail := failUserList
				if fail {
					failUserList = false
				}
				msgs := append([]opencode.Message{}, messages...)
				mu.Unlock()
				if fail {
					http.Error(w, "temporal", http.StatusInternalServerError)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": msgs})
				return
			}
			mu.Lock()
			msgs := append([]opencode.Message{}, messages...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": msgs})
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			mu.Lock()
			prompts++
			messages = []opencode.Message{
				{ID: "msg_new", Type: "user", Text: "prompt"},
				{ID: "msg_new_a", Type: "assistant", Content: []opencode.Part{{Type: "text", Text: "respuesta tras reintento"}}},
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
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if _, _, err := svc.ResendGlobalMessage(ctx, oldUser.ID, nil); !errors.Is(err, ErrRewindBoundary) {
		t.Fatalf("primer reintento con fallo transitorio = %v", err)
	}
	if svc.GlobalJobRunning() {
		t.Fatal("quedó turno ocupado tras fallo transitorio")
	}
	if _, ok, err := store.GlobalAssistantReceipt(ctx, oldUser.ID, "resend"); err != nil || !ok {
		t.Fatalf("el receipt debía sobrevivir al fallo transitorio: ok=%v err=%v", ok, err)
	}
	mu.Lock()
	gotPrompts := prompts
	mu.Unlock()
	if gotPrompts != 0 {
		t.Fatalf("reposteó con fallo transitorio: %d", gotPrompts)
	}
	user, job, err := svc.ResendGlobalMessage(ctx, oldUser.ID, nil)
	if err != nil {
		t.Fatalf("segundo reintento del receipt: %v", err)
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
	gotPrompts = prompts
	mu.Unlock()
	if gotPrompts != 1 {
		t.Fatalf("prompts=%d", gotPrompts)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 2 || msgs[0].ID != "repl_crash" || msgs[1].Content != "respuesta tras reintento" {
		t.Fatalf("historial recuperado = %+v", msgs)
	}
}

func TestServiceRejectsNonDataAttachmentURIs(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	svc := New(store, opencode.NewClient("http://127.0.0.1:1", ""), nil, nil)
	for _, uri := range []string{"file:///etc/passwd", "http://example.test/x.png", "data:image/png;base64,@@@"} {
		if _, _, err := svc.StartGlobalReply(ctx, "hola", []opencode.PromptFile{{URI: uri, Name: "x.png"}}, nil); err == nil {
			t.Fatalf("URI no válida %q debía rechazarse", uri)
		}
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 0 {
		t.Fatalf("quedaron mensajes con URI inválida: %+v", msgs)
	}
}

func TestLegacyRewindFailsClosedWithoutTimestamp(t *testing.T) {
	for _, action := range []string{"undo", "resend"} {
		t.Run(action, func(t *testing.T) {
			ctx := context.Background()
			store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			_ = store.SetGlobalAssistantSession(ctx, "ses_1")
			user, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
			_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta"})
			var mu sync.Mutex
			stages, commits, prompts := 0, 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if serveIdleRewindEndpoints(w, r, map[string]any{}) {
					return
				}
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
					_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.Message{
						{ID: "msg_old", Type: "user", Text: "prompt\nMensaje de la persona:\nhola"},
					}})
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/stage"):
					mu.Lock()
					stages++
					mu.Unlock()
					_, _ = w.Write([]byte(`{"data":{"messageID":"msg_old","files":[]}}`))
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/revert/commit"):
					mu.Lock()
					commits++
					mu.Unlock()
					w.WriteHeader(http.StatusNoContent)
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/prompt"):
					mu.Lock()
					prompts++
					mu.Unlock()
					_, _ = w.Write([]byte(`{"data":{"id":"msg_new"}}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
			if action == "undo" {
				err = svc.UndoGlobalMessagesFrom(ctx, user.ID)
			} else {
				_, _, err = svc.ResendGlobalMessage(ctx, user.ID, nil)
			}
			if !errors.Is(err, ErrRewindBoundary) {
				t.Fatalf("%s legacy sin timestamp = %v, quiero ErrRewindBoundary", action, err)
			}
			mu.Lock()
			gotStages, gotCommits, gotPrompts := stages, commits, prompts
			mu.Unlock()
			if gotStages != 0 || gotCommits != 0 || gotPrompts != 0 {
				t.Fatalf("legacy sin timestamp revirtió/duplicó: stages=%d commits=%d prompts=%d", gotStages, gotCommits, gotPrompts)
			}
			msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
			if len(msgs) != 2 || msgs[0].ID != user.ID || msgs[0].Content != "hola" {
				t.Fatalf("historial alterado sin timestamp: %+v", msgs)
			}
		})
	}
}
