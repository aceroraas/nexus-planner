package nexusapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// telegramDaemon serves the exact shapes the Telegram/automations/triggers
// handlers return (internal/api/server.go) and records every request, so
// the tests pin method, path and body against the real API. Note what is
// absent: no token field anywhere, only token_set.
func telegramDaemon(t *testing.T, bodies *map[string]map[string]any, seen *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.Method+" "+r.URL.RequestURI())
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			var body map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("body inválido en %s %s: %v", r.Method, r.URL.Path, err)
			}
			(*bodies)[r.Method+" "+r.URL.Path] = body
		}
		encode := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.Method + " " + r.URL.Path {
		case "GET /api/telegram/channels":
			encode(map[string]any{"data": []map[string]any{
				{"id": "tg1", "name": "Asistente", "token_set": true, "chat_id": "12345",
					"enabled": true, "created_at": "2026-12-13T10:00:00Z"},
				{"id": "tg2", "name": "", "token_set": false, "chat_id": "",
					"enabled": false, "created_at": "2026-12-13T11:00:00Z"},
			}})
		case "POST /api/telegram/channels":
			w.WriteHeader(http.StatusCreated)
			encode(map[string]any{"id": "tg3", "name": "Nuevo", "token_set": true,
				"chat_id": "", "enabled": true, "created_at": "2026-12-14T10:00:00Z"})
		case "PATCH /api/telegram/channels/tg1":
			encode(map[string]any{"id": "tg1", "name": "Asistente", "token_set": true,
				"chat_id": "12345", "enabled": false, "created_at": "2026-12-13T10:00:00Z"})
		case "DELETE /api/telegram/channels/tg2", "DELETE /api/channels/legacy1",
			"DELETE /api/triggers/tr1":
			w.WriteHeader(http.StatusNoContent)
		case "GET /api/projects/p1/telegram":
			// Defaults del daemon cuando no hay fila guardada.
			encode(map[string]any{"project_id": "p1", "enabled": true, "chat_id": "",
				"use_global_chat": true, "notify_success": true, "notify_failure": true,
				"notify_approval": true, "notify_progress": true})
		case "PUT /api/projects/p1/telegram":
			encode(map[string]any{"project_id": "p1", "enabled": true, "chat_id": "-100999",
				"use_global_chat": false, "notify_success": false, "notify_failure": true,
				"notify_approval": true, "notify_progress": false})
		case "GET /api/projects/p1/channels":
			encode(map[string]any{"data": []map[string]any{
				{"id": "legacy1", "project_id": "p1", "kind": "telegram", "token_set": true,
					"chat_id": "777", "enabled": true, "created_at": "2026-11-01T10:00:00Z"},
			}})
		case "GET /api/projects/p1/automations":
			encode(map[string]any{"available": true, "data": []map[string]any{
				{"id": "auto1", "name": "Resumen diario", "directory": "/home/raas/nexus-planner",
					"status": "active", "nextDueAt": 1765700000000, "runCount": 12,
					"lastRunAt": 1765613600000, "lastOutcome": "ok", "lastOutput": "listo",
					"running": false,
					"trigger": map[string]any{"type": "interval", "every": "1d"},
					"action":  map[string]any{"type": "prompt", "prompt": "Resumí el día"}},
				{"id": "auto2", "name": "Rara", "status": "paused", "runCount": 0,
					"trigger": "cada tanto", "action": 42},
			}})
		case "GET /api/projects/pviejo/automations":
			encode(map[string]any{"data": []map[string]any{}, "available": false,
				"detail": "opencode 2.2.7 no expone automations; actualizá a 2.5+"})
		case "POST /api/automations/auto1/pause", "POST /api/automations/auto1/resume",
			"POST /api/automations/auto1/run":
			encode(map[string]any{"ok": true, "action": "pause"})
		case "GET /api/projects/p1/triggers":
			encode(map[string]any{"data": []map[string]any{
				{"id": "tr1", "project_id": "p1", "name": "Cada mañana", "kind": "interval",
					"plan_id": "pl1", "interval_seconds": 86400, "enabled": true,
					"next_run_at": "2026-12-15T09:00:00Z", "last_run_at": nil,
					"created_at": "2026-12-13T10:00:00Z", "updated_at": "2026-12-13T10:00:00Z"},
				{"id": "tr2", "project_id": "p1", "name": "Hook CI", "kind": "webhook",
					"task_id": "t9", "interval_seconds": 0, "enabled": false,
					"created_at": "2026-12-13T10:00:00Z", "updated_at": "2026-12-13T10:00:00Z",
					"webhook_url": "/api/hooks/token-secreto"},
			}})
		case "POST /api/projects/p1/triggers":
			w.WriteHeader(http.StatusCreated)
			encode(map[string]any{
				"trigger": map[string]any{"id": "tr3", "project_id": "p1", "name": "Hook nuevo",
					"kind": "webhook", "plan_id": "pl1", "interval_seconds": 0, "enabled": true,
					"created_at": "2026-12-14T10:00:00Z", "updated_at": "2026-12-14T10:00:00Z"},
				"webhook_url": "/api/hooks/otro-token",
			})
		case "PATCH /api/triggers/tr1":
			encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestTelegramChannelsUseRealShapes(t *testing.T) {
	bodies := map[string]map[string]any{}
	var seen []string
	server := telegramDaemon(t, &bodies, &seen)
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	channels, err := client.TelegramChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(channels) != 2 || !channels[0].TokenSet || channels[0].ChatID != "12345" ||
		!channels[0].Enabled || channels[1].TokenSet || channels[1].Enabled {
		t.Fatalf("canales = %+v", channels)
	}

	created, err := client.CreateTelegramChannel(ctx, " Nuevo ", " 123:abc ", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "tg3" || !created.TokenSet {
		t.Fatalf("creado = %+v", created)
	}
	if got := bodies["POST /api/telegram/channels"]; got["name"] != "Nuevo" ||
		got["token"] != "123:abc" || got["enabled"] != true {
		t.Fatalf("body POST canales = %v", got)
	}

	// PATCH parcial: solo enabled, sin tocar token/chat/nombre.
	enabled := false
	updated, err := client.UpdateTelegramChannel(ctx, "tg1", TelegramChannelPatch{Enabled: &enabled})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Enabled {
		t.Fatalf("actualizado = %+v", updated)
	}
	got := bodies["PATCH /api/telegram/channels/tg1"]
	if len(got) != 1 || got["enabled"] != false {
		t.Fatalf("body PATCH debe llevar solo enabled: %v", got)
	}

	if err := client.DeleteTelegramChannel(ctx, "tg2"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(seen, "\n")
	for _, want := range []string{
		"GET /api/telegram/channels", "POST /api/telegram/channels",
		"PATCH /api/telegram/channels/tg1", "DELETE /api/telegram/channels/tg2",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("no se pidió %q: %v", want, seen)
		}
	}
}

func TestProjectTelegramAndLegacyUseRealShapes(t *testing.T) {
	bodies := map[string]map[string]any{}
	var seen []string
	server := telegramDaemon(t, &bodies, &seen)
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	settings, err := client.ProjectTelegramSettings(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if !settings.Enabled || !settings.UseGlobalChat || !settings.NotifySuccess ||
		!settings.NotifyFailure || !settings.NotifyApproval || !settings.NotifyProgress {
		t.Fatalf("defaults del daemon = %+v", settings)
	}

	settings.ChatID = " -100999 "
	settings.UseGlobalChat = false
	settings.NotifySuccess = false
	settings.NotifyProgress = false
	saved, err := client.SetProjectTelegramSettings(ctx, "p1", settings)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ChatID != "-100999" || saved.UseGlobalChat || saved.NotifySuccess {
		t.Fatalf("guardado = %+v", saved)
	}
	got := bodies["PUT /api/projects/p1/telegram"]
	if got["chat_id"] != "-100999" || got["use_global_chat"] != false ||
		got["notify_failure"] != true || got["enabled"] != true {
		t.Fatalf("body PUT telegram proyecto = %v", got)
	}
	if _, ok := got["project_id"]; ok {
		t.Fatalf("el PUT no lleva project_id (va en la ruta): %v", got)
	}

	legacy, err := client.ProjectLegacyChannels(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if len(legacy) != 1 || legacy[0].Kind != "telegram" || !legacy[0].TokenSet {
		t.Fatalf("legacy = %+v", legacy)
	}
	if err := client.DeleteLegacyChannel(ctx, "legacy1"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(seen, "\n"), "DELETE /api/channels/legacy1") {
		t.Fatalf("no se pidió el DELETE legacy: %v", seen)
	}
}

func TestAutomationsUseRealShapes(t *testing.T) {
	bodies := map[string]map[string]any{}
	var seen []string
	server := telegramDaemon(t, &bodies, &seen)
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	result, err := client.ProjectAutomations(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Available || len(result.Data) != 2 {
		t.Fatalf("resultado = %+v", result)
	}
	first := result.Data[0]
	if first.Status != "active" || first.RunCount != 12 || first.NextDueAt != 1765700000000 ||
		first.Trigger == nil || first.Trigger.Every != "1d" ||
		first.Action == nil || first.Action.Prompt != "Resumí el día" {
		t.Fatalf("automatización = %+v trigger=%+v action=%+v", first, first.Trigger, first.Action)
	}
	// Formas inesperadas de trigger/action no rompen la lista entera.
	second := result.Data[1]
	if second.Trigger == nil || second.Trigger.Every != "" || second.Action == nil {
		t.Fatalf("automatización rara = %+v", second)
	}

	// opencode viejo: available:false con detalle, sin error.
	old, err := client.ProjectAutomations(ctx, "pviejo")
	if err != nil {
		t.Fatal(err)
	}
	if old.Available || len(old.Data) != 0 || !strings.Contains(old.Detail, "2.5+") {
		t.Fatalf("opencode viejo = %+v", old)
	}

	for _, action := range []string{"pause", "resume", "run"} {
		if err := client.AutomationControl(ctx, "auto1", action); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.AutomationControl(ctx, "auto1", "delete"); err == nil {
		t.Fatal("una acción inválida debe fallar antes de llamar a la API")
	}
	joined := strings.Join(seen, "\n")
	for _, want := range []string{
		"POST /api/automations/auto1/pause", "POST /api/automations/auto1/resume",
		"POST /api/automations/auto1/run",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("no se pidió %q: %v", want, seen)
		}
	}
	if strings.Contains(joined, "delete") {
		t.Fatalf("la acción inválida no debe llegar a la API: %v", seen)
	}
}

func TestTriggersUseRealShapes(t *testing.T) {
	bodies := map[string]map[string]any{}
	var seen []string
	server := telegramDaemon(t, &bodies, &seen)
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	triggers, err := client.ProjectTriggers(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if len(triggers) != 2 {
		t.Fatalf("triggers = %+v", triggers)
	}
	if triggers[0].PlanID == nil || *triggers[0].PlanID != "pl1" ||
		triggers[0].IntervalSeconds != 86400 || triggers[0].NextRunAt == nil {
		t.Fatalf("trigger intervalo = %+v", triggers[0])
	}
	if triggers[1].TaskID == nil || *triggers[1].TaskID != "t9" ||
		triggers[1].WebhookURL != "/api/hooks/token-secreto" || triggers[1].Enabled {
		t.Fatalf("trigger webhook = %+v", triggers[1])
	}

	// Crear webhook: webhook_url viene al lado del trigger y se fusiona;
	// sin interval_seconds en el body.
	created, err := client.CreateTrigger(ctx, "p1", "Hook nuevo", "webhook", "pl1", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "tr3" || created.WebhookURL != "/api/hooks/otro-token" {
		t.Fatalf("creado = %+v", created)
	}
	got := bodies["POST /api/projects/p1/triggers"]
	if got["kind"] != "webhook" || got["plan_id"] != "pl1" {
		t.Fatalf("body POST trigger = %v", got)
	}
	if _, ok := got["interval_seconds"]; ok {
		t.Fatalf("un webhook no lleva interval_seconds: %v", got)
	}
	if _, ok := got["task_id"]; ok {
		t.Fatalf("con plan no va task_id: %v", got)
	}

	if err := client.SetTriggerEnabled(ctx, "tr1", false); err != nil {
		t.Fatal(err)
	}
	if got := bodies["PATCH /api/triggers/tr1"]; len(got) != 1 || got["enabled"] != false {
		t.Fatalf("body PATCH trigger = %v", got)
	}
	if err := client.DeleteTrigger(ctx, "tr1"); err != nil {
		t.Fatal(err)
	}
}
