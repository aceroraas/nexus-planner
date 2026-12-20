package nexusapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Formas JSON reales de los handlers del asistente global y presencia
// (internal/api/server.go + tipos planner/assistant/opencode).
func TestClientGlobalAssistant(t *testing.T) {
	var sentBody map[string]any
	var resendBody map[string]any
	var replyDecision string
	var presenceBody map[string]any
	clearExpected := ""
	undoCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.EscapedPath() {
		case "GET /api/assistant/global/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "m1", "project_id": "", "role": "user", "content": "hola", "actions": "[]", "created_at": "2026-12-13T10:00:00Z"},
				{"id": "m2", "project_id": "", "role": "assistant", "content": "listo", "actions": `[{"type":"create_plan","ok":true,"detail":"plan creado","plan_id":"pl1"}]`, "created_at": "2026-12-13T10:00:05Z"},
			}})
		case "POST /api/assistant/global/messages":
			_ = json.NewDecoder(r.Body).Decode(&sentBody)
			if sentBody["text"] == "ocupado" {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "asistente ocupado", "detail": "el asistente ya está respondiendo otra consulta"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user": map[string]any{"id": "m3", "role": "user", "content": sentBody["text"], "actions": "[]", "created_at": "2026-12-13T10:01:00Z"},
				"job":  map[string]any{"id": "j1", "status": "running", "started_at": "2026-12-13T10:01:00Z"},
			})
		case "DELETE /api/assistant/global/messages":
			clearExpected = r.URL.Query().Get("expected_last_id")
			w.WriteHeader(http.StatusNoContent)
		case "POST /api/assistant/global/messages/m1/resend":
			_ = json.NewDecoder(r.Body).Decode(&resendBody)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user": map[string]any{"id": "m5", "role": "user", "content": "hola", "actions": "[]", "created_at": "2026-12-13T10:02:00Z"},
				"job":  map[string]any{"id": "j2", "status": "running", "started_at": "2026-12-13T10:02:00Z"},
			})
		case "POST /api/assistant/global/messages/m1/undo":
			undoCalled = true
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case "GET /api/assistant/global/job":
			_ = json.NewEncoder(w).Encode(map[string]any{"job": map[string]any{
				"id": "j1", "status": "completed", "started_at": "2026-12-13T10:01:00Z", "finished_at": "2026-12-13T10:01:20Z",
			}})
		case "GET /api/assistant/global/permissions":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "perm/1", "sessionID": "ses1", "action": "bash", "resources": []string{"go test ./..."}, "message": "correr tests"},
			}})
		case "POST /api/assistant/global/permissions/perm%2F1":
			var in struct {
				Decision string `json:"decision"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			replyDecision = in.Decision
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case "POST /api/presence":
			_ = json.NewDecoder(r.Body).Decode(&presenceBody)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	messages, err := client.GlobalAssistantMessages(ctx)
	if err != nil || len(messages) != 2 || messages[1].Role != "assistant" {
		t.Fatalf("messages = %+v err=%v", messages, err)
	}
	actions := messages[1].DecodedActions()
	if len(actions) != 1 || !actions[0].OK || actions[0].Detail != "plan creado" || actions[0].PlanID != "pl1" {
		t.Fatalf("actions = %+v", actions)
	}

	user, job, err := client.SendGlobalAssistant(ctx, "armá un plan")
	if err != nil || user.ID != "m3" || !job.Running() || job.ID != "j1" {
		t.Fatalf("send user=%+v job=%+v err=%v", user, job, err)
	}
	if sentBody["text"] != "armá un plan" {
		t.Fatalf("body enviado = %+v", sentBody)
	}
	if _, ok := sentBody["files"]; !ok {
		t.Fatalf("el envío debe mandar files (aunque vacío): %+v", sentBody)
	}
	chatCtx, _ := sentBody["context"].(map[string]any)
	if chatCtx["route"] != "/assistant" {
		t.Fatalf("context = %+v", sentBody["context"])
	}

	if _, _, err := client.SendGlobalAssistant(ctx, "ocupado"); err == nil ||
		!strings.Contains(err.Error(), "asistente ocupado") {
		t.Fatalf("409 debe llegar en español con detalle, err=%v", err)
	}

	job, err = client.GlobalAssistantJob(ctx)
	if err != nil || job.Status != "completed" || job.FinishedAt == nil {
		t.Fatalf("job = %+v err=%v", job, err)
	}

	perms, err := client.GlobalAssistantPermissions(ctx)
	if err != nil || len(perms) != 1 || perms[0].Action != "bash" || perms[0].SessionID != "ses1" {
		t.Fatalf("perms = %+v err=%v", perms, err)
	}
	if err := client.ReplyGlobalAssistantPermission(ctx, "perm/1", PermissionAlways); err != nil {
		t.Fatalf("reply: %v", err)
	}
	if replyDecision != "always" {
		t.Fatalf("decision = %q", replyDecision)
	}

	resendUser, resendJob, err := client.ResendGlobalAssistant(ctx, "m1")
	if err != nil || resendUser.ID != "m5" || !resendJob.Running() {
		t.Fatalf("resend user=%+v job=%+v err=%v", resendUser, resendJob, err)
	}
	if ctxBody, _ := resendBody["context"].(map[string]any); ctxBody["route"] != "/assistant" {
		t.Fatalf("resend context = %+v", resendBody["context"])
	}
	if err := client.UndoGlobalAssistant(ctx, "m1"); err != nil || !undoCalled {
		t.Fatalf("undo called=%v err=%v", undoCalled, err)
	}
	if err := client.ClearGlobalAssistant(ctx, "m2"); err != nil {
		t.Fatalf("clear (204): %v", err)
	}
	if clearExpected != "m2" {
		t.Fatalf("expected_last_id enviado = %q, quiero m2", clearExpected)
	}
	if err := client.Presence(ctx, true, "nexus-desktop-test"); err != nil {
		t.Fatalf("presence (204): %v", err)
	}
	if presenceBody["visible"] != true || presenceBody["client_id"] != "nexus-desktop-test" {
		t.Fatalf("presence body = %+v", presenceBody)
	}
}

func TestAssistantMessageDecodedActionsMalformed(t *testing.T) {
	if got := (AssistantMessage{Actions: "no-json"}).DecodedActions(); got != nil {
		t.Fatalf("actions rotas deben dar nil, no %v", got)
	}
	if got := (AssistantMessage{}).DecodedActions(); got != nil {
		t.Fatalf("actions vacías deben dar nil, no %v", got)
	}
}
