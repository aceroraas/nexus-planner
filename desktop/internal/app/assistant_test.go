package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/nexusapi"
)

// fakeAssistantNexusd serves home plus a stateful global assistant: sending
// starts a running job that completes after a couple of job polls and
// appends the reply, like the real background turn.
func fakeAssistantNexusd(t *testing.T) (*httptest.Server, func() string, func(string)) {
	t.Helper()
	var mu sync.Mutex
	messages := []map[string]any{
		{"id": "m1", "role": "user", "content": "¿qué corre hoy?", "actions": "[]", "created_at": "2026-12-13T10:00:00Z"},
		{"id": "m2", "role": "assistant", "content": "Un run esperando aprobación.", "actions": `[{"type":"x","ok":true,"detail":"revisé los runs"}]`, "created_at": "2026-12-13T10:00:05Z"},
	}
	jobStatus := "idle"
	jobPolls := 0
	perms := []map[string]any{
		{"id": "perm1", "sessionID": "ses1", "action": "bash", "resources": []string{"go test ./..."}, "message": "correr tests"},
	}
	decision := ""
	nextUser := 10
	external := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/assistant/global/messages/") {
			rest := strings.TrimPrefix(r.URL.Path, "/api/assistant/global/messages/")
			if strings.HasSuffix(rest, "/resend") {
				id := strings.TrimSuffix(rest, "/resend")
				idx := -1
				content := ""
				for i, msg := range messages {
					if msg["id"] == id && msg["role"] == "user" {
						idx = i
						content, _ = msg["content"].(string)
						break
					}
				}
				if idx < 0 {
					http.NotFound(w, r)
					return
				}
				nextUser++
				user := map[string]any{
					"id": fmt.Sprintf("user-%d", nextUser), "role": "user", "content": content,
					"actions": "[]", "created_at": "2026-12-13T10:02:00Z",
				}
				kept := append([]map[string]any{}, messages[:idx]...)
				messages = append(kept, user)
				jobStatus, jobPolls = "running", 0
				_ = json.NewEncoder(w).Encode(map[string]any{
					"user": user,
					"job":  map[string]any{"id": "j-resend", "status": "running"},
				})
				return
			}
			if strings.HasSuffix(rest, "/undo") {
				id := strings.TrimSuffix(rest, "/undo")
				idx := -1
				for i, msg := range messages {
					if msg["id"] == id && msg["role"] == "user" {
						idx = i
						break
					}
				}
				if idx < 0 {
					http.NotFound(w, r)
					return
				}
				messages = append([]map[string]any{}, messages[:idx]...)
				jobStatus = "idle"
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
				return
			}
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "service": "nexusd"})
		case "GET /api/opencode/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"running": true, "version": "1.2.3"})
		case "GET /api/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "p1", "name": "Nexus Planner", "path": "/tmp/nexus"},
			}})
		case "GET /api/projects/p1/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}})
		case "GET /api/assistant/global/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": messages})
		case "POST /api/assistant/global/messages":
			var in struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			user := map[string]any{"id": "m3", "role": "user", "content": in.Text, "actions": "[]", "created_at": "2026-12-13T10:01:00Z"}
			messages = append(messages, user)
			jobStatus, jobPolls = "running", 0
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user": user,
				"job":  map[string]any{"id": "j1", "status": "running"},
			})
		case "DELETE /api/assistant/global/messages":
			if jobStatus == "running" {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "el asistente está respondiendo"})
				return
			}
			lastID := ""
			if len(messages) > 0 {
				lastID, _ = messages[len(messages)-1]["id"].(string)
			}
			if !r.URL.Query().Has("expected_last_id") || r.URL.Query().Get("expected_last_id") != lastID {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error":  "el historial cambió mientras se confirmaba la limpieza",
					"detail": "no borré nada; revisá el chat y volvé a intentar",
				})
				return
			}
			messages = []map[string]any{}
			jobStatus = "idle"
			w.WriteHeader(http.StatusNoContent)
		case "GET /api/assistant/global/job":
			if jobStatus == "running" {
				jobPolls++
				if jobPolls >= 3 {
					jobStatus = "completed"
					nextUser++
					messages = append(messages, map[string]any{
						"id": fmt.Sprintf("assistant-%d", nextUser), "role": "assistant", "content": "Plan armado en tres pasos.",
						"actions": "[]", "created_at": "2026-12-13T10:01:20Z",
					})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"job": map[string]any{"id": "j1", "status": jobStatus}})
		case "GET /api/assistant/global/permissions":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": perms})
		case "POST /api/assistant/global/permissions/perm1":
			var in struct {
				Decision string `json:"decision"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			decision = in.Decision
			perms = []map[string]any{}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	decisionFn := func() string {
		mu.Lock()
		defer mu.Unlock()
		return decision
	}
	addExternal := func(content string) {
		mu.Lock()
		defer mu.Unlock()
		external++
		messages = append(messages, map[string]any{
			"id": fmt.Sprintf("external-%d", external), "role": "user", "content": content,
			"actions": "[]", "created_at": "2026-12-13T10:03:00Z",
		})
	}
	return server, decisionFn, addExternal
}

func countingAssistantProxy(t *testing.T, upstream *httptest.Server) (*httptest.Server, func() int) {
	t.Helper()
	var mu sync.Mutex
	clears := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/assistant/global/messages" {
			mu.Lock()
			clears++
			mu.Unlock()
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, upstream.URL+r.URL.RequestURI(), r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		for k, vals := range r.Header {
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		resp, err := upstream.Client().Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vals := range resp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	return proxy, func() int {
		mu.Lock()
		defer mu.Unlock()
		return clears
	}
}

func TestAssistantFlowSendPermissionAndClear(t *testing.T) {
	server, decision, _ := fakeAssistantNexusd(t)
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	a.pollInterval = 20 * time.Millisecond
	a.watchInterval = time.Hour // el watcher se prueba aparte, sin interferir
	tt := ui.NewTester(a.View, 1280, 1800)

	waitText(t, tt, "Nexus Planner")
	if err := tt.Click("Asistente"); err != nil {
		t.Fatalf("click asistente desde Inicio: %v", err)
	}
	waitText(t, tt, "Asistente global")
	waitText(t, tt, "¿qué corre hoy?")
	waitText(t, tt, "Un run esperando aprobación.")
	waitText(t, tt, "✓ revisé los runs")
	waitText(t, tt, "Permiso pendiente")
	waitText(t, tt, "Acción: bash")

	if err := tt.Click("Permitir una vez"); err != nil {
		t.Fatalf("click permitir: %v", err)
	}
	waitText(t, tt, "Permiso concedido una vez.")
	if decision() != "once" {
		t.Fatalf("decision enviada = %q", decision())
	}

	if err := tt.Click("Ej.: armá un plan para cerrar el P0 del desktop"); err != nil {
		t.Fatalf("click textarea: %v", err)
	}
	tt.Type("armá un plan")
	if err := tt.Click("Enviar mensaje"); err != nil {
		t.Fatalf("click enviar: %v", err)
	}
	// El job corre en segundo plano; el polling de la pantalla trae la
	// respuesta sin tocar nada.
	waitText(t, tt, "Plan armado en tres pasos.")
	waitText(t, tt, "Último turno completado.")

	if err := tt.Click("Limpiar historial"); err != nil {
		t.Fatalf("click limpiar: %v", err)
	}
	waitText(t, tt, "¿Limpiar todo el historial del asistente?")
	if err := tt.Click("Sí, limpiar historial"); err != nil {
		t.Fatalf("click confirmar limpiar: %v", err)
	}
	waitText(t, tt, "Historial limpio.")
	waitText(t, tt, "Todavía no hay mensajes.")
}

func TestAssistantOfflineIsClear(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()

	a := New(nexusapi.New(url, "nexus", ""))
	a.watchInterval = time.Hour
	tt := ui.NewTester(a.View, 1280, 1200)

	waitText(t, tt, "Sin conexión con nexusd")
	if err := tt.Click("Asistente"); err != nil {
		t.Fatalf("asistente debe ser accesible desde Inicio aun sin conexión: %v", err)
	}
	waitText(t, tt, "Asistente global")
	waitText(t, tt, "No pude cargar el asistente")
	waitText(t, tt, "Reintentar")
}

func TestAssistantResendAndUndo(t *testing.T) {
	server, _, _ := fakeAssistantNexusd(t)
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	a.pollInterval = 20 * time.Millisecond
	a.watchInterval = time.Hour
	tt := ui.NewTester(a.View, 1280, 1800)

	waitText(t, tt, "Nexus Planner")
	if err := tt.Click("Asistente"); err != nil {
		t.Fatalf("click asistente desde Inicio: %v", err)
	}
	waitText(t, tt, "Un run esperando aprobación.")
	waitText(t, tt, "Reenviar")
	if err := tt.Click("Reenviar"); err != nil {
		t.Fatalf("click reenviar: %v", err)
	}
	waitText(t, tt, "¿Reenviar este mensaje?")
	waitText(t, tt, "Se descartan 2 mensaje(s) del chat")
	if err := tt.Click("Sí, reenviar"); err != nil {
		t.Fatalf("confirmar reenviar: %v", err)
	}
	waitText(t, tt, "Mensaje reenviado. El asistente está respondiendo…")
	waitText(t, tt, "Plan armado en tres pasos.")
	waitText(t, tt, "Deshacer")
	if err := tt.Click("Deshacer"); err != nil {
		t.Fatalf("click deshacer: %v", err)
	}
	waitText(t, tt, "¿Deshacer este turno?")
	waitText(t, tt, "Se eliminarán 2 mensaje(s) del chat")
	if err := tt.Click("Sí, deshacer"); err != nil {
		t.Fatalf("confirmar deshacer: %v", err)
	}
	waitText(t, tt, "Último turno deshecho.")
	waitText(t, tt, "Todavía no hay mensajes.")
	waitState(t, a, "texto restaurado", func(st state) bool {
		return strings.TrimSpace(a.assistantDraft.Peek()) == "¿qué corre hoy?"
	})
}

func TestAssistantDoubleClearAndConfirmClearedByNewTurn(t *testing.T) {
	upstream, _, _ := fakeAssistantNexusd(t)
	defer upstream.Close()
	proxy, clears := countingAssistantProxy(t, upstream)
	defer proxy.Close()

	a := New(nexusapi.New(proxy.URL, "nexus", ""))
	a.pollInterval = 20 * time.Millisecond
	a.watchInterval = time.Hour
	tt := ui.NewTester(a.View, 1280, 1800)
	waitText(t, tt, "Nexus Planner")
	if err := tt.Click("Asistente"); err != nil {
		t.Fatalf("click asistente: %v", err)
	}
	waitText(t, tt, "Un run esperando aprobación.")

	// First open the confirmation card, then start a new turn: it must hide the
	// old clear card so confirming it cannot wipe the newer turn.
	if err := tt.Click("Limpiar historial"); err != nil {
		t.Fatalf("click limpiar: %v", err)
	}
	waitText(t, tt, "¿Limpiar todo el historial del asistente?")
	if err := tt.Click("Ej.: armá un plan para cerrar el P0 del desktop"); err != nil {
		t.Fatalf("focus textarea: %v", err)
	}
	tt.Type("nuevo turno")
	if err := tt.Click("Enviar mensaje"); err != nil {
		t.Fatalf("enviar: %v", err)
	}
	waitText(t, tt, "Plan armado en tres pasos.")
	waitState(t, a, "confirmación de limpiar oculta", func(st state) bool { return !st.confirmClear })

	// Two synchronous clear calls before the UI frame processes state must
	// issue only one DELETE thanks to the latch.
	a.requestClearAssistant()
	waitStateFrame(t, tt, a, "confirmación de limpiar abierta", func(st state) bool { return st.confirmClear })
	a.clearAssistant()
	a.clearAssistant()
	waitText(t, tt, "Historial limpio.")
	if got := clears(); got != 1 {
		t.Fatalf("doble confirmación de limpiar envió %d DELETE, quiero 1", got)
	}
}

func TestAssistantClearCardHidesWhenExternalTurnArrives(t *testing.T) {
	upstream, _, addExternal := fakeAssistantNexusd(t)
	defer upstream.Close()
	proxy, clears := countingAssistantProxy(t, upstream)
	defer proxy.Close()

	a := New(nexusapi.New(proxy.URL, "nexus", ""))
	a.pollInterval = 20 * time.Millisecond
	a.watchInterval = time.Hour
	tt := ui.NewTester(a.View, 1280, 1800)
	waitText(t, tt, "Nexus Planner")
	if err := tt.Click("Asistente"); err != nil {
		t.Fatalf("click asistente: %v", err)
	}
	waitText(t, tt, "Un run esperando aprobación.")
	if err := tt.Click("Limpiar historial"); err != nil {
		t.Fatalf("click limpiar: %v", err)
	}
	waitText(t, tt, "¿Limpiar todo el historial del asistente?")

	// A newer external turn arrives while the card is open; the poll probe
	// must bring it in and hide the obsolete card before it can delete it.
	addExternal("turno externo nuevo")
	waitStateFrame(t, tt, a, "tarjeta de limpieza obsoleta oculta", func(st state) bool { return !st.confirmClear })
	waitText(t, tt, "turno externo nuevo")
	if got := clears(); got != 0 {
		t.Fatalf("tarjeta obsoleta envió %d DELETE", got)
	}
}

func TestAssistantClearRejectsHistoryChangedAtConfirm(t *testing.T) {
	upstream, _, addExternal := fakeAssistantNexusd(t)
	defer upstream.Close()
	proxy, clears := countingAssistantProxy(t, upstream)
	defer proxy.Close()

	a := New(nexusapi.New(proxy.URL, "nexus", ""))
	a.pollInterval = time.Hour // sin refresh: prueba el DELETE condicional al confirmar
	a.watchInterval = time.Hour
	tt := ui.NewTester(a.View, 1280, 1800)
	waitText(t, tt, "Nexus Planner")
	if err := tt.Click("Asistente"); err != nil {
		t.Fatalf("click asistente: %v", err)
	}
	waitText(t, tt, "Un run esperando aprobación.")
	if err := tt.Click("Limpiar historial"); err != nil {
		t.Fatalf("click limpiar: %v", err)
	}
	waitText(t, tt, "¿Limpiar todo el historial del asistente?")

	addExternal("turno externo nuevo")
	a.clearAssistant()
	waitStateFrame(t, tt, a, "limpieza condicional terminada", func(st state) bool { return !st.busy })
	waitText(t, tt, "no borré nada")
	waitText(t, tt, "turno externo nuevo")
	if got := clears(); got != 1 {
		t.Fatalf("limpieza condicional envió %d DELETE, quiero 1 (409 sin borrar)", got)
	}
}
