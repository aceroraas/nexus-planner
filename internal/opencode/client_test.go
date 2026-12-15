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
		"Forms":           func() error { _, err := client.Forms(ctx, "ses_1"); return err },
		"CancelForm":      func() error { return client.CancelForm(ctx, "ses_1", "frm_1", "") },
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

func TestFormsListAndCancel(t *testing.T) {
	var gotMethod, gotPath, gotMessage string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form":
			_, _ = w.Write([]byte(`{"data":[{"id":"frm_1","sessionID":"ses_1","title":"Questions"}]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/form/frm_1":
			gotMethod, gotPath, gotMessage = r.Method, r.URL.Path, r.URL.Query().Get("message")
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewClient(server.URL, "")
	forms, err := client.Forms(context.Background(), "ses_1")
	if err != nil || len(forms) != 1 || forms[0].ID != "frm_1" {
		t.Fatalf("forms = %+v, %v", forms, err)
	}
	if err := client.CancelForm(context.Background(), "ses_1", "frm_1", "no hay UI & texto plano"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if gotMethod != http.MethodDelete || gotPath != "/api/session/ses_1/form/frm_1" || gotMessage != "no hay UI & texto plano" {
		t.Fatalf("cancel request = %s %s msg=%q", gotMethod, gotPath, gotMessage)
	}
}
