package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/nexusapi"
)

// telegramDaemon is a stateful fake nexusd for the P1 entrega 2 screens:
// global Telegram bots, project alerts, legacy channels, opencode
// automations and Nexus triggers, with the real JSON shapes. Tokens are
// never served back (only token_set), exactly like the daemon.
type telegramDaemon struct {
	mu            sync.Mutex
	channels      []map[string]any
	settings      map[string]any
	legacy        []map[string]any
	automations   []map[string]any
	autoAvailable bool
	autoDown      bool // automations answer 503, like opencode caído
	triggers      []map[string]any
	requests      []string
	bodies        map[string]map[string]any
	nextID        int
}

func newTelegramDaemon(t *testing.T) (*httptest.Server, *telegramDaemon) {
	t.Helper()
	d := &telegramDaemon{
		channels: []map[string]any{
			{"id": "tg1", "name": "Asistente", "token_set": true, "chat_id": "12345",
				"enabled": true, "created_at": "2026-12-13T10:00:00Z"},
			{"id": "tg2", "name": "Viejo", "token_set": false, "chat_id": "",
				"enabled": false, "created_at": "2026-12-13T11:00:00Z"},
		},
		settings: map[string]any{
			"project_id": "p1", "enabled": true, "chat_id": "", "use_global_chat": true,
			"notify_success": true, "notify_failure": true,
			"notify_approval": true, "notify_progress": true,
		},
		legacy: []map[string]any{
			{"id": "legacy1", "project_id": "p1", "kind": "telegram", "token_set": true,
				"chat_id": "777", "enabled": true, "created_at": "2026-11-01T10:00:00Z"},
		},
		automations: []map[string]any{
			{"id": "auto1", "name": "Resumen diario", "directory": "/home/raas/nexus-planner",
				"status": "active", "nextDueAt": 1765700000000, "runCount": 12,
				"lastOutcome": "ok", "running": false,
				"trigger": map[string]any{"type": "interval", "every": "1d"},
				"action":  map[string]any{"type": "prompt", "prompt": "Resumí el día"}},
		},
		autoAvailable: true,
		triggers: []map[string]any{
			{"id": "tr1", "project_id": "p1", "name": "Cada mañana", "kind": "interval",
				"plan_id": "pl1", "interval_seconds": 86400, "enabled": true,
				"next_run_at": "2026-12-15T09:00:00Z",
				"created_at":  "2026-12-13T10:00:00Z", "updated_at": "2026-12-13T10:00:00Z"},
			{"id": "tr2", "project_id": "p1", "name": "Hook CI", "kind": "webhook",
				"task_id": "t9", "interval_seconds": 0, "enabled": false,
				"created_at": "2026-12-13T10:00:00Z", "updated_at": "2026-12-13T10:00:00Z",
				"webhook_url": "/api/hooks/token-secreto"},
		},
		bodies: map[string]map[string]any{},
		nextID: 100,
	}
	server := httptest.NewServer(http.HandlerFunc(d.handle))
	t.Cleanup(server.Close)
	return server, d
}

