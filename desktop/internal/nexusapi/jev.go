package nexusapi

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// Decisiones con Jev (global): configuración del proveedor OpenRouter y
// detección cacheada de capacidad. La API key nunca sale del daemon: las
// vistas solo traen key_set. Este cliente puede enviar una key nueva para
// activar o rotarla, pero no existe forma de leer la guardada.

// JevState mirrors GET /api/jev/status and the responses of activate/test.
type JevState struct {
	Provider      string     `json:"provider"`
	ProviderLabel string     `json:"provider_label"`
	Model         string     `json:"model"`
	KeySet        bool       `json:"key_set"`
	Activated     bool       `json:"activated"`
	Status        string     `json:"status"`
	StatusMessage string     `json:"status_message"`
	Detail        string     `json:"detail,omitempty"`
	Threshold     float64    `json:"threshold"`
	LatencyMS     int        `json:"latency_ms"`
	LastCheckAt   *time.Time `json:"last_check_at,omitempty"`
	UpdatedAt     *time.Time `json:"updated_at,omitempty"`
	BreakerOpen   bool       `json:"breaker_open,omitempty"`
	BreakerUntil  *time.Time `json:"breaker_until,omitempty"`
}

// JevStatus reads the cached Jev capability status without calling the
// provider (GET /api/jev/status).
func (c *Client) JevStatus(ctx context.Context) (JevState, error) {
	var out JevState
	err := c.do(ctx, http.MethodGet, "/api/jev/status", nil, &out)
	return out, err
}

// ActivateJev tests the candidate key against OpenRouter and only saves it
// encrypted as activated when the test is positive
// (POST /api/jev/activate). A rejected key returns an APIError with the
// Spanish reason and is never persisted.
func (c *Client) ActivateJev(ctx context.Context, provider, apiKey string) (JevState, error) {
	var out JevState
	body := map[string]string{
		"provider": strings.TrimSpace(provider),
		"api_key":  strings.TrimSpace(apiKey),
	}
	err := c.do(ctx, http.MethodPost, "/api/jev/activate", body, &out)
	return out, err
}

// TestJev probes the saved key once and returns the updated cached status
// (POST /api/jev/test). Provider failures come back as a 200 with
// status != "ok", so the screen can show the exact Spanish reason.
func (c *Client) TestJev(ctx context.Context) (JevState, error) {
	var out JevState
	err := c.do(ctx, http.MethodPost, "/api/jev/test", map[string]string{}, &out)
	return out, err
}

// RemoveJev deletes the encrypted key and returns the daemon to the
// behavior without Jev (DELETE /api/jev/config, 204).
func (c *Client) RemoveJev(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/api/jev/config", nil, nil)
}
