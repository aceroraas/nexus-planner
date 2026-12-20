package nexusapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// AssistantMessage mirrors one global assistant chat entry. Actions is the
// daemon's JSON-encoded action list, kept as text exactly as served.
type AssistantMessage struct {
	ID          string       `json:"id"`
	ProjectID   string       `json:"project_id"`
	Role        string       `json:"role"` // "user" | "assistant"
	Content     string       `json:"content"`
	Actions     string       `json:"actions"`
	Attachments []Attachment `json:"attachments,omitempty"`
	CreatedAt   time.Time    `json:"created_at"`
}

// AssistantAction is one entry of AssistantMessage.Actions once decoded.
type AssistantAction struct {
	Type    string `json:"type"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail"`
	Link    string `json:"link,omitempty"`
	RunID   string `json:"run_id,omitempty"`
	PlanID  string `json:"plan_id,omitempty"`
	TaskID  string `json:"task_id,omitempty"`
	Project string `json:"project_id,omitempty"`
}

// DecodedActions parses the actions JSON string; malformed or empty input
// yields no actions instead of failing the whole chat.
func (m AssistantMessage) DecodedActions() []AssistantAction {
	if strings.TrimSpace(m.Actions) == "" {
		return nil
	}
	var out []AssistantAction
	if err := json.Unmarshal([]byte(m.Actions), &out); err != nil {
		return nil
	}
	return out
}

// AssistantJob mirrors GET /api/assistant/global/job: the current or last
// background turn. Status is idle, running, completed or failed.
type AssistantJob struct {
	ID         string     `json:"id,omitempty"`
	Status     string     `json:"status"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Error      string     `json:"error,omitempty"`
}

func (j AssistantJob) Running() bool { return j.Status == "running" }

// PermissionRequest mirrors an opencode permission ask, as served by
// GET /api/assistant/global/permissions (and the per-run equivalent).
type PermissionRequest struct {
	ID             string                    `json:"id"`
	SessionID      string                    `json:"sessionID"`
	Action         string                    `json:"action"`
	Resources      []string                  `json:"resources"`
	Message        string                    `json:"message,omitempty"`
	Classification *PermissionClassification `json:"classification,omitempty"`
}

// Permission decisions accepted by the daemon.
const (
	PermissionOnce   = "once"
	PermissionAlways = "always"
	PermissionReject = "reject"
)

// GlobalAssistantMessages returns the global chat history, oldest first.
func (c *Client) GlobalAssistantMessages(ctx context.Context) ([]AssistantMessage, error) {
	var out struct {
		Data []AssistantMessage `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/assistant/global/messages", nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []AssistantMessage{}
	}
	return out.Data, nil
}

// PromptFile is one image attached to an assistant turn.
type PromptFile struct {
	URI  string `json:"uri"`
	Name string `json:"name,omitempty"`
}

// SendGlobalAssistant posts one message and returns the stored user message
// plus the background job that will produce the reply. The reply itself
// arrives later in the history; poll GlobalAssistantJob meanwhile. A 409
// means a turn is already running.
func (c *Client) SendGlobalAssistant(ctx context.Context, text string) (AssistantMessage, AssistantJob, error) {
	return c.SendGlobalAssistantWithFiles(ctx, text, nil)
}

func (c *Client) SendGlobalAssistantWithFiles(ctx context.Context, text string, files []PromptFile) (AssistantMessage, AssistantJob, error) {
	if files == nil {
		files = []PromptFile{}
	}
	body := map[string]any{
		"text":  text,
		"files": files,
		"context": map[string]string{
			"route": "/assistant",
			"title": "Asistente (desktop)",
		},
	}
	var out struct {
		User AssistantMessage `json:"user"`
		Job  AssistantJob     `json:"job"`
	}
	err := c.do(ctx, http.MethodPost, "/api/assistant/global/messages", body, &out)
	return out.User, out.Job, err
}

// ResendGlobalAssistant rewinds the chat/opencode turn at messageID and sends
// that user message again as a new background job.
func (c *Client) ResendGlobalAssistant(ctx context.Context, messageID string) (AssistantMessage, AssistantJob, error) {
	body := map[string]any{
		"context": map[string]string{
			"route": "/assistant",
			"title": "Asistente (desktop)",
		},
	}
	var out struct {
		User AssistantMessage `json:"user"`
		Job  AssistantJob     `json:"job"`
	}
	path := "/api/assistant/global/messages/" + url.PathEscape(messageID) + "/resend"
	err := c.do(ctx, http.MethodPost, path, body, &out)
	return out.User, out.Job, err
}

// UndoGlobalAssistant removes the user message at messageID and everything
// after it from the Nexus chat and rewinds opencode to before that turn.
func (c *Client) UndoGlobalAssistant(ctx context.Context, messageID string) error {
	path := "/api/assistant/global/messages/" + url.PathEscape(messageID) + "/undo"
	return c.do(ctx, http.MethodPost, path, map[string]any{}, nil)
}

// ClearGlobalAssistant deletes the history and resets the opencode session,
// conditionally on expectedLastID still being the newest message ("" for an
// empty chat). The daemon answers 409 while a turn is running or when the
// history changed since the person confirmed, deleting nothing.
func (c *Client) ClearGlobalAssistant(ctx context.Context, expectedLastID string) error {
	path := "/api/assistant/global/messages?expected_last_id=" + url.QueryEscape(expectedLastID)
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

func (c *Client) GlobalAssistantJob(ctx context.Context) (AssistantJob, error) {
	var out struct {
		Job AssistantJob `json:"job"`
	}
	err := c.do(ctx, http.MethodGet, "/api/assistant/global/job", nil, &out)
	return out.Job, err
}

func (c *Client) GlobalAssistantPermissions(ctx context.Context) ([]PermissionRequest, error) {
	var out struct {
		Data []PermissionRequest `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/assistant/global/permissions", nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []PermissionRequest{}
	}
	return out.Data, nil
}

// ReplyGlobalAssistantPermission answers one permission ask with
// PermissionOnce, PermissionAlways or PermissionReject.
func (c *Client) ReplyGlobalAssistantPermission(ctx context.Context, requestID, decision string) error {
	if err := validPermissionDecision(decision); err != nil {
		return err
	}
	body := map[string]string{"decision": decision}
	path := "/api/assistant/global/permissions/" + url.PathEscape(requestID)
	return c.do(ctx, http.MethodPost, path, body, nil)
}

// Presence tells the daemon whether this client window is visible and
// focused, so it does not duplicate assistant replies over Telegram while
// the person is looking at Nexus. Best effort: callers ignore failures.
func (c *Client) Presence(ctx context.Context, visible bool, clientID string) error {
	body := map[string]any{"visible": visible, "client_id": clientID}
	return c.do(ctx, http.MethodPost, "/api/presence", body, nil)
}
