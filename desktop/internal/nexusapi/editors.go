package nexusapi

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// Model mirrors one entry of GET /api/models. The value stored on tasks,
// plans and steps is "provider_id/id", as the web UI sends it.
type Model struct {
	ID         string         `json:"id"`
	ModelID    string         `json:"model_id"`
	ProviderID string         `json:"provider_id"`
	Name       string         `json:"name"`
	Variants   []ModelVariant `json:"variants"`
	Context    int            `json:"context"`
	Input      []string       `json:"input"`
	Enabled    bool           `json:"enabled"`
}

type ModelVariant struct {
	ID string `json:"id"`
}

// Value is the model string the daemon stores and the runner resolves.
func (m Model) Value() string {
	if m.ProviderID == "" {
		return m.ID
	}
	return m.ProviderID + "/" + m.ID
}

// Skill mirrors one entry of GET /api/skills. Tasks and steps store skill IDs.
type Skill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
}

// SecretMeta mirrors the secret listings: names and scope only, never values.
// The daemon never serves a secret value, so neither does this client.
type SecretMeta struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Name      string    `json:"name"`
	Scope     string    `json:"scope"` // "project" | "global"
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Models lists the enabled opencode models. Without opencode the daemon
// answers 503, which surfaces as an APIError in Spanish.
func (c *Client) Models(ctx context.Context) ([]Model, error) {
	var out struct {
		Data []Model `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/models", nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []Model{}
	}
	return out.Data, nil
}

// Skills lists global skills plus the project's own when projectID is set.
func (c *Client) Skills(ctx context.Context, projectID string) ([]Skill, error) {
	path := "/api/skills"
	if projectID != "" {
		path += "?project_id=" + url.QueryEscape(projectID)
	}
	var out struct {
		Data []Skill `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []Skill{}
	}
	return out.Data, nil
}

