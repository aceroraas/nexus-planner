package jev

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"nexus/internal/planner"
	"nexus/internal/vault"
)

type testEnv struct {
	svc   *Service
	store *planner.Store
	vault *vault.Vault
}

func newTestEnv(t *testing.T, endpoint string, timeout time.Duration) testEnv {
	t.Helper()
	dir := t.TempDir()
	store, err := planner.Open(filepath.Join(dir, "nexus.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	v, err := vault.New(dir)
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	client := NewClient()
	client.Endpoint = endpoint
	client.Timeout = timeout
	return testEnv{svc: NewService(store, v, Options{Client: client}), store: store, vault: v}
}

func okHandler(calls *atomic.Int32) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "typesafe/jev-1.14-20261014", "provider": "TypeSafe",
			"answers": map[string]any{"connectivity": map[string]any{"type": "noul", "noul": 0.99}},
			"usage":   map[string]any{"input_tokens": 10, "output_tokens": 0, "cost": 0.0000004},
		})
	}
}

func TestStatusWithoutKeyMakesNoProviderCall(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		okHandler(&calls)(w, r)
	}))
	defer server.Close()
	env := newTestEnv(t, server.URL, time.Second)
	view, err := env.svc.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != string(StatusUnconfigured) || view.StatusMessage != "Jev no configurado" {
		t.Fatalf("view = %+v", view)
	}
	if view.KeySet || view.Activated || view.Provider != ProviderOpenRouter || view.Threshold != DefaultThreshold {
		t.Fatalf("view = %+v", view)
	}
	if calls.Load() != 0 {
		t.Fatalf("status sin key llamó al proveedor %d veces", calls.Load())
	}
	if _, err := env.svc.Test(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Test sin key = %v, quiero ErrNotConfigured", err)
	}
	env.svc.Startup(context.Background())
	if calls.Load() != 0 {
		t.Fatalf("Startup sin key llamó al proveedor %d veces", calls.Load())
	}
}

func TestActivateRejectsInvalidKeyWithoutSaving(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "invalid key"}})
	}))
	defer server.Close()
	env := newTestEnv(t, server.URL, time.Second)
	view, err := env.svc.Activate(context.Background(), "openrouter", "sk-or-mala")
	if err == nil || StatusOf(err) != StatusInvalidKey {
		t.Fatalf("err = %v status = %s", err, StatusOf(err))
	}
	if view != (StatusView{}) {
		t.Fatalf("view en error = %+v", view)
	}
	if _, err := env.store.GetJevConfig(context.Background()); !errors.Is(err, planner.ErrNotFound) {
		t.Fatalf("una key rechazada no debe guardarse: %v", err)
	}
	view, err = env.svc.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != string(StatusUnconfigured) || view.KeySet {
		t.Fatalf("status tras rechazo = %+v", view)
	}
}

func TestActivateValidatesProviderAndKey(t *testing.T) {
	env := newTestEnv(t, "http://127.0.0.1:1", time.Second)
	if _, err := env.svc.Activate(context.Background(), "", "k"); !errors.Is(err, ErrProviderMissing) {
		t.Fatalf("provider vacío = %v", err)
	}
	if _, err := env.svc.Activate(context.Background(), "typesafe", "k"); !errors.Is(err, ErrUnsupportedProv) {
		t.Fatalf("provider desconocido = %v", err)
	}
	if _, err := env.svc.Activate(context.Background(), "openrouter", "   "); !errors.Is(err, ErrAPIKeyRequired) {
		t.Fatalf("key vacía = %v", err)
	}
}

func TestActivateSavesEncryptedOnlyAfterPositiveTest(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(okHandler(&calls))
	defer server.Close()
	env := newTestEnv(t, server.URL, time.Second)
	const apiKey = "sk-or-clave-secreta"
	view, err := env.svc.Activate(context.Background(), "openrouter", apiKey)
	if err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if view.Status != string(StatusOK) || !view.KeySet || !view.Activated || view.ProviderLabel != "OpenRouter" || view.Model != ModelOpenRouterJev {
		t.Fatalf("view = %+v", view)
	}
	if view.Threshold != 0.90 {
		t.Fatalf("threshold = %v, quiero 0.90", view.Threshold)
	}
	if view.LatencyMS < 0 || view.LastCheckAt == nil {
		t.Fatalf("latency/last check = %+v", view)
	}
	if strings.Contains(jsonString(t, view), apiKey) {
		t.Fatalf("la vista serializada no debe contener la key: %s", jsonString(t, view))
	}
	cfg, err := env.store.GetJevConfig(context.Background())
	if err != nil {
		t.Fatalf("config guardada: %v", err)
	}
	if cfg.KeyEnc == "" || cfg.KeyEnc == apiKey || strings.Contains(cfg.KeyEnc, apiKey) {
		t.Fatalf("la key debe estar cifrada: %q", cfg.KeyEnc)
	}
	plain, err := env.vault.Decrypt(cfg.KeyEnc)
	if err != nil || plain != apiKey {
		t.Fatalf("decrypt = %q, %v", plain, err)
	}
	if cfg.Provider != "openrouter" || cfg.Model != ModelOpenRouterJev || cfg.Threshold != 0.90 || !cfg.Activated {
		t.Fatalf("cfg = %+v", cfg)
	}

	// Status y startup leen la caché/una sola prueba; GET no llama al proveedor.
	if _, err := env.svc.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("Status hizo llamadas extra: %d", calls.Load())
	}
	_ = jsonString(t, view)
}

