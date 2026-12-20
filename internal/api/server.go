// Package api is the HTTP surface of Nexus Planner: the planner table, the
// plans and the live runs. It is intentionally small.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"nexus/internal/analyzer"
	"nexus/internal/assistant"
	"nexus/internal/jev"
	"nexus/internal/mcpconfig"
	"nexus/internal/opencode"
	"nexus/internal/permissions"
	"nexus/internal/planner"
	"nexus/internal/presence"
	"nexus/internal/runner"
	"nexus/internal/vault"
	"nexus/internal/version"
	"nexus/internal/webui"
)

type DecisionResolver interface {
	ResolveApproval(ctx context.Context, runID, stepID string, approved bool)
	ResolvePermission(ctx context.Context, runID, requestID, decision string)
}

type Server struct {
	store     *planner.Store
	runner    *runner.Runner
	assistant *assistant.Service
	jev       *jev.Service
	vault     *vault.Vault
	oc        *opencode.Manager
	mcp       *mcpconfig.Store
	presence  *presence.Tracker
	resolver  DecisionResolver
	webDir    string
	authUser  string
	authPass  string
	logger    *slog.Logger
	httpSrv   *http.Server
	quit      func()
}

type Deps struct {
	Store     *planner.Store
	Presence  *presence.Tracker
	Resolver  DecisionResolver
	MCP       *mcpconfig.Store
	Runner    *runner.Runner
	Assistant *assistant.Service
	Jev       *jev.Service
	Vault     *vault.Vault
	OC        *opencode.Manager
	WebDir    string
	Addr      string
	AuthUser  string
	AuthPass  string
	Logger    *slog.Logger
	Quit      func()
}

func New(d Deps) *Server {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	s := &Server{store: d.Store, runner: d.Runner, assistant: d.Assistant, jev: d.Jev, vault: d.Vault, oc: d.OC, mcp: d.MCP, presence: d.Presence, resolver: d.Resolver, webDir: d.WebDir, authUser: d.AuthUser, authPass: d.AuthPass, logger: d.Logger, quit: d.Quit}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/version", s.version)
	mux.HandleFunc("GET /api/attachments/{id}", s.getAttachment)
	mux.HandleFunc("POST /api/system/shutdown", s.shutdown)
	mux.HandleFunc("GET /api/opencode/status", s.opencodeStatus)
	mux.HandleFunc("GET /api/opencode/projects", s.opencodeProjects)
	mux.HandleFunc("GET /api/opencode/mcps", s.opencodeMCPs)
	mux.HandleFunc("GET /api/opencode/mcp-config", s.listMCPConfigs)
	mux.HandleFunc("PUT /api/opencode/mcp-config/{name}", s.saveMCPConfig)
	mux.HandleFunc("DELETE /api/opencode/mcp-config/{name}", s.deleteMCPConfig)
	mux.HandleFunc("GET /api/projects/{id}/tool-policies", s.listToolPolicies)
	mux.HandleFunc("DELETE /api/projects/{id}/tool-policies/{action}", s.deleteToolPolicy)
	mux.HandleFunc("GET /api/projects/{id}/telegram", s.getProjectTelegram)
	mux.HandleFunc("PUT /api/projects/{id}/telegram", s.setProjectTelegram)
	mux.HandleFunc("GET /api/projects/{id}/triggers", s.listTriggers)
	mux.HandleFunc("POST /api/projects/{id}/triggers", s.createTrigger)
	mux.HandleFunc("PATCH /api/triggers/{id}", s.updateTrigger)
	mux.HandleFunc("DELETE /api/triggers/{id}", s.deleteTrigger)
	mux.HandleFunc("POST /api/hooks/{token}", s.webhookTrigger)
	mux.HandleFunc("GET /api/projects/{id}/automations", s.projectAutomations)
	mux.HandleFunc("POST /api/automations/{id}/pause", s.automationAction)
	mux.HandleFunc("POST /api/automations/{id}/resume", s.automationAction)
	mux.HandleFunc("POST /api/automations/{id}/run", s.automationAction)
	mux.HandleFunc("GET /api/opencode/update", s.opencodeUpdate)
	mux.HandleFunc("POST /api/opencode/upgrade", s.opencodeUpgrade)
	mux.HandleFunc("POST /api/opencode/pair", s.opencodePair)
	mux.HandleFunc("GET /api/models", s.models)
	mux.HandleFunc("GET /api/skills", s.skills)
	mux.HandleFunc("GET /api/secrets", s.listGlobalSecrets)
	mux.HandleFunc("PUT /api/secrets", s.setGlobalSecret)
	mux.HandleFunc("GET /api/projects/{id}/secrets", s.listSecrets)
	mux.HandleFunc("PUT /api/projects/{id}/secrets", s.setSecret)
	mux.HandleFunc("DELETE /api/projects/{id}/secrets", s.deleteSecret)
	mux.HandleFunc("DELETE /api/secrets/{id}", s.deleteSecretByID)
	mux.HandleFunc("GET /api/telegram/channels", s.listTelegramChannels)
	mux.HandleFunc("POST /api/telegram/channels", s.createTelegramChannel)
	mux.HandleFunc("PATCH /api/telegram/channels/{id}", s.updateTelegramChannel)
	mux.HandleFunc("DELETE /api/telegram/channels/{id}", s.deleteTelegramChannel)
	mux.HandleFunc("GET /api/jev/status", s.jevStatus)
	mux.HandleFunc("POST /api/jev/activate", s.jevActivate)
	mux.HandleFunc("POST /api/jev/test", s.jevTest)
	mux.HandleFunc("DELETE /api/jev/config", s.jevRemove)
	mux.HandleFunc("GET /api/jev/calibration", s.jevCalibration)
	mux.HandleFunc("GET /api/jev/calibration/export", s.jevCalibrationExport)
	mux.HandleFunc("POST /api/jev/decisions/{decisionID}/outcome", s.jevDecisionOutcome)
	mux.HandleFunc("POST /api/permissions/classify", s.classifyPermission)
	mux.HandleFunc("GET /api/telemetry", s.telemetryState)
	mux.HandleFunc("PUT /api/telemetry", s.updateTelemetry)
	mux.HandleFunc("DELETE /api/telemetry", s.clearTelemetry)
	mux.HandleFunc("DELETE /api/telemetry/learning", s.clearLearning)
	mux.HandleFunc("GET /api/projects/{id}/channels", s.listChannels)
	mux.HandleFunc("POST /api/projects/{id}/channels", s.createChannel)
	mux.HandleFunc("PATCH /api/channels/{id}", s.updateChannel)
	mux.HandleFunc("DELETE /api/channels/{id}", s.deleteChannel)
	mux.HandleFunc("GET /api/assistant/global/messages", s.globalAssistantMessages)
	mux.HandleFunc("POST /api/assistant/global/messages", s.globalAssistantSend)
	mux.HandleFunc("POST /api/assistant/global/messages/{id}/resend", s.resendGlobalAssistantMessage)
	mux.HandleFunc("POST /api/assistant/global/messages/{id}/undo", s.undoGlobalAssistantMessage)
	mux.HandleFunc("GET /api/assistant/global/job", s.globalAssistantJob)
	mux.HandleFunc("GET /api/assistant/global/permissions", s.globalAssistantPermissions)
	mux.HandleFunc("POST /api/assistant/global/permissions/{requestID}", s.replyGlobalAssistantPermission)
	mux.HandleFunc("POST /api/presence", s.presencePing)
	mux.HandleFunc("DELETE /api/assistant/global/messages", s.clearGlobalAssistant)
	mux.HandleFunc("GET /api/assistant/{projectID}/messages", s.assistantMessages)
	mux.HandleFunc("POST /api/assistant/{projectID}/messages", s.assistantSend)
	mux.HandleFunc("GET /api/assistant/settings", s.assistantSettings)
	mux.HandleFunc("PUT /api/assistant/settings", s.updateAssistantSettings)
	mux.HandleFunc("GET /api/projects", s.listProjects)
	mux.HandleFunc("POST /api/projects/analyze", s.analyzeProjectPath)
	mux.HandleFunc("POST /api/projects", s.createProject)
	mux.HandleFunc("GET /api/projects/{id}", s.getProject)
	mux.HandleFunc("PATCH /api/projects/{id}", s.updateProject)
	mux.HandleFunc("DELETE /api/projects/{id}", s.deleteProject)
	mux.HandleFunc("GET /api/projects/{id}/runs", s.listProjectRuns)
	mux.HandleFunc("GET /api/tasks", s.listTasks)
	mux.HandleFunc("POST /api/tasks", s.createTask)
	mux.HandleFunc("PATCH /api/tasks/{id}", s.updateTask)
	mux.HandleFunc("DELETE /api/tasks/{id}", s.deleteTask)
	mux.HandleFunc("POST /api/tasks/{id}/run", s.runTask)
	mux.HandleFunc("GET /api/plans/{id}", s.getPlan)
	mux.HandleFunc("POST /api/plans", s.createPlan)
	mux.HandleFunc("PATCH /api/plans/{id}", s.updatePlan)
	mux.HandleFunc("DELETE /api/plans/{id}", s.deletePlan)
	mux.HandleFunc("POST /api/plans/{id}/run", s.runPlan)
	mux.HandleFunc("POST /api/plans/{id}/review", s.planReview)
	mux.HandleFunc("GET /api/plans/{id}/reviews", s.planReviews)
	mux.HandleFunc("GET /api/runs/{id}", s.getRun)
	mux.HandleFunc("DELETE /api/runs/{id}", s.deleteRun)
	mux.HandleFunc("POST /api/runs/delete", s.deleteRuns)
	mux.HandleFunc("GET /api/sessions/{id}/messages", s.sessionMessages)
	mux.HandleFunc("POST /api/runs/{id}/cancel", s.cancelRun)
	mux.HandleFunc("POST /api/runs/{id}/retry", s.retryRun)
	mux.HandleFunc("POST /api/runs/{id}/steps/{stepID}/approval", s.approveStep)
	mux.HandleFunc("GET /api/runs/{id}/chat", s.runChat)
	mux.HandleFunc("POST /api/runs/{id}/chat", s.runChatSend)
	mux.HandleFunc("POST /api/runs/{id}/analyze", s.runAnalyze)
	mux.HandleFunc("GET /api/runs/{id}/permissions", s.runPermissions)
	mux.HandleFunc("POST /api/runs/{id}/permissions/{requestID}", s.replyRunPermission)
	mux.Handle("/", s.spa())
	var handler http.Handler = mux
	if d.AuthPass != "" {
		handler = basicAuth(mux, d.AuthUser, d.AuthPass)
	}
	s.httpSrv = &http.Server{Addr: d.Addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	return s
}

func basicAuth(next http.Handler, user, pass string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(u), []byte(user)) != 1 ||
			subtle.ConstantTimeCompare([]byte(p), []byte(pass)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="Nexus Planner"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) Start() error {
	s.logger.Info("http.started", "addr", s.httpSrv.Addr)
	return s.httpSrv.ListenAndServe()
}

func (s *Server) Shutdown(ctx context.Context) error { return s.httpSrv.Shutdown(ctx) }

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "nexusd", "version": version.Version, "time": time.Now().UTC()})
}