func (d *telegramDaemon) handle(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requests = append(d.requests, r.Method+" "+r.URL.RequestURI())
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	if body != nil {
		d.bodies[r.Method+" "+r.URL.Path] = body
	}
	encode := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	find := func(items []map[string]any, id string) map[string]any {
		for _, item := range items {
			if item["id"] == id {
				return item
			}
		}
		return nil
	}
	remove := func(items []map[string]any, id string) []map[string]any {
		kept := items[:0]
		for _, item := range items {
			if item["id"] != id {
				kept = append(kept, item)
			}
		}
		return kept
	}

	switch {
	case r.Method+" "+r.URL.Path == "GET /api/health":
		encode(map[string]any{"status": "ok", "service": "nexusd"})
	case r.Method+" "+r.URL.Path == "GET /api/opencode/status":
		encode(map[string]any{"running": true, "version": "2.5.1"})
	case r.Method+" "+r.URL.Path == "GET /api/projects":
		encode(map[string]any{"data": []map[string]any{
			{"id": "p1", "name": "Nexus Planner", "path": "/home/raas/nexus-planner"},
		}})
	case r.Method+" "+r.URL.Path == "GET /api/projects/p1":
		encode(map[string]any{
			"project": map[string]any{"id": "p1", "name": "Nexus Planner", "path": "/home/raas/nexus-planner"},
			"tasks": []map[string]any{
				{"id": "t1", "project_id": "p1", "title": "Desktop P0", "status": "doing", "plan_id": "pl1", "mode": "plan"},
				{"id": "t9", "project_id": "p1", "title": "Revisar correo", "status": "todo", "mode": "direct"},
			},
			"plans": []map[string]any{
				{"id": "pl1", "project_id": "p1", "name": "Carril desktop", "steps": []map[string]any{}},
			},
		})
	case r.Method+" "+r.URL.Path == "GET /api/projects/p1/runs":
		encode(map[string]any{"data": []map[string]any{}})
	case r.Method+" "+r.URL.Path == "GET /api/telegram/channels":
		encode(map[string]any{"data": d.channels})
	case r.Method+" "+r.URL.Path == "POST /api/telegram/channels":
		d.nextID++
		ch := map[string]any{
			"id": "tg" + itoaTest(d.nextID), "name": body["name"], "token_set": true,
			"chat_id": body["chat_id"], "enabled": true, "created_at": "2026-12-14T10:00:00Z",
		}
		d.channels = append(d.channels, ch)
		w.WriteHeader(http.StatusCreated)
		encode(ch)
	case strings.HasPrefix(r.URL.Path, "/api/telegram/channels/") && r.Method == http.MethodPatch:
		ch := find(d.channels, strings.TrimPrefix(r.URL.Path, "/api/telegram/channels/"))
		if ch == nil {
			http.NotFound(w, r)
			return
		}
		for _, key := range []string{"name", "chat_id", "enabled"} {
			if value, ok := body[key]; ok {
				ch[key] = value
			}
		}
		if token, ok := body["token"].(string); ok && token != "" {
			ch["token_set"] = true
		}
		encode(ch)
	case strings.HasPrefix(r.URL.Path, "/api/telegram/channels/") && r.Method == http.MethodDelete:
		d.channels = remove(d.channels, strings.TrimPrefix(r.URL.Path, "/api/telegram/channels/"))
		w.WriteHeader(http.StatusNoContent)
	case r.Method+" "+r.URL.Path == "GET /api/projects/p1/telegram":
		encode(d.settings)
	case r.Method+" "+r.URL.Path == "PUT /api/projects/p1/telegram":
		for key, value := range body {
			d.settings[key] = value
		}
		encode(d.settings)
	case r.Method+" "+r.URL.Path == "GET /api/projects/p1/channels":
		encode(map[string]any{"data": d.legacy})
	case strings.HasPrefix(r.URL.Path, "/api/channels/") && r.Method == http.MethodDelete:
		d.legacy = remove(d.legacy, strings.TrimPrefix(r.URL.Path, "/api/channels/"))
		w.WriteHeader(http.StatusNoContent)
	case r.Method+" "+r.URL.Path == "GET /api/projects/p1/automations":
		if d.autoDown {
			w.WriteHeader(http.StatusServiceUnavailable)
			encode(map[string]any{"error": "opencode no disponible", "detail": "sin opencode"})
			return
		}
		if !d.autoAvailable {
			encode(map[string]any{"data": []map[string]any{}, "available": false,
				"detail": "opencode 2.2.7 no expone automations; actualizá a 2.5+"})
			return
		}
		encode(map[string]any{"data": d.automations, "available": true})
	case strings.HasPrefix(r.URL.Path, "/api/automations/") && r.Method == http.MethodPost:
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/automations/"), "/")
		auto := find(d.automations, parts[0])
		if auto == nil || len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		switch parts[1] {
		case "pause":
			auto["status"] = "paused"
		case "resume":
			auto["status"] = "active"
		case "run":
			auto["runCount"] = auto["runCount"].(int) + 1
		}
		encode(map[string]any{"ok": true, "action": parts[1]})
	case r.Method+" "+r.URL.Path == "GET /api/projects/p1/triggers":
		encode(map[string]any{"data": d.triggers})
	case r.Method+" "+r.URL.Path == "POST /api/projects/p1/triggers":
		d.nextID++
		trigger := map[string]any{
			"id": "tr" + itoaTest(d.nextID), "project_id": "p1", "name": body["name"],
			"kind": body["kind"], "enabled": true,
			"created_at": "2026-12-14T10:00:00Z", "updated_at": "2026-12-14T10:00:00Z",
		}
		for _, key := range []string{"plan_id", "task_id", "interval_seconds"} {
			if value, ok := body[key]; ok {
				trigger[key] = value
			}
		}
		webhookURL := ""
		if body["kind"] == "webhook" {
			webhookURL = "/api/hooks/token-nuevo"
			trigger["webhook_url"] = webhookURL
		}
		d.triggers = append(d.triggers, trigger)
		w.WriteHeader(http.StatusCreated)
		encode(map[string]any{"trigger": trigger, "webhook_url": webhookURL})
	case strings.HasPrefix(r.URL.Path, "/api/triggers/") && r.Method == http.MethodPatch:
		trigger := find(d.triggers, strings.TrimPrefix(r.URL.Path, "/api/triggers/"))
		if trigger == nil {
			http.NotFound(w, r)
			return
		}
		trigger["enabled"] = body["enabled"]
		encode(map[string]any{"ok": true})
	case strings.HasPrefix(r.URL.Path, "/api/triggers/") && r.Method == http.MethodDelete:
		d.triggers = remove(d.triggers, strings.TrimPrefix(r.URL.Path, "/api/triggers/"))
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func itoaTest(n int) string { return strconv.Itoa(n) }

func (d *telegramDaemon) saw(want string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, req := range d.requests {
		if req == want {
			return true
		}
	}
	return false
}

func (d *telegramDaemon) body(key string) map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.bodies[key]
}

func TestTelegramGlobalFlow(t *testing.T) {
	server, daemon := newTelegramDaemon(t)
	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 900)

	waitText(t, tt, "Nexus Planner")
	click(t, tt, "Telegram")
	waitText(t, tt, "Asistente")
	waitText(t, tt, "activo · token configurado · chat 12345 vinculado")
	waitText(t, tt, "pausado · sin token · esperando el primer mensaje")
	waitText(t, tt, "2 bots · 1 activo con token")

	// Crear sin token: validación clara, sin request.
	click(t, tt, "Conectar bot")
	waitText(t, tt, "Conectar bot de Telegram")
	click(t, tt, "Guardar bot")
	waitText(t, tt, "El token del bot es obligatorio")
	if daemon.saw("POST /api/telegram/channels") {
		t.Fatal("sin token no debe llamar a la API")
	}

	// Crear con token: se envía, nunca se muestra, el campo se limpia.
	click(t, tt, "Nombre del bot")
	tt.Type("Alertas")
	click(t, tt, "Token del bot")
	tt.Type("123456:token-que-no-se-ve")
	click(t, tt, "Guardar bot")
	waitText(t, tt, "Bot guardado: Alertas.")
	waitText(t, tt, "Alertas")
	if tt.HasText("token-que-no-se-ve") {
		t.Fatalf("el token apareció en pantalla: %q", tt.Texts())
	}
	if got := daemon.body("POST /api/telegram/channels"); got["token"] != "123456:token-que-no-se-ve" || got["name"] != "Alertas" {
		t.Fatalf("body POST canales = %v", got)
	}
	if a.snapshot().telegramDraft != nil {
		t.Fatal("el borrador (con el token) debe descartarse tras guardar")
	}

	// Editar el activo rotando el token: avisa que hay que pausar/activar.
	click(t, tt, "Editar Asistente")
	waitText(t, tt, "Editar bot · Asistente")
	waitText(t, tt, "Ya hay un token guardado. Dejar el campo vacío lo conserva")
	click(t, tt, "Token del bot")
	tt.Type("999:token-rotado")
	click(t, tt, "Guardar bot")
	waitText(t, tt, "Bot guardado: Asistente. Como estaba activo, pausalo y activalo")
	if got := daemon.body("PATCH /api/telegram/channels/tg1"); got["token"] != "999:token-rotado" || got["chat_id"] != "12345" {
		t.Fatalf("body PATCH rotación = %v", got)
	}
	if tt.HasText("token-rotado") {
		t.Fatalf("el token rotado apareció en pantalla: %q", tt.Texts())
	}

	// Pausar y activar desde la lista: PATCH solo enabled.
	click(t, tt, "Pausar Asistente")
	waitText(t, tt, "Bot pausado: Asistente.")
	if got := daemon.body("PATCH /api/telegram/channels/tg1"); len(got) != 1 || got["enabled"] != false {
		t.Fatalf("body PATCH pausa = %v", got)
	}
	click(t, tt, "Activar Asistente")
	waitText(t, tt, "Bot activado: Asistente.")

	// Borrar con confirmación; cancelar primero no borra.
	click(t, tt, "Borrar Viejo")
	waitText(t, tt, "¿Borrar el bot Viejo?")
	click(t, tt, "No borrar")
	if !tt.HasText("Viejo") {
		t.Fatal("cancelar el borrado no debe borrar")
	}
	click(t, tt, "Borrar Viejo")
	click(t, tt, "Sí, borrar bot")
	waitText(t, tt, "Bot borrado: Viejo.")
	if !daemon.saw("DELETE /api/telegram/channels/tg2") {
		t.Fatalf("no se pidió el DELETE del bot: %v", daemon.requests)
	}
}

