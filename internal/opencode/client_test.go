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

func TestHTTPErrorStatusClassificationAndMessage(t *testing.T) {
	cases := []struct {
		status     int
		definitive bool
	}{
		{http.StatusBadRequest, true},
		{http.StatusNotFound, true},
		{http.StatusConflict, true},
		{http.StatusRequestTimeout, false},
		{http.StatusTooManyRequests, false},
		{http.StatusInternalServerError, false},
		{http.StatusServiceUnavailable, false},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "detalle", tc.status)
		}))
		client := NewClient(srv.URL, "")
		err := client.ReplyPermission(context.Background(), "ses", "req", "once", "")
		srv.Close()
		if err == nil {
			t.Fatalf("HTTP %d: error esperado", tc.status)
		}
		status, ok := HTTPStatus(err)
		if !ok || status != tc.status {
			t.Fatalf("HTTP %d: status = %d %v", tc.status, status, ok)
		}
		wantPrefix := "opencode POST /api/session/ses/permission/req/reply: HTTP "
		if !strings.HasPrefix(err.Error(), wantPrefix) {
			t.Fatalf("HTTP %d: formato de error cambió: %q", tc.status, err.Error())
		}
		if got := IsDefinitivePermissionError(err); got != tc.definitive {
			t.Fatalf("HTTP %d: definitivo = %v, quería %v", tc.status, got, tc.definitive)
		}
	}
	if IsDefinitivePermissionError(context.DeadlineExceeded) || IsDefinitivePermissionError(ErrUnavailable) {
		t.Fatal("timeout/no disponible no deben clasificarse como definitivos")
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

func TestPromptMessageAndRevertEndpoints(t *testing.T) {
	var promptText string
	var stageMessage string
	var stageFiles *bool
	committed, cleared := false, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			var body struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			promptText = body.Text
			_, _ = w.Write([]byte(`{"data":{"id":"msg_new"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/stage":
			var body struct {
				MessageID string `json:"messageID"`
				Files     bool   `json:"files"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			stageMessage = body.MessageID
			f := body.Files
			stageFiles = &f
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_1","files":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/revert/commit":
			committed = true
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/revert":
			cleared = true
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewClient(server.URL, "")
	ctx := context.Background()
	id, err := client.PromptMessage(ctx, "ses_1", "hola", nil, nil)
	if err != nil || id != "msg_new" || promptText != "hola" {
		t.Fatalf("prompt id=%q text=%q err=%v", id, promptText, err)
	}
	if err := client.RevertStage(ctx, "ses_1", "msg_1", false); err != nil {
		t.Fatalf("stage: %v", err)
	}
	if stageMessage != "msg_1" || stageFiles == nil || *stageFiles {
		t.Fatalf("stage body message=%q files=%v", stageMessage, stageFiles)
	}
	if err := client.RevertCommit(ctx, "ses_1"); err != nil || !committed {
		t.Fatalf("commit=%v err=%v", committed, err)
	}
	if err := client.RevertClear(ctx, "ses_1"); err != nil || !cleared {
		t.Fatalf("clear=%v err=%v", cleared, err)
	}
}

func TestFormQuestionTextIsDeterministicWithOptions(t *testing.T) {
	form := Form{
		Title: "Questions",
		Fields: []FormField{{
			Key: "q0", Title: "Rama", Description: "¿Qué rama querés usar?",
			Options: []FormOption{
				{Value: "main", Label: "main", Description: "rama principal"},
				{Value: "feature", Label: "feature", Description: "rama nueva"},
			},
		}},
	}
	got := form.QuestionText()
	for _, want := range []string{"¿Qué rama querés usar?", "- main: rama principal", "- feature: rama nueva"} {
		if !strings.Contains(got, want) {
			t.Fatalf("QuestionText() = %q, falta %q", got, want)
		}
	}
	if got != form.QuestionText() {
		t.Fatal("QuestionText() no es determinístico")
	}
}

func TestClientMessageAndUserMessages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message/msg_1":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_1","type":"user","text":"hola"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/message":
			if r.URL.Query().Get("type") != "user" || r.URL.Query().Get("order") != "desc" || r.URL.Query().Get("limit") != "5" {
				http.Error(w, "query inesperada", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"msg_2","type":"user","text":"dos"},{"id":"msg_1","type":"user","text":"uno"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewClient(server.URL, "")
	msg, err := client.Message(context.Background(), "ses_1", "msg_1")
	if err != nil || msg.ID != "msg_1" || msg.Type != "user" || msg.Text != "hola" {
		t.Fatalf("message = %+v, %v", msg, err)
	}
	msgs, err := client.UserMessages(context.Background(), "ses_1", 5)
	if err != nil || len(msgs) != 2 || msgs[0].ID != "msg_2" {
		t.Fatalf("user messages = %+v, %v", msgs, err)
	}
}
