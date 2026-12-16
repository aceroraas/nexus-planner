package assistant

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

func TestAssistantClearLearningDuringReplyKeepsAudit(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: root, JevMode: planner.JevModeOn})
	var mu sync.Mutex
	replies := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/reply") {
			if err := store.ClearLearning(ctx); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			mu.Lock()
			replies++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	svc.SetJev(&fakeAssistantJev{configured: true, decision: assistantLowDecision(0.97)})
	item := opencode.PermissionRequest{ID: "req-clear-reply", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	if !svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeOn, item) {
		t.Fatal("debería auto-aprobar con reply exitoso")
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].RequestID != item.ID || !sec[0].AutoApproved {
		t.Fatalf("vaciado entre auditoría y reply dejó auto-aprobación sin rastro: %+v", sec)
	}
	records, _ := store.ListJevAuditRecords(ctx, project.ID)
	found := false
	for _, rec := range records {
		if rec.RequestID == item.ID && rec.AutoApproved {
			found = true
		}
	}
	if !found {
		t.Fatalf("auditoría legacy del asistente perdida: %+v", records)
	}
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	if sec, _ := store.SecurityPermissionAudits(ctx, project.ID); len(sec) != 0 {
		t.Fatalf("claim completado debía permitir borrar auditoría: %+v", sec)
	}
}
