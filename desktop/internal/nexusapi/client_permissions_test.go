package nexusapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Formas reales del daemon (internal/api/server.go + web/src/api.ts):
// tool-policies es un mapa plano, revocar es DELETE 204, los permisos de
// un run vienen en {"data":[...]} y responder es POST {"decision":...}.
func TestClientToolPoliciesAndRunPermissions(t *testing.T) {
	var replyBody map[string]string
	var revoked string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/projects/p1/tool-policies":
			// Mapa plano acción→efecto, sin envoltorio data.
			_, _ = w.Write([]byte(`{"shell":"allow","edit":"allow","webfetch":"allow"}`))
		case "DELETE /api/projects/p1/tool-policies/shell":
			revoked = "shell"
			w.WriteHeader(http.StatusNoContent)
		case "GET /api/projects/p2/tool-policies":
			_, _ = w.Write([]byte(`{}`))
		case "GET /api/runs/r1/permissions":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "req1", "sessionID": "ses1", "action": "shell",
					"resources": []string{"go test ./..."}, "message": "ejecutar tests"},
			}})
		case "POST /api/runs/r1/permissions/req1":
			_ = json.NewDecoder(r.Body).Decode(&replyBody)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case "GET /api/runs/r-sin-opencode/permissions":
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": "opencode no disponible", "detail": "opencode no está corriendo"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := New(server.URL, "nexus", "secreto")
	ctx := context.Background()

	policies, err := client.ToolPolicies(ctx, "p1")
	if err != nil {
		t.Fatalf("tool policies: %v", err)
	}
	if len(policies) != 3 || policies[0].Action != "edit" || policies[1].Action != "shell" ||
		policies[2].Action != "webfetch" || policies[1].Effect != "allow" {
		t.Fatalf("políticas ordenadas = %+v", policies)
	}
	if empty, err := client.ToolPolicies(ctx, "p2"); err != nil || len(empty) != 0 {
		t.Fatalf("sin políticas = %+v, %v", empty, err)
	}
	if err := client.RevokeToolPolicy(ctx, "p1", "shell"); err != nil || revoked != "shell" {
		t.Fatalf("revocar = %v, revocada %q", err, revoked)
	}

	perms, err := client.RunPermissions(ctx, "r1")
	if err != nil || len(perms) != 1 || perms[0].ID != "req1" || perms[0].Action != "shell" ||
		len(perms[0].Resources) != 1 || perms[0].SessionID != "ses1" {
		t.Fatalf("permisos del run = %+v, %v", perms, err)
	}
	if err := client.ReplyRunPermission(ctx, "r1", "req1", PermissionAlways); err != nil {
		t.Fatalf("responder permiso: %v", err)
	}
	if replyBody["decision"] != "always" {
		t.Fatalf("body de respuesta = %+v", replyBody)
	}
	if err := client.ReplyRunPermission(ctx, "r1", "req1", "quizás"); err == nil ||
		!strings.Contains(err.Error(), "inválida") {
		t.Fatalf("decisión inválida debe fallar sin llamar: %v", err)
	}
	if _, err := client.RunPermissions(ctx, "r-sin-opencode"); err == nil ||
		!strings.Contains(err.Error(), "opencode no disponible") {
		t.Fatalf("503 sin opencode debe decirlo: %v", err)
	}
}
