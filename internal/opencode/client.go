// Package opencode is the small HTTP client Nexus Planner uses to drive the
// local opencode server: sessions, prompts, waits and message reads. It never
// reimplements the agent runtime; opencode owns the tools and the model loop.
package opencode

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	URL      string
	Password string
	Port     int
	Binary   string
	Logger   *slog.Logger
}

type Manager struct {
	cfg    Config
	url    string
	pass   string
	client *Client
	cmd    *exec.Cmd
	logger *slog.Logger
}

func NewManager(cfg Config) *Manager {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Manager{cfg: cfg, logger: cfg.Logger}
}

// Start connects to a configured server or spawns a private `opencode serve`.
func (m *Manager) Start(ctx context.Context) error {
	if strings.TrimSpace(m.cfg.URL) != "" {
		m.url = strings.TrimRight(strings.TrimSpace(m.cfg.URL), "/")
		m.pass = m.cfg.Password
		m.client = NewClient(m.url, m.pass)
		return m.waitReady(ctx, 15*time.Second)
	}

	pass := m.cfg.Password
	if pass == "" {
		var b [24]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		pass = hex.EncodeToString(b[:])
	}
	binary := m.cfg.Binary
	if binary == "" {
		binary = "opencode"
	}
	if _, err := exec.LookPath(binary); err != nil {
		return fmt.Errorf("opencode binary not found: %w", err)
	}

	port := m.cfg.Port
	if port <= 0 {
		port = 4098
	}
	for attempt := 0; attempt < 20; attempt++ {
		if portFree(port) {
			break
		}
		port++
	}
	m.url = fmt.Sprintf("http://127.0.0.1:%d", port)
	m.pass = pass
	m.client = NewClient(m.url, pass)

	cmd := Command(binary, "serve", "--hostname", "127.0.0.1", "--port", strconv.Itoa(port))
	cmd.Env = append(os.Environ(), "OPENCODE_SERVER_PASSWORD="+pass)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	configureProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start opencode serve: %w", err)
	}
	m.cmd = cmd
	m.logger.Info("opencode.started", "url", m.url, "pid", cmd.Process.Pid)
	if err := m.waitReady(ctx, 30*time.Second); err != nil {
		_ = m.Stop()
		return err
	}
	return nil
}

func portFree(port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func (m *Manager) waitReady(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		callCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		_, err := m.client.Info(callCtx)
		cancel()
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(350 * time.Millisecond):
		}
	}
	return errors.New("opencode server did not answer /api/info")
}

func (m *Manager) Stop() error {
	if m.cmd == nil || m.cmd.Process == nil {
		return nil
	}
	return stopProcess(m.cmd)
}

func (m *Manager) Client() *Client { return m.client }
func (m *Manager) URL() string     { return m.url }
func (m *Manager) Binary() string  { return m.cfg.Binary }

