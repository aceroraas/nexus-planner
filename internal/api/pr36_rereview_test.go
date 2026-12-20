package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"nexus/internal/assistant"
	"nexus/internal/opencode"
	"nexus/internal/planner"
)

// (j) DELETE is conditional on expected_last_id: missing -> 400, changed
// history -> 409 deleting nothing, exact baseline -> 204.
func TestClearGlobalAssistantConditional(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	first, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	second, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "ok"})
	_ = store.SetGlobalAssistantSession(ctx, "ses_1")
	svc := assistant.New(store, opencode.NewClient("http://127.0.0.1:1", ""), nil, nil)
	srv := &Server{store: store, oc: opencode.NewManager(opencode.Config{}), assistant: svc}

	clear := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.clearGlobalAssistant(rec, httptest.NewRequest(http.MethodDelete, target, nil))
		return rec
	}

	if rec := clear("/api/assistant/global/messages"); rec.Code != http.StatusBadRequest {
		t.Fatalf("sin expected_last_id = %d, quiero 400: %s", rec.Code, rec.Body.String())
	}
	// External turn arrived after the baseline was captured.
	if rec := clear("/api/assistant/global/messages?expected_last_id=" + first.ID); rec.Code != http.StatusConflict {
		t.Fatalf("baseline viejo = %d, quiero 409: %s", rec.Code, rec.Body.String())
	} else if !strings.Contains(rec.Body.String(), "no borré nada") {
		t.Fatalf("conflicto sin detalle visible: %s", rec.Body.String())
	}
	items, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(items) != 2 {
		t.Fatalf("el conflicto borró historial: %+v", items)
	}
	if id, _ := store.GlobalAssistantSession(ctx); id != "ses_1" {
		t.Fatalf("el conflicto reseteó la sesión: %q", id)
	}
	// While a turn holds the global slot, clear conflicts and deletes
	// nothing; the claim also blocks a concurrent send slipping in.
	if !svc.ClaimGlobalIdle() {
		t.Fatal("no pude tomar el slot global para la prueba")
	}
	if rec := clear("/api/assistant/global/messages?expected_last_id=" + second.ID); rec.Code != http.StatusConflict {
		t.Fatalf("clear con turno en curso = %d, quiero 409: %s", rec.Code, rec.Body.String())
	}
	svc.ReleaseGlobalClaim()
	items, _ = store.ListGlobalAssistantMessages(ctx, 10)
	if len(items) != 2 {
		t.Fatalf("clear con turno en curso borró historial: %+v", items)
	}
	if rec := clear("/api/assistant/global/messages?expected_last_id=" + second.ID); rec.Code != http.StatusNoContent {
		t.Fatalf("baseline exacto = %d, quiero 204: %s", rec.Code, rec.Body.String())
	}
	items, _ = store.ListGlobalAssistantMessages(ctx, 10)
	if len(items) != 0 {
		t.Fatalf("historial no limpio: %+v", items)
	}
	if id, _ := store.GlobalAssistantSession(ctx); id != "" {
		t.Fatalf("sesión no reseteada: %q", id)
	}
}
