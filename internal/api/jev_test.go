package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"nexus/internal/jev"
	"nexus/internal/planner"
	"nexus/internal/vault"
)

func jevTestServer(t *testing.T, handler http.HandlerFunc) (*Server, *planner.Store) {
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
	provider := httptest.NewServer(handler)
	t.Cleanup(provider.Close)
	client := jev.NewClient()
	client.Endpoint = provider.URL + "/api/v1/decisions"
	client.Timeout = time.Second
	svc := jev.NewService(store, v, jev.Options{Client: client, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(Deps{Store: store, Vault: v, Jev: svc, Logger: logger})
	return srv, store
}

func doJevRequest(srv *Server, method, path, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	rec := httptest.NewRecorder()
	srv.httpSrv.Handler.ServeHTTP(rec, req)
	return rec
}

func decodeJevView(t *testing.T, rec *httptest.ResponseRecorder) jev.StatusView {
	t.Helper()
	var view jev.StatusView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	return view
}

func TestJevStatusWithoutKey(t *testing.T) {
	srv, _ := jevTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("status sin key no debe llamar al proveedor")
	})
	rec := doJevRequest(srv, http.MethodGet, "/api/jev/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status code = %d body=%s", rec.Code, rec.Body.String())
	}
	view := decodeJevView(t, rec)
	if view.Status != string(jev.StatusUnconfigured) || view.KeySet || view.Activated {
		t.Fatalf("view = %+v", view)
	}
	if view.StatusMessage != "Jev no configurado" || view.Threshold != 0.90 || view.Provider != "openrouter" {
		t.Fatalf("view = %+v", view)
	}
}

func TestJevActivateRejectsBadKeyWithClearReason(t *testing.T) {
	srv, store := jevTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "invalid api key"}})
	})
	rec := doJevRequest(srv, http.MethodPost, "/api/jev/activate", `{"provider":"openrouter","api_key":"sk-or-mala"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "La key fue rechazada") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "sk-or-mala") {
		t.Fatalf("la respuesta no debe contener la key: %s", rec.Body.String())
	}
	if _, err := store.GetJevConfig(t.Context()); !errors.Is(err, planner.ErrNotFound) {
		t.Fatalf("una key rechazada no debe guardarse: %v", err)
	}
	rec = doJevRequest(srv, http.MethodGet, "/api/jev/status", "")
	if view := decodeJevView(t, rec); view.Status != string(jev.StatusUnconfigured) {
		t.Fatalf("status tras fallo = %+v", view)
	}
}

func TestJevActivateValidatesInput(t *testing.T) {
	srv, _ := jevTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("input inválido no debe llamar al proveedor")
	})
	for _, tc := range []struct {
		body string
		want string
	}{
		{`{"provider":"","api_key":"k"}`, "proveedor requerido"},
		{`{"provider":"typesafe","api_key":"k"}`, "solo OpenRouter"},
		{`{"provider":"openrouter","api_key":"  "}`, "API key es obligatoria"},
	} {
		rec := doJevRequest(srv, http.MethodPost, "/api/jev/activate", tc.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("body %s => %d %s", tc.body, rec.Code, rec.Body.String())
		}
	}
}

func TestJevActivateTestAndRemoveFlow(t *testing.T) {
	var calls atomic.Int32
	srv, store := jevTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer sk-or-buena" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "typesafe/jev-1.14-20261014", "provider": "TypeSafe",
			"answers": map[string]any{"connectivity": map[string]any{"type": "noul", "noul": 0.99}},
			"usage":   map[string]any{"input_tokens": 10, "output_tokens": 0, "cost": 0.0000004},
		})
	})
	rec := doJevRequest(srv, http.MethodPost, "/api/jev/activate", `{"provider":"openrouter","api_key":"sk-or-buena"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("activate = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "sk-or-buena") {
		t.Fatalf("la respuesta de activate filtró la key: %s", rec.Body.String())
	}
	view := decodeJevView(t, rec)
	if view.Status != string(jev.StatusOK) || !view.KeySet || !view.Activated || view.StatusMessage != "Jev activado" {
		t.Fatalf("view = %+v", view)
	}
	cfg, err := store.GetJevConfig(t.Context())
	if err != nil || cfg.KeyEnc == "" || cfg.KeyEnc == "sk-or-buena" {
		t.Fatalf("config cifrada = %+v, %v", cfg, err)
	}

	// GET status usa la caché y no vuelve a llamar al proveedor.
	rec = doJevRequest(srv, http.MethodGet, "/api/jev/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls tras status = %d, quiero 1", calls.Load())
	}

	// Probar conexión hace exactamente una llamada y devuelve el estado.
	rec = doJevRequest(srv, http.MethodPost, "/api/jev/test", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("test = %d %s", rec.Code, rec.Body.String())
	}
	if view := decodeJevView(t, rec); view.Status != string(jev.StatusOK) {
		t.Fatalf("view test = %+v", view)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls tras test = %d, quiero 2", calls.Load())
	}

	rec = doJevRequest(srv, http.MethodDelete, "/api/jev/config", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := store.GetJevConfig(t.Context()); !errors.Is(err, planner.ErrNotFound) {
		t.Fatalf("config tras delete = %v", err)
	}
	rec = doJevRequest(srv, http.MethodGet, "/api/jev/status", "")
	if view := decodeJevView(t, rec); view.Status != string(jev.StatusUnconfigured) {
		t.Fatalf("status final = %+v", view)
	}
	rec = doJevRequest(srv, http.MethodPost, "/api/jev/test", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Jev no configurado") {
		t.Fatalf("test sin config = %d %s", rec.Code, rec.Body.String())
	}
}
