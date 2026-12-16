// Package nexusapi is the desktop client's typed view of the nexusd HTTP API.
// It never imports the planner or runner: the daemon stays the source of truth.
package nexusapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Client is safe for concurrent use: Ajustes can reconfigure the
// connection while the poller and watcher are reading through it.
type Client struct {
	mu       sync.RWMutex
	baseURL  string
	username string
	password string
	http     *http.Client
}

type Health struct {
	Status  string    `json:"status"`
	Service string    `json:"service"`
	Version string    `json:"version,omitempty"`
	Time    time.Time `json:"time"`
}

// OpenCodeStatus mirrors GET /api/opencode/status.
type OpenCodeStatus struct {
	Running bool   `json:"running"`
	URL     string `json:"url"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

type Project struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Path        string    `json:"path"`
	Description string    `json:"description"`
	JevMode     string    `json:"jev_mode"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Attachment struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	MIME string `json:"mime"`
	Size int64  `json:"size"`
	Data string `json:"data,omitempty"`
}

type Task struct {
	ID            string       `json:"id"`
	ProjectID     string       `json:"project_id"`
	Title         string       `json:"title"`
	Description   string       `json:"description"`
	Status        string       `json:"status"`
	Priority      int          `json:"priority"`
	DueAt         *time.Time   `json:"due_at,omitempty"`
	PlanID        *string      `json:"plan_id,omitempty"`
	RepeatSeconds int          `json:"repeat_seconds"`
	NextRunAt     *time.Time   `json:"next_run_at,omitempty"`
	LastRunAt     *time.Time   `json:"last_run_at,omitempty"`
	Mode          string       `json:"mode"`
	DirectPrompt  string       `json:"direct_prompt"`
	Directory     string       `json:"directory"`
	Model         string       `json:"model"`
	Effort        string       `json:"effort"`
	Skills        []string     `json:"skills"`
	Secrets       []string     `json:"secrets"`
	Attachments   []Attachment `json:"attachments,omitempty"`
	CreatedAt     time.Time    `json:"created_at"`
	UpdatedAt     time.Time    `json:"updated_at"`
}

