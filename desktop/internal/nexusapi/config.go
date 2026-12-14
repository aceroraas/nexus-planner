package nexusapi

import (
	"context"
	"net/http"
	"net/url"
)

// P1 configuration: secrets (global and per project), the skills catalog
// (read-only; see Skills in editors.go) and the global MCP configuration of
// opencode. Shapes verified against the daemon handlers
// (internal/api/server.go), internal/mcpconfig and the web UI
// (SecretsPage, SkillsPage, MCPPage, ProjectPage's secrets tab).

// SetGlobalSecret creates or updates a global secret (PUT /api/secrets).
// The daemon normalizes the name to NEXUS_GLOBAL_* and answers with the
// stored metadata only: the value is encrypted in the vault and never
// served back, so this client cannot show it either.
func (c *Client) SetGlobalSecret(ctx context.Context, name, value string) (SecretMeta, error) {
	var out SecretMeta
	body := map[string]string{"name": name, "value": value}
	err := c.do(ctx, http.MethodPut, "/api/secrets", body, &out)
	return out, err
}

// SetProjectSecret creates or updates a project secret
// (PUT /api/projects/{id}/secrets, scope "project"). The daemon normalizes
// the name to NEXUS_* and rejects NEXUS_GLOBAL_* names here: globals are
// loaded through SetGlobalSecret, exactly like the web UI.
func (c *Client) SetProjectSecret(ctx context.Context, projectID, name, value string) (SecretMeta, error) {
	var out SecretMeta
	body := map[string]string{"name": name, "value": value, "scope": "project"}
	path := "/api/projects/" + url.PathEscape(projectID) + "/secrets"
	err := c.do(ctx, http.MethodPut, path, body, &out)
	return out, err
}

// DeleteSecret deletes one secret by ID (DELETE /api/secrets/{id}, 204).
// The global screen uses it, like the web UI.
func (c *Client) DeleteSecret(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/secrets/"+url.PathEscape(id), nil, nil)
}

// DeleteProjectSecret deletes a project secret by name
// (DELETE /api/projects/{id}/secrets?name=…&scope=project, 204). Asking for
// scope "project" explicitly means this call can never remove a global
// secret that happens to be listed in the project, whatever the caller
// passes.
func (c *Client) DeleteProjectSecret(ctx context.Context, projectID, name string) error {
	query := url.Values{"name": {name}, "scope": {"project"}}
	path := "/api/projects/" + url.PathEscape(projectID) + "/secrets?" + query.Encode()
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

// MCPMaskedPlaceholder is what the daemon serves instead of a sensitive
// environment/header value (mcpconfig.MaskedPlaceholder). Sending it back
// unchanged keeps the stored value; removing the key deletes it. The real
// value never reaches this client.
const MCPMaskedPlaceholder = "••••"

// MCPConfig mirrors one entry of the global opencode MCP configuration, as
// GET /api/opencode/mcp-config serves it (sensitive values masked) and
// PUT /api/opencode/mcp-config/{name} accepts it. Type is "local" (Command
// + Environment) or "remote" (URL + Headers).
type MCPConfig struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"` // "local" | "remote"
	Command     []string          `json:"command,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	URL         string            `json:"url,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Enabled     bool              `json:"enabled"`
}

// MCPStatus mirrors one entry of GET /api/opencode/mcps: the runtime state
// opencode reports for a server, which may exist without being in the
// global config (and vice versa).
type MCPStatus struct {
	Name          string `json:"name"`
	IntegrationID string `json:"integrationID,omitempty"`
	Status        struct {
		Status string `json:"status"` // e.g. "connected"
		Detail string `json:"detail,omitempty"`
	} `json:"status"`
}

// MCPConfigs lists the global MCP configuration with sensitive values
// masked by the daemon (GET /api/opencode/mcp-config).
func (c *Client) MCPConfigs(ctx context.Context) ([]MCPConfig, error) {
	var out struct {
		Data []MCPConfig `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/opencode/mcp-config", nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []MCPConfig{}
	}
	return out.Data, nil
}

// SaveMCPConfig creates or updates one global MCP server
// (PUT /api/opencode/mcp-config/{name}). The daemon merges masked values
// back to the stored ones, validates, writes opencode.json atomically with
// a .nexus.bak backup and answers with the saved config, masked again.
// Renaming is not an update: the name in the path is the identity, so a
// rename is create-new plus delete-old, like the web UI (name locked while
// editing).
func (c *Client) SaveMCPConfig(ctx context.Context, cfg MCPConfig) (MCPConfig, error) {
	var out MCPConfig
	path := "/api/opencode/mcp-config/" + url.PathEscape(cfg.Name)
	err := c.do(ctx, http.MethodPut, path, cfg, &out)
	return out, err
}

// DeleteMCPConfig removes one server from the global config
// (DELETE /api/opencode/mcp-config/{name}, 204). A name that is not
// configured answers 400 ("MCP no encontrado").
func (c *Client) DeleteMCPConfig(ctx context.Context, name string) error {
	path := "/api/opencode/mcp-config/" + url.PathEscape(name)
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

// MCPStatuses lists the MCP servers opencode currently knows, with their
// connection state (GET /api/opencode/mcps). projectID may be empty for
// the global view; without opencode the daemon answers 503.
func (c *Client) MCPStatuses(ctx context.Context, projectID string) ([]MCPStatus, error) {
	path := "/api/opencode/mcps"
	if projectID != "" {
		path += "?project_id=" + url.QueryEscape(projectID)
	}
	var out struct {
		Data []MCPStatus `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []MCPStatus{}
	}
	return out.Data, nil
}