type Status struct {
	Running bool   `json:"running"`
	URL     string `json:"url"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (m *Manager) Status(ctx context.Context) Status {
	st := Status{URL: m.url}
	if m.client == nil {
		st.Error = ErrUnavailable.Error()
		return st
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	info, err := m.client.Info(callCtx)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	st.Running = true
	st.Version = info.Version
	return st
}

// ---- client ----

// ErrUnavailable is returned when Nexus has no opencode client to call:
// the binary was not found, the private server never started, or no server
// URL was configured. Nexus requires opencode to execute anything; callers
// must surface this as a controlled failure (a failed run, a 503), never as
// a panic. A nil *Client is a valid representation of this state, which is
// why every method funnels through do and do guards the nil receiver.
var ErrUnavailable = errors.New("opencode no disponible: instalá opencode o configurá NEXUS_OPENCODE_URL y reiniciá Nexus")

// HTTPError is returned by do for non-2xx responses. It keeps the historical
// error text format while exposing the status code so callers can distinguish
// a definitive rejection (4xx, excluding timeouts/rate limits) from an
// ambiguous delivery failure (5xx, network, timeout or unavailable).
type HTTPError struct {
	Method     string
	Path       string
	StatusCode int
	Detail     string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("opencode %s %s: HTTP %d: %s", e.Method, e.Path, e.StatusCode, e.Detail)
}

// HTTPStatus returns the HTTP status code carried by err, if any.
func HTTPStatus(err error) (int, bool) {
	if err == nil {
		return 0, false
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode, true
	}
	// Legacy "HTTP <code>" text form fakes and wrapped errors use.
	msg := strings.ToLower(err.Error())
	if idx := strings.Index(msg, "http "); idx >= 0 {
		rest := msg[idx+5:]
		code, digits := 0, 0
		for digits < len(rest) && rest[digits] >= '0' && rest[digits] <= '9' {
			code = code*10 + int(rest[digits]-'0')
			digits++
		}
		if digits > 0 {
			return code, true
		}
	}
	return 0, false
}

// IsDefinitivePermissionError reports whether a permission reply error proves
// opencode rejected the request without applying it (a 4xx other than 408/429).
// Timeouts, transport failures, 5xx and ErrUnavailable are ambiguous: the reply
// may already have been applied, so callers must preserve the trace and claim.
func IsDefinitivePermissionError(err error) bool {
	if err == nil {
		return false
	}
	status, ok := HTTPStatus(err)
	if !ok {
		// Timeouts, transport failures, unavailable clients and any other
		// non-HTTP error cannot prove opencode ignored the reply.
		return false
	}
	return status >= 400 && status < 500 && status != http.StatusRequestTimeout && status != http.StatusTooManyRequests
}

type Client struct {
	baseURL string
	pass    string
	http    *http.Client
}

func NewClient(baseURL, password string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		pass:    password,
		http:    &http.Client{},
	}
}

type Info struct {
	Version string   `json:"version"`
	URLs    []string `json:"urls"`
}

type Model struct {
	ID           string         `json:"id"`
	ModelID      string         `json:"modelID"`
	ProviderID   string         `json:"providerID"`
	Name         string         `json:"name"`
	Type         string         `json:"type"`
	Variants     []ModelVariant `json:"variants"`
	Enabled      bool           `json:"enabled"`
	Status       string         `json:"status"`
	Capabilities struct {
		Tools bool     `json:"tools"`
		Input []string `json:"input"`
	} `json:"capabilities"`
	Limit struct {
		Context int `json:"context"`
		Output  int `json:"output"`
	} `json:"limit"`
}

type ModelVariant struct {
	ID string `json:"id"`
}

type Project struct {
	ID        string `json:"id"`
	Canonical string `json:"canonical"`
	VCS       string `json:"vcs"`
	Time      struct {
		Created float64 `json:"created"`
		Updated float64 `json:"updated"`
		Active  float64 `json:"active"`
	} `json:"time"`
}

type Skill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
}

type Automation struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Directory   string  `json:"directory"`
	Status      string  `json:"status"`
	NextDueAt   float64 `json:"nextDueAt"`
	RunCount    int     `json:"runCount"`
	LastRunAt   float64 `json:"lastRunAt"`
	LastOutcome string  `json:"lastOutcome"`
	LastOutput  string  `json:"lastOutput"`
	Running     bool    `json:"running"`
	Trigger     any     `json:"trigger"`
	Action      any     `json:"action"`
}

func (c *Client) Automations(ctx context.Context, directory string) ([]Automation, error) {
	path := "/api/experimental/automation"
	if strings.TrimSpace(directory) != "" {
		path += "?directory=" + url.QueryEscape(directory)
	}
	var resp struct {
		Data []Automation `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, path, nil, &resp)
	return resp.Data, err
}

func (c *Client) AutomationControl(ctx context.Context, id, action string) error {
	return c.do(ctx, http.MethodPost, "/api/experimental/automation/"+id+"/"+action, nil, nil)
}

type MCP struct {
	Name          string `json:"name"`
	IntegrationID string `json:"integrationID"`
	Status        struct {
		Status string `json:"status"`
		Detail string `json:"detail"`
	} `json:"status"`
}

func (c *Client) MCPs(ctx context.Context, directory string) ([]MCP, error) {
	path := "/api/mcp"
	if strings.TrimSpace(directory) != "" {
		path += "?location%5Bdirectory%5D=" + url.QueryEscape(directory)
	}
	var resp struct {
		Data []MCP `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, path, nil, &resp)
	return resp.Data, err
}

type EnvSecret struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Scope     string  `json:"scope"`
	ProjectID string  `json:"projectID"`
	Created   float64 `json:"timeCreated"`
	Updated   float64 `json:"timeUpdated"`
}

func (c *Client) Pair(ctx context.Context) (string, error) {
	var resp struct {
		Code string `json:"code"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/pair", nil, &resp); err != nil {
		return "", err
	}
	return resp.Code, nil
}

