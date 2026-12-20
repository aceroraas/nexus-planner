package jev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	ProviderOpenRouter        = "openrouter"
	ProviderLabelOpenRouter   = "OpenRouter"
	ModelOpenRouterJev        = "typesafe/jev-1.14"
	DefaultOpenRouterEndpoint = "https://openrouter.ai/api/v1/decisions"
	DefaultTimeout            = 2 * time.Second
	DefaultThreshold          = 0.90
)

// Question is the typed question shape of the OpenRouter Decisions API. The
// type is "noul", "choice", "score" or "box"; criteria carries the option
// map for choice and the ordered levels for score.
type Question struct {
	Type         string `json:"type"`
	Instructions string `json:"instructions,omitempty"`
	Criteria     any    `json:"criteria,omitempty"`
}

// Request is a typed decision request against one state.
type Request struct {
	Model     string              `json:"model"`
	State     any                 `json:"state"`
	Questions map[string]Question `json:"questions"`
}

// Answer is one typed answer. Choice.Probabilities is the probability per
// option; act on probabilities[choice], not on confidence.
type Answer struct {
	Type          string             `json:"type"`
	Noul          *float64           `json:"noul,omitempty"`
	Choice        string             `json:"choice,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Confidence    *float64           `json:"confidence,omitempty"`
	Score         *float64           `json:"score,omitempty"`
}

// Usage is the provider-reported token and cost accounting. The real
// OpenRouter Decisions payload sends input_tokens/output_tokens/cost (and
// is_byok/cost_details); it does not send cache fields, so no guessed cache
// names are decoded from the wire. The fields stay for internal accounting.
type Usage struct {
	InputTokens      int     `json:"input_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	CacheReadTokens  int     `json:"-"`
	CacheWriteTokens int     `json:"-"`
	Cost             float64 `json:"cost"`
}

// Response mirrors the OpenRouter Decisions API response.
type Response struct {
	ID       string            `json:"id"`
	Model    string            `json:"model"`
	Provider string            `json:"provider"`
	Answers  map[string]Answer `json:"answers"`
	Usage    Usage             `json:"usage"`
}

// Client talks to the OpenRouter Decisions API with plain net/http. It does
// one attempt per call: timeout or error is returned immediately so callers
// can fall back without retry loops.
type Client struct {
	Endpoint   string
	Model      string
	HTTPClient *http.Client
	Timeout    time.Duration
}

// NewClient returns a client pinned to the versioned OpenRouter Jev model.
func NewClient() *Client {
	return &Client{
		Endpoint:   DefaultOpenRouterEndpoint,
		Model:      ModelOpenRouterJev,
		HTTPClient: &http.Client{},
		Timeout:    DefaultTimeout,
	}
}

func (c *Client) model() string {
	if c == nil || strings.TrimSpace(c.Model) == "" {
		return ModelOpenRouterJev
	}
	return c.Model
}

func (c *Client) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}

func (c *Client) timeout() time.Duration {
	if c != nil && c.Timeout > 0 {
		return c.Timeout
	}
	return DefaultTimeout
}

// TestConnection performs the minimal judgment used to detect capability.
// Any valid noul answer proves the account, key and model are usable.
func (c *Client) TestConnection(ctx context.Context, apiKey string) (CheckResult, error) {
	start := time.Now()
	resp, err := c.Call(ctx, apiKey, Request{
		Model: c.model(),
		State: "Nexus Planner connectivity test.",
		Questions: map[string]Question{
			"connectivity": {
				Type:         "noul",
				Instructions: "Does the state mention Nexus Planner?",
			},
		},
	})
	if err != nil {
		return CheckResult{Latency: time.Since(start)}, err
	}
	answer, ok := resp.Answers["connectivity"]
	if !ok || answer.Type != "noul" || answer.Noul == nil || *answer.Noul < 0 || *answer.Noul > 1 {
		return CheckResult{Latency: time.Since(start)}, &ProviderError{
			Kind:   StatusBadResponse,
			Detail: "respuesta sin answer noul válido para connectivity",
		}
	}
	return CheckResult{
		Latency:  time.Since(start),
		Model:    resp.Model,
		Provider: resp.Provider,
		Usage:    resp.Usage,
	}, nil
}

// CheckResult is the outcome of a minimal capability test.
type CheckResult struct {
	Latency  time.Duration
	Model    string
	Provider string
	Usage    Usage
}

// Call sends one typed decision request. It has no retries and enforces a
// short timeout; non-2xx responses are classified into ProviderError.
func (c *Client) Call(ctx context.Context, apiKey string, req Request) (*Response, error) {
	if req.Model == "" {
		req.Model = c.model()
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, &ProviderError{Kind: StatusBadResponse, Detail: "no se pudo armar el request"}
	}
	callCtx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, c.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, &ProviderError{Kind: StatusBadResponse, Detail: "endpoint de Jev inválido"}
	}
	httpReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(httpReq)
	if err != nil {
		detail := err.Error()
		if errors.Is(err, context.DeadlineExceeded) {
			detail = fmt.Sprintf("timeout de %s", c.timeout())
		}
		return nil, &ProviderError{Kind: StatusUnreachable, Detail: detail}
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return nil, &ProviderError{Kind: StatusUnreachable, Detail: readErr.Error()}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, statusError(resp.StatusCode, raw)
	}
	var out Response
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, &ProviderError{Kind: StatusBadResponse, Detail: "respuesta JSON inválida"}
	}
	if len(out.Answers) == 0 {
		return nil, &ProviderError{Kind: StatusBadResponse, Detail: "respuesta sin answers"}
	}
	return &out, nil
}

func statusError(status int, body []byte) *ProviderError {
	detail := providerDetail(body)
	pe := &ProviderError{HTTPStatus: status, Detail: detail}
	switch status {
	case http.StatusUnauthorized:
		pe.Kind = StatusInvalidKey
	case http.StatusForbidden:
		pe.Kind = StatusNoAccess
	case http.StatusPaymentRequired:
		pe.Kind = StatusNoBalance
	case http.StatusTooManyRequests:
		pe.Kind = StatusRateLimited
	default:
		pe.Kind = StatusBadResponse
		if detail == "" {
			pe.Detail = fmt.Sprintf("HTTP %d de OpenRouter", status)
		} else {
			pe.Detail = fmt.Sprintf("HTTP %d de OpenRouter: %s", status, detail)
		}
	}
	return pe
}

func providerDetail(body []byte) string {
	var payload struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
		Detail  any    `json:"detail"`
	}
	if err := json.Unmarshal(body, &payload); err == nil {
		if msg := strings.TrimSpace(payload.Error.Message); msg != "" {
			return truncateDetail(msg)
		}
		if msg := strings.TrimSpace(payload.Message); msg != "" {
			return truncateDetail(msg)
		}
		if payload.Detail != nil {
			if msg, ok := payload.Detail.(string); ok && strings.TrimSpace(msg) != "" {
				return truncateDetail(msg)
			}
		}
	}
	return truncateDetail(strings.TrimSpace(string(body)))
}

func truncateDetail(s string) string {
	r := []rune(s)
	if len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return s
}
