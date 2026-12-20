package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/nexusapi"
)

type jevDaemon struct {
	mu       sync.Mutex
	active   bool
	requests []string
	bodies   map[string]map[string]any
}

func newJevDaemon(t *testing.T) (*httptest.Server, *jevDaemon) {
	t.Helper()
	d := &jevDaemon{bodies: map[string]map[string]any{}}
	server := httptest.NewServer(http.HandlerFunc(d.handle))
	t.Cleanup(server.Close)
	return server, d
}

func (d *jevDaemon) handle(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requests = append(d.requests, r.Method+" "+r.URL.Path)
	if r.Body != nil {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil && len(body) > 0 {
			d.bodies[r.Method+" "+r.URL.Path] = body
		}
	}
	encode := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	unconfigured := map[string]any{
		"provider": "openrouter", "provider_label": "OpenRouter", "model": "typesafe/jev-1.14",
		"key_set": false, "activated": false, "status": "unconfigured",
		"status_message": "Jev no configurado", "threshold": 0.9, "latency_ms": 0,
	}
	okState := map[string]any{
		"provider": "openrouter", "provider_label": "OpenRouter", "model": "typesafe/jev-1.14",
		"key_set": true, "activated": true, "status": "ok",
		"status_message": "Jev activado", "threshold": 0.9, "latency_ms": 12,
		"last_check_at": "2026-12-14T10:00:00Z",
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/health":
		encode(map[string]any{"status": "ok", "service": "nexusd"})
	case "GET /api/opencode/status":
		encode(map[string]any{"running": true, "version": "1.2.3"})
	case "GET /api/projects":
		encode(map[string]any{"data": []map[string]any{}})
	case "GET /api/assistant/global/job":
		encode(map[string]any{"job": map[string]any{"status": "idle"}})
	case "GET /api/assistant/global/permissions":
		encode(map[string]any{"data": []map[string]any{}})
	case "GET /api/jev/status":
		if d.active {
			encode(okState)
		} else {
			encode(unconfigured)
		}
	case "GET /api/jev/calibration":
		encode(map[string]any{
			"records": 0, "types": []map[string]any{}, "ready_for_on": false,
			"criterion": map[string]any{
				"min_permission_decisions": 100, "min_other_type_decisions": 50,
				"min_near_threshold_decisions": 25, "requires_manual_activation": true,
				"ready": false, "reasons": []string{"permisos etiquetados: 0/100"},
			},
			"notes": []string{},
		})
	case "GET /api/telemetry":
		encode(map[string]any{"enabled": false, "explicit": "", "derived_from_jev": false, "retention_days": 365, "simple_records": 0, "learned_outcomes": 0, "security_records": 0})
	case "PUT /api/telemetry":
		enabled, _ := d.bodies["PUT /api/telemetry"]["enabled"].(bool)
		encode(map[string]any{"enabled": enabled, "explicit": map[bool]string{true: "on", false: "off"}[enabled], "derived_from_jev": false, "retention_days": 365})
	case "DELETE /api/telemetry":
		encode(map[string]any{"cleared": 0, "state": map[string]any{"enabled": false, "retention_days": 365}})
	case "DELETE /api/telemetry/learning":
		encode(map[string]any{"ok": true, "state": map[string]any{"enabled": false, "retention_days": 365}})
	case "POST /api/jev/activate":
		if d.bodies["POST /api/jev/activate"]["api_key"] != "sk-or-buena" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			encode(map[string]any{"error": "La key fue rechazada"})
			return
		}
		d.active = true
		encode(okState)
	case "POST /api/jev/test":
		if !d.active {
			w.WriteHeader(http.StatusConflict)
			encode(map[string]any{"error": "Jev no configurado"})
			return
		}
		encode(okState)
	case "DELETE /api/jev/config":
		d.active = false
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func (d *jevDaemon) saw(want string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, req := range d.requests {
		if req == want {
			return true
		}
	}
	return false
}

func (d *jevDaemon) body(key string) map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.bodies[key]
}