func (c *Client) Info(ctx context.Context) (Info, error) {
	var out Info
	err := c.do(ctx, http.MethodGet, "/api/info", nil, &out)
	return out, err
}

func (c *Client) Models(ctx context.Context) ([]Model, error) {
	var resp struct {
		Data []Model `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/api/model", nil, &resp)
	return resp.Data, err
}

// Projects lists the folders opencode knows about in this server instance.
func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	var out []Project
	err := c.do(ctx, http.MethodGet, "/api/project", nil, &out)
	return out, err
}

// Skills lists the skills available in one location (empty = server default).
func (c *Client) Skills(ctx context.Context, directory string) ([]Skill, error) {
	path := "/api/skill"
	if strings.TrimSpace(directory) != "" {
		path += "?location%5Bdirectory%5D=" + url.QueryEscape(directory)
	}
	var resp struct {
		Data []Skill `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, path, nil, &resp)
	return resp.Data, err
}

func (c *Client) ProjectForPath(ctx context.Context, path string) (Project, bool) {
	projects, err := c.Projects(ctx)
	if err != nil {
		return Project{}, false
	}
	clean := strings.TrimRight(path, "/")
	for _, p := range projects {
		if strings.TrimRight(p.Canonical, "/") == clean {
			return p, true
		}
	}
	return Project{}, false
}