type Step struct {
	ID        string   `json:"id"`
	PlanID    string   `json:"plan_id"`
	Position  int      `json:"position"`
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

type Plan struct {
	ID            string     `json:"id"`
	ProjectID     string     `json:"project_id"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	Enabled       bool       `json:"enabled"`
	Model         string     `json:"model"`
	Effort        string     `json:"effort"`
	JevMode       string     `json:"jev_mode,omitempty"`
	Steps         []Step     `json:"steps"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	LastRunID     string     `json:"last_run_id,omitempty"`
	LastRunStatus string     `json:"last_run_status,omitempty"`
	LastRunAt     *time.Time `json:"last_run_at,omitempty"`
}

type JevDecision struct {
	ID                   string             `json:"id,omitempty"`
	Mode                 string             `json:"mode,omitempty"`
	Question             string             `json:"question"`
	Options              map[string]string  `json:"options,omitempty"`
	Choice               string             `json:"choice,omitempty"`
	Probability          float64            `json:"probability,omitempty"`
	Probabilities        map[string]float64 `json:"probabilities,omitempty"`
	Threshold            float64            `json:"threshold"`
	ThresholdMet         bool               `json:"threshold_met"`
	WouldAction          string             `json:"would_action,omitempty"`
	Applied              bool               `json:"applied"`
	SkippedReason        string             `json:"skipped_reason,omitempty"`
	Fallback             bool               `json:"fallback"`
	FallbackReason       string             `json:"fallback_reason,omitempty"`
	Model                string             `json:"model,omitempty"`
	ModelUsed            string             `json:"model_used,omitempty"`
	InputTokens          int                `json:"input_tokens,omitempty"`
	OutputTokens         int                `json:"output_tokens,omitempty"`
	CostUSD              float64            `json:"cost_usd,omitempty"`
	LatencyMS            int                `json:"latency_ms,omitempty"`
	CreatedAt            time.Time          `json:"created_at"`
	FailureClass         string             `json:"failure_class,omitempty"`
	FailureProbability   float64            `json:"failure_probability,omitempty"`
	FailureThresholdMet  bool               `json:"failure_threshold_met,omitempty"`
	FailureOutcome       string             `json:"failure_outcome,omitempty"`
	FailureOutcomeSource string             `json:"failure_outcome_source,omitempty"`
	FailureLabeledAt     *time.Time         `json:"failure_labeled_at,omitempty"`
	FailureDamaging      bool               `json:"failure_damaging,omitempty"`
	Attempt              int                `json:"attempt,omitempty"`
	CacheReadTokens      int                `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens     int                `json:"cache_write_tokens,omitempty"`
	RetryOutcome         string             `json:"retry_outcome,omitempty"`
	HumanDecision        string             `json:"human_decision,omitempty"`
	WaitMS               int                `json:"wait_ms,omitempty"`
	Outcome              string             `json:"outcome,omitempty"`
	OutcomeSource        string             `json:"outcome_source,omitempty"`
	LabeledAt            *time.Time         `json:"labeled_at,omitempty"`
	OutcomeNote          string             `json:"outcome_note,omitempty"`
	Damaging             bool               `json:"damaging,omitempty"`
}

type RunStep struct {
	ID                    string                  `json:"id"`
	RunID                 string                  `json:"run_id"`
	StepID                string                  `json:"step_id"`
	Position              int                     `json:"position"`
	Stage                 string                  `json:"stage"`
	Title                 string                  `json:"title"`
	Prompt                string                  `json:"prompt"`
	Directory             string                  `json:"directory"`
	Model                 string                  `json:"model"`
	Effort                string                  `json:"effort"`
	JevMode               string                  `json:"jev_mode,omitempty"`
	Skills                []string                `json:"skills"`
	Secrets               []string                `json:"secrets"`
	Approval              bool                    `json:"approval"`
	ModelUsed             string                  `json:"model_used,omitempty"`
	Status                string                  `json:"status"`
	SessionID             string                  `json:"session_id,omitempty"`
	Output                string                  `json:"output,omitempty"`
	Error                 string                  `json:"error,omitempty"`
	InputTokens           int                     `json:"input_tokens"`
	OutputTokens          int                     `json:"output_tokens"`
	CacheReadTokens       int                     `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens      int                     `json:"cache_write_tokens,omitempty"`
	ReasoningTokens       int                     `json:"reasoning_tokens,omitempty"`
	CostUSD               float64                 `json:"cost_usd"`
	PriorCacheReadTokens  int                     `json:"prior_cache_read_tokens,omitempty"`
	PriorCacheWriteTokens int                     `json:"prior_cache_write_tokens,omitempty"`
	PriorReasoningTokens  int                     `json:"prior_reasoning_tokens,omitempty"`
	Attempt               int                     `json:"attempt,omitempty"`
	HumanWaitMS           int                     `json:"human_wait_ms,omitempty"`
	PermissionWaitMS      int                     `json:"permission_wait_ms,omitempty"`
	StartedAt             *time.Time              `json:"started_at,omitempty"`
	FinishedAt            *time.Time              `json:"finished_at,omitempty"`
	JevDecision           *JevDecision            `json:"jev_decision,omitempty"`
	JevDecisions          []JevDecision           `json:"jev_decisions,omitempty"`
	JevRouting            *JevRouting             `json:"jev_routing,omitempty"`
	JevPermissions        []JevPermissionDecision `json:"jev_permissions,omitempty"`
}

type Run struct {
	ID          string       `json:"id"`
	PlanID      string       `json:"plan_id"`
	Title       string       `json:"title"`
	TaskID      *string      `json:"task_id,omitempty"`
	Status      string       `json:"status"`
	Trigger     string       `json:"trigger"`
	Error       string       `json:"error,omitempty"`
	StartedAt   time.Time    `json:"started_at"`
	FinishedAt  *time.Time   `json:"finished_at,omitempty"`
	Steps       []RunStep    `json:"steps"`
	JevAnalysis *JevAnalysis `json:"jev_analysis,omitempty"`
}

// ProjectBrief mirrors POST /api/projects/analyze: the daemon's deterministic
// folder analysis (manifests and docs only, never secrets).
type ProjectBrief struct {
	Name        string   `json:"name,omitempty"`
	Description string   `json:"description"`
	Stack       []string `json:"stack,omitempty"`
	KeyDirs     []string `json:"key_dirs,omitempty"`
	Commands    []string `json:"commands,omitempty"`
}

// ProjectDetail mirrors GET /api/projects/{id}: project, tasks and plans in
// one response, exactly as the daemon serves them.
type ProjectDetail struct {
	Project Project `json:"project"`
	Tasks   []Task  `json:"tasks"`
	Plans   []Plan  `json:"plans"`
}

type APIError struct {
	Status int
	Detail string
}

func (e *APIError) Error() string {
	switch e.Status {
	case http.StatusUnauthorized:
		return "nexusd rechazó la autenticación: revisá usuario y password en Ajustes (o NEXUS_AUTH_USER/NEXUS_AUTH_PASSWORD)"
	case http.StatusNotFound:
		if e.Detail != "" {
			return "no encontrado en nexusd: " + e.Detail
		}
		return "no encontrado en nexusd"
	case http.StatusServiceUnavailable:
		if e.Detail != "" {
			return "servicio no disponible: " + e.Detail
		}
		return "servicio no disponible en nexusd"
	}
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

func (c *Client) BaseURL() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.baseURL
}

func (c *Client) Username() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.username
}