func TestProjectAlertsAndLegacyFlow(t *testing.T) {
	server, daemon := newTelegramDaemon(t)
	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 900)

	waitText(t, tt, "Abrir proyecto")
	click(t, tt, "Abrir proyecto")
	waitText(t, tt, "Alertas de Telegram")
	click(t, tt, "Alertas de Telegram")
	// Defaults del daemon + estado honesto con el bot global real.
	waitText(t, tt, "salen por el bot global Asistente al chat global 12345")
	waitText(t, tt, "Activar alertas de este proyecto")

	// Cambios: chat propio y sin avisos de avance.
	click(t, tt, "Chat de alertas")
	tt.Type("-100999")
	waitText(t, tt, "Cambios sin guardar.")
	waitText(t, tt, "al chat propio -100999")
	click(t, tt, "Avisar el avance de cada paso")
	click(t, tt, "Guardar alertas")
	waitText(t, tt, "Alertas guardadas.")
	got := daemon.body("PUT /api/projects/p1/telegram")
	if got["chat_id"] != "-100999" || got["notify_progress"] != false ||
		got["enabled"] != true || got["use_global_chat"] != true {
		t.Fatalf("body PUT alertas = %v", got)
	}

	// Legacy: rotulado sin uso, solo borrar.
	waitText(t, tt, "Canales legacy del proyecto (sin uso)")
	waitText(t, tt, "legacy · sin uso")
	waitText(t, tt, "nadie lo pollea")
	click(t, tt, "Borrar canal legacy legacy1")
	waitText(t, tt, "¿Borrar el canal legacy legacy1?")
	click(t, tt, "Sí, borrar canal legacy")
	waitText(t, tt, "Canal legacy borrado.")
	waitText(t, tt, "No hay canales legacy en este proyecto.")
	if !daemon.saw("DELETE /api/channels/legacy1") {
		t.Fatalf("no se pidió el DELETE legacy: %v", daemon.requests)
	}

	click(t, tt, "← Proyecto")
	waitText(t, tt, "Tareas")
}

