package nexusapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJevClientUsesRealShapes(t *testing.T) {
	seen := []string{}
	bodies := map[string]map[string]any{}
	var statusCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		if r.Body != nil {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err == nil && len(body) > 0 {
				bodies[r.Method+" "+r.URL.Path] = body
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
			"status_message": "Jev activado", "threshold": 0.9, "latency_ms": 18,
			"last_check_at": "2026-12-14T10:00:00Z",
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/jev/status":
			statusCalls++
			if statusCalls == 1 {
				encode(unconfigured)
			} else {
				encode(okState)
			}
		case "POST /api/jev/activate":
			if bodies["POST /api/jev/activate"]["api_key"] == "sk-or-bad" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				encode(map[string]any{"error": "La key fue rechazada"})
				return
			}
			encode(okState)
		case "POST /api/jev/test":
			encode(okState)
		case "DELETE /api/jev/config":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	state, err := client.JevStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.KeySet || state.Status != "unconfigured" || state.ProviderLabel != "OpenRouter" {
		t.Fatalf("estado inicial = %+v", state)
	}

	if _, err := client.ActivateJev(ctx, "openrouter", "sk-or-bad"); err == nil || !strings.Contains(err.Error(), "La key fue rechazada") {
		t.Fatalf("error de key mala = %v", err)
	}
	if got := bodies["POST /api/jev/activate"]; got["provider"] != "openrouter" || got["api_key"] != "sk-or-bad" {
		t.Fatalf("body rechazo = %v", got)
	}

	state, err = client.ActivateJev(ctx, " openrouter ", " sk-or-buena ")
	if err != nil {
		t.Fatal(err)
	}
	if !state.KeySet || !state.Activated || state.Status != "ok" || state.LatencyMS != 18 {
		t.Fatalf("estado activado = %+v", state)
	}
	if got := bodies["POST /api/jev/activate"]; got["provider"] != "openrouter" || got["api_key"] != "sk-or-buena" {
		t.Fatalf("body trim no aplicado: %v", got)
	}

	state, err = client.TestJev(ctx)
	if err != nil || state.Status != "ok" {
		t.Fatalf("test = %+v, %v", state, err)
	}
	if err := client.RemoveJev(ctx); err != nil {
		t.Fatal(err)
	}
	state, err = client.JevStatus(ctx)
	if err != nil || !state.KeySet {
		t.Fatalf("estado final = %+v, %v", state, err)
	}
	joined := strings.Join(seen, "\n")
	want := []string{
		"GET /api/jev/status",
		"POST /api/jev/activate",
		"POST /api/jev/test",
		"DELETE /api/jev/config",
	}
	for _, item := range want {
		if !strings.Contains(joined, item) {
			t.Fatalf("falta %q en:\n%s", item, joined)
		}
	}
}
