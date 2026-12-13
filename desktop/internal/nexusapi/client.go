// Package nexusapi is the desktop client's typed view of the nexusd HTTP API.
// It never imports the planner or runner: the daemon stays the source of truth.
package nexusapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	baseURL  string
	username string
	password string
	http     *http.Client
}

type Health struct {
	Status  string    `json:"status"`
	Service string    `json:"service"`
	Time    time.Time `json:"time"`
}

type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Description string `json:"description"`
}

type APIError struct {
	Status int
	Detail string
}

func (e *APIError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("nexusd respondió %d", e.Status)
	}
	return fmt.Sprintf("nexusd respondió %d: %s", e.Status, e.Detail)
}

func New(baseURL, username, password string) *Client {
	return &Client{
		baseURL:  strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		username: username,
		password: password,
		http:     &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *Client) BaseURL() string { return c.baseURL }

func (c *Client) WithHTTP(client *http.Client) *Client {
	c.http = client
	return c
}

func (c *Client) Health(ctx context.Context) (Health, error) {
	var out struct {
		Health
		Data Health `json:"data"`
	}
	if err := c.get(ctx, "/api/health", &out); err != nil {
		return Health{}, err
	}
	if out.Data.Status != "" {
		return out.Data, nil
	}
	return out.Health, nil
}

func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	var out struct {
		Data []Project `json:"data"`
	}
	if err := c.get(ctx, "/api/projects", &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []Project{}
	}
	return out.Data, nil
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	if c.baseURL == "" {
		return fmt.Errorf("falta la URL de nexusd")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	if c.username != "" || c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 8<<10))
		return &APIError{Status: res.StatusCode, Detail: strings.TrimSpace(string(body))}
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("respuesta inválida de nexusd: %w", err)
	}
	return nil
}
