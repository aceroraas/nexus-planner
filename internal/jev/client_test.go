package jev

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func okResponse() map[string]any {
	return map[string]any{
		"id":       "gen-dec-1",
		"model":    "typesafe/jev-1.14-20261014",
		"provider": "TypeSafe",
		"answers": map[string]any{
			"connectivity": map[string]any{"type": "noul", "noul": 0.97},
		},
		"usage": map[string]any{"input_tokens": 12, "output_tokens": 0, "cost": 0.000001},
	}
}

func TestTestConnectionOKAndRequestShape(t *testing.T) {
	var seenAuth, seenPath, seenContentType string
	var reqBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		seenContentType = r.Header.Get("Content-Type")
		seenPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		_ = json.NewEncoder(w).Encode(okResponse())
	}))
	defer server.Close()

	client := NewClient()
	client.Endpoint = server.URL + "/api/v1/decisions"
	result, err := client.TestConnection(context.Background(), "sk-or-test")
	if err != nil {
		t.Fatalf("TestConnection: %v", err)
	}
	if result.Model != "typesafe/jev-1.14-20261014" || result.Provider != "TypeSafe" {
		t.Fatalf("result = %+v", result)
	}
	if result.Usage.InputTokens != 12 || result.Usage.Cost != 0.000001 {
		t.Fatalf("usage = %+v", result.Usage)
	}
	if seenAuth != "Bearer sk-or-test" {
		t.Fatalf("Authorization = %q", seenAuth)
	}
	if seenContentType != "application/json" {
		t.Fatalf("Content-Type = %q", seenContentType)
	}
	if seenPath != "/api/v1/decisions" {
		t.Fatalf("path = %q", seenPath)
	}
	if reqBody["model"] != ModelOpenRouterJev {
		t.Fatalf("model = %v, quiero %s", reqBody["model"], ModelOpenRouterJev)
	}
	if state, _ := reqBody["state"].(string); !strings.Contains(state, "Nexus") {
		t.Fatalf("state = %v", reqBody["state"])
	}
	questions, _ := reqBody["questions"].(map[string]any)
	conn, _ := questions["connectivity"].(map[string]any)
	if conn["type"] != "noul" || conn["instructions"] == "" {
		t.Fatalf("questions = %v", questions)
	}
}

func TestCallParsesChoiceProbabilities(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "typesafe/jev-1.14-20261014",
			"answers": map[string]any{
				"action": map[string]any{
					"type":          "choice",
					"choice":        "continue",
					"probabilities": map[string]float64{"continue": 0.91, "retry": 0.06, "human": 0.03},
					"confidence":    0.865,
				},
			},
		})
	}))
	defer server.Close()
	client := NewClient()
	client.Endpoint = server.URL
	resp, err := client.Call(context.Background(), "key", Request{
		State: "step done",
		Questions: map[string]Question{
			"action": {
				Type:         "choice",
				Instructions: "¿Cumplió el objetivo?",
				Criteria:     map[string]string{"continue": "sí", "retry": "reintentar", "human": "pedir humano"},
			},
		},
	})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	ans := resp.Answers["action"]
	if ans.Type != "choice" || ans.Choice != "continue" {
		t.Fatalf("answer = %+v", ans)
	}
	if ans.Probabilities["continue"] != 0.91 {
		t.Fatalf("probabilities = %+v", ans.Probabilities)
	}
	if ans.Confidence == nil || *ans.Confidence != 0.865 {
		t.Fatalf("confidence = %v", ans.Confidence)
	}
}

func TestProviderStatusClassification(t *testing.T) {
	cases := []struct {
		status int
		kind   Status
	}{
		{http.StatusUnauthorized, StatusInvalidKey},
		{http.StatusForbidden, StatusNoAccess},
		{http.StatusPaymentRequired, StatusNoBalance},
		{http.StatusTooManyRequests, StatusRateLimited},
		{http.StatusInternalServerError, StatusBadResponse},
		{http.StatusBadRequest, StatusBadResponse},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "upstream failure"}})
			}))
			defer server.Close()
			client := NewClient()
			client.Endpoint = server.URL
			_, err := client.TestConnection(context.Background(), "key")
			if err == nil {
				t.Fatal("esperaba error")
			}
			var pe *ProviderError
			if !errors.As(err, &pe) {
				t.Fatalf("error = %T %v", err, err)
			}
			if pe.Kind != tc.kind {
				t.Fatalf("kind = %s, quiero %s", pe.Kind, tc.kind)
			}
			if pe.Message() != tc.kind.Message() {
				t.Fatalf("message = %q", pe.Message())
			}
			if StatusOf(err) != tc.kind {
				t.Fatalf("StatusOf = %s", StatusOf(err))
			}
			if strings.Contains(err.Error(), "key") && tc.kind != StatusInvalidKey {
				t.Fatalf("el error no debe filtrar la key: %v", err)
			}
		})
	}
}

func TestTimeoutAndUnreachable(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(okResponse())
	}))
	defer slow.Close()
	client := NewClient()
	client.Endpoint = slow.URL
	client.Timeout = 30 * time.Millisecond
	_, err := client.TestConnection(context.Background(), "key")
	if StatusOf(err) != StatusUnreachable {
		t.Fatalf("timeout status = %s, err = %v", StatusOf(err), err)
	}

	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	client.Endpoint = url
	client.Timeout = time.Second
	_, err = client.TestConnection(context.Background(), "key")
	if StatusOf(err) != StatusUnreachable {
		t.Fatalf("unreachable status = %s, err = %v", StatusOf(err), err)
	}
}

func TestBadResponseAndRefusal(t *testing.T) {
	var status atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch status.Load() {
		case 0:
			_, _ = w.Write([]byte("not json"))
		case 1:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": map[string]any{"connectivity": map[string]any{"type": "refusal"}},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"answers": map[string]any{}})
		}
	}))
	defer server.Close()
	client := NewClient()
	client.Endpoint = server.URL
	for i := 0; i < 3; i++ {
		status.Store(int32(i))
		_, err := client.TestConnection(context.Background(), "key")
		if StatusOf(err) != StatusBadResponse {
			t.Fatalf("caso %d: status = %s err = %v", i, StatusOf(err), err)
		}
	}
}
