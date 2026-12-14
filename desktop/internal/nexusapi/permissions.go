package nexusapi

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
)

// Permisos de herramientas (P1 entrega 3). Dos cosas distintas que la API
// expone por separado, igual que la web:
//
//   - Políticas guardadas por proyecto ("Permitir siempre"): GET
//     /api/projects/{id}/tool-policies devuelve un mapa plano
//     acción→efecto (p. ej. {"shell":"allow"}) y DELETE
//     /api/projects/{id}/tool-policies/{action} revoca una (204). No hay
//     endpoint para crear ni editar una política a mano: nacen cuando la
//     persona responde "Permitir siempre" en un run o en el asistente, y
//     tampoco hay fecha guardada que mostrar.
//   - Pedidos pendientes de un run: GET /api/runs/{id}/permissions
//     devuelve {"data":[PermissionRequest]} y POST
//     /api/runs/{id}/permissions/{requestID} con {"decision":...}
//     responde once/always/reject. Sin opencode el daemon responde 503.

// ToolPolicy is one saved "permitir siempre" rule of a project.
type ToolPolicy struct {
	Action string // tool de opencode: shell, edit, write, webfetch, …
	Effect string // "allow" en la práctica; se muestra tal cual venga
}

// ToolPolicies lists the saved policies of a project, sorted by action so
// the screen order is stable (the daemon serves a JSON map).
func (c *Client) ToolPolicies(ctx context.Context, projectID string) ([]ToolPolicy, error) {
	var raw map[string]string
	path := "/api/projects/" + url.PathEscape(projectID) + "/tool-policies"
	if err := c.do(ctx, http.MethodGet, path, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]ToolPolicy, 0, len(raw))
	for action, effect := range raw {
		out = append(out, ToolPolicy{Action: action, Effect: effect})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Action < out[j].Action })
	return out, nil
}

// RevokeToolPolicy deletes one saved policy: the next time that tool asks,
// the person is asked again. The daemon answers 204, or 404 if the policy
// (or the project) does not exist.
func (c *Client) RevokeToolPolicy(ctx context.Context, projectID, action string) error {
	path := "/api/projects/" + url.PathEscape(projectID) +
		"/tool-policies/" + url.PathEscape(action)
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

// RunPermissions lists the permission asks opencode is waiting on for one
// run. A 503 means opencode is not available right now, not that the run
// has no pending asks.
func (c *Client) RunPermissions(ctx context.Context, runID string) ([]PermissionRequest, error) {
	var out struct {
		Data []PermissionRequest `json:"data"`
	}
	path := "/api/runs/" + url.PathEscape(runID) + "/permissions"
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []PermissionRequest{}
	}
	return out.Data, nil
}

// ReplyRunPermission answers one pending ask of a run with PermissionOnce,
// PermissionAlways or PermissionReject. "always" also saves the tool
// policy for the run's project, daemon-side.
func (c *Client) ReplyRunPermission(ctx context.Context, runID, requestID, decision string) error {
	if err := validPermissionDecision(decision); err != nil {
		return err
	}
	body := map[string]string{"decision": decision}
	path := "/api/runs/" + url.PathEscape(runID) +
		"/permissions/" + url.PathEscape(requestID)
	return c.do(ctx, http.MethodPost, path, body, nil)
}

func validPermissionDecision(decision string) error {
	switch decision {
	case PermissionOnce, PermissionAlways, PermissionReject:
		return nil
	}
	return fmt.Errorf("decisión de permiso inválida: %q (vale once, always o reject)", decision)
}