func jsonString(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestTestUpdatesCachedAndPersistedStatus(t *testing.T) {
	var mu sync.Mutex
	status := http.StatusOK
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		mu.Lock()
		code := status
		mu.Unlock()
		if code != http.StatusOK {
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "no balance"}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "typesafe/jev-1.14-20261014",
			"answers": map[string]any{"connectivity": map[string]any{"type": "noul", "noul": 0.98}},
		})
	}))
	defer server.Close()
	env := newTestEnv(t, server.URL, time.Second)
	if _, err := env.svc.Activate(context.Background(), "openrouter", "key-ok"); err != nil {
		t.Fatal(err)
	}
	// La prueba usa la key descifrada y actualiza el estado.
	mu.Lock()
	status = http.StatusPaymentRequired
	mu.Unlock()
	view, err := env.svc.Test(context.Background())
	if err != nil {
		t.Fatalf("Test devolvió error de transporte: %v", err)
	}
	if view.Status != string(StatusNoBalance) || view.StatusMessage != "La cuenta de OpenRouter no tiene saldo" {
		t.Fatalf("view = %+v", view)
	}
	if !view.KeySet || !view.Activated {
		t.Fatalf("la config sigue guardada tras fallar la prueba: %+v", view)
	}
	stored, err := env.store.GetJevConfig(context.Background())
	if err != nil || stored.Status != string(StatusNoBalance) || stored.Error == "" {
		t.Fatalf("persistida = %+v, %v", stored, err)
	}
	// Nuevo servicio sobre el mismo store ve el estado cacheado persistido.
	second := NewService(env.store, env.vault, Options{Client: &Client{Endpoint: server.URL, Timeout: time.Second}})
	cached, err := second.Status(context.Background())
	if err != nil || cached.Status != string(StatusNoBalance) {
		t.Fatalf("caché en disco = %+v, %v", cached, err)
	}
	if calls.Load() != 2 {
		t.Fatalf("Status no debe probar contra el proveedor: calls=%d, quiero 2", calls.Load())
	}
	// Recuperar la conexión vuelve a ok.
	mu.Lock()
	status = http.StatusOK
	mu.Unlock()
	view, err = env.svc.Test(context.Background())
	if err != nil || view.Status != string(StatusOK) || view.Detail != "" {
		t.Fatalf("recuperación = %+v, %v", view, err)
	}
	if calls.Load() != 3 {
		t.Fatalf("calls = %d, quiero 3", calls.Load())
	}
}

func TestStartupTestsSavedKeyOnce(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(okHandler(&calls))
	defer server.Close()
	env := newTestEnv(t, server.URL, time.Second)
	if _, err := env.svc.Activate(context.Background(), "openrouter", "key-ok"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls tras activar = %d", calls.Load())
	}
	env.svc.Startup(context.Background())
	if calls.Load() != 2 {
		t.Fatalf("calls tras startup = %d, quiero 2", calls.Load())
	}
}

func TestRemoveClearsKeyAndReturnsToUnconfigured(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(okHandler(&calls))
	defer server.Close()
	env := newTestEnv(t, server.URL, time.Second)
	if _, err := env.svc.Activate(context.Background(), "openrouter", "key-ok"); err != nil {
		t.Fatal(err)
	}
	if err := env.svc.Remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.GetJevConfig(context.Background()); !errors.Is(err, planner.ErrNotFound) {
		t.Fatalf("config tras remove = %v", err)
	}
	view, err := env.svc.Status(context.Background())
	if err != nil || view.Status != string(StatusUnconfigured) || view.KeySet {
		t.Fatalf("view = %+v, %v", view, err)
	}
	// Idempotente y sin llamadas al proveedor.
	if err := env.svc.Remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d", calls.Load())
	}
}
