package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
