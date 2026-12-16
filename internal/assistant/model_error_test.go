package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

// Regression: when the model fails (quota, provider), opencode records the
// failure in the assistant message with empty content. Nexus used to ignore
// message.error and answer "el analista no devolvió texto" or a fake
// "Listo.", hiding the real reason.
func TestAnalyzeRunShowsProviderError(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, planner.Plan{ProjectID: project.ID, Name: "Plan", Steps: []planner.Step{{Title: "Paso", Prompt: "hacer"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/session/ses_1/message"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
				"id": "msg_a", "type": "assistant", "content": []any{}, "finish": "error",
				"error": map[string]any{
					"type":    "provider.free-limit",
					"message": "Free usage limit reached. Connect a provider or subscribe to OpenCode Go to keep going.",
					"status":  429,
				},
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.AnalyzeRun(ctx, run.ID); err != nil {
		t.Fatalf("AnalyzeRun: %v", err)
	}
	msgs, err := store.ListRunMessages(ctx, run.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) == 0 {
		t.Fatal("no run messages")
	}
	content := msgs[len(msgs)-1].Content
	if !strings.Contains(content, "Free usage limit reached") {
		t.Fatalf("analysis message hides the provider error: %q", content)
	}
	if !strings.Contains(content, "provider.free-limit") {
		t.Fatalf("analysis message hides the error type: %q", content)
	}
	if strings.Contains(content, "no devolvió texto") {
		t.Fatalf("analysis message still uses the generic fallback: %q", content)
	}
}

// The same in the run chat: the answer bubble must show the failure instead
// of "Listo.".
func TestDiscussRunShowsProviderError(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, planner.Plan{ProjectID: project.ID, Name: "Plan", Steps: []planner.Step{{Title: "Paso", Prompt: "hacer"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/session/ses_1/message"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
				"id": "msg_a", "type": "assistant", "content": []any{}, "finish": "error",
				"error": map[string]any{
					"type":    "provider.free-limit",
					"message": "Free usage limit reached.",
					"status":  429,
				},
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	_, reply, err := svc.DiscussRun(ctx, run.ID, "¿qué pasó?")
	if err != nil {
		t.Fatalf("DiscussRun: %v", err)
	}
	if !strings.Contains(reply.Content, "Free usage limit reached") {
		t.Fatalf("reply hides the provider error: %q", reply.Content)
	}
	if reply.Content == "Listo." {
		t.Fatalf("reply is the generic fallback: %q", reply.Content)
	}
}

// A healthy answer keeps working: the text of the last assistant message is
// the reply.
func TestDiscussRunKeepsAssistantText(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, planner.Plan{ProjectID: project.ID, Name: "Plan", Steps: []planner.Step{{Title: "Paso", Prompt: "hacer"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses_1/wait":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/session/ses_1/message"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
				"id": "msg_a", "type": "assistant", "finish": "stop",
				"content": []map[string]any{{"type": "text", "text": "El modeloand answer"}},
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	_, reply, err := svc.DiscussRun(ctx, run.ID, "¿qué pasó?")
	if err != nil {
		t.Fatalf("DiscussRun: %v", err)
	}
	if !strings.Contains(reply.Content, "El modeloand answer") {
		t.Fatalf("reply = %q", reply.Content)
	}
}
