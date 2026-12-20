package opencode

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
)

// (a) Only definitive 4xx rejections prove the prompt never started; every
// ambiguous failure must still interrupt.
func TestPromptDefinitivelyRejectedClassification(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 409, 422, 429} {
		err := &HTTPError{Method: http.MethodPost, Path: "/api/session/ses_1/prompt", StatusCode: status, Detail: "no"}
		if !PromptDefinitivelyRejected(err) {
			t.Fatalf("HTTP %d debía ser rechazo definitivo", status)
		}
		if !PromptDefinitivelyRejected(fmt.Errorf("enviar prompt: %w", err)) {
			t.Fatalf("HTTP %d envuelto debía ser rechazo definitivo", status)
		}
	}
	for _, status := range []int{402, 408, 413, 500, 502, 503} {
		err := &HTTPError{Method: http.MethodPost, Path: "/api/session/ses_1/prompt", StatusCode: status, Detail: "quizás"}
		if PromptDefinitivelyRejected(err) {
			t.Fatalf("HTTP %d es ambiguo, no definitivo", status)
		}
	}
	for _, err := range []error{
		errors.New("connection reset by peer"),
		errors.New("context deadline exceeded"),
		errors.New("opencode /prompt: decode: unexpected EOF"),
		ErrUnavailable,
		nil,
	} {
		if PromptDefinitivelyRejected(err) {
			t.Fatalf("%v es ambiguo, no definitivo", err)
		}
	}
	// A 5xx body mentioning a definitive code must not fool the classifier:
	// the typed status wins over body text.
	err := &HTTPError{Method: http.MethodPost, Path: "/prompt", StatusCode: 500, Detail: "HTTP 400 not found"}
	if PromptDefinitivelyRejected(err) {
		t.Fatal("500 con cuerpo engañoso clasificado como definitivo")
	}
	if status, ok := HTTPStatus(err); !ok || status != 500 {
		t.Fatalf("HTTPStatus = %d,%v", status, ok)
	}
}
