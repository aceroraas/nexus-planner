package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCreateSessionAppliesSavedPolicies(t *testing.T) {
	var body createSession
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/session" || r.Method != http.MethodPost {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "")
	if _, err := client.CreateSession(context.Background(), "demo", "/tmp", "", "", map[string]string{
		"shell": "allow",
		"edit":  "allow",
		"read":  "allow",
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	effects := map[string]string{}
	for _, permission := range body.Permissions {
		effects[permission.Action] = permission.Effect
	}
	for _, action := range []string{"bash", "shell", "edit", "write", "webfetch", "read"} {
		want := "ask"
		if action == "shell" || action == "edit" || action == "read" {
			want = "allow"
		}
		if effects[action] != want {
			t.Fatalf("%s effect = %q, want %q (all: %+v)", action, effects[action], want, effects)
		}
	}
}

// Regression: when opencode is not available Manager.Client() is nil and
// that typed nil is handed to the runner, assistant, scheduler and
// permissions service. Every client method must fail with ErrUnavailable
// instead of panicking on the nil receiver.
func TestNilClientReturnsErrUnavailable(t *testing.T) {
	ctx := context.Background()
	var client *Client

	calls := map[string]func() error{
		"Info":              func() error { _, err := client.Info(ctx); return err },
		"Models":            func() error { _, err := client.Models(ctx); return err },
		"Projects":          func() error { _, err := client.Projects(ctx); return err },
		"Skills":            func() error { _, err := client.Skills(ctx, ""); return err },
		"MCPs":              func() error { _, err := client.MCPs(ctx, ""); return err },
		"Automations":       func() error { _, err := client.Automations(ctx, ""); return err },
		"AutomationControl": func() error { return client.AutomationControl(ctx, "id", "run") },
		"Pair":              func() error { _, err := client.Pair(ctx); return err },
		"CreateSession": func() error {
			_, err := client.CreateSession(ctx, "demo", "/tmp", "", "", nil)
			return err
		},
		"Prompt":          func() error { return client.Prompt(ctx, "ses_1", "hola", nil, nil) },
		"Wait":            func() error { return client.Wait(ctx, "ses_1") },
		"Session":         func() error { _, err := client.Session(ctx, "ses_1"); return err },
		"Messages":        func() error { _, err := client.Messages(ctx, "ses_1"); return err },
		"Interrupt":       func() error { return client.Interrupt(ctx, "ses_1") },
		"DeleteSession":   func() error { return client.DeleteSession(ctx, "ses_1") },
		"Permissions":     func() error { _, err := client.Permissions(ctx, ""); return err },
		"ReplyPermission": func() error { return client.ReplyPermission(ctx, "ses_1", "req_1", "once", "") },
		"ListSecrets":     func() error { _, err := client.ListSecrets(ctx, ""); return err },
		"SetSecret":       func() error { return client.SetSecret(ctx, "X", "v", "global", "") },
		"DeleteSecret":    func() error { return client.DeleteSecret(ctx, "X", "global", "") },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s on nil client: err = %v, want ErrUnavailable", name, err)
		}
	}
	if _, ok := client.ProjectForPath(ctx, "/tmp"); ok {
		t.Error("ProjectForPath on nil client: ok = true, want false")
	}

	// A zero-value client (no base URL / http client) is equally unavailable.
	empty := &Client{}
	if _, err := empty.CreateSession(ctx, "demo", "/tmp", "", "", nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("CreateSession on empty client: err = %v, want ErrUnavailable", err)
	}
}