func (s *Server) version(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"service": "nexusd", "version": version.Version})
}

// shutdown stops the daemon gracefully: the suite updater calls it before
// replacing the app directory, then starts the new version.
func (s *Server) getAttachment(w http.ResponseWriter, r *http.Request) {
	meta, path, err := s.store.Attachment(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", meta.MIME)
	safeName := strings.NewReplacer("\r", "", "\n", "", `"`, "").Replace(meta.Name)
	w.Header().Set("Content-Disposition", `inline; filename="`+safeName+`"`)
	http.ServeContent(w, r, meta.Name, meta.CreatedAt, f)
}

func attachmentIDs(items []planner.Attachment) []string {
	ids := make([]string, 0, len(items))
	for _, a := range items {
		if a.ID != "" {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

func validatePromptFiles(files []opencode.PromptFile) error {
	if len(files) > 6 {
		return errors.New("hasta 6 imágenes por mensaje")
	}
	for _, f := range files {
		if !strings.HasPrefix(strings.TrimSpace(f.URI), "data:") {
			return errors.New("adjunto inválido: URI no permitida")
		}
		mime, data, err := decodeImageDataURL(strings.TrimSpace(f.URI))
		if err != nil {
			return err
		}
		if err := planner.ValidateImageAttachment(f.Name, mime, data); err != nil {
			return err
		}
	}
	return nil
}

func decodeImageDataURL(uri string) (string, []byte, error) {
	if !strings.HasPrefix(uri, "data:") {
		return "", nil, errors.New("la imagen debe ser un data URL")
	}
	rest := strings.TrimPrefix(uri, "data:")
	parts := strings.SplitN(rest, ",", 2)
	if len(parts) != 2 {
		return "", nil, errors.New("data URL inválido")
	}
	header := parts[0]
	payload := parts[1]
	mime := strings.TrimSuffix(header, ";base64")
	if !strings.HasSuffix(header, ";base64") {
		return "", nil, errors.New("la imagen debe estar en base64")
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", nil, errors.New("base64 inválido en la imagen")
	}
	return mime, data, nil
}

func (s *Server) resolveAttachments(ctx context.Context, input []planner.Attachment) ([]planner.Attachment, error) {
	if len(input) > planner.MaxTaskAttachments() {
		return nil, fmt.Errorf("una tarea puede tener hasta %d imágenes", planner.MaxTaskAttachments())
	}
	out := make([]planner.Attachment, 0, len(input))
	for _, a := range input {
		if a.ID != "" {
			meta, _, err := s.store.Attachment(ctx, a.ID)
			if err != nil {
				return nil, fmt.Errorf("adjunto no encontrado")
			}
			out = append(out, meta)
			continue
		}
		mime, data, err := decodeImageDataURL(a.Data)
		if err != nil {
			return nil, err
		}
		if err := planner.ValidateImageAttachment(a.Name, mime, data); err != nil {
			return nil, err
		}
		meta, err := s.store.SaveAttachment(ctx, a.Name, mime, data)
		if err != nil {
			return nil, err
		}
		out = append(out, meta)
	}
	return out, nil
}

func (s *Server) shutdown(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	if s.quit != nil {
		go s.quit()
	}
}

func (s *Server) opencodeStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.oc.Status(r.Context()))
}

func (s *Server) opencodePair(w http.ResponseWriter, r *http.Request) {
	if s.oc.Client() == nil {
		writeError(w, http.StatusServiceUnavailable, "opencode no disponible", opencode.ErrUnavailable.Error())
		return
	}
	code, err := s.oc.Client().Pair(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": s.oc.URL() + "/auth/connect/" + code})
}

func (s *Server) listToolPolicies(w http.ResponseWriter, r *http.Request) {
	policies, err := s.store.ToolPolicies(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, policies)
}

func (s *Server) deleteToolPolicy(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteToolPolicy(r.Context(), r.PathValue("id"), r.PathValue("action")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getProjectTelegram(w http.ResponseWriter, r *http.Request) {
	settings, err := s.store.ProjectTelegram(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) setProjectTelegram(w http.ResponseWriter, r *http.Request) {
	if _, err := s.store.GetProject(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		Enabled        bool   `json:"enabled"`
		ChatID         string `json:"chat_id"`
		UseGlobalChat  bool   `json:"use_global_chat"`
		NotifySuccess  bool   `json:"notify_success"`
		NotifyFailure  bool   `json:"notify_failure"`
		NotifyApproval bool   `json:"notify_approval"`
		NotifyProgress bool   `json:"notify_progress"`
	}
	if !decode(w, r, &in) {
		return
	}
	settings := planner.ProjectTelegram{
		ProjectID: r.PathValue("id"), Enabled: in.Enabled, ChatID: strings.TrimSpace(in.ChatID),
		UseGlobalChat: in.UseGlobalChat, NotifySuccess: in.NotifySuccess,
		NotifyFailure: in.NotifyFailure, NotifyApproval: in.NotifyApproval,
		NotifyProgress: in.NotifyProgress,
	}
	if err := s.store.SetProjectTelegram(r.Context(), settings); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) listTriggers(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListTriggers(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	type view struct {
		planner.Trigger
		WebhookURL string `json:"webhook_url,omitempty"`
	}
	out := make([]view, 0, len(items))
	for _, t := range items {
		v := view{Trigger: t}
		if t.Kind == "webhook" {
			v.WebhookURL = "/api/hooks/" + t.Token
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) createTrigger(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name            string  `json:"name"`
		Kind            string  `json:"kind"`
		PlanID          *string `json:"plan_id"`
		TaskID          *string `json:"task_id"`
		IntervalSeconds int     `json:"interval_seconds"`
		Enabled         *bool   `json:"enabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name requerido", "")
		return
	}
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = "interval"
	}
	if kind != "interval" && kind != "webhook" {
		writeError(w, http.StatusBadRequest, "kind inválido", "interval o webhook")
		return
	}
	if kind == "interval" && in.IntervalSeconds < 5 {
		writeError(w, http.StatusBadRequest, "intervalo inválido", "mínimo 5 segundos")
		return
	}
	project, err := s.store.GetProject(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if in.PlanID == nil && in.TaskID == nil {
		writeError(w, http.StatusBadRequest, "falta destino", "plan_id o task_id")
		return
	}
	if in.PlanID != nil && *in.PlanID != "" {
		if plan, err := s.store.GetPlan(r.Context(), *in.PlanID); err != nil || plan.ProjectID != project.ID {
			writeError(w, http.StatusBadRequest, "plan inválido", "")
			return
		}
	}
	if in.TaskID != nil && *in.TaskID != "" {
		if task, err := s.store.GetTask(r.Context(), *in.TaskID); err != nil || task.ProjectID != project.ID {
			writeError(w, http.StatusBadRequest, "tarea inválida", "")
			return
		}
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	trigger, err := s.store.CreateTrigger(r.Context(), planner.Trigger{
		ProjectID: project.ID, Name: name, Kind: kind, PlanID: in.PlanID, TaskID: in.TaskID,
		IntervalSeconds: in.IntervalSeconds, Enabled: enabled,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	url := ""
	if kind == "webhook" {
		url = "/api/hooks/" + trigger.Token
	}
	writeJSON(w, http.StatusCreated, map[string]any{"trigger": trigger, "webhook_url": url})
}

func (s *Server) updateTrigger(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled requerido", "")
		return
	}
	if err := s.store.SetTriggerEnabled(r.Context(), r.PathValue("id"), *in.Enabled); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) deleteTrigger(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteTrigger(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) webhookTrigger(w http.ResponseWriter, r *http.Request) {
	trigger, err := s.store.TriggerByToken(r.Context(), r.PathValue("token"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if !trigger.Enabled {
		writeError(w, http.StatusForbidden, "trigger pausado", "")
		return
	}
	project, err := s.store.GetProject(r.Context(), trigger.ProjectID)
	if err != nil {
		s.fail(w, err)
		return
	}
	var run planner.Run
	switch {
	case trigger.PlanID != nil && *trigger.PlanID != "":
		run, err = s.store.CreateRun(r.Context(), *trigger.PlanID, "", "webhook")
	case trigger.TaskID != nil && *trigger.TaskID != "":
		task, terr := s.store.GetTask(r.Context(), *trigger.TaskID)
		if terr != nil {
			s.fail(w, terr)
			return
		}
		dir, derr := resolveTaskDir(project.Path, task.Directory)
		if derr != nil {
			writeError(w, http.StatusBadRequest, "carpeta inválida", derr.Error())
			return
		}
		run, err = s.store.CreateDirectRun(r.Context(), project.ID, task.ID, task.Title, task.DirectPrompt, dir, task.Model, task.Effort, task.Skills, task.Secrets)
	default:
		writeError(w, http.StatusBadRequest, "trigger sin destino", "")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.runner.Start(context.Background(), run.ID)
	writeJSON(w, http.StatusAccepted, run)
}

func (s *Server) projectAutomations(w http.ResponseWriter, r *http.Request) {
	if s.oc.Client() == nil {
		writeError(w, http.StatusServiceUnavailable, "opencode no disponible", opencode.ErrUnavailable.Error())
		return
	}
	project, err := s.store.GetProject(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	items, err := s.oc.Client().Automations(r.Context(), project.Path)
	if err != nil {
		detail := err.Error()
		if strings.Contains(detail, "HTTP 404") {
			writeJSON(w, http.StatusOK, map[string]any{"data": []opencode.Automation{}, "available": false, "detail": "opencode 2.2.7 no expone automations; actualizá a 2.5+"})
			return
		}
		s.fail(w, err)
		return
	}
	if items == nil {
		items = []opencode.Automation{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items, "available": true})
}

func (s *Server) automationAction(w http.ResponseWriter, r *http.Request) {
	if s.oc.Client() == nil {
		writeError(w, http.StatusServiceUnavailable, "opencode no disponible", opencode.ErrUnavailable.Error())
		return
	}
	action := "run"
	switch {
	case strings.HasSuffix(r.URL.Path, "/pause"):
		action = "pause"
	case strings.HasSuffix(r.URL.Path, "/resume"):
		action = "resume"
	}
	if err := s.oc.Client().AutomationControl(r.Context(), r.PathValue("id"), action); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "action": action})
}

func (s *Server) listMCPConfigs(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeError(w, http.StatusServiceUnavailable, "config MCP no disponible", "")
		return
	}
	items, err := s.mcp.ListGlobal()
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]mcpconfig.Config, 0, len(items))
	for _, cfg := range items {
		out = append(out, mcpconfig.Mask(cfg))
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) saveMCPConfig(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeError(w, http.StatusServiceUnavailable, "config MCP no disponible", "")
		return
	}
	var in mcpconfig.Config
	if !decode(w, r, &in) {
		return
	}
	name := r.PathValue("name")
	in.Name = name
	existing, ok, err := s.mcp.GetGlobal(name)
	if err != nil {
		s.fail(w, err)
		return
	}
	if ok {
		in = mcpconfig.MergeMasked(existing, in)
	}
	if err := s.mcp.UpsertGlobal(in); err != nil {
		writeError(w, http.StatusBadRequest, "config MCP inválida", err.Error())
		return
	}
	saved, _, _ := s.mcp.GetGlobal(name)
	writeJSON(w, http.StatusOK, mcpconfig.Mask(saved))
}

func (s *Server) deleteMCPConfig(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeError(w, http.StatusServiceUnavailable, "config MCP no disponible", "")
		return
	}
	if err := s.mcp.RemoveGlobal(r.PathValue("name")); err != nil {
		writeError(w, http.StatusBadRequest, "no se pudo quitar el MCP", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) opencodeMCPs(w http.ResponseWriter, r *http.Request) {
	if s.oc.Client() == nil {
		writeError(w, http.StatusServiceUnavailable, "opencode no disponible", opencode.ErrUnavailable.Error())
		return
	}
	dir := ""
	if projectID := strings.TrimSpace(r.URL.Query().Get("project_id")); projectID != "" {
		if project, err := s.store.GetProject(r.Context(), projectID); err == nil {
			dir = project.Path
		}
	}
	items, err := s.oc.Client().MCPs(r.Context(), dir)
	if err != nil {
		s.fail(w, err)
		return
	}
	if items == nil {
		items = []opencode.MCP{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) opencodeUpdate(w http.ResponseWriter, r *http.Request) {
	current := ""
	if s.oc.Client() != nil {
		if info, err := s.oc.Client().Info(r.Context()); err == nil {
			current = info.Version
		}
	}
	rel, err := opencode.LatestRelease(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"current": current, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"current": current, "latest": rel.Tag, "name": rel.Name, "url": rel.URL,
		"published_at": rel.PublishedAt, "notes": rel.Body,
		"update_available": opencode.VersionLess(current, rel.Tag),
	})
}

func (s *Server) opencodeUpgrade(w http.ResponseWriter, r *http.Request) {
	binary := s.oc.Binary()
	if strings.TrimSpace(binary) == "" {
		binary = "opencode"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	cmd := opencode.CommandContext(ctx, binary, "upgrade")
	out, err := cmd.CombinedOutput()
	detail := strings.TrimSpace(string(out))
	if len(detail) > 8000 {
		detail = detail[len(detail)-8000:]
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "detail": detail, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": detail, "restart": "reiniciá Nexus para usar el binario nuevo"})
}

func (s *Server) opencodeProjects(w http.ResponseWriter, r *http.Request) {
	if s.oc.Client() == nil {
		writeError(w, http.StatusServiceUnavailable, "opencode no disponible", opencode.ErrUnavailable.Error())
		return
	}
	items, err := s.oc.Client().Projects(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	type view struct {
		ID       string  `json:"id"`
		Path     string  `json:"path"`
		VCS      string  `json:"vcs"`
		ActiveAt float64 `json:"active_at"`
		Readable bool    `json:"readable"`
	}
	out := make([]view, 0, len(items))
	seen := map[string]bool{}
	for _, p := range items {
		if p.Canonical == "" || seen[p.Canonical] {
			continue
		}
		seen[p.Canonical] = true
		info, statErr := os.Stat(p.Canonical)
		readable := statErr == nil && info.IsDir()
		out = append(out, view{ID: p.ID, Path: p.Canonical, VCS: p.VCS, ActiveAt: p.Time.Active, Readable: readable})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) assistantMessages(w http.ResponseWriter, r *http.Request) {
	if s.assistant == nil {
		writeError(w, http.StatusServiceUnavailable, "asistente no disponible", "")
		return
	}
	items, err := s.store.ListAssistantMessages(r.Context(), r.PathValue("projectID"), 100)
	if err != nil {
		s.fail(w, err)
		return
	}
	if items == nil {
		items = []planner.AssistantMessage{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) assistantSend(w http.ResponseWriter, r *http.Request) {
	if s.assistant == nil {
		writeError(w, http.StatusServiceUnavailable, "asistente no disponible", "")
		return
	}
	var in struct {
		Text  string                `json:"text"`
		Files []opencode.PromptFile `json:"files"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := validatePromptFiles(in.Files); err != nil {
		writeError(w, http.StatusBadRequest, "adjunto inválido", err.Error())
		return
	}
	user, reply, err := s.assistant.ReplyWithFiles(r.Context(), r.PathValue("projectID"), in.Text, in.Files)
	if err != nil {
		s.fail(w, assistantFailure(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "reply": reply})
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	if s.oc.Client() == nil {
		writeError(w, http.StatusServiceUnavailable, "opencode no disponible", opencode.ErrUnavailable.Error())
		return
	}
	items, err := s.oc.Client().Models(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	type variant struct {
		ID string `json:"id"`
	}
	type model struct {
		ID         string    `json:"id"`
		ModelID    string    `json:"model_id"`
		ProviderID string    `json:"provider_id"`
		Name       string    `json:"name"`
		Variants   []variant `json:"variants"`
		Context    int       `json:"context"`
		Input      []string  `json:"input"`
		Enabled    bool      `json:"enabled"`
	}
	out := make([]model, 0, len(items))
	for _, m := range items {
		if !m.Enabled {
			continue
		}
		vs := make([]variant, 0, len(m.Variants))
		for _, v := range m.Variants {
			vs = append(vs, variant{ID: v.ID})
		}
		out = append(out, model{
			ID: m.ID, ModelID: m.ModelID, ProviderID: m.ProviderID, Name: m.Name,
			Variants: vs, Context: m.Limit.Context, Input: m.Capabilities.Input, Enabled: m.Enabled,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) skills(w http.ResponseWriter, r *http.Request) {
	if s.oc.Client() == nil {
		writeError(w, http.StatusServiceUnavailable, "opencode no disponible", opencode.ErrUnavailable.Error())
		return
	}
	dir := strings.TrimSpace(r.URL.Query().Get("directory"))
	if projectID := strings.TrimSpace(r.URL.Query().Get("project_id")); projectID != "" {
		p, err := s.store.GetProject(r.Context(), projectID)
		if err != nil {
			s.fail(w, err)
			return
		}
		dir = p.Path
	}
	global, err := s.oc.Client().Skills(r.Context(), "")
	if err != nil {
		s.fail(w, err)
		return
	}
	items := global
	if dir != "" {
		local, lerr := s.oc.Client().Skills(r.Context(), dir)
		if lerr == nil {
			seen := make(map[string]bool, len(items))
			for _, s := range items {
				seen[s.ID] = true
			}
			for _, s := range local {
				if !seen[s.ID] {
					items = append(items, s)
				}
			}
		}
	}
	if items == nil {
		items = []opencode.Skill{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

// ---- projects ----

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListProjects(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if items == nil {
		items = []planner.Project{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) analyzeProjectPath(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if !decode(w, r, &in) {
		return
	}
	brief, err := analyzer.Analyze(in.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, "no se pudo analizar la carpeta", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, brief)
}

func normalizeJevMode(raw string, allowInherit bool) (string, bool) {
	mode := strings.TrimSpace(raw)
	if mode == "" {
		if allowInherit {
			return "", true
		}
		return planner.JevModeOff, true
	}
	switch mode {
	case planner.JevModeOff, planner.JevModeShadow, planner.JevModeOn:
		return mode, true
	default:
		return "", false
	}
}

func validateStepJevModes(steps []planner.Step) error {
	for _, st := range steps {
		if _, ok := normalizeJevMode(st.JevMode, true); !ok {
			return fmt.Errorf("el paso %q tiene un modo Jev inválido (%q); usá off, shadow u on", st.Title, st.JevMode)
		}
	}
	return nil
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name        string `json:"name"`
		Path        string `json:"path"`
		Description string `json:"description"`
		JevMode     string `json:"jev_mode"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Path = strings.TrimSpace(in.Path)
	if in.Name == "" || in.Path == "" {
		writeError(w, http.StatusBadRequest, "name and path are required", "")
		return
	}
	jevMode, ok := normalizeJevMode(in.JevMode, false)
	if !ok {
		writeError(w, http.StatusBadRequest, "modo Jev inválido", "usá off, shadow u on")
		return
	}
	if len([]rune(in.Description)) > planner.MaxProjectDescription {
		writeError(w, http.StatusBadRequest, "descripción demasiado larga", fmt.Sprintf("máximo %d caracteres; resumí el proyecto, no inventaries todo el repo", planner.MaxProjectDescription))
		return
	}
	path, err := prepareDir(in.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid project path", err.Error())
		return
	}
	p, err := s.store.CreateProject(r.Context(), planner.Project{Name: in.Name, Path: path, Description: strings.TrimSpace(in.Description), JevMode: jevMode})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, err := s.store.GetProject(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	tasks, err := s.store.ListTasks(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	plans, err := s.store.ListPlans(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if tasks == nil {
		tasks = []planner.Task{}
	}
	if plans == nil {
		plans = []planner.Plan{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"project": p, "tasks": tasks, "plans": plans})
}

func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.GetProject(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		Name        *string `json:"name"`
		Path        *string `json:"path"`
		Description *string `json:"description"`
		JevMode     *string `json:"jev_mode"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.JevMode != nil {
		mode, ok := normalizeJevMode(*in.JevMode, false)
		if !ok {
			writeError(w, http.StatusBadRequest, "modo Jev inválido", "usá off, shadow u on")
			return
		}
		p.JevMode = mode
	}
	if in.Name != nil {
		p.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		description := strings.TrimSpace(*in.Description)
		if len([]rune(description)) > planner.MaxProjectDescription {
			writeError(w, http.StatusBadRequest, "descripción demasiado larga", fmt.Sprintf("máximo %d caracteres; resumí el proyecto, no inventaries todo el repo", planner.MaxProjectDescription))
			return
		}
		p.Description = description
	}
	if in.Path != nil {
		path, err := prepareDir(*in.Path)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid project path", err.Error())
			return
		}
		p.Path = path
	}
	out, err := s.store.UpdateProject(r.Context(), p)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	plans, err := s.store.ListPlans(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	var runIDs []string
	for _, plan := range plans {
		ids, _ := s.store.RunIDsByPlan(r.Context(), plan.ID)
		runIDs = append(runIDs, ids...)
	}
	s.deleteSessions(r.Context(), runIDs)
	if sessionID, err := s.store.AssistantSession(r.Context(), r.PathValue("id")); err == nil && sessionID != "" {
		s.deleteSessionIDs(r.Context(), []string{sessionID})
	}
	_ = s.store.DeleteSecretsForProject(r.Context(), r.PathValue("id"))
	if err := s.store.DeleteProject(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- secrets (Nexus vault) ----

var envSecretName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,127}$`)

func (s *Server) listGlobalSecrets(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListSecrets(r.Context(), "")
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]planner.SecretMeta, 0)
	for _, item := range items {
		if item.Scope == "global" {
			out = append(out, item)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) setGlobalSecret(w http.ResponseWriter, r *http.Request) {
	if s.vault == nil {
		writeError(w, http.StatusServiceUnavailable, "vault no disponible", "")
		return
	}
	var in struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	if !decode(w, r, &in) {
		return
	}
	name, err := normalizeGlobalSecretName(in.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "nombre global inválido", err.Error())
		return
	}
	if strings.TrimSpace(in.Value) == "" {
		writeError(w, http.StatusBadRequest, "valor requerido", "")
		return
	}
	enc, err := s.vault.Encrypt(in.Value)
	if err != nil {
		s.fail(w, err)
		return
	}
	meta, err := s.store.SetSecret(r.Context(), "", name, "global", enc)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, meta)
}

func (s *Server) listSecrets(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListSecrets(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if items == nil {
		items = []planner.SecretMeta{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items, "project_loaded": true})
}

func (s *Server) setSecret(w http.ResponseWriter, r *http.Request) {
	if s.vault == nil {
		writeError(w, http.StatusServiceUnavailable, "vault no disponible", "")
		return
	}
	var in struct {
		Name  string `json:"name"`
		Value string `json:"value"`
		Scope string `json:"scope"`
	}
	if !decode(w, r, &in) {
		return
	}
	name, err := normalizeProjectSecretName(in.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "nombre de proyecto inválido", err.Error())
		return
	}
	scope := strings.TrimSpace(in.Scope)
	if scope == "" {
		scope = "project"
	}
	if strings.TrimSpace(in.Value) == "" {
		writeError(w, http.StatusBadRequest, "valor requerido", "")
		return
	}
	if scope == "global" {
		writeError(w, http.StatusBadRequest, "scope inválido", "los globales se cargan en /api/secrets")
		return
	}
	if _, err := s.store.GetProject(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	enc, err := s.vault.Encrypt(in.Value)
	if err != nil {
		s.fail(w, err)
		return
	}
	meta, err := s.store.SetSecret(r.Context(), r.PathValue("id"), name, scope, enc)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, meta)
}

func (s *Server) deleteSecret(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	if name == "" {
		writeError(w, http.StatusBadRequest, "name requerido", "")
		return
	}
	items, err := s.store.ListSecrets(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, item := range items {
		if item.Name == name && (scope == "" || item.Scope == scope) && (item.Scope == "global" || item.ProjectID == r.PathValue("id")) {
			if err := s.store.DeleteSecret(r.Context(), item.ID); err != nil {
				s.fail(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	s.fail(w, planner.ErrNotFound)
}

func (s *Server) deleteSecretByID(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteSecret(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- global Telegram channels ----

type telegramChannelView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	TokenSet  bool   `json:"token_set"`
	ChatID    string `json:"chat_id"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"created_at"`
}

func telegramView(c planner.TelegramChannel) telegramChannelView {
	return telegramChannelView{
		ID: c.ID, Name: c.Name, TokenSet: strings.TrimSpace(c.Token) != "",
		ChatID: c.ChatID, Enabled: c.Enabled, CreatedAt: c.CreatedAt.Format(time.RFC3339),
	}
}

func (s *Server) listTelegramChannels(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListTelegramChannels(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]telegramChannelView, 0, len(items))
	for _, c := range items {
		out = append(out, telegramView(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) createTelegramChannel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name    string `json:"name"`
		Token   string `json:"token"`
		ChatID  string `json:"chat_id"`
		Enabled *bool  `json:"enabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	token := strings.TrimSpace(in.Token)
	if token == "" {
		writeError(w, http.StatusBadRequest, "token requerido", "")
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	c, err := s.store.CreateTelegramChannel(r.Context(), planner.TelegramChannel{
		Name: strings.TrimSpace(in.Name), Token: token, ChatID: strings.TrimSpace(in.ChatID), Enabled: enabled,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, telegramView(c))
}

func (s *Server) updateTelegramChannel(w http.ResponseWriter, r *http.Request) {
	c, err := s.store.GetTelegramChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		Name    *string `json:"name"`
		Token   *string `json:"token"`
		ChatID  *string `json:"chat_id"`
		Enabled *bool   `json:"enabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		c.Name = strings.TrimSpace(*in.Name)
	}
	if in.Token != nil && strings.TrimSpace(*in.Token) != "" {
		c.Token = strings.TrimSpace(*in.Token)
	}
	if in.ChatID != nil {
		c.ChatID = strings.TrimSpace(*in.ChatID)
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	c, err = s.store.UpdateTelegramChannel(r.Context(), c)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, telegramView(c))
}

func (s *Server) deleteTelegramChannel(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteTelegramChannel(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- Decisiones con Jev (global config + capability detection) ----

func (s *Server) jevService(w http.ResponseWriter) (*jev.Service, bool) {
	if s.jev == nil {
		writeError(w, http.StatusServiceUnavailable, "Jev no disponible", "")
		return nil, false
	}
	return s.jev, true
}

func (s *Server) jevStatus(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.jevService(w)
	if !ok {
		return
	}
	view, err := svc.Status(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) jevActivate(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.jevService(w)
	if !ok {
		return
	}
	var in struct {
		Provider string `json:"provider"`
		APIKey   string `json:"api_key"`
	}
	if !decode(w, r, &in) {
		return
	}
	view, err := svc.Activate(r.Context(), in.Provider, in.APIKey)
	if err != nil {
		var pe *jev.ProviderError
		switch {
		case errors.As(err, &pe):
			writeError(w, http.StatusUnprocessableEntity, pe.Message(), "")
		case errors.Is(err, jev.ErrProviderMissing), errors.Is(err, jev.ErrUnsupportedProv), errors.Is(err, jev.ErrAPIKeyRequired):
			writeError(w, http.StatusBadRequest, err.Error(), "")
		default:
			s.fail(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) jevTest(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.jevService(w)
	if !ok {
		return
	}
	view, err := svc.Test(r.Context())
	if err != nil {
		if errors.Is(err, jev.ErrNotConfigured) {
			writeError(w, http.StatusConflict, "Jev no configurado", "")
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) jevRemove(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.jevService(w)
	if !ok {
		return
	}
	if err := svc.Remove(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) jevCalibration(w http.ResponseWriter, r *http.Request) {
	projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
	if projectID != "" {
		if _, err := s.store.GetProject(r.Context(), projectID); err != nil {
			s.fail(w, err)
			return
		}
	}
	data, err := s.store.GetCalibrationData(r.Context(), projectID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, jev.BuildReport(data))
}

func (s *Server) jevCalibrationExport(w http.ResponseWriter, r *http.Request) {
	projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
	if projectID != "" {
		if _, err := s.store.GetProject(r.Context(), projectID); err != nil {
			s.fail(w, err)
			return
		}
	}
	if !s.store.TelemetryEnabled(r.Context()) {
		writeError(w, http.StatusConflict, "telemetría apagada", "activá la recolección para exportar")
		return
	}
	rows, err := s.store.ListLearningDecisions(r.Context(), projectID)
	if err != nil {
		s.fail(w, err)
		return
	}
	raw, err := jev.EncodeLearningJSONL(rows)
	if err != nil {
		s.fail(w, err)
		return
	}
	name := "nexus-jev-calibracion.jsonl"
	if projectID != "" {
		name = "nexus-jev-calibracion-" + projectID + ".jsonl"
	}
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) telemetryState(w http.ResponseWriter, r *http.Request) {
	state, err := s.store.TelemetryState(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) updateTelemetry(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled       *bool `json:"enabled"`
		RetentionDays *int  `json:"retention_days"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Enabled == nil && in.RetentionDays == nil {
		writeError(w, http.StatusBadRequest, "enabled o retention_days requerido", "")
		return
	}
	if in.Enabled != nil {
		if _, err := s.store.SetTelemetryPreference(r.Context(), *in.Enabled); err != nil {
			s.fail(w, err)
			return
		}
	}
	if in.RetentionDays != nil {
		if err := s.store.SetTelemetryRetention(r.Context(), *in.RetentionDays); err != nil {
			writeError(w, http.StatusBadRequest, "retención inválida", err.Error())
			return
		}
	}
	state, err := s.store.TelemetryState(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) clearTelemetry(w http.ResponseWriter, r *http.Request) {
	cleared, err := s.store.ClearTelemetryRecords(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	state, _ := s.store.TelemetryState(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"cleared": cleared, "state": state})
}

func (s *Server) clearLearning(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !in.Confirm {
		writeError(w, http.StatusBadRequest, "confirmación requerida", "usá {\"confirm\":true} para vaciar el aprendizaje")
		return
	}
	if err := s.store.ClearLearning(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	state, _ := s.store.TelemetryState(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": state})
}

func (s *Server) jevDecisionOutcome(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Outcome  string `json:"outcome"`
		Source   string `json:"source"`
		Note     string `json:"note"`
		Damaging bool   `json:"damaging"`
	}
	if !decode(w, r, &in) {
		return
	}
	outcome := strings.TrimSpace(in.Outcome)
	switch outcome {
	case planner.JevOutcomeCorrect, planner.JevOutcomeIncorrect, planner.JevOutcomeInconclusive:
	default:
		writeError(w, http.StatusBadRequest, "resultado inválido", "usá correct, incorrect o inconclusive")
		return
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = planner.JevOutcomeSourceHuman
	}
	if source != planner.JevOutcomeSourceHuman && source != planner.JevOutcomeSourcePostHoc {
		writeError(w, http.StatusBadRequest, "origen inválido", "usá human o post_hoc")
		return
	}
	note := strings.TrimSpace(in.Note)
	if len([]rune(note)) > 500 {
		note = string([]rune(note)[:500])
	}
	kind, err := s.store.LabelJevDecision(r.Context(), r.PathValue("decisionID"), outcome, source, note, in.Damaging)
	if err != nil {
		if errors.Is(err, planner.ErrNotFound) {
			writeError(w, http.StatusNotFound, "decisión no encontrada", "")
			return
		}
		if errors.Is(err, planner.ErrTelemetryDisabled) {
			writeError(w, http.StatusConflict, "telemetría apagada", "activá la recolección para etiquetar resultados")
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "type": kind})
}

// classifyPermission exposes the deterministic allowlist/destructive classifier
// without needing a Jev key. It only labels and orders requests; it never
// approves anything.
func (s *Server) classifyPermission(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProjectID string   `json:"project_id"`
		Action    string   `json:"action"`
		Resources []string `json:"resources"`
		Message   string   `json:"message"`
		Metadata  any      `json:"metadata"`
	}
	if !decode(w, r, &in) {
		return
	}
	root := ""
	if projectID := strings.TrimSpace(in.ProjectID); projectID != "" {
		project, err := s.store.GetProject(r.Context(), projectID)
		if err != nil {
			s.fail(w, err)
			return
		}
		root = project.Path
	}
	req := opencode.PermissionRequest{
		Action: in.Action, Resources: in.Resources, Message: in.Message, Metadata: in.Metadata,
	}
	classification := permissions.Classify(req, root)
	writeJSON(w, http.StatusOK, map[string]any{
		"classification": classification,
		"root_available": root != "",
		"note":           "Solo etiqueta y ordena; nunca aprueba por sí sola.",
	})
}

// ---- legacy project channels ----

type channelView struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Kind      string `json:"kind"`
	TokenSet  bool   `json:"token_set"`
	ChatID    string `json:"chat_id"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"created_at"`
}

func channelViewOf(c planner.Channel) channelView {
	return channelView{
		ID: c.ID, ProjectID: c.ProjectID, Kind: c.Kind, TokenSet: strings.TrimSpace(c.Token) != "",
		ChatID: c.ChatID, Enabled: c.Enabled, CreatedAt: c.CreatedAt.Format(time.RFC3339),
	}
}

func (s *Server) listChannels(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListChannels(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]channelView, 0, len(items))
	for _, c := range items {
		out = append(out, channelViewOf(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token   string `json:"token"`
		ChatID  string `json:"chat_id"`
		Enabled *bool  `json:"enabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	token := strings.TrimSpace(in.Token)
	if token == "" {
		writeError(w, http.StatusBadRequest, "token is required", "")
		return
	}
	if _, err := s.store.GetProject(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	c, err := s.store.CreateChannel(r.Context(), planner.Channel{
		ProjectID: r.PathValue("id"), Kind: "telegram", Token: token,
		ChatID: strings.TrimSpace(in.ChatID), Enabled: enabled,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, channelViewOf(c))
}

func (s *Server) updateChannel(w http.ResponseWriter, r *http.Request) {
	c, err := s.store.GetChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		Token   *string `json:"token"`
		ChatID  *string `json:"chat_id"`
		Enabled *bool   `json:"enabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Token != nil && strings.TrimSpace(*in.Token) != "" {
		c.Token = strings.TrimSpace(*in.Token)
	}
	if in.ChatID != nil {
		c.ChatID = strings.TrimSpace(*in.ChatID)
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	c, err = s.store.UpdateChannel(r.Context(), c)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, channelViewOf(c))
}

func (s *Server) deleteChannel(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteChannel(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- tasks ----

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project_id")
	if projectID == "" {
		writeError(w, http.StatusBadRequest, "project_id is required", "")
		return
	}
	items, err := s.store.ListTasks(r.Context(), projectID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if items == nil {
		items = []planner.Task{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var t planner.Task
	if !decode(w, r, &t) {
		return
	}
	t.Title = strings.TrimSpace(t.Title)
	if t.ProjectID == "" || t.Title == "" {
		writeError(w, http.StatusBadRequest, "project_id and title are required", "")
		return
	}
	if _, err := s.store.GetProject(r.Context(), t.ProjectID); err != nil {
		s.fail(w, err)
		return
	}
	if t.Status == "" {
		t.Status = planner.TaskInbox
	}
	attachments, err := s.resolveAttachments(r.Context(), t.Attachments)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	t.Attachments = attachments
	out, err := s.store.CreateTask(r.Context(), t)
	if err != nil {
		s.fail(w, err)
		return
	}
	ids := attachmentIDs(attachments)
	if err := s.store.ReplaceTaskAttachments(r.Context(), out.ID, ids); err != nil {
		s.fail(w, err)
		return
	}
	out.Attachments = attachments
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.store.GetTask(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		Title         *string               `json:"title"`
		Description   *string               `json:"description"`
		Status        *string               `json:"status"`
		Priority      *int                  `json:"priority"`
		DueAt         *time.Time            `json:"due_at"`
		PlanID        *string               `json:"plan_id"`
		RepeatSeconds *int                  `json:"repeat_seconds"`
		Mode          *string               `json:"mode"`
		DirectPrompt  *string               `json:"direct_prompt"`
		Directory     *string               `json:"directory"`
		Model         *string               `json:"model"`
		Effort        *string               `json:"effort"`
		Skills        *[]string             `json:"skills"`
		Secrets       *[]string             `json:"secrets"`
		Attachments   *[]planner.Attachment `json:"attachments"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Title != nil {
		t.Title = strings.TrimSpace(*in.Title)
	}
	if in.Description != nil {
		t.Description = strings.TrimSpace(*in.Description)
	}
	if in.Status != nil {
		t.Status = *in.Status
	}
	if in.Priority != nil {
		t.Priority = *in.Priority
	}
	if in.DueAt != nil {
		t.DueAt = in.DueAt
	}
	if in.PlanID != nil {
		if strings.TrimSpace(*in.PlanID) == "" {
			t.PlanID = nil
		} else {
			t.PlanID = in.PlanID
		}
	}
	if in.RepeatSeconds != nil {
		t.RepeatSeconds = *in.RepeatSeconds
	}
	if in.Mode != nil {
		t.Mode = *in.Mode
	}
	if in.DirectPrompt != nil {
		t.DirectPrompt = strings.TrimSpace(*in.DirectPrompt)
	}
	if in.Directory != nil {
		t.Directory = strings.TrimSpace(*in.Directory)
	}
	if in.Model != nil {
		t.Model = strings.TrimSpace(*in.Model)
	}
	if in.Effort != nil {
		t.Effort = strings.TrimSpace(*in.Effort)
	}
	if in.Skills != nil {
		t.Skills = *in.Skills
	}
	if in.Secrets != nil {
		t.Secrets = *in.Secrets
	}
	if in.Attachments != nil {
		attachments, aerr := s.resolveAttachments(r.Context(), *in.Attachments)
		if aerr != nil {
			writeError(w, http.StatusBadRequest, aerr.Error(), "")
			return
		}
		t.Attachments = attachments
	}
	out, err := s.store.UpdateTask(r.Context(), t)
	if err != nil {
		s.fail(w, err)
		return
	}
	if in.Attachments != nil {
		if err := s.store.ReplaceTaskAttachments(r.Context(), out.ID, attachmentIDs(t.Attachments)); err != nil {
			s.fail(w, err)
			return
		}
		out.Attachments = t.Attachments
	} else if byTask, aerr := s.store.TaskAttachments(r.Context(), []string{out.ID}); aerr == nil {
		out.Attachments = byTask[out.ID]
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	runIDs, err := s.store.RunIDsByTask(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.deleteSessions(r.Context(), runIDs)
	if err := s.store.DeleteRuns(r.Context(), runIDs); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.store.DeleteTask(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- plans ----

func (s *Server) getPlan(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.GetPlan(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if p.Steps == nil {
		p.Steps = []planner.Step{}
	}
	writeJSON(w, http.StatusOK, p)
}

type planInput struct {
	ProjectID   string         `json:"project_id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Enabled     *bool          `json:"enabled"`
	Model       *string        `json:"model"`
	Effort      *string        `json:"effort"`
	JevMode     *string        `json:"jev_mode"`
	Steps       []planner.Step `json:"steps"`
}

func (s *Server) createPlan(w http.ResponseWriter, r *http.Request) {
	var in planInput
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.ProjectID == "" || in.Name == "" {
		writeError(w, http.StatusBadRequest, "project_id and name are required", "")
		return
	}
	project, err := s.store.GetProject(r.Context(), in.ProjectID)
	if err != nil {
		s.fail(w, err)
		return
	}
	steps := cleanSteps(in.Steps)
	if err := validateStepJevModes(steps); err != nil {
		writeError(w, http.StatusBadRequest, "modo Jev inválido", err.Error())
		return
	}
	if err := validateStepDirs(project.Path, steps); err != nil {
		writeError(w, http.StatusBadRequest, "invalid step directory", err.Error())
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	model, effort := "", ""
	if in.Model != nil {
		model = strings.TrimSpace(*in.Model)
	}
	if in.Effort != nil {
		effort = strings.TrimSpace(*in.Effort)
	}
	jevMode := ""
	if in.JevMode != nil {
		var ok bool
		jevMode, ok = normalizeJevMode(*in.JevMode, true)
		if !ok {
			writeError(w, http.StatusBadRequest, "modo Jev inválido", "usá heredar (vacío), off, shadow u on")
			return
		}
	}
	p, err := s.store.CreatePlan(r.Context(), planner.Plan{
		ProjectID: in.ProjectID, Name: in.Name, Description: strings.TrimSpace(in.Description),
		Enabled: enabled, Model: model, Effort: effort, JevMode: jevMode, Steps: steps,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) updatePlan(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.GetPlan(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	project, err := s.store.GetProject(r.Context(), p.ProjectID)
	if err != nil {
		s.fail(w, err)
		return
	}
	var in planInput
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Name) != "" {
		p.Name = strings.TrimSpace(in.Name)
	}
	p.Description = strings.TrimSpace(in.Description)
	if in.Enabled != nil {
		p.Enabled = *in.Enabled
	}
	if in.Model != nil {
		p.Model = strings.TrimSpace(*in.Model)
	}
	if in.Effort != nil {
		p.Effort = strings.TrimSpace(*in.Effort)
	}
	if in.JevMode != nil {
		mode, ok := normalizeJevMode(*in.JevMode, true)
		if !ok {
			writeError(w, http.StatusBadRequest, "modo Jev inválido", "usá heredar (vacío), off, shadow u on")
			return
		}
		p.JevMode = mode
	}
	if in.Steps != nil {
		p.Steps = cleanSteps(in.Steps)
		if err := validateStepJevModes(p.Steps); err != nil {
			writeError(w, http.StatusBadRequest, "modo Jev inválido", err.Error())
			return
		}
		if err := validateStepDirs(project.Path, p.Steps); err != nil {
			writeError(w, http.StatusBadRequest, "invalid step directory", err.Error())
			return
		}
	}
	out, err := s.store.SavePlan(r.Context(), p)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type planReviewSuggestion struct {
	ID            string             `json:"id,omitempty"`
	Available     bool               `json:"available"`
	Fallback      bool               `json:"fallback,omitempty"`
	Reason        string             `json:"reason,omitempty"`
	Question      string             `json:"question,omitempty"`
	Options       map[string]string  `json:"options,omitempty"`
	Choice        string             `json:"choice,omitempty"`
	Probability   float64            `json:"probability,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Threshold     float64            `json:"threshold,omitempty"`
	ThresholdMet  bool               `json:"threshold_met,omitempty"`
	Model         string             `json:"model,omitempty"`
	ModelUsed     string             `json:"model_used,omitempty"`
	InputTokens   int                `json:"input_tokens,omitempty"`
	OutputTokens  int                `json:"output_tokens,omitempty"`
	CostUSD       float64            `json:"cost_usd,omitempty"`
	LatencyMS     int                `json:"latency_ms,omitempty"`
}

type planReviewResponse struct {
	History    planner.PlanHistory   `json:"history"`
	Issues     []string              `json:"issues"`
	Suggestion *planReviewSuggestion `json:"suggestion,omitempty"`
}

// planReview summarizes immutable run history for a plan and asks Jev for an
// advisory keep/adjust/human suggestion. It never edits the plan. Without a
// Jev key it still returns the deterministic history and signals.
func (s *Server) planReview(w http.ResponseWriter, r *http.Request) {
	planID := r.PathValue("id")
	history, err := s.store.PlanHistory(r.Context(), planID, 20)
	if err != nil {
		s.fail(w, err)
		return
	}
	issues := append([]string{}, history.Signals...)
	resp := planReviewResponse{History: history, Issues: issues}
	plan, _ := s.store.GetPlan(r.Context(), planID)
	projectID := plan.ProjectID
	mode := strings.TrimSpace(plan.JevMode)
	if mode == "" && projectID != "" {
		if project, err := s.store.GetProject(r.Context(), projectID); err == nil {
			mode = strings.TrimSpace(project.JevMode)
		}
	}
	if s.jev == nil {
		resp.Suggestion = &planReviewSuggestion{Available: false, Reason: "Jev no disponible"}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if !s.store.TelemetryEnabled(r.Context()) {
		resp.Suggestion = &planReviewSuggestion{Available: false, Reason: "Telemetría apagada"}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if !s.jev.Configured(r.Context()) {
		resp.Suggestion = &planReviewSuggestion{Available: false, Reason: "Jev no configurado"}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	input := jev.PlanReviewInput{
		PlanName: history.PlanName, PlanDescription: history.PlanDescription,
		TotalRuns: history.TotalRuns, CompletedRuns: history.CompletedRuns, FailedRuns: history.FailedRuns,
		TotalCostUSD: history.TotalCostUSD, AvgCostCompleted: history.AvgCostCompleted,
		JevCostUSD: history.TotalJevCostUSD, Signals: history.Signals,
	}
	for _, st := range history.Steps {
		input.Steps = append(input.Steps, jev.PlanReviewStep{
			Title: st.Title, Model: st.Model, Runs: st.Runs, Completed: st.Completed, Failed: st.Failed,
			AvgCostUSD: st.AvgCostUSD, AvgInputTokens: st.AvgInputTokens, AvgOutputTokens: st.AvgOutputTokens,
			Decisions: st.Decisions, Fallbacks: st.Fallbacks, Retries: st.Retries, Escalations: st.Escalations,
			Routing: st.Routing, LastChoice: st.LastChoice, LastProbability: st.LastProbability,
		})
	}
	decision, err := s.jev.ReviewPlan(r.Context(), input)
	now := time.Now().UTC()
	if err != nil {
		if errors.Is(err, jev.ErrNotConfigured) {
			resp.Suggestion = &planReviewSuggestion{Available: false, Reason: "Jev no configurado"}
			writeJSON(w, http.StatusOK, resp)
			return
		}
		rec := planner.JevPlanReview{
			PlanID: planID, ProjectID: projectID, Mode: mode, Question: jev.PlanReviewQuestion,
			Options: jev.PlanReviewCriteria(), Threshold: s.jev.Threshold(), Fallback: true,
			FallbackReason: err.Error(), SkippedReason: "fallback: revisión no disponible",
			Model: jev.ModelOpenRouterJev, CreatedAt: now,
		}
		if saved, saveErr := s.store.SavePlanReview(r.Context(), rec); saveErr == nil {
			resp.Suggestion = &planReviewSuggestion{ID: saved.ID, Available: true, Fallback: true, Reason: err.Error(), Threshold: s.jev.Threshold()}
		} else {
			s.logger.Warn("plan.review_save", "plan", planID, "err", saveErr)
			resp.Suggestion = &planReviewSuggestion{Available: true, Fallback: true, Reason: err.Error()}
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	rec := planner.JevPlanReview{
		PlanID: planID, ProjectID: projectID, Mode: mode, Question: decision.Question,
		Options: decision.Options, Choice: decision.Choice, Probability: decision.Probability,
		Probabilities: decision.Probabilities, Threshold: decision.Threshold, ThresholdMet: decision.ThresholdMet,
		Applied: false, SkippedReason: "revisión advisory: no aplica cambios",
		Model: decision.Model, ModelUsed: decision.ModelUsed,
		InputTokens: decision.Usage.InputTokens, OutputTokens: decision.Usage.OutputTokens,
		CacheReadTokens: decision.Usage.CacheReadTokens, CacheWriteTokens: decision.Usage.CacheWriteTokens,
		CostUSD: decision.Usage.Cost, LatencyMS: decision.LatencyMS, CreatedAt: now,
	}
	saved, saveErr := s.store.SavePlanReview(r.Context(), rec)
	if saveErr != nil {
		s.logger.Warn("plan.review_save", "plan", planID, "err", saveErr)
	}
	resp.Suggestion = &planReviewSuggestion{
		ID: saved.ID, Available: true, Question: decision.Question, Options: decision.Options,
		Choice: decision.Choice, Probability: decision.Probability, Probabilities: decision.Probabilities,
		Threshold: decision.Threshold, ThresholdMet: decision.ThresholdMet,
		Model: decision.Model, ModelUsed: decision.ModelUsed,
		InputTokens: decision.Usage.InputTokens, OutputTokens: decision.Usage.OutputTokens,
		CostUSD: decision.Usage.Cost, LatencyMS: decision.LatencyMS,
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) planReviews(w http.ResponseWriter, r *http.Request) {
	if _, err := s.store.GetPlan(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	reviews, err := s.store.ListPlanReviews(r.Context(), r.PathValue("id"), 20)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": reviews})
}

func (s *Server) deletePlan(w http.ResponseWriter, r *http.Request) {
	runIDs, err := s.store.RunIDsByPlan(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.deleteSessions(r.Context(), runIDs)
	if err := s.store.DeletePlan(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func validateStepDirs(projectPath string, steps []planner.Step) error {
	for _, st := range steps {
		dir := strings.TrimSpace(st.Directory)
		if dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(projectPath, dir)
		}
		info, err := os.Stat(filepath.Clean(dir))
		if err != nil || !info.IsDir() {
			return fmt.Errorf("el paso %q apunta a %q, que no existe o no es una carpeta", st.Title, st.Directory)
		}
	}
	return nil
}

func cleanSteps(in []planner.Step) []planner.Step {
	out := make([]planner.Step, 0, len(in))
	for _, st := range in {
		st.Title = strings.TrimSpace(st.Title)
		if st.Title == "" {
			continue
		}
		st.Stage = strings.TrimSpace(st.Stage)
		st.Prompt = strings.TrimSpace(st.Prompt)
		st.Directory = strings.TrimSpace(st.Directory)
		st.Model = strings.TrimSpace(st.Model)
		st.Effort = strings.TrimSpace(st.Effort)
		if mode, ok := normalizeJevMode(st.JevMode, true); ok {
			st.JevMode = mode
		}
		if st.Skills == nil {
			st.Skills = []string{}
		}
		if st.Secrets == nil {
			st.Secrets = []string{}
		}
		out = append(out, st)
	}
	return out
}

// ---- runs ----

func (s *Server) runPlan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TaskID  string `json:"task_id"`
		Trigger string `json:"trigger"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in)
	trigger := strings.TrimSpace(in.Trigger)
	if trigger == "" {
		trigger = "manual"
	}
	run, err := s.store.CreateRun(r.Context(), r.PathValue("id"), in.TaskID, trigger)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.runner.Start(context.Background(), run.ID)
	writeJSON(w, http.StatusAccepted, run)
}

func (s *Server) runTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.store.GetTask(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if t.PlanID != nil && *t.PlanID != "" && t.Mode != planner.TaskModeDirect {
		run, err := s.store.CreateRun(r.Context(), *t.PlanID, t.ID, "task")
		if err != nil {
			s.fail(w, err)
			return
		}
		s.runner.Start(context.Background(), run.ID)
		writeJSON(w, http.StatusAccepted, run)
		return
	}
	prompt := strings.TrimSpace(t.DirectPrompt)
	if prompt == "" {
		writeError(w, http.StatusBadRequest, "la tarea directa no tiene instrucciones", "")
		return
	}
	project, err := s.store.GetProject(r.Context(), t.ProjectID)
	if err != nil {
		s.fail(w, err)
		return
	}
	dir, err := resolveTaskDir(project.Path, t.Directory)
	if err != nil {
		writeError(w, http.StatusBadRequest, "carpeta inválida", err.Error())
		return
	}
	run, err := s.store.CreateDirectRun(r.Context(), project.ID, t.ID, t.Title, prompt, dir, t.Model, t.Effort, t.Skills, t.Secrets)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.runner.Start(context.Background(), run.ID)
	writeJSON(w, http.StatusAccepted, run)
}

func resolveTaskDir(projectPath, sub string) (string, error) {
	sub = strings.TrimSpace(sub)
	if sub == "" {
		return projectPath, nil
	}
	if !filepath.IsAbs(sub) {
		sub = filepath.Join(projectPath, sub)
	}
	sub = filepath.Clean(sub)
	info, err := os.Stat(sub)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("la carpeta %q no existe", sub)
	}
	return sub, nil
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.store.GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if run.Steps == nil {
		run.Steps = []planner.RunStep{}
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) deleteRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	run, err := s.store.GetRun(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if run.Status == planner.RunRunning || run.Status == planner.RunQueued || run.Status == planner.RunWaiting {
		s.runner.Cancel(id)
	}
	s.deleteSessions(r.Context(), []string{id})
	if err := s.store.DeleteRuns(r.Context(), []string{id}); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteRuns(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &in) {
		return
	}
	for _, id := range in.IDs {
		s.runner.Cancel(id)
	}
	s.deleteSessions(r.Context(), in.IDs)
	if err := s.store.DeleteRuns(r.Context(), in.IDs); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": len(in.IDs)})
}

// deleteSessions removes the opencode sessions a set of runs opened. A missing
// session is fine: the goal is that no orphan session survives the run row.
func (s *Server) deleteSessions(ctx context.Context, runIDs []string) {
	if len(runIDs) == 0 {
		return
	}
	sessions, err := s.store.SessionIDsForRuns(ctx, runIDs)
	if err != nil {
		s.logger.Warn("runs.sessions", "err", err)
		return
	}
	s.deleteSessionIDs(ctx, sessions)
}

func (s *Server) deleteSessionIDs(ctx context.Context, ids []string) {
	if s.oc == nil || s.oc.Client() == nil {
		return
	}
	for _, id := range ids {
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		_ = s.oc.Client().DeleteSession(callCtx, id)
		cancel()
	}
}

func (s *Server) globalAssistantMessages(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListGlobalAssistantMessages(r.Context(), 100)
	if err != nil {
		s.fail(w, err)
		return
	}
	if items == nil {
		items = []planner.AssistantMessage{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) presencePing(w http.ResponseWriter, r *http.Request) {
	if s.presence == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var in struct {
		ClientID string `json:"client_id"`
		Visible  bool   `json:"visible"`
	}
	if !decode(w, r, &in) {
		return
	}
	s.presence.Touch(in.ClientID, in.Visible)
	w.WriteHeader(http.StatusNoContent)
}

type permissionView struct {
	opencode.PermissionRequest
	Classification permissions.Classification `json:"classification"`
}

func sortPermissionViews(items []permissionView) {
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].Classification.Order < items[j].Classification.Order
	})
}

func (s *Server) globalAssistantPermissions(w http.ResponseWriter, r *http.Request) {
	if s.assistant == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": []permissionView{}})
		return
	}
	items, err := s.assistant.GlobalPermissions(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]permissionView, 0, len(items))
	for _, item := range items {
		out = append(out, permissionView{
			PermissionRequest: item,
			Classification:    s.assistant.ClassifyGlobalPermission(r.Context(), item),
		})
	}
	sortPermissionViews(out)
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) replyGlobalAssistantPermission(w http.ResponseWriter, r *http.Request) {
	if s.assistant == nil {
		writeError(w, http.StatusServiceUnavailable, "asistente no disponible", "")
		return
	}
	var in struct {
		Decision string `json:"decision"`
		Message  string `json:"message"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Decision != "once" && in.Decision != "always" && in.Decision != "reject" {
		writeError(w, http.StatusBadRequest, "decisión inválida", "once, always o reject")
		return
	}
	if err := s.assistant.ReplyGlobalPermission(r.Context(), r.PathValue("requestID"), in.Decision, in.Message); err != nil {
		if errors.Is(err, planner.ErrPermissionClaimed) {
			writeError(w, http.StatusConflict, "el permiso ya fue respondido", err.Error())
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) globalAssistantJob(w http.ResponseWriter, r *http.Request) {
	if s.assistant == nil {
		writeJSON(w, http.StatusOK, map[string]any{"job": map[string]string{"status": "idle"}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": s.assistant.GlobalJobStatus()})
}

// clearGlobalAssistant is conditional: the client sends the last message id
// it saw when the person confirmed (expected_last_id, "" for an empty chat).
// If the history changed since, nothing is deleted and the conflict is
// visible instead of silently deleting an unseen external turn.
func (s *Server) clearGlobalAssistant(w http.ResponseWriter, r *http.Request) {
	if !r.URL.Query().Has("expected_last_id") {
		writeError(w, http.StatusBadRequest, "falta expected_last_id", "la limpieza es condicional al último mensaje visto al confirmar")
		return
	}
	expectedLastID := r.URL.Query().Get("expected_last_id")
	if s.assistant != nil {
		if !s.assistant.ClaimGlobalIdle() {
			writeError(w, http.StatusConflict, "el asistente está respondiendo", "esperá a que termine antes de limpiar el chat")
			return
		}
		defer s.assistant.ReleaseGlobalClaim()
	}
	sessionID, _ := s.store.GlobalAssistantSession(r.Context())
	cleared, err := s.store.ClearGlobalAssistantMessagesIfLast(r.Context(), expectedLastID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !cleared {
		writeError(w, http.StatusConflict, "el historial cambió mientras se confirmaba la limpieza", "no borré nada; revisá el chat y volvé a intentar")
		return
	}
	if s.oc.Client() != nil && sessionID != "" {
		callCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		_ = s.oc.Client().DeleteSession(callCtx, sessionID)
		cancel()
	}
	if err := s.store.ClearGlobalAssistantSessionIfCurrent(r.Context(), sessionID); err != nil {
		s.fail(w, err)
		return
	}
	if s.assistant != nil {
		s.assistant.ResetGlobalJob()
	}
	w.WriteHeader(http.StatusNoContent)
}

type globalAssistantSendInput struct {
	Text    string                 `json:"text"`
	Files   []opencode.PromptFile  `json:"files"`
	Context *assistant.PageContext `json:"context"`
}

func (s *Server) globalAssistantSend(w http.ResponseWriter, r *http.Request) {
	if s.assistant == nil {
		writeError(w, http.StatusServiceUnavailable, "asistente no disponible", "")
		return
	}
	var in globalAssistantSendInput
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		writeError(w, http.StatusBadRequest, "mensaje vacío", "")
		return
	}
	if err := validatePromptFiles(in.Files); err != nil {
		writeError(w, http.StatusBadRequest, "adjunto inválido", err.Error())
		return
	}
	user, job, err := s.assistant.StartGlobalReply(r.Context(), in.Text, in.Files, in.Context)
	if err != nil {
		if errors.Is(err, assistant.ErrBusy) {
			writeError(w, http.StatusConflict, "asistente ocupado", err.Error())
			return
		}
		s.fail(w, assistantFailure(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "job": job})
}

func (s *Server) resendGlobalAssistantMessage(w http.ResponseWriter, r *http.Request) {
	if s.assistant == nil {
		writeError(w, http.StatusServiceUnavailable, "asistente no disponible", "")
		return
	}
	var in struct {
		Context *assistant.PageContext `json:"context"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	user, job, err := s.assistant.ResendGlobalMessage(r.Context(), r.PathValue("id"), in.Context)
	if err != nil {
		if errors.Is(err, assistant.ErrBusy) {
			writeError(w, http.StatusConflict, "asistente ocupado", err.Error())
			return
		}
		if errors.Is(err, assistant.ErrNotLatestMessage) {
			writeError(w, http.StatusConflict, "el mensaje no es el último turno", err.Error())
			return
		}
		if errors.Is(err, assistant.ErrRewindBoundary) {
			writeError(w, http.StatusConflict, "no se puede rebobinar la sesión de opencode", err.Error())
			return
		}
		if errors.Is(err, assistant.ErrNotUserMessage) || errors.Is(err, planner.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "mensaje inválido", err.Error())
			return
		}
		s.fail(w, assistantFailure(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "job": job})
}

func (s *Server) undoGlobalAssistantMessage(w http.ResponseWriter, r *http.Request) {
	if s.assistant == nil {
		writeError(w, http.StatusServiceUnavailable, "asistente no disponible", "")
		return
	}
	err := s.assistant.UndoGlobalMessagesFrom(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, assistant.ErrBusy) {
			writeError(w, http.StatusConflict, "asistente ocupado", err.Error())
			return
		}
		if errors.Is(err, assistant.ErrNotLatestMessage) {
			writeError(w, http.StatusConflict, "el mensaje no es el último turno", err.Error())
			return
		}
		if errors.Is(err, assistant.ErrRewindBoundary) {
			writeError(w, http.StatusConflict, "no se puede rebobinar la sesión de opencode", err.Error())
			return
		}
		if errors.Is(err, assistant.ErrNotUserMessage) || errors.Is(err, planner.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "mensaje inválido", err.Error())
			return
		}
		s.fail(w, assistantFailure(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) assistantSettings(w http.ResponseWriter, r *http.Request) {
	model := s.store.Setting(r.Context(), "assistant_model", "")
	effort := s.store.Setting(r.Context(), "assistant_effort", "")
	writeJSON(w, http.StatusOK, map[string]any{"model": model, "effort": effort})
}

func (s *Server) updateAssistantSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Model  string `json:"model"`
		Effort string `json:"effort"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.store.SetSetting(r.Context(), "assistant_model", strings.TrimSpace(in.Model)); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.store.SetSetting(r.Context(), "assistant_effort", strings.TrimSpace(in.Effort)); err != nil {
		s.fail(w, err)
		return
	}
	_ = s.store.ClearAssistantSessions(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"model": strings.TrimSpace(in.Model), "effort": strings.TrimSpace(in.Effort)})
}

func (s *Server) runChat(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListRunMessages(r.Context(), r.PathValue("id"), 100)
	if err != nil {
		s.fail(w, err)
		return
	}
	if items == nil {
		items = []planner.AssistantMessage{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) runChatSend(w http.ResponseWriter, r *http.Request) {
	if s.assistant == nil {
		writeError(w, http.StatusServiceUnavailable, "asistente no disponible", "")
		return
	}
	var in struct {
		Text  string                `json:"text"`
		Files []opencode.PromptFile `json:"files"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := validatePromptFiles(in.Files); err != nil {
		writeError(w, http.StatusBadRequest, "adjunto inválido", err.Error())
		return
	}
	user, reply, err := s.assistant.DiscussRunWithFiles(r.Context(), r.PathValue("id"), in.Text, in.Files)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "reply": reply})
}

func (s *Server) runPermissions(w http.ResponseWriter, r *http.Request) {
	if s.oc == nil || s.oc.Client() == nil {
		writeError(w, http.StatusServiceUnavailable, "opencode no disponible", opencode.ErrUnavailable.Error())
		return
	}
	run, project, sessions, ok := s.runScope(w, r)
	if !ok {
		return
	}
	_ = run
	items, err := s.oc.Client().Permissions(r.Context(), project.Path)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]permissionView, 0)
	for _, item := range items {
		if sessions[item.SessionID] {
			out = append(out, permissionView{
				PermissionRequest: item,
				Classification:    permissions.Classify(item, project.Path),
			})
		}
	}
	sortPermissionViews(out)
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) replyRunPermission(w http.ResponseWriter, r *http.Request) {
	if s.oc == nil || s.oc.Client() == nil {
		writeError(w, http.StatusServiceUnavailable, "opencode no disponible", opencode.ErrUnavailable.Error())
		return
	}
	run, project, sessions, ok := s.runScope(w, r)
	if !ok {
		return
	}
	var in struct {
		Decision string `json:"decision"`
		Message  string `json:"message"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Decision != "once" && in.Decision != "always" && in.Decision != "reject" {
		writeError(w, http.StatusBadRequest, "decisión inválida", "once, always o reject")
		return
	}
	items, err := s.oc.Client().Permissions(r.Context(), project.Path)
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, item := range items {
		if item.ID == r.PathValue("requestID") && sessions[item.SessionID] {
			claimOwner := planner.NewPermissionClaimOwner("human-run")
			claimed, claimErr := s.store.ClaimPermissionReply(r.Context(), item.SessionID, item.ID, claimOwner)
			if claimErr != nil {
				s.fail(w, claimErr)
				return
			}
			if !claimed {
				writeError(w, http.StatusConflict, "el permiso ya fue respondido", planner.ErrPermissionClaimed.Error())
				return
			}
			owned, ownErr := s.store.RenewPermissionReplyClaim(r.Context(), item.SessionID, item.ID, claimOwner)
			if ownErr != nil || !owned {
				_ = s.store.ReleasePermissionReplyOwned(context.Background(), item.SessionID, item.ID, claimOwner)
				writeError(w, http.StatusConflict, "el permiso ya fue respondido", planner.ErrPermissionClaimed.Error())
				return
			}
			replyCtx, cancel := context.WithTimeout(r.Context(), planner.PermissionReplyTimeout)
			err = s.oc.Client().ReplyPermission(replyCtx, item.SessionID, item.ID, in.Decision, in.Message)
			cancel()
			if err != nil {
				if opencode.IsDefinitivePermissionError(err) {
					_ = s.store.ReleasePermissionReplyOwned(context.Background(), item.SessionID, item.ID, claimOwner)
				} else {
					// Ambiguous: the human reply may already have been
					// applied; persist the uncertain trace past the lease.
					_ = s.store.MarkPermissionReplyUncertain(context.Background(), project.ID, run.ID, item.SessionID, item.ID)
				}
				s.fail(w, err)
				return
			}
			_, _ = s.store.MarkPermissionReplyCompletedOwned(context.Background(), item.SessionID, item.ID, claimOwner)
			if in.Decision == "always" {
				_ = s.store.SetToolPolicy(r.Context(), project.ID, item.Action, "allow")
			}
			_ = s.store.ResolvePermissionDecision(r.Context(), project.ID, run.ID, item.SessionID, item.ID, in.Decision, s.store.TelemetryEnabled(r.Context()))
			if s.resolver != nil {
				go s.resolver.ResolvePermission(context.Background(), r.PathValue("id"), item.ID, in.Decision)
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
	}
	writeError(w, http.StatusNotFound, "permiso no encontrado para esta ejecución", "")
}

func (s *Server) runScope(w http.ResponseWriter, r *http.Request) (planner.Run, planner.Project, map[string]bool, bool) {
	run, err := s.store.GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return run, planner.Project{}, nil, false
	}
	plan, err := s.store.GetPlan(r.Context(), run.PlanID)
	if err != nil {
		s.fail(w, err)
		return run, planner.Project{}, nil, false
	}
	project, err := s.store.GetProject(r.Context(), plan.ProjectID)
	if err != nil {
		s.fail(w, err)
		return run, planner.Project{}, nil, false
	}
	sessions := map[string]bool{}
	for _, st := range run.Steps {
		if st.SessionID != "" {
			sessions[st.SessionID] = true
		}
	}
	if id, err := s.store.RunSession(r.Context(), run.ID); err == nil && id != "" {
		sessions[id] = true
	}
	return run, project, sessions, true
}

func (s *Server) runAnalyze(w http.ResponseWriter, r *http.Request) {
	if s.assistant == nil {
		writeError(w, http.StatusServiceUnavailable, "asistente no disponible", "")
		return
	}
	if _, err := s.store.GetRun(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	go func() {
		_ = s.assistant.AnalyzeRun(context.Background(), r.PathValue("id"))
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "analyzing"})
}

func (s *Server) sessionMessages(w http.ResponseWriter, r *http.Request) {
	if s.oc.Client() == nil {
		writeError(w, http.StatusServiceUnavailable, "opencode no disponible", opencode.ErrUnavailable.Error())
		return
	}
	msgs, err := s.oc.Client().Messages(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if msgs == nil {
		msgs = []opencode.Message{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": msgs})
}

func (s *Server) approveStep(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Approved bool `json:"approved"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !s.runner.Approve(r.PathValue("id"), r.PathValue("stepID"), in.Approved) {
		writeError(w, http.StatusNotFound, "no hay una aprobación pendiente para ese paso", "")
		return
	}
	if s.resolver != nil {
		go s.resolver.ResolveApproval(context.Background(), r.PathValue("id"), r.PathValue("stepID"), in.Approved)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"approved": in.Approved})
}

func (s *Server) cancelRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.runner.Cancel(id)
	writeJSON(w, http.StatusAccepted, map[string]any{"id": id, "status": "canceling"})
}

func (s *Server) retryRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.runner.Running(id) {
		writeError(w, http.StatusConflict, "la ejecución anterior todavía se está cerrando", "esperá un segundo y reintentá")
		return
	}
	var in struct {
		StepID string `json:"step_id"`
	}
	if !decode(w, r, &in) {
		return
	}
	run, startAt, oldSessions, err := s.store.RetryRunFrom(r.Context(), id, strings.TrimSpace(in.StepID))
	if err != nil {
		writeError(w, http.StatusBadRequest, "no se puede reintentar", err.Error())
		return
	}
	s.deleteSessionIDs(r.Context(), oldSessions)
	s.runner.StartAt(context.Background(), run.ID, startAt)
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) listProjectRuns(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListRuns(r.Context(), r.PathValue("id"), 30)
	if err != nil {
		s.fail(w, err)
		return
	}
	if items == nil {
		items = []planner.Run{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

// ---- helpers ----

func decode(w http.ResponseWriter, r *http.Request, out any) bool {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 32<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body", err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg, detail string) {
	body := map[string]any{"error": msg}
	if detail != "" {
		body["detail"] = detail
	}
	writeJSON(w, status, body)
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	msg := http.StatusText(status)
	if errors.Is(err, planner.ErrNotFound) {
		status = http.StatusNotFound
		msg = http.StatusText(status)
	}
	if errors.Is(err, opencode.ErrUnavailable) {
		status = http.StatusServiceUnavailable
		msg = "opencode no disponible"
	}
	writeError(w, status, msg, err.Error())
}

func assistantFailure(err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{"eof", "connection reset", "broken pipe", "connection refused"} {
		if strings.Contains(msg, needle) {
			return fmt.Errorf("opencode se reinició o cerró la conexión. Reintentá el mensaje. (%v)", err)
		}
	}
	return err
}

func prepareDir(input string) (string, error) {
	dir := strings.TrimSpace(input)
	if dir == "" {
		return "", errors.New("empty path")
	}
	if strings.HasPrefix(dir, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, strings.TrimPrefix(dir, "~"))
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", abs)
	}
	return abs, nil
}

func (s *Server) spa() http.Handler {
	// A built bundle on disk wins: it is the dev server's output and the
	// operator's override. Without it, use the bundle embedded in the binary.
	if _, err := os.Stat(filepath.Join(s.webDir, "index.html")); err == nil {
		return diskSPA(s.webDir)
	}
	sub, err := fs.Sub(webui.FS, "dist")
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "Nexus Planner UI not built", http.StatusNotFound)
		})
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}
		if f, err := sub.Open(clean); err == nil {
			_ = f.Close()
			fileServer.ServeHTTP(w, r)
			return
		}
		index, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			http.Error(w, "Nexus Planner UI not built. Run `make web`.", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	})
}

func diskSPA(webDir string) http.Handler {
	fs := http.FileServer(http.Dir(webDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		if info, err := os.Stat(filepath.Join(webDir, filepath.Clean(r.URL.Path))); err == nil && !info.IsDir() {
			fs.ServeHTTP(w, r)
			return
		}
		index := filepath.Join(webDir, "index.html")
		if _, err := os.Stat(index); err != nil {
			http.Error(w, "Nexus Planner UI not built. Run `make web`.", http.StatusNotFound)
			return
		}
		http.ServeFile(w, r, index)
	})
}
