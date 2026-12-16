package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Regression: opencode answers 400 when a prompt carries a skill id it does
// not know. Nexus used to forward the raw HTTP error and the run died with
// it; the client now says which skill is missing.
func TestPromptReportsUnknownSkill(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := decodeJSON(r, &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"_tag":"InvalidRequestError","message":"Skill not found: short-editing","field":"skills"}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "")
	err := client.Prompt(context.Background(), "ses_1", "hola", []string{"short-editing"}, nil)
	var missing *SkillNotFoundError
	if !errors.As(err, &missing) {
		t.Fatalf("err = %v, want SkillNotFoundError", err)
	}
	if missing.Skill != "short-editing" {
		t.Fatalf("skill = %q, want short-editing", missing.Skill)
	}
	refs, _ := body["skills"].([]any)
	if len(refs) != 1 {
		t.Fatalf("skills body = %v, want one ref", body["skills"])
	}
}

// Other 400s keep the old error shape, so the UI still shows the same text.
func TestPromptKeepsHTTPErrorForOtherFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"_tag":"InvalidRequestError","message":"nope","field":"text"}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "")
	err := client.Prompt(context.Background(), "ses_1", "hola", []string{"clips"}, nil)
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("err = %v, want HTTPError", err)
	}
	if httpErr.Status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", httpErr.Status)
	}
	want := "opencode POST /api/session/ses_1/prompt: HTTP 400: "
	if !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("err = %q, want prefix %q", err.Error(), want)
	}
	var missing *SkillNotFoundError
	if errors.As(err, &missing) {
		t.Fatalf("err = %v, must not be a SkillNotFoundError", err)
	}
}

func decodeJSON(r *http.Request, out any) error {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(out)
}
