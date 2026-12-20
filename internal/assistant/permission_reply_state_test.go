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

func claimsFixAssistantService(t *testing.T, replyStatus int) (context.Context, *planner.Store, planner.Project, *Service, string) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/permission/request" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.PermissionRequest{
				{ID: "req-human-claims", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}},
			}})
		case strings.HasSuffix(r.URL.Path, "/reply") && r.Method == http.MethodPost:
			if replyStatus == http.StatusNoContent {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			http.Error(w, "reply failed", replyStatus)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := store.SetGlobalAssistantSession(ctx, "ses-global"); err != nil {
		t.Fatal(err)
	}
	project, err := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: root, JevMode: planner.JevModeOn})
	if err != nil {
		t.Fatal(err)
	}
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	svc.SetJev(&fakeAssistantJev{configured: true, decision: assistantLowDecision(0.97)})
	return ctx, store, project, svc, root
}

func TestAssistantDefinitiveReplyClearsLearningAutoApproved(t *testing.T) {
	ctx, store, project, svc, root := claimsFixAssistantService(t, http.StatusBadRequest)
	item := opencode.PermissionRequest{ID: "req-400", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	if svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeOn, item) {
		t.Fatal("reply 400 no debe auto-aprobar")
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].AutoApproved || sec[0].ReplyState != planner.PermissionReplyStateNotApplied {
		t.Fatalf("security tras 400 = %+v", sec)
	}
	assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, item.ID)
	if !ok || assist.AutoApproved || assist.ReplyState != planner.PermissionReplyStateNotApplied {
		t.Fatalf("asistente tras 400 = %+v ok=%v", assist, ok)
	}
	rows, _ := store.ListLearningDecisions(ctx, project.ID)
	if len(rows) != 1 || rows[0].AutoApproved || rows[0].Applied {
		t.Fatalf("learning tras 400 sigue aplicado: %+v", rows)
	}
	if ok, err := store.ClaimPermissionReply(ctx, item.SessionID, item.ID, planner.NewPermissionClaimOwner("human")); err != nil || !ok {
		t.Fatalf("claim no liberado tras 400: %v %v", ok, err)
	}
}

func TestAssistantAmbiguousReplyMarksUncertainAndSurvivesClearLearning(t *testing.T) {
	ctx, store, project, svc, root := claimsFixAssistantService(t, http.StatusServiceUnavailable)
	item := opencode.PermissionRequest{ID: "req-503", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	if svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeOn, item) {
		t.Fatal("reply ambiguo no debe reportar auto-aprobado")
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || !sec[0].AutoApproved || sec[0].ReplyState != planner.PermissionReplyStateUncertain {
		t.Fatalf("security ambigua = %+v", sec)
	}
	assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, item.ID)
	if !ok || !assist.AutoApproved || assist.ReplyState != planner.PermissionReplyStateUncertain {
		t.Fatalf("asistente ambiguo = %+v ok=%v", assist, ok)
	}
	rows, _ := store.ListLearningDecisions(ctx, project.ID)
	if len(rows) != 1 || !rows[0].AutoApproved || !rows[0].Applied {
		t.Fatalf("learning ambiguo perdió aplicado: %+v", rows)
	}
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	sec, _ = store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || !sec[0].AutoApproved || sec[0].ReplyState != planner.PermissionReplyStateUncertain {
		t.Fatalf("vaciado borró traza incierta asistente: %+v", sec)
	}
	if _, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, item.ID); !ok {
		t.Fatal("vaciado borró auditoría incierta del asistente")
	}
}

func TestAssistantHumanRejectReflectsInAssistantRecordTelemetryOff(t *testing.T) {
	ctx, store, project, svc, root := claimsFixAssistantService(t, http.StatusNoContent)
	if _, err := store.SetTelemetryPreference(ctx, false); err != nil {
		t.Fatal(err)
	}
	// Auto-approve first (telemetry off still audits security + assistant),
	// then simulate the human taking over the same request id is not
	// possible (claim completed), so use a shadow-style record instead:
	// handle in shadow with telemetry off leaves a minimal record, and the
	// human reject must be reflected on it.
	item := opencode.PermissionRequest{ID: "req-human-claims", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	if svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeShadow, item) {
		t.Fatal("shadow no debe auto-aprobar")
	}
	if err := svc.ReplyGlobalPermission(ctx, item.ID, "reject", ""); err != nil {
		t.Fatal(err)
	}
	assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, item.ID)
	if !ok || assist.HumanDecision != "reject" || assist.ResolvedAt == nil {
		t.Fatalf("asistente no refleja rechazo humano (telemetry off): %+v ok=%v", assist, ok)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].HumanDecision != "reject" || sec[0].ResolvedAt == nil {
		t.Fatalf("security no refleja rechazo: %+v", sec)
	}
}