// Configure swaps the connection (URL and credentials) in place, so every
// goroutine already holding the client sees the new settings.
func (c *Client) Configure(baseURL, username, password string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	c.username = username
	c.password = password
}

func (c *Client) WithHTTP(client *http.Client) *Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.http = client
	return c
}

func (c *Client) Shutdown(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/api/system/shutdown", nil, nil)
}

func (c *Client) Health(ctx context.Context) (Health, error) {
	var out Health
	err := c.do(ctx, http.MethodGet, "/api/health", nil, &out)
	return out, err
}

func (c *Client) OpenCodeStatus(ctx context.Context) (OpenCodeStatus, error) {
	var out OpenCodeStatus
	err := c.do(ctx, http.MethodGet, "/api/opencode/status", nil, &out)
	return out, err
}

func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	var out struct {
		Data []Project `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/projects", nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []Project{}
	}
	return out.Data, nil
}

// UpdateProject changes the project's name/path? The daemon's PATCH only
// accepts name and description; path stays as registered.
func (c *Client) UpdateProject(ctx context.Context, id, name, description string) (Project, error) {
	var out Project
	body := map[string]string{"name": name, "description": description}
	err := c.do(ctx, http.MethodPatch, "/api/projects/"+url.PathEscape(id), body, &out)
	return out, err
}

// UpdateProjectJevMode sets the project-level Decisiones con Jev mode
// (PATCH /api/projects/{id}, jev_mode: off|shadow|on).
func (c *Client) UpdateProjectJevMode(ctx context.Context, id, mode string) (Project, error) {
	var out Project
	body := map[string]string{"jev_mode": strings.TrimSpace(mode)}
	err := c.do(ctx, http.MethodPatch, "/api/projects/"+url.PathEscape(id), body, &out)
	return out, err
}

// AnalyzeProject asks the daemon to analyze a folder and draft its brief.
func (c *Client) AnalyzeProject(ctx context.Context, path string) (ProjectBrief, error) {
	var out ProjectBrief
	err := c.do(ctx, http.MethodPost, "/api/projects/analyze", map[string]string{"path": path}, &out)
	return out, err
}

// CreateProject registers a folder as a project with its brief.
func (c *Client) CreateProject(ctx context.Context, name, path, description string) (Project, error) {
	var out Project
	body := map[string]string{"name": name, "path": path, "description": description}
	err := c.do(ctx, http.MethodPost, "/api/projects", body, &out)
	return out, err
}

func (c *Client) Project(ctx context.Context, id string) (ProjectDetail, error) {
	var out ProjectDetail
	err := c.do(ctx, http.MethodGet, "/api/projects/"+url.PathEscape(id), nil, &out)
	if out.Tasks == nil {
		out.Tasks = []Task{}
	}
	if out.Plans == nil {
		out.Plans = []Plan{}
	}
	return out, err
}

func (c *Client) Tasks(ctx context.Context, projectID string) ([]Task, error) {
	var out struct {
		Data []Task `json:"data"`
	}
	path := "/api/tasks?project_id=" + url.QueryEscape(projectID)
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []Task{}
	}
	return out.Data, nil
}

func (c *Client) ProjectRuns(ctx context.Context, projectID string) ([]Run, error) {
	var out struct {
		Data []Run `json:"data"`
	}
	path := "/api/projects/" + url.PathEscape(projectID) + "/runs"
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Data == nil {
		out.Data = []Run{}
	}
	return out.Data, nil
}

func (c *Client) Plan(ctx context.Context, id string) (Plan, error) {
	var out Plan
	err := c.do(ctx, http.MethodGet, "/api/plans/"+url.PathEscape(id), nil, &out)
	if out.Steps == nil {
		out.Steps = []Step{}
	}
	return out, err
}

func (c *Client) Run(ctx context.Context, id string) (Run, error) {
	var out Run
	err := c.do(ctx, http.MethodGet, "/api/runs/"+url.PathEscape(id), nil, &out)
	if out.Steps == nil {
		out.Steps = []RunStep{}
	}
	return out, err
}

// RunPlan starts a plan run. taskID may be empty for a manual run.
func (c *Client) RunPlan(ctx context.Context, planID, taskID string) (Run, error) {
	body := map[string]string{"trigger": "desktop"}
	if taskID != "" {
		body["task_id"] = taskID
	}
	var out Run
	err := c.do(ctx, http.MethodPost, "/api/plans/"+url.PathEscape(planID)+"/run", body, &out)
	return out, err
}

// RunTask starts a task, with its plan or as a direct run, as the daemon decides.
func (c *Client) RunTask(ctx context.Context, taskID string) (Run, error) {
	var out Run
	err := c.do(ctx, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/run", map[string]string{}, &out)
	return out, err
}

func (c *Client) CancelRun(ctx context.Context, runID string) error {
	return c.do(ctx, http.MethodPost, "/api/runs/"+url.PathEscape(runID)+"/cancel", map[string]string{}, nil)
}

// RetryRun retries a run, optionally from a specific step (empty lets the
// daemon decide where to resume).
func (c *Client) RetryRun(ctx context.Context, runID, stepID string) (Run, error) {
	var out Run
	body := map[string]string{"step_id": stepID}
	err := c.do(ctx, http.MethodPost, "/api/runs/"+url.PathEscape(runID)+"/retry", body, &out)
	return out, err
}

// ApproveStep answers a human approval gate: true approves, false rejects.
func (c *Client) ApproveStep(ctx context.Context, runID, stepID string, approved bool) error {
	body := map[string]bool{"approved": approved}
	path := "/api/runs/" + url.PathEscape(runID) + "/steps/" + url.PathEscape(stepID) + "/approval"
	return c.do(ctx, http.MethodPost, path, body, nil)
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	c.mu.RLock()
	baseURL, username, password, httpClient := c.baseURL, c.username, c.password, c.http
	c.mu.RUnlock()
	if baseURL == "" {
		return fmt.Errorf("falta la URL de nexusd: configurala en Ajustes o con NEXUS_URL")
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if username != "" || password != "" {
		req.SetBasicAuth(username, password)
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("no pude conectar con nexusd en %s: %w", baseURL, err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return &APIError{Status: res.StatusCode, Detail: errorDetail(res.Body)}
	}
	if out == nil || res.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return nil
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("respuesta inválida de nexusd: %w", err)
	}
	return nil
}

// errorDetail reads the daemon's {"error": ..., "detail": ...} shape, falling
// back to the raw body for anything else.
func errorDetail(body io.Reader) string {
	raw, _ := io.ReadAll(io.LimitReader(body, 8<<10))
	var parsed struct {
		Error  string `json:"error"`
		Detail string `json:"detail"`
	}
	if json.Unmarshal(raw, &parsed) == nil && (parsed.Error != "" || parsed.Detail != "") {
		if parsed.Detail != "" && parsed.Error != "" {
			return parsed.Error + " — " + parsed.Detail
		}
		return parsed.Error + parsed.Detail
	}
	return strings.TrimSpace(string(raw))
}