func TestAutomationsAndTriggersFlow(t *testing.T) {
	server, daemon := newTelegramDaemon(t)
	a := New(nexusapi.New(server.URL, "nexus", ""))
	var copied string
	a.copyText = func(text string) error { copied = text; return nil }
	tt := ui.NewTester(a.View, 1280, 1600)

	waitText(t, tt, "Abrir proyecto")
	click(t, tt, "Abrir proyecto")
	waitText(t, tt, "Automatizaciones y disparadores")
	click(t, tt, "Automatizaciones y disparadores")
	waitText(t, tt, "Automatizaciones de opencode")
	waitText(t, tt, "Resumen diario")
	waitText(t, tt, "cada 1d · activo · 12 ejecuciones")
	waitText(t, tt, "Disparadores de Nexus")
	waitText(t, tt, "Cada mañana")
	waitText(t, tt, "cada 1 día · Plan · Carril desktop · activo")
	waitText(t, tt, "Hook CI")
	waitText(t, tt, server.URL+"/api/hooks/token-secreto")

	// Pausar la automatización y ejecutarla.
	click(t, tt, "Pausar Resumen diario")
	waitText(t, tt, "Automatización pausada: Resumen diario.")
	waitText(t, tt, "cada 1d · pausado")
	click(t, tt, "Ejecutar Resumen diario")
	waitText(t, tt, "Automatización ejecutada ahora: Resumen diario.")
	if !daemon.saw("POST /api/automations/auto1/pause") || !daemon.saw("POST /api/automations/auto1/run") {
		t.Fatalf("faltan acciones de automatización: %v", daemon.requests)
	}

	// Copiar la URL del webhook: completa, con aviso de secreto.
	click(t, tt, "Copiar URL de Hook CI")
	waitText(t, tt, "URL del webhook copiada.")
	if copied != server.URL+"/api/hooks/token-secreto" {
		t.Fatalf("copiado = %q", copied)
	}

	// Activar el disparador webhook pausado.
	click(t, tt, "Activar disparador Hook CI")
	waitText(t, tt, "Disparador activado: Hook CI.")
	if got := daemon.body("PATCH /api/triggers/tr2"); len(got) != 1 || got["enabled"] != true {
		t.Fatalf("body PATCH trigger = %v", got)
	}

	// Crear sin destino: validación sin request.
	click(t, tt, "Nombre del disparador")
	tt.Type("Sin destino")
	click(t, tt, "Crear disparador")
	waitText(t, tt, "Elegí un destino")
	if daemon.saw("POST /api/projects/p1/triggers") {
		t.Fatal("sin destino no debe llamar a la API")
	}

	// Crear intervalo hacia el plan (1 hora por defecto).
	click(t, tt, "Elegir plan o tarea…")
	click(t, tt, "Plan · Carril desktop")
	click(t, tt, "Crear disparador")
	waitText(t, tt, "Disparador creado: Sin destino.")
	got := daemon.body("POST /api/projects/p1/triggers")
	if got["kind"] != "interval" || got["plan_id"] != "pl1" || got["interval_seconds"] != float64(3600) {
		t.Fatalf("body POST trigger intervalo = %v", got)
	}

	// Crear webhook hacia la tarea directa.
	click(t, tt, "Nombre del disparador")
	tt.Type("Hook nuevo")
	click(t, tt, "Intervalo (cada cierto tiempo)")
	click(t, tt, "Webhook (POST a una URL secreta)")
	click(t, tt, "Plan · Carril desktop")
	click(t, tt, "Tarea · Revisar correo")
	click(t, tt, "Crear disparador")
	waitText(t, tt, "Disparador creado: Hook nuevo.")
	waitText(t, tt, server.URL+"/api/hooks/token-nuevo")
	got = daemon.body("POST /api/projects/p1/triggers")
	if got["kind"] != "webhook" || got["task_id"] != "t9" {
		t.Fatalf("body POST trigger webhook = %v", got)
	}
	if _, ok := got["interval_seconds"]; ok {
		t.Fatalf("un webhook no lleva interval_seconds: %v", got)
	}

	// Borrar un disparador con confirmación.
	click(t, tt, "Borrar disparador Cada mañana")
	waitText(t, tt, "¿Borrar el disparador Cada mañana?")
	click(t, tt, "Sí, borrar disparador")
	waitText(t, tt, "Disparador borrado: Cada mañana.")
	if !daemon.saw("DELETE /api/triggers/tr1") {
		t.Fatalf("no se pidió el DELETE del trigger: %v", daemon.requests)
	}
}

