package nexusapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// P1 entrega 2: Telegram global, alertas por proyecto, canales legacy,
// automatizaciones de opencode y disparadores de Nexus. Formas verificadas
// contra los handlers del daemon (internal/api/server.go), los tipos de
// internal/planner e internal/opencode, el bot (internal/telegram/bot.go)
// y la web (ChannelsPage y las tabs telegram/automations/triggers de
// ProjectPage).
//
// El token de un bot nunca sale del daemon: las vistas solo traen
// token_set. Este cliente puede enviar un token nuevo (crear o rotar),
// pero no existe forma de leer el guardado.

// TelegramChannel mirrors one entry of GET /api/telegram/channels: a
// global bot. The daemon's bot polls only these channels (the enabled
// ones); project channels below are legacy and nothing polls them.
type TelegramChannel struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	TokenSet  bool      `json:"token_set"`
	ChatID    string    `json:"chat_id"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
}

// TelegramChannels lists the global bots (GET /api/telegram/channels).
func (c *Client) TelegramChannels(ctx context.Context) ([]TelegramChannel, error) {
	var out struct {
		Data []TelegramChannel `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/telegram/channels", nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []TelegramChannel{}
	}
	return out.Data, nil
}

// CreateTelegramChannel registers a global bot
// (POST /api/telegram/channels). The token is required by the daemon;
// chatID may be empty: the first message the bot receives binds the chat.
func (c *Client) CreateTelegramChannel(ctx context.Context, name, token, chatID string, enabled bool) (TelegramChannel, error) {
	var out TelegramChannel
	body := map[string]any{
		"name":    strings.TrimSpace(name),
		"token":   strings.TrimSpace(token),
		"chat_id": strings.TrimSpace(chatID),
		"enabled": enabled,
	}
	err := c.do(ctx, http.MethodPost, "/api/telegram/channels", body, &out)
	return out, err
}

// TelegramChannelPatch is a partial update for
// PATCH /api/telegram/channels/{id}: only the non-nil fields are sent.
// The daemon ignores an empty token (keeps the stored one) and an empty
// name (keeps the previous one); an empty chat_id is applied, which
// unbinds the chat so the next message rebinds it.
type TelegramChannelPatch struct {
	Name    *string `json:"name,omitempty"`
	Token   *string `json:"token,omitempty"`
	ChatID  *string `json:"chat_id,omitempty"`
	Enabled *bool   `json:"enabled,omitempty"`
}

// UpdateTelegramChannel applies a partial update to a global bot.
func (c *Client) UpdateTelegramChannel(ctx context.Context, id string, patch TelegramChannelPatch) (TelegramChannel, error) {
	var out TelegramChannel
	path := "/api/telegram/channels/" + url.PathEscape(id)
	err := c.do(ctx, http.MethodPatch, path, patch, &out)
	return out, err
}

// DeleteTelegramChannel removes a global bot
// (DELETE /api/telegram/channels/{id}, 204).
func (c *Client) DeleteTelegramChannel(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/telegram/channels/"+url.PathEscape(id), nil, nil)
}

// ProjectTelegram mirrors GET/PUT /api/projects/{id}/telegram: where a
// project sends its alerts. With no row stored, the daemon answers its
// defaults: enabled, global chat, and every notification on.
type ProjectTelegram struct {
	ProjectID      string `json:"project_id"`
	Enabled        bool   `json:"enabled"`
	ChatID         string `json:"chat_id"`
	UseGlobalChat  bool   `json:"use_global_chat"`
	NotifySuccess  bool   `json:"notify_success"`
	NotifyFailure  bool   `json:"notify_failure"`
	NotifyApproval bool   `json:"notify_approval"`
	NotifyProgress bool   `json:"notify_progress"`
}