func (c *Client) ListSecrets(ctx context.Context, projectID string) ([]EnvSecret, error) {
	path := "/api/experimental/secret"
	if projectID != "" {
		path += "?projectID=" + url.QueryEscape(projectID)
	}
	var resp struct {
		Data []EnvSecret `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, path, nil, &resp)
	return resp.Data, err
}

func (c *Client) SetSecret(ctx context.Context, name, value, scope, projectID string) error {
	body := map[string]any{"name": name, "value": value, "scope": scope}
	if projectID != "" {
		body["projectID"] = projectID
	}
	return c.do(ctx, http.MethodPut, "/api/experimental/secret", body, nil)
}

func (c *Client) DeleteSecret(ctx context.Context, name, scope, projectID string) error {
	q := url.Values{}
	q.Set("name", name)
	q.Set("scope", scope)
	if projectID != "" {
		q.Set("projectID", projectID)
	}
	return c.do(ctx, http.MethodDelete, "/api/experimental/secret?"+q.Encode(), nil, nil)
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	if c == nil || c.http == nil || strings.TrimSpace(c.baseURL) == "" {
		return ErrUnavailable
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.pass != "" {
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("opencode:"+c.pass)))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		detail := strings.TrimSpace(string(raw))
		if len(detail) > 600 {
			detail = detail[:600]
		}
		return &HTTPError{Method: method, Path: path, StatusCode: resp.StatusCode, Detail: detail}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("opencode %s: decode: %w", path, err)
		}
	}
	return nil
}

// PromptDefinitivelyRejected reports whether a prompt error proves opencode
// did NOT accept the prompt: the request was rejected before any turn could
// start, so interrupting the session would kill an unrelated legitimate turn.
// Ambiguous failures (5xx, network, timeout, decode after 2xx, unknown 4xx)
// may mean the prompt was accepted and its response was lost; those must
// still interrupt so the agent never runs invisibly.
func PromptDefinitivelyRejected(err error) bool {
	status, ok := HTTPStatus(err)
	if !ok {
		return false
	}
	switch status {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden,
		http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity,
		http.StatusTooManyRequests:
		return true
	}
	return false
}

// IsNotFound reports whether an error is a real HTTP 404 from opencode.
// Never classify a 5xx body merely because it contains "not found": callers
// use this to decide whether a rewind/message was applied, so false positives
// would delete local history incorrectly.
func IsNotFound(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	// Parse the actual status token emitted by do() ("...: HTTP 500: body")
	// rather than searching the body: a 500 whose body says "not found" is
	// NOT a missing message/session.
	if idx := strings.Index(msg, "http "); idx >= 0 {
		rest := msg[idx+5:]
		code := 0
		digits := 0
		for digits < len(rest) && rest[digits] >= '0' && rest[digits] <= '9' {
			code = code*10 + int(rest[digits]-'0')
			digits++
		}
		if digits > 0 {
			return code == http.StatusNotFound
		}
	}
	return strings.Contains(msg, "status 404") || strings.Contains(msg, "statuscode=404") || strings.Contains(msg, "statuscode:404")
}

type ModelRef struct {
	ProviderID string `json:"providerID"`
	ID         string `json:"id"`
	Variant    string `json:"variant,omitempty"`
}

type SessionRevert struct {
	MessageID string `json:"messageID"`
	PartID    string `json:"partID,omitempty"`
	Snapshot  string `json:"snapshot,omitempty"`
}

type Session struct {
	ID        string         `json:"id"`
	ParentID  string         `json:"parentID"`
	ProjectID string         `json:"projectID"`
	Title     string         `json:"title"`
	Model     *ModelRef      `json:"model,omitempty"`
	Cost      float64        `json:"cost"`
	Tokens    Tokens         `json:"tokens"`
	Outcome   string         `json:"outcome"`
	Revert    *SessionRevert `json:"revert,omitempty"`
	Location  struct {
		Directory string `json:"directory"`
	} `json:"location"`
	Time struct {
		Created float64 `json:"created"`
		Updated float64 `json:"updated"`
		Busy    float64 `json:"busy"`
		Idle    float64 `json:"idle"`
	} `json:"time"`
}

type Tokens struct {
	Input     int         `json:"input"`
	Output    int         `json:"output"`
	Reasoning int         `json:"reasoning"`
	Cache     TokensCache `json:"cache"`
}

// TokensCache mirrors opencode 2.5's per-session token cache accounting
// (tokens.cache.read / tokens.cache.write).
type TokensCache struct {
	Read  int `json:"read"`
	Write int `json:"write"`
}

type createSession struct {
	Title       string       `json:"title,omitempty"`
	Location    *Location    `json:"location,omitempty"`
	Model       *ModelRef    `json:"model,omitempty"`
	Permissions []Permission `json:"permissions,omitempty"`
}

type Location struct {
	Directory string `json:"directory"`
}

type Permission struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

func (c *Client) CreateSession(ctx context.Context, title, directory, model, effort string, policies map[string]string) (Session, error) {
	permissions := []Permission{}
	known := map[string]bool{}
	for _, action := range []string{"bash", "shell", "edit", "write", "webfetch"} {
		effect := "ask"
		if policies[action] == "allow" {
			effect = "allow"
		}
		permissions = append(permissions, Permission{Action: action, Resource: "*", Effect: effect})
		known[action] = true
	}
	for action, effect := range policies {
		if known[action] || effect != "allow" {
			continue
		}
		permissions = append(permissions, Permission{Action: action, Resource: "*", Effect: "allow"})
	}
	body := createSession{
		Title:    title,
		Location: &Location{Directory: directory},
		// Dangerous tools ask the human; a saved project policy can allow them.
		Permissions: permissions,
	}
	if strings.TrimSpace(model) != "" {
		provider, id, ok := strings.Cut(strings.TrimSpace(model), "/")
		if ok && provider != "" && id != "" {
			body.Model = &ModelRef{ProviderID: provider, ID: id}
			if strings.TrimSpace(effort) != "" {
				body.Model.Variant = strings.TrimSpace(effort)
			}
		}
	}
	var resp struct {
		Data Session `json:"data"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/session", body, &resp); err != nil {
		return Session{}, err
	}
	return resp.Data, nil
}

type PermissionRequest struct {
	ID        string   `json:"id"`
	SessionID string   `json:"sessionID"`
	Action    string   `json:"action"`
	Resources []string `json:"resources"`
	Message   string   `json:"message"`
	Metadata  any      `json:"metadata"`
}

