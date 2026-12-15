// Package jev integrates TypeSafe Jev's typed decisions through OpenRouter.
// The capability is optional: without a configured key nothing in Nexus calls
// Jev and nothing changes.
package jev

import (
	"context"
	"errors"
)

// Status is the cached result of the last Jev capability check.
type Status string

const (
	StatusUnconfigured Status = "unconfigured"
	StatusOK           Status = "ok"
	StatusInvalidKey   Status = "invalid_key"
	StatusNoAccess     Status = "no_access"
	StatusNoBalance    Status = "no_balance"
	StatusRateLimited  Status = "rate_limited"
	StatusUnreachable  Status = "unreachable"
	StatusBadResponse  Status = "bad_response"
)

// Message returns the user-facing Spanish text for a status.
func (s Status) Message() string {
	switch s {
	case StatusOK:
		return "Jev activado"
	case StatusUnconfigured:
		return "Jev no configurado"
	case StatusInvalidKey:
		return "La key fue rechazada"
	case StatusNoAccess:
		return "La cuenta de OpenRouter no tiene acceso a Jev"
	case StatusNoBalance:
		return "La cuenta de OpenRouter no tiene saldo"
	case StatusRateLimited:
		return "OpenRouter limitó las solicitudes; probá más tarde"
	case StatusUnreachable:
		return "No se pudo conectar con Jev"
	default:
		return "Jev devolvió una respuesta inválida"
	}
}

// ProviderError is a classified failure talking to the Jev provider. Detail
// is for logs/diagnostics and never contains the API key.
type ProviderError struct {
	Kind       Status
	HTTPStatus int
	Detail     string
}

func (e *ProviderError) Error() string {
	if e == nil {
		return ""
	}
	kind := e.Kind
	if kind == "" {
		kind = StatusBadResponse
	}
	return kind.Message()
}

func (e *ProviderError) Message() string {
	if e == nil {
		return StatusBadResponse.Message()
	}
	return e.Kind.Message()
}

var (
	ErrNotConfigured   = errors.New("Jev no configurado")
	ErrProviderMissing = errors.New("proveedor requerido")
	ErrUnsupportedProv = errors.New("proveedor no soportado; por ahora solo OpenRouter")
	ErrAPIKeyRequired  = errors.New("la API key es obligatoria")
)

// StatusOf classifies any error produced by this package.
func StatusOf(err error) Status {
	if err == nil {
		return StatusOK
	}
	var pe *ProviderError
	if errors.As(err, &pe) && pe.Kind != "" {
		return pe.Kind
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return StatusUnreachable
	}
	return StatusBadResponse
}