// ProjectTelegramSettings reads a project's alert settings.
func (c *Client) ProjectTelegramSettings(ctx context.Context, projectID string) (ProjectTelegram, error) {
	var out ProjectTelegram
	path := "/api/projects/" + url.PathEscape(projectID) + "/telegram"
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

// SetProjectTelegramSettings saves a project's alert settings
// (PUT /api/projects/{id}/telegram, full replace like the web panel).
func (c *Client) SetProjectTelegramSettings(ctx context.Context, projectID string, settings ProjectTelegram) (ProjectTelegram, error) {
	var out ProjectTelegram
	body := map[string]any{
		"enabled":         settings.Enabled,
		"chat_id":         strings.TrimSpace(settings.ChatID),
		"use_global_chat": settings.UseGlobalChat,
		"notify_success":  settings.NotifySuccess,
		"notify_failure":  settings.NotifyFailure,
		"notify_approval": settings.NotifyApproval,
		"notify_progress": settings.NotifyProgress,
	}
	path := "/api/projects/" + url.PathEscape(projectID) + "/telegram"
	err := c.do(ctx, http.MethodPut, path, body, &out)
	return out, err
}

// LegacyChannel mirrors one entry of GET /api/projects/{id}/channels:
// the old per-project Telegram channels. The current bot only polls the
// global channels, so these neither receive nor send anything; they are
// listed so they can be recognized and cleaned up, never as working
// configuration.
type LegacyChannel struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Kind      string    `json:"kind"`
	TokenSet  bool      `json:"token_set"`
	ChatID    string    `json:"chat_id"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
}

// ProjectLegacyChannels lists a project's legacy channels.
func (c *Client) ProjectLegacyChannels(ctx context.Context, projectID string) ([]LegacyChannel, error) {
	var out struct {
		Data []LegacyChannel `json:"data"`
	}
	path := "/api/projects/" + url.PathEscape(projectID) + "/channels"
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []LegacyChannel{}
	}
	return out.Data, nil
}

// DeleteLegacyChannel removes one legacy channel
// (DELETE /api/channels/{id}, 204). There is deliberately no create or
// edit here: offering to configure something that does not run would be
// a lie; deletion is the honest action.
func (c *Client) DeleteLegacyChannel(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/channels/"+url.PathEscape(id), nil, nil)
}

// AutomationTrigger is the schedule opencode reports for an automation,
// as the web UI reads it. opencode passes it through as free-form JSON,
// so decoding is tolerant: an unexpected shape yields an empty trigger
// instead of failing the whole list.
type AutomationTrigger struct {
	Type  string `json:"type,omitempty"`
	Every string `json:"every,omitempty"`
	Cron  string `json:"cron,omitempty"`
	At    string `json:"at,omitempty"`
}

func (t *AutomationTrigger) UnmarshalJSON(raw []byte) error {
	type plain AutomationTrigger
	var decoded plain
	if err := json.Unmarshal(raw, &decoded); err != nil {
		*t = AutomationTrigger{}
		return nil
	}
	*t = AutomationTrigger(decoded)
	return nil
}

// AutomationAction is what an automation runs, as the web UI reads it.
type AutomationAction struct {
	Type   string `json:"type,omitempty"`
	Prompt string `json:"prompt,omitempty"`
}

func (a *AutomationAction) UnmarshalJSON(raw []byte) error {
	type plain AutomationAction
	var decoded plain
	if err := json.Unmarshal(raw, &decoded); err != nil {
		*a = AutomationAction{}
		return nil
	}
	*a = AutomationAction(decoded)
	return nil
}

// Automation mirrors one entry of GET /api/projects/{id}/automations:
// a routine opencode itself runs for the project. NextDueAt and
// LastRunAt are epoch milliseconds, as the web UI treats them.
type Automation struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Directory   string             `json:"directory"`
	Status      string             `json:"status"` // "active" | "paused" | …
	NextDueAt   float64            `json:"nextDueAt"`
	RunCount    int                `json:"runCount"`
	LastRunAt   float64            `json:"lastRunAt"`
	LastOutcome string             `json:"lastOutcome"`
	LastOutput  string             `json:"lastOutput"`
	Running     bool               `json:"running"`
	Trigger     *AutomationTrigger `json:"trigger"`
	Action      *AutomationAction  `json:"action"`
}

// AutomationsResult is GET /api/projects/{id}/automations. Available is
// false (with Detail) when the installed opencode does not expose
// automations; the daemon still answers 200 with an empty list. Without
// opencode at all the daemon answers 503, which surfaces as an error.
type AutomationsResult struct {
	Data      []Automation
	Available bool
	Detail    string
}

// ProjectAutomations lists a project's opencode automations.
func (c *Client) ProjectAutomations(ctx context.Context, projectID string) (AutomationsResult, error) {
	var out struct {
		Data      []Automation `json:"data"`
		Available *bool        `json:"available"`
		Detail    string       `json:"detail"`
	}
	path := "/api/projects/" + url.PathEscape(projectID) + "/automations"
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return AutomationsResult{}, err
	}
	result := AutomationsResult{Data: out.Data, Available: true, Detail: out.Detail}
	if out.Available != nil {
		result.Available = *out.Available
	}
	if result.Data == nil {
		result.Data = []Automation{}
	}
	return result, nil
}

// AutomationControl pauses, resumes or runs one automation now
// (POST /api/automations/{id}/pause|resume|run). Creating and editing
// automations stays in opencode; the API offers no such endpoint.
func (c *Client) AutomationControl(ctx context.Context, id, action string) error {
	switch action {
	case "pause", "resume", "run":
	default:
		return fmt.Errorf("acción de automatización inválida: %q (pause, resume o run)", action)
	}
	path := "/api/automations/" + url.PathEscape(id) + "/" + action
	return c.do(ctx, http.MethodPost, path, map[string]any{}, nil)
}

// Trigger mirrors one entry of GET /api/projects/{id}/triggers: a Nexus
// interval or webhook that starts a plan or a direct task. WebhookURL is
// the daemon-relative path ("/api/hooks/<token>"); the token inside it
// is a secret, like the web UI treats it.
type Trigger struct {
	ID              string     `json:"id"`
	ProjectID       string     `json:"project_id"`
	Name            string     `json:"name"`
	Kind            string     `json:"kind"` // "interval" | "webhook"
	PlanID          *string    `json:"plan_id,omitempty"`
	TaskID          *string    `json:"task_id,omitempty"`
	IntervalSeconds int        `json:"interval_seconds"`
	Enabled         bool       `json:"enabled"`
	NextRunAt       *time.Time `json:"next_run_at,omitempty"`
	LastRunAt       *time.Time `json:"last_run_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	WebhookURL      string     `json:"webhook_url,omitempty"`
}