func (c *Client) Permissions(ctx context.Context, directory string) ([]PermissionRequest, error) {
	path := "/api/permission/request"
	if strings.TrimSpace(directory) != "" {
		path += "?location%5Bdirectory%5D=" + url.QueryEscape(directory)
	}
	var resp struct {
		Data []PermissionRequest `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, path, nil, &resp)
	return resp.Data, err
}

func (c *Client) ReplyPermission(ctx context.Context, sessionID, requestID, decision, message string) error {
	body := map[string]any{"decision": decision}
	if strings.TrimSpace(message) != "" {
		body["message"] = message
	}
	return c.do(ctx, http.MethodPost, "/api/session/"+sessionID+"/permission/"+requestID+"/reply", body, nil)
}

// Form is a pending interactive request created by opencode tools such as
// "question". Nexus has no form UI for assistant/run sessions, so it must
// cancel pending forms with an explanation or the session's /wait blocks
// until the timeout while the agent stays busy forever.
type Form struct {
	ID        string         `json:"id"`
	SessionID string         `json:"sessionID"`
	Title     string         `json:"title"`
	Metadata  map[string]any `json:"metadata"`
	Fields    []FormField    `json:"fields"`
}

type FormField struct {
	Key         string       `json:"key"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Type        string       `json:"type"`
	Options     []FormOption `json:"options"`
}

type FormOption struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// QuestionText formats the form deterministically so callers can preserve the
// user-facing question/options even when the form cannot be displayed.
func (f Form) QuestionText() string {
	var parts []string
	for _, field := range f.Fields {
		question := strings.TrimSpace(field.Description)
		if question == "" {
			question = strings.TrimSpace(field.Title)
		}
		if question != "" {
			parts = append(parts, question)
		}
		var opts []string
		for _, opt := range field.Options {
			label := strings.TrimSpace(opt.Label)
			if label == "" {
				label = strings.TrimSpace(opt.Value)
			}
			if label == "" {
				continue
			}
			line := "- " + label
			if desc := strings.TrimSpace(opt.Description); desc != "" {
				line += ": " + desc
			}
			opts = append(opts, line)
		}
		if len(opts) > 0 {
			parts = append(parts, strings.Join(opts, "\n"))
		}
	}
	if len(parts) == 0 {
		return strings.TrimSpace(f.Title)
	}
	return strings.Join(parts, "\n")
}

func (c *Client) Forms(ctx context.Context, sessionID string) ([]Form, error) {
	var resp struct {
		Data []Form `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/api/session/"+sessionID+"/form", nil, &resp)
	return resp.Data, err
}

// CancelForm dismisses a pending form. The optional message is delivered to
// the tool caller (the model) as the reason it was not answered.
func (c *Client) CancelForm(ctx context.Context, sessionID, formID, message string) error {
	path := "/api/session/" + sessionID + "/form/" + formID
	if strings.TrimSpace(message) != "" {
		path += "?message=" + url.QueryEscape(message)
	}
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

type PromptFile struct {
	URI  string `json:"uri"`
	Name string `json:"name,omitempty"`
}

// PromptMessage posts a prompt and returns the opencode message ID the
// server created for it (empty when an older server does not return one).
func (c *Client) PromptMessage(ctx context.Context, sessionID, text string, skills []string, files []PromptFile) (string, error) {
	body := map[string]any{"text": text}
	if len(files) > 0 {
		body["files"] = files
	}
	if len(skills) > 0 {
		refs := make([]map[string]string, 0, len(skills))
		for _, id := range skills {
			if strings.TrimSpace(id) != "" {
				refs = append(refs, map[string]string{"id": id})
			}
		}
		if len(refs) > 0 {
			body["skills"] = refs
		}
	}
	var resp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	err := c.do(ctx, http.MethodPost, "/api/session/"+sessionID+"/prompt", body, &resp)
	return resp.Data.ID, err
}

func (c *Client) Prompt(ctx context.Context, sessionID, text string, skills []string, files []PromptFile) error {
	_, err := c.PromptMessage(ctx, sessionID, text, skills, files)
	return err
}

func (c *Client) Wait(ctx context.Context, sessionID string) error {
	var err error
	for attempt := 0; attempt < waitAttempts; attempt++ {
		err = c.do(ctx, http.MethodPost, "/api/experimental/session/"+sessionID+"/wait", nil, nil)
		if err == nil {
			return nil
		}
		if !transientError(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 750 * time.Millisecond):
		}
	}
	return err
}

const waitAttempts = 3

func transientError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{"eof", "connection reset", "broken pipe", "connection refused"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func (c *Client) Session(ctx context.Context, sessionID string) (Session, error) {
	var resp struct {
		Data Session `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/api/session/"+sessionID, nil, &resp)
	return resp.Data, err
}

// ActiveSessions lists sessions whose agent is running right now. It is used
// to avoid rewinding a session while an external turn is still in flight.
// Any entry in the active map blocks: newer opencode versions may emit active
// types beyond "running"/"busy", and an unknown type must fail closed.
func (c *Client) ActiveSessions(ctx context.Context) (map[string]bool, error) {
	var resp struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/api/session/active", nil, &resp)
	out := map[string]bool{}
	for id := range resp.Data {
		out[id] = true
	}
	return out, err
}

func (c *Client) Interrupt(ctx context.Context, sessionID string) error {
	return c.do(ctx, http.MethodPost, "/api/session/"+sessionID+"/interrupt", nil, nil)
}

func (c *Client) DeleteSession(ctx context.Context, sessionID string) error {
	return c.do(ctx, http.MethodDelete, "/api/session/"+sessionID, nil, nil)
}

// RevertStage marks a reversible session boundary at messageID (inclusive).
// files=false leaves workspace files untouched; only the conversation is undone.
func (c *Client) RevertStage(ctx context.Context, sessionID, messageID string, files bool) error {
	body := map[string]any{"messageID": messageID, "files": files}
	return c.do(ctx, http.MethodPost, "/api/session/"+sessionID+"/revert/stage", body, nil)
}

func (c *Client) RevertCommit(ctx context.Context, sessionID string) error {
	return c.do(ctx, http.MethodPost, "/api/session/"+sessionID+"/revert/commit", nil, nil)
}

func (c *Client) RevertClear(ctx context.Context, sessionID string) error {
	return c.do(ctx, http.MethodDelete, "/api/session/"+sessionID+"/revert", nil, nil)
}

// MessageFile is the attachment metadata opencode stores on a user message.
// The same bytes Nexus sent as a data URL may come back inline or as source.
type MessageFile struct {
	Data   string `json:"data"`
	MIME   string `json:"mime"`
	Name   string `json:"name"`
	Source struct {
		Type string `json:"type"`
		URI  string `json:"uri"`
	} `json:"source"`
}

type Message struct {
	ID      string        `json:"id"`
	Type    string        `json:"type"`
	Text    string        `json:"text"`
	Files   []MessageFile `json:"files"`
	Content []Part        `json:"content"`
	Cost    float64       `json:"cost"`
	Tokens  Tokens        `json:"tokens"`
	Finish  string        `json:"finish"`
	Time    struct {
		Created float64 `json:"created"`
	} `json:"time"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type Part struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Executed bool            `json:"executed"`
	State    json.RawMessage `json:"state"`
}

// Messages returns the session transcript, oldest first.
func (c *Client) Messages(ctx context.Context, sessionID string) ([]Message, error) {
	var resp struct {
		Data []Message `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/api/session/"+sessionID+"/message?order=asc&limit=200", nil, &resp)
	return resp.Data, err
}

// Message fetches one message by ID, independent of the list page limit.
func (c *Client) Message(ctx context.Context, sessionID, messageID string) (Message, error) {
	var resp struct {
		Data Message `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/api/session/"+url.PathEscape(sessionID)+"/message/"+url.PathEscape(messageID), nil, &resp)
	return resp.Data, err
}

// UserMessages returns the newest user messages first (bounded). Used only to
// resolve legacy chat rows that predate the stored opencode message id.
func (c *Client) UserMessages(ctx context.Context, sessionID string, limit int) ([]Message, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var resp struct {
		Data []Message `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/api/session/"+url.PathEscape(sessionID)+"/message?type=user&order=desc&limit="+strconv.Itoa(limit), nil, &resp)
	return resp.Data, err
}

// Output concatenates the assistant text of a completed session.
func Output(messages []Message) string {
	var b strings.Builder
	for _, m := range messages {
		if m.Type != "assistant" {
			continue
		}
		for _, p := range m.Content {
			if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
				if b.Len() > 0 {
					b.WriteString("\n\n")
				}
				b.WriteString(p.Text)
			}
		}
	}
	return b.String()
}