func TestAutomationsUnavailableKeepsTriggers(t *testing.T) {
	server, daemon := newTelegramDaemon(t)
	daemon.mu.Lock()
	daemon.autoAvailable = false
	daemon.mu.Unlock()
	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 1600)

	waitText(t, tt, "Abrir proyecto")
	click(t, tt, "Abrir proyecto")
	waitText(t, tt, "Automatizaciones y disparadores")
	click(t, tt, "Automatizaciones y disparadores")
	waitText(t, tt, "Automatizaciones no disponibles en esta versión de opencode.")
	waitText(t, tt, "Detalle del daemon: opencode 2.2.7 no expone automations")
	// Los disparadores de Nexus siguen visibles y usables.
	waitText(t, tt, "Cada mañana")
	waitText(t, tt, "Nuevo disparador")
	if tt.HasText("Resumen diario") {
		t.Fatal("con available:false no debe inventar automatizaciones")
	}
}

func TestAutomationsDownKeepsTriggers(t *testing.T) {
	server, daemon := newTelegramDaemon(t)
	daemon.mu.Lock()
	daemon.autoDown = true
	daemon.mu.Unlock()
	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 1600)

	waitText(t, tt, "Abrir proyecto")
	click(t, tt, "Abrir proyecto")
	waitText(t, tt, "Automatizaciones y disparadores")
	click(t, tt, "Automatizaciones y disparadores")
	waitText(t, tt, "No pude cargar las automatizaciones de opencode")
	waitText(t, tt, "Reintentar automatizaciones")
	waitText(t, tt, "Cada mañana")
}