// ProjectTriggers lists a project's Nexus triggers.
func (c *Client) ProjectTriggers(ctx context.Context, projectID string) ([]Trigger, error) {
	var out struct {
		Data []Trigger `json:"data"`
	}
	path := "/api/projects/" + url.PathEscape(projectID) + "/triggers"
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []Trigger{}
	}
	return out.Data, nil
}

// CreateTrigger registers an interval or webhook trigger
// (POST /api/projects/{id}/triggers). Exactly one of planID/taskID names
// the target; intervalSeconds applies to interval triggers (daemon
// minimum: 5). The create response carries webhook_url beside the
// trigger, not inside it; it is merged here so callers see one shape.
func (c *Client) CreateTrigger(ctx context.Context, projectID, name, kind, planID, taskID string, intervalSeconds int) (Trigger, error) {
	body := map[string]any{"name": strings.TrimSpace(name), "kind": kind}
	if planID != "" {
		body["plan_id"] = planID
	}
	if taskID != "" {
		body["task_id"] = taskID
	}
	if kind == "interval" {
		body["interval_seconds"] = intervalSeconds
	}
	var out struct {
		Trigger    Trigger `json:"trigger"`
		WebhookURL string  `json:"webhook_url"`
	}
	path := "/api/projects/" + url.PathEscape(projectID) + "/triggers"
	if err := c.do(ctx, http.MethodPost, path, body, &out); err != nil {
		return Trigger{}, err
	}
	if out.Trigger.WebhookURL == "" {
		out.Trigger.WebhookURL = out.WebhookURL
	}
	return out.Trigger, nil
}

// SetTriggerEnabled pauses or resumes a trigger
// (PATCH /api/triggers/{id} with {"enabled": …}: the only edit the API
// supports; name, kind, target and interval are fixed at creation).
func (c *Client) SetTriggerEnabled(ctx context.Context, id string, enabled bool) error {
	path := "/api/triggers/" + url.PathEscape(id)
	return c.do(ctx, http.MethodPatch, path, map[string]bool{"enabled": enabled}, nil)
}

// DeleteTrigger removes a trigger (DELETE /api/triggers/{id}, 204).
func (c *Client) DeleteTrigger(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/triggers/"+url.PathEscape(id), nil, nil)
}
