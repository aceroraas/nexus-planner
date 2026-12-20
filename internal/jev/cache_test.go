package jev

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUsageParsesRealProviderPayloadWithoutInventingCache(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "typesafe/jev-1.14-20261014", "provider": "TypeSafe",
			"answers": map[string]any{"q": choiceAnswer(StepActionContinue, 0.95)},
			"usage": map[string]any{
				"input_tokens": 100, "output_tokens": 12, "cost": 0.0001,
				"is_byok": false, "cost_details": map[string]any{"upstream_inference_cost": 0.0001},
			},
		})
	}))
	defer server.Close()
	client := NewClient()
	client.Endpoint = server.URL
	resp, err := client.Call(context.Background(), "sk-test", Request{
		State:     "estado",
		Questions: map[string]Question{StepQuestionKey: {Type: "choice", Instructions: "x", Criteria: StepCriteria()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Usage.InputTokens != 100 || resp.Usage.OutputTokens != 12 || resp.Usage.Cost != 0.0001 {
		t.Fatalf("usage = %+v", resp.Usage)
	}
	if resp.Usage.CacheReadTokens != 0 || resp.Usage.CacheWriteTokens != 0 {
		t.Fatalf("payload sin caché no debe inventar caché: %+v", resp.Usage)
	}
}