func TestJevScreenRejectsBadKeyAndDoesNotSave(t *testing.T) {
	server, daemon := newJevDaemon(t)
	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 900)

	waitText(t, tt, "Decisiones con Jev")
	click(t, tt, "Decisiones con Jev")
	waitText(t, tt, "Jev no configurado")
	click(t, tt, "Activar Decisiones con Jev")
	waitText(t, tt, "Proveedor: OpenRouter")
	click(t, tt, "API key de OpenRouter")
	tt.Type("sk-or-mala")
	click(t, tt, "Probar conexión y activar")
	waitText(t, tt, "La key fue rechazada")
	if tt.HasText("sk-or-mala") {
		t.Fatalf("la key apareció en pantalla: %q", tt.Texts())
	}
	if st := a.snapshot(); st.jevDraft == nil || st.jev.KeySet {
		t.Fatalf("tras rechazo debe seguir el formulario y sin key guardada: draft=%v key_set=%v", st.jevDraft != nil, st.jev.KeySet)
	}
	if daemon.saw("DELETE /api/jev/config") {
		t.Fatal("un rechazo no debe borrar nada")
	}
}

func TestJevScreenActivateTestAndRemove(t *testing.T) {
	server, daemon := newJevDaemon(t)
	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 900)

	waitText(t, tt, "Decisiones con Jev")
	click(t, tt, "Decisiones con Jev")
	waitText(t, tt, "Jev no configurado")
	click(t, tt, "Activar Decisiones con Jev")
	click(t, tt, "API key de OpenRouter")
	tt.Type("sk-or-buena")
	click(t, tt, "Probar conexión y activar")
	waitText(t, tt, "Jev activado")
	waitText(t, tt, "activado")
	waitText(t, tt, "API key cifrada: ••••••••••")
	if tt.HasText("sk-or-buena") {
		t.Fatalf("la key apareció en pantalla: %q", tt.Texts())
	}
	if st := a.snapshot(); st.jevDraft != nil || !st.jev.KeySet || !st.jev.Activated {
		t.Fatalf("estado tras activar = %+v", st.jev)
	}
	if got := daemon.body("POST /api/jev/activate"); got["provider"] != "openrouter" || got["api_key"] != "sk-or-buena" {
		t.Fatalf("body activate = %v", got)
	}

	click(t, tt, "Probar conexión")
	waitText(t, tt, "Conexión con Jev OK")
	if !daemon.saw("POST /api/jev/test") {
		t.Fatal("Probar conexión no llamó a la API")
	}

	click(t, tt, "Quitar key")
	waitText(t, tt, "¿Quitar la API key de OpenRouter y desactivar Decisiones con Jev?")
	click(t, tt, "No quitar")
	if !tt.HasText("Probar conexión") {
		t.Fatal("No quitar no debe desactivar la pantalla")
	}
	click(t, tt, "Quitar key")
	click(t, tt, "Sí, quitar key")
	waitText(t, tt, "Jev no configurado")
	waitText(t, tt, "Decisiones con Jev desactivadas. La key se borró del daemon.")
	if !daemon.saw("DELETE /api/jev/config") {
		t.Fatal("quitar key no llamó a DELETE")
	}
	if st := a.snapshot(); st.jev.KeySet || st.jev.Activated {
		t.Fatalf("estado tras quitar = %+v", st.jev)
	}
}

func TestJevTelemetryPanelTogglesAndClears(t *testing.T) {
	server, daemon := newJevDaemon(t)
	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 900)
	waitText(t, tt, "Decisiones con Jev")
	click(t, tt, "Decisiones con Jev")
	waitText(t, tt, "Telemetría para mejoras")
	click(t, tt, "Recolectar telemetría: apagada")
	waitText(t, tt, "Telemetría: encendida.")
	if st := a.snapshot(); !st.jevTelemetry.Enabled || st.jevTelemetry.Explicit != "on" {
		t.Fatalf("telemetría tras toggle = %+v", st.jevTelemetry)
	}
	if got := daemon.body("PUT /api/telemetry"); got["enabled"] != true {
		t.Fatalf("body telemetry = %v", got)
	}
	click(t, tt, "Borrar telemetría guardada")
	waitText(t, tt, "¿Borrar los registros simples de telemetría?")
	click(t, tt, "Sí, borrar telemetría")
	waitText(t, tt, "Telemetría simple borrada")
	click(t, tt, "Vaciar aprendizaje")
	waitText(t, tt, "¿Vaciar todo el aprendizaje y la auditoría de seguridad?")
	click(t, tt, "Sí, vaciar aprendizaje")
	waitText(t, tt, "Aprendizaje y auditoría de seguridad vaciados.")
}
