package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/nexusapi"
)

func TestSettingsScreenSavePersistsAndKeyrings(t *testing.T) {
	server := fakeNexusd(t)
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	store := newFileSettingsStore(filepath.Join(t.TempDir(), "settings.json"))
	a.store = store
	kr := &fakeKeyring{}
	a.keyring = kr
	openAtLogin := false
	a.hooks.openAtLogin = func() bool { return openAtLogin }
	a.hooks.setOpenAtLogin = func(v bool) error { openAtLogin = v; return nil }
	var trayVisible []bool
	a.hooks.setTrayVisible = func(v bool) { trayVisible = append(trayVisible, v) }

	tt := ui.NewTester(a.View, 1280, 1500) // Ajustes es largo y scrollea
	waitText(t, tt, "Nexus Planner")
	if err := tt.Click("Ajustes"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Conexión con nexusd")
	waitText(t, tt, "nexusd: conectado")
	waitText(t, tt, "opencode: en línea 1.2.3")
	waitText(t, tt, "Password actual: sin password")

	// Password tipeada en el campo enmascarado + toggles reales.
	if err := tt.Click("Password de nexusd"); err != nil {
		t.Fatal(err)
	}
	tt.Type("clave-nueva")
	if err := tt.Click("Notificaciones nativas (runs, aprobaciones, asistente)"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Abrir Nexus Desktop al iniciar sesión"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Guardar ajustes"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "Ajustes guardados.")
	waitText(t, tt, "Password actual: keyring del sistema")

	if kr.value != "clave-nueva" {
		t.Fatalf("keyring = %q", kr.value)
	}
	raw, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "clave-nueva") || strings.Contains(string(raw), "password") {
		t.Fatalf("la password no debe estar en el archivo:\n%s", raw)
	}
	saved, _, err := store.Load()
	if err != nil || saved.NotificationsEnabled || !saved.TrayEnabled || saved.URL != server.URL {
		t.Fatalf("guardado = %+v %v", saved, err)
	}
	if !openAtLogin {
		t.Fatal("el toggle de arranque con el sistema debe aplicarse")
	}
	if len(trayVisible) == 0 || !trayVisible[len(trayVisible)-1] {
		t.Fatalf("bandeja visible aplicada: %v", trayVisible)
	}
	if got := a.setPassword.Peek(); got != "" {
		t.Fatalf("el campo password debe limpiarse tras guardar: %q", got)
	}
}

func TestSettingsScreen401DiagnosticAndNoDuplicateStart(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", "mala"))
	spawned := false
	a.daemon = testManager(probeClient(a.client),
		func(string, []string, string) (daemonProcess, error) {
			spawned = true
			return newFakeProcess(""), nil
		})
	tt := ui.NewTester(a.View, 1280, 820)
	waitText(t, tt, "Sin conexión con nexusd")
	if err := tt.Click("Ajustes"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "rechazó la autenticación")
	if err := tt.Click("Iniciar nexusd ahora"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "no inicio otro daemon")
	if spawned {
		t.Fatal("con 401 el daemon ya corre: no se inicia otro")
	}
}

func TestOfflineCardStartsDaemonAndGeneratesKeyringPassword(t *testing.T) {
	// URL muerta de verdad: la sonda inicial da offline y recién ahí se
	// genera la password. El manager y el proceso son dobles.
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()

	a := New(nexusapi.New(url, "nexus", ""))
	kr := &fakeKeyring{}
	a.keyring = kr
	binary := writeExecutable(t, filepath.Join(t.TempDir(), "nexusd"))
	st := a.currentSettings()
	st.NexusdPath = binary
	st.DataDir = t.TempDir()
	a.applySettings(st, "", passwordNone)

	var spawned atomicBool
	a.daemon = testManager(
		func(context.Context) (probeResult, string) {
			if spawned.get() {
				return probeHealthy, ""
			}
			return probeOffline, "connection refused"
		},
		func(string, []string, string) (daemonProcess, error) {
			spawned.set(true)
			return newFakeProcess(""), nil
		},
	)

	tt := ui.NewTester(a.View, 1280, 820)
	waitText(t, tt, "Puedo iniciarlo si encuentro el binario")
	if err := tt.Click("Iniciar nexusd"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "nexusd iniciado desde")
	if kr.value == "" || len(kr.value) < 20 {
		t.Fatalf("password generada en keyring = %q", kr.value)
	}
	if _, source := a.currentPassword(); source != passwordGenerate {
		t.Fatalf("fuente = %q", source)
	}
}

type atomicBool struct {
	mu sync.Mutex
	v  bool
}

func (b *atomicBool) get() bool  { b.mu.Lock(); defer b.mu.Unlock(); return b.v }
func (b *atomicBool) set(v bool) { b.mu.Lock(); b.v = v; b.mu.Unlock() }

func TestNotificationsToggleSuppressesWatcher(t *testing.T) {
	var mu sync.Mutex
	runStatus := "running"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"id": "p1", "name": "Nexus"}}})
		case "/api/projects/p1/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "r1", "title": "Carril", "status": runStatus, "finished_at": "2026-12-13T10:05:00Z", "steps": []map[string]any{}},
			}})
		case "/api/assistant/global/job":
			_ = json.NewEncoder(w).Encode(map[string]any{"job": map[string]any{"status": "idle"}})
		case "/api/assistant/global/permissions":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	st := a.currentSettings()
	st.NotificationsEnabled = false
	a.applySettings(st, "", passwordNone)
	notified := 0
	a.hooks.notify = func(notifyEvent, func()) { notified++ }

	a.watchOnce() // baseline
	mu.Lock()
	runStatus = "completed"
	mu.Unlock()
	a.watchOnce()
	if notified != 0 {
		t.Fatalf("con notificaciones apagadas no debe notificar (%d)", notified)
	}
	// Al volver a encenderlas no se reproduce lo que pasó apagadas.
	st.NotificationsEnabled = true
	a.applySettings(st, "", passwordNone)
	a.watchOnce()
	if notified != 0 {
		t.Fatalf("no debe reproducir eventos viejos (%d)", notified)
	}
}

func TestApplyTrayEnabledHooks(t *testing.T) {
	a := New(nexusapi.New("http://127.0.0.1:8080", "nexus", ""))
	created := 0
	a.hooks.createTray = func() error { created++; return nil }
	a.applyTrayEnabled(true) // sin bandeja creada: la crea
	if created != 1 {
		t.Fatalf("createTray llamado %d veces", created)
	}
	var visible []bool
	a.hooks.setTrayVisible = func(v bool) { visible = append(visible, v) }
	a.applyTrayEnabled(false)
	a.applyTrayEnabled(true)
	if len(visible) != 2 || visible[0] || !visible[1] {
		t.Fatalf("visibilidad bandeja: %v", visible)
	}
}

func TestEnsureDaemonRunningDoesNotGeneratePasswordWhenAlreadyRunning(t *testing.T) {
	server := fakeNexusd(t)
	defer server.Close()
	a := New(nexusapi.New(server.URL, "nexus", ""))
	kr := &fakeKeyring{}
	a.keyring = kr
	notice, err := a.ensureDaemonRunning()
	if err != nil || !strings.Contains(notice, "ya estaba corriendo") {
		t.Fatalf("notice=%q err=%v", notice, err)
	}
	if kr.value != "" || kr.sets != 0 {
		t.Fatalf("no debe generar/guardar password si el daemon ya corre: %q sets=%d", kr.value, kr.sets)
	}
}