func TestAlertsStatusLine(t *testing.T) {
	bot := nexusapi.TelegramChannel{ID: "tg1", Name: "Asistente", TokenSet: true, ChatID: "12345", Enabled: true}
	base := nexusapi.ProjectTelegram{Enabled: true, UseGlobalChat: true}
	cases := []struct {
		name     string
		settings nexusapi.ProjectTelegram
		channels []nexusapi.TelegramChannel
		want     string
	}{
		{"desactivadas", nexusapi.ProjectTelegram{}, []nexusapi.TelegramChannel{bot}, "desactivadas"},
		{"sin bot", base, nil, "Sin bot global activo"},
		{"bot pausado", base, []nexusapi.TelegramChannel{{Name: "X", TokenSet: true, ChatID: "1"}}, "Sin bot global activo"},
		{"chat global", base, []nexusapi.TelegramChannel{bot}, "al chat global 12345"},
		{"chat propio", nexusapi.ProjectTelegram{Enabled: true, ChatID: "-100999", UseGlobalChat: true},
			[]nexusapi.TelegramChannel{bot}, "al chat propio -100999"},
		{"sin vincular", base,
			[]nexusapi.TelegramChannel{{Name: "Asistente", TokenSet: true, Enabled: true}}, "/start"},
		{"sin destino", nexusapi.ProjectTelegram{Enabled: true},
			[]nexusapi.TelegramChannel{bot}, "Sin chat de destino"},
	}
	for _, tc := range cases {
		if got := alertsStatusLine(tc.settings, tc.channels); !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q no contiene %q", tc.name, got, tc.want)
		}
	}
}

func TestTelegramDraftRules(t *testing.T) {
	// Nuevo sin token: problema. Con token: ok.
	draft := newTelegramDraft(nil)
	if len(draft.problems()) != 1 {
		t.Fatalf("problemas sin token = %v", draft.problems())
	}
	draft.token.Set("123:abc")
	if len(draft.problems()) != 0 {
		t.Fatalf("problemas con token = %v", draft.problems())
	}
	if draft.pollerStale() {
		t.Fatal("un bot nuevo no tiene poller viejo")
	}

	// Editar activo sin tocar token/chat: patch sin token, sin stale.
	ch := nexusapi.TelegramChannel{ID: "tg1", Name: "Asistente", TokenSet: true, ChatID: "12345", Enabled: true}
	edit := newTelegramDraft(&ch)
	patch := edit.patch()
	if patch.Token != nil || patch.Name == nil || *patch.Name != "Asistente" ||
		patch.ChatID == nil || *patch.ChatID != "12345" {
		t.Fatalf("patch sin cambios = %+v", patch)
	}
	if edit.pollerStale() {
		t.Fatal("sin cambios de token/chat no hay stale")
	}
	edit.token.Set("999:nuevo")
	if !edit.pollerStale() {
		t.Fatal("rotar el token de un activo debe avisar stale")
	}
	if patch = edit.patch(); patch.Token == nil || *patch.Token != "999:nuevo" {
		t.Fatalf("patch con token nuevo = %+v", patch)
	}

	// Nombre vacío al editar: problema (la API conservaría el anterior).
	edit.name.Set("  ")
	if len(edit.problems()) != 1 {
		t.Fatalf("problemas nombre vacío = %v", edit.problems())
	}

	// Bot pausado: cambiar el chat no es stale, el próximo arranque lo toma.
	paused := ch
	paused.Enabled = false
	editPaused := newTelegramDraft(&paused)
	editPaused.chatID.Set("555")
	if editPaused.pollerStale() {
		t.Fatal("un bot pausado no tiene poller corriendo")
	}
}

func TestIntervalAndMetaLabels(t *testing.T) {
	for seconds, want := range map[int]string{
		0: "sin intervalo", 30: "30 segundos", 60: "1 minuto", 900: "15 minutos",
		3600: "1 hora", 21600: "6 horas", 86400: "1 día", 172800: "2 días",
	} {
		if got := formatIntervalEs(seconds); got != want {
			t.Errorf("formatIntervalEs(%d) = %q, quiero %q", seconds, got, want)
		}
	}
	auto := nexusapi.Automation{
		Name: "X", Status: "paused", RunCount: 1, Running: true,
		Trigger: &nexusapi.AutomationTrigger{Cron: "0 9 * * *"},
	}
	if got := automationMeta(auto); !strings.Contains(got, "cron 0 9 * * *") ||
		!strings.Contains(got, "pausado") || !strings.Contains(got, "1 ejecución") {
		t.Fatalf("automationMeta = %q", got)
	}
}