// GlobalSecrets lists global secret names (GET /api/secrets).
func (c *Client) GlobalSecrets(ctx context.Context) ([]SecretMeta, error) {
	var out struct {
		Data []SecretMeta `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/secrets", nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []SecretMeta{}
	}
	return out.Data, nil
}

// ProjectSecrets lists the secret names a project can use: its own plus the
// globals, exactly as GET /api/projects/{id}/secrets serves them.
func (c *Client) ProjectSecrets(ctx context.Context, projectID string) ([]SecretMeta, error) {
	var out struct {
		Data          []SecretMeta `json:"data"`
		ProjectLoaded bool         `json:"project_loaded"`
	}
	path := "/api/projects/" + url.PathEscape(projectID) + "/secrets"
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []SecretMeta{}
	}
	return out.Data, nil
}

// TaskInput is the create/update shape of a task, matching the daemon's
// handlers and the web UI's TaskModal. DueAt is a calendar date at UTC
// midnight. PlanID "" means no plan (and clears it on update). Skills and
// Secrets hold names/IDs only.
//
// Daemon quirk, verified in updateTask: PATCH treats due_at null the same as
// absent, so an existing due date cannot be cleared through the API yet. The
// editor blocks that case instead of pretending it saved.
type TaskInput struct {
	ProjectID     string       `json:"project_id,omitempty"`
	Title         string       `json:"title"`
	Description   string       `json:"description"`
	Status        string       `json:"status"`
	Priority      int          `json:"priority"`
	DueAt         *time.Time   `json:"due_at"`
	PlanID        string       `json:"plan_id"`
	RepeatSeconds int          `json:"repeat_seconds"`
	Mode          string       `json:"mode"` // "plan" | "direct"
	DirectPrompt  string       `json:"direct_prompt"`
	Directory     string       `json:"directory"`
	Model         string       `json:"model"`
	Effort        string       `json:"effort"`
	Skills        []string     `json:"skills"`
	Secrets       []string     `json:"secrets"`
	Attachments   []Attachment `json:"attachments"`
}

func (in TaskInput) normalized() TaskInput {
	if in.Skills == nil {
		in.Skills = []string{}
	}
	if in.Secrets == nil {
		in.Secrets = []string{}
	}
	return in
}

// CreateTask creates a task (POST /api/tasks, 201 with the stored task).
func (c *Client) CreateTask(ctx context.Context, in TaskInput) (Task, error) {
	var out Task
	err := c.do(ctx, http.MethodPost, "/api/tasks", in.normalized(), &out)
	return out, err
}

// UpdateTask patches a task (PATCH /api/tasks/{id}). Every field is sent, so
// the editor's draft is the whole truth, like the web UI.
func (c *Client) UpdateTask(ctx context.Context, id string, in TaskInput) (Task, error) {
	var out Task
	in.ProjectID = "" // the daemon ignores it on update; don't pretend otherwise
	err := c.do(ctx, http.MethodPatch, "/api/tasks/"+url.PathEscape(id), in.normalized(), &out)
	return out, err
}

// DeleteTask deletes a task and its runs (DELETE /api/tasks/{id}, 204).
func (c *Client) DeleteTask(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/tasks/"+url.PathEscape(id), nil, nil)
}

// StepInput is one step of a plan save. ID "" creates a step; an existing ID
// keeps its identity. Position is assigned by the daemon from array order.
// The daemon silently drops steps with an empty title, so the editor
// requires one before saving.
type StepInput struct {
	ID        string   `json:"id"`
	Stage     string   `json:"stage"`
	Title     string   `json:"title"`
	Prompt    string   `json:"prompt"`
	Directory string   `json:"directory"`
	Model     string   `json:"model"`
	Effort    string   `json:"effort"`
	JevMode   string   `json:"jev_mode,omitempty"`
	Skills    []string `json:"skills"`
	Secrets   []string `json:"secrets"`
	Approval  bool     `json:"approval"`
}

// PlanInput is the create/update shape of a plan. Model and Effort are the
// plan defaults steps inherit when their own are empty. Steps is always
// sent in full: on update the daemon replaces the whole lane, and an empty
// array clears it.
type PlanInput struct {
	ProjectID   string      `json:"project_id,omitempty"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Enabled     *bool       `json:"enabled"`
	Model       *string     `json:"model"`
	Effort      *string     `json:"effort"`
	JevMode     *string     `json:"jev_mode"`
	Steps       []StepInput `json:"steps"`
}

func (in PlanInput) normalized() PlanInput {
	if in.Steps == nil {
		in.Steps = []StepInput{}
	}
	for i := range in.Steps {
		if in.Steps[i].Skills == nil {
			in.Steps[i].Skills = []string{}
		}
		if in.Steps[i].Secrets == nil {
			in.Steps[i].Secrets = []string{}
		}
	}
	return in
}

// CreatePlan creates a plan with its steps (POST /api/plans, 201).
func (c *Client) CreatePlan(ctx context.Context, in PlanInput) (Plan, error) {
	var out Plan
	err := c.do(ctx, http.MethodPost, "/api/plans", in.normalized(), &out)
	if out.Steps == nil {
		out.Steps = []Step{}
	}
	return out, err
}

// UpdatePlan saves a plan and replaces its steps (PATCH /api/plans/{id}).
// Run history keeps its own snapshot; editing never rewrites a past run.
func (c *Client) UpdatePlan(ctx context.Context, id string, in PlanInput) (Plan, error) {
	var out Plan
	in.ProjectID = ""
	err := c.do(ctx, http.MethodPatch, "/api/plans/"+url.PathEscape(id), in.normalized(), &out)
	if out.Steps == nil {
		out.Steps = []Step{}
	}
	return out, err
}

// DeletePlan deletes a plan, its runs and their sessions
// (DELETE /api/plans/{id}, 204).
func (c *Client) DeletePlan(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/plans/"+url.PathEscape(id), nil, nil)
}
