package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"nexus/internal/assistant"
	"nexus/internal/opencode"
	"nexus/internal/planner"
)

func decodeGlobalSend(t *testing.T, body string) (globalAssistantSendInput, bool, *httptest.ResponseRecorder) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/assistant/global/messages", strings.NewReader(body))
	rec := httptest.NewRecorder()
	var in globalAssistantSendInput
	ok := decode(rec, r, &in)
	return in, ok, rec
}

func TestGlobalAssistantSendInputContext(t *testing.T) {
	body := `{
		"text": "¿Qué página estoy viendo?",
		"files": [{"uri": "data:text/plain;base64,aG9sYQ==", "name": "nota.txt"}],
		"context": {
			"route": "/plans/4f8132f6-86f1-4e83-8f5b-b5536c5e0588",
			"project_id": "a1b2c3",
			"plan_id": "4f8132f6-86f1-4e83-8f5b-b5536c5e0588",
			"run_id": "r1",
			"title": "Ciclo de feature end-to-end (plantilla)"
		}
	}`
	in, ok, rec := decodeGlobalSend(t, body)
	if !ok {
		t.Fatalf("decode devolvió error: %d %s", rec.Code, rec.Body.String())
	}
	if in.Text != "¿Qué página estoy viendo?" {
		t.Fatalf("text = %q", in.Text)
	}
	if len(in.Files) != 1 || in.Files[0].Name != "nota.txt" {
		t.Fatalf("files no se decodificaron: %+v", in.Files)
	}
	if in.Context == nil {
		t.Fatal("context quedó nil")
	}
	if in.Context.Route != "/plans/4f8132f6-86f1-4e83-8f5b-b5536c5e0588" ||
		in.Context.ProjectID != "a1b2c3" ||
		in.Context.PlanID != "4f8132f6-86f1-4e83-8f5b-b5536c5e0588" ||
		in.Context.RunID != "r1" ||
		in.Context.Title != "Ciclo de feature end-to-end (plantilla)" {
		t.Fatalf("context incompleto: %+v", *in.Context)
	}
}

func TestGlobalAssistantSendInputWithoutContext(t *testing.T) {
	in, ok, rec := decodeGlobalSend(t, `{"text":"hola","files":[]}`)
	if !ok {
		t.Fatalf("el body viejo no decodificó: %d %s", rec.Code, rec.Body.String())
	}
	if in.Context != nil {
		t.Fatalf("context = %+v, quiero nil para clientes viejos", *in.Context)
	}
	if in.Text != "hola" {
		t.Fatalf("text = %q", in.Text)
	}
}

func TestGlobalAssistantSendInputRejectsUnknownTopLevel(t *testing.T) {
	_, ok, rec := decodeGlobalSend(t, `{"text":"hola","extra":"no"}`)
	if ok {
		t.Fatal("decode aceptó un campo desconocido en el nivel superior")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, quiero 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "invalid JSON body") {
		t.Fatalf("respuesta = %s", rec.Body.String())
	}
}

func TestGlobalAssistantSendInputRejectsUnknownContextField(t *testing.T) {
	_, ok, rec := decodeGlobalSend(t, `{"text":"hola","context":{"route":"/x","path":"/secreto"}}`)
	if ok {
		t.Fatal("decode aceptó un campo desconocido dentro de context")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, quiero 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "invalid JSON body") {
		t.Fatalf("respuesta = %s", rec.Body.String())
	}
}

func TestGlobalAssistantUndoAndResendRoutes(t *testing.T) {
	ctx := t.Context()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SetGlobalAssistantSession(ctx, "ses1"); err != nil {
		t.Fatal(err)
	}
	user, err := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "hola"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetGlobalAssistantOpencodeMessageID(ctx, user.ID, "msg_u1"); err != nil {
		t.Fatal(err)
	}
	assistantMsg, err := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "chau"})
	if err != nil {
		t.Fatal(err)
	}
	staged := ""
	committed := false
	ocServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/permission/request" {
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/form") {
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses1/message/msg_u1":
			_, _ = w.Write([]byte(`{"data":{"id":"msg_u1","type":"user","text":"prompt\nMensaje de la persona:\nhola"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses1/message":
			if committed {
				_, _ = w.Write([]byte(`{"data":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"msg_u1","type":"user","text":"prompt\nMensaje de la persona:\nhola"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses1/revert/stage":
			var body struct {
				MessageID string `json:"messageID"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			staged = body.MessageID
			_, _ = w.Write([]byte(`{"data":{"messageID":"msg_u1","files":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses1/revert/commit":
			committed = true
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ocServer.Close()
	svc := assistant.New(store, opencode.NewClient(ocServer.URL, ""), nil, nil)
	srv := New(Deps{Store: store, Assistant: svc})

	rec := doJevRequest(srv, http.MethodPost, "/api/assistant/global/messages/"+user.ID+"/undo", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("undo = %d %s", rec.Code, rec.Body.String())
	}
	if staged != "msg_u1" {
		t.Fatalf("stage = %q", staged)
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 0 {
		t.Fatalf("mensajes tras undo = %+v", msgs)
	}

	// Resend on an assistant target is a client error, not a 500.
	rec = doJevRequest(srv, http.MethodPost, "/api/assistant/global/messages/"+assistantMsg.ID+"/resend", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("resend asistente = %d %s", rec.Code, rec.Body.String())
	}
}

func TestGlobalAssistantResendUndoRejectNonLatestTarget(t *testing.T) {
	ctx := t.Context()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetGlobalAssistantSession(ctx, "ses1")
	u1, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "uno"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, u1.ID, "msg_u1")
	_, _ = store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: "respuesta"})
	u2, _ := store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: "dos"})
	_ = store.SetGlobalAssistantOpencodeMessageID(ctx, u2.ID, "msg_u2")
	stageCalls := 0
	ocServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/revert/stage") {
			stageCalls++
		}
		http.NotFound(w, r)
	}))
	defer ocServer.Close()
	svc := assistant.New(store, opencode.NewClient(ocServer.URL, ""), nil, nil)
	srv := New(Deps{Store: store, Assistant: svc})
	for _, path := range []string{"/resend", "/undo"} {
		rec := doJevRequest(srv, http.MethodPost, "/api/assistant/global/messages/"+u1.ID+path, "{}")
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "último turno") {
			t.Fatalf("%s objetivo no-último = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if stageCalls != 0 {
		t.Fatalf("objetivo no-último hizo stage: %d", stageCalls)
	}
}

func TestAssistantRoutesRejectNonDataAttachmentURIs(t *testing.T) {
	ctx := t.Context()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	svc := assistant.New(store, opencode.NewClient("http://127.0.0.1:1", ""), nil, nil)
	srv := New(Deps{Store: store, Assistant: svc})
	body := `{"text":"hola","files":[{"uri":"file:///etc/passwd","name":"x.png"}]}`
	for _, path := range []string{
		"/api/assistant/global/messages",
		"/api/assistant/proj-x/messages",
		"/api/runs/run-x/chat",
	} {
		rec := doJevRequest(srv, http.MethodPost, path, body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "adjunto inválido") {
			t.Fatalf("%s con file:// = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	msgs, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(msgs) != 0 {
		t.Fatalf("quedaron mensajes con URI file://: %+v", msgs)
	}
}
