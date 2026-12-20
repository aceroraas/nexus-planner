// Package assistant implements the chat that helps a person create and improve
// plans. It is one persistent opencode session per project plus a tiny action
// protocol: the model can emit <nexus-action> JSON blocks that Nexus executes.
package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nexus/internal/jev"
	"nexus/internal/mcpconfig"
	"nexus/internal/opencode"
	"nexus/internal/permissions"
	"nexus/internal/planner"

	"github.com/google/uuid"
)

// JevPermissions is the optional Decisiones con Jev capability for assistant
// tool permissions. A nil service or an unconfigured key leaves behavior
// exactly as before (everything human, no calls, no trace).
type JevPermissions interface {
	Configured(context.Context) bool
	Threshold() float64
	JudgePermission(context.Context, jev.PermissionInput) (jev.PermissionDecision, error)
}

type MCPManager interface {
	ListGlobal() ([]mcpconfig.Config, error)
	UpsertGlobal(mcpconfig.Config) error
	RemoveGlobal(string) error
}

type Runner interface {
	Start(ctx context.Context, runID string)
	StartAt(ctx context.Context, runID string, startAt int)
	Cancel(runID string)
	Approve(runID, stepID string, approved bool) bool
}

// Version is the Nexus Planner version the assistant knows about.
const Version = "0.4.0"

// ErrBusy is returned when a turn is already running in the global session.
var ErrBusy = fmt.Errorf("el asistente ya está respondiendo otra consulta")

// ErrNotUserMessage is returned when resend/undo targets an assistant message.
var ErrNotUserMessage = errors.New("el mensaje debe ser de la persona")

// ErrNotLatestMessage is returned when resend/undo targets an older turn.
var ErrNotLatestMessage = errors.New("solo se puede reenviar o deshacer el último mensaje de la persona")

// ErrRewindBoundary is returned when opencode cannot locate the turn to revert.
var ErrRewindBoundary = errors.New("no se pudo rebobinar el contexto de opencode")

// Notifier receives the final text of a global assistant turn. Telegram uses
// it to warn the person when the web UI is not in the foreground.
type Notifier interface {
	AssistantReady(ctx context.Context, text string)
}

// GlobalJob is the state of the current (or last) background assistant turn.
type GlobalJob struct {
	ID         string     `json:"id,omitempty"`
	Status     string     `json:"status"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Error      string     `json:"error,omitempty"`
}

// PageContext is the optional snapshot of the page a web turn was sent from.
// It is a closed allowlist: five fields, never a full project, plan or run.
type PageContext struct {
	Route     string `json:"route,omitempty"`
	ProjectID string `json:"project_id,omitempty"`
	PlanID    string `json:"plan_id,omitempty"`
	RunID     string `json:"run_id,omitempty"`
	Title     string `json:"title,omitempty"`
}

const (
	maxPageRouteRunes = 300
	maxPageTitleRunes = 300
	maxPageIDRunes    = 100
)

type Service struct {
	store  *planner.Store
	client *opencode.Client
	runner Runner
	logger *slog.Logger

	busy     atomic.Bool
	jobMu    sync.Mutex
	job      *GlobalJob
	notifier Notifier
	mcp      MCPManager
	jev      JevPermissions

	permMu          sync.Mutex
	seenPermissions map[string]bool
	turnMu          sync.RWMutex
	turnProjectID   string
	turnRoot        string
	turnMode        string

	analysisMu   sync.Mutex
	analysisBusy map[string]bool

	sessionLocksMu sync.Mutex
	sessionLocks   map[string]*sync.Mutex
}

// SetJev wires the optional Jev permission classifier for the global
// assistant. It is optional and safe to omit (tests and unconfigured daemons).
func (s *Service) SetJev(j JevPermissions) { s.jev = j }

func (s *Service) setTurnPermissionContext(ctx context.Context, projectID string) {
	projectID = strings.TrimSpace(projectID)
	root, mode := "", ""
	if projectID != "" {
		if project, err := s.store.GetProject(ctx, projectID); err == nil {
			root, mode = project.Path, strings.TrimSpace(project.JevMode)
		}
	}
	s.turnMu.Lock()
	s.turnProjectID, s.turnRoot, s.turnMode = projectID, root, mode
	s.turnMu.Unlock()
}

func (s *Service) clearTurnPermissionContext() {
	s.turnMu.Lock()
	s.turnProjectID, s.turnRoot, s.turnMode = "", "", ""
	s.turnMu.Unlock()
}

func (s *Service) turnPermissionContext() (string, string, string) {
	s.turnMu.RLock()
	defer s.turnMu.RUnlock()
	return s.turnProjectID, s.turnRoot, s.turnMode
}

// ClassifyGlobalPermission returns the deterministic label/order for a
// pending assistant permission request. It never approves anything and works
// without a Jev key; without a resolvable project root, allowlist stays off.
func (s *Service) ClassifyGlobalPermission(ctx context.Context, item opencode.PermissionRequest) permissions.Classification {
	_, root, _ := s.turnPermissionContext()
	return permissions.Classify(item, root)
}

// planSupportRules keeps the assistant's helping behavior explicit: it must
// separate objective from plan, propose a real lane, and explain the result.
const planSupportRules = `- Cómo ayudás con objetivos y planes:
  - Si te piden un plan, identificá primero el objetivo y su criterio de éxito; si falta, preguntá antes de inventarlo.
  - Proponé el plan como carril: pasos ordenados, dependencias, criterios de aceptación por paso y un cierre de verificación cuando haga falta.
  - Revisá que el plan cubra el objetivo y que cada paso sea ejecutable por opencode; si algo no encaja, decilo y proponé el ajuste.
  - Si la tarea existe, vinculá el plan con task_id; si es nueva, usá create_objective. No dejes un plan suelto si hay un objetivo concreto.
  - No te limites a emitir JSON: explicá el porqué del carril, qué se verifica y qué decide la persona. Al terminar, resumí qué quedó y el próximo paso.
  - Si la persona mezcla objetivo con plan, corregilo con suavidad y mostrá la separación con su caso concreto.`

const noInteractiveFormRule = "- No uses herramientas interactivas de preguntas/formularios (question): Nexus no muestra esos formularios y la sesión quedaría esperando para siempre. Si necesitás preguntar algo, escribilo en texto plano y terminá el turno.\n"

const nexusEcosystemRules = `- Mapa de Nexus (qué hace cada botón):
  - Proyecto → Tareas: objetivos. "Nueva tarea" crea objetivo y detalle; el botón de ejecutar lanza; la papelera borra.
  - Proyecto → Planes: carriles. "Nuevo plan" crea nombre, estrategia y criterios; "Ejecutar" lanza; la papelera borra.
  - Proyecto → Runs: historial. Abrí un run para ver pasos, sesión, permisos, tokens y errores.
  - Proyecto → Secretos: variables cifradas del proyecto o globales; el valor nunca se muestra.
  - Proyecto → Automatizaciones: rutinas de opencode; Nexus solo las muestra, ejecuta, pausa o activa.
  - Proyecto → Disparadores: intervalos o webhooks de Nexus con destino plan o tarea; pausar, activar o borrar.
  - Proyecto → Permisos: tools con "Permitir siempre" guardado; "Revocar" vuelve a preguntar. Si el asistente pide permiso, aparece una tarjeta en el chat con Permitir una vez, Permitir siempre o Rechazar.
  - Proyecto → Alertas: Telegram del proyecto, chat y eventos.
  - Global: Asistente (chat, modelo, flotante), Telegram (bots), Secretos globales, Skills (global/proyecto, find-skills), MCP (config global), Nuevo proyecto.
  - Botones clave: "Analizar carpeta" arma el brief; "Agregar con IA" abre el asistente; "Buscar con IA" usa find-skills; "Permitir siempre" guarda política; "Reintentar" retoma desde el paso fallido; "Cancelar" corta el run; "Aprobar/Rechazar" son gates humanos.
- Relaciones: Proyecto 1..n tareas, planes, runs, secretos, disparadores y alertas. Tarea 0..1 plan; plan 1..n pasos; run 1..n pasos ejecutados; cada paso abre una sesión opencode. Un run de tarea lleva objetivo y detalle; un run de plan suelto no. Skills globales o de proyecto; MCP global; secreto de proyecto pisa al global; permisos por proyecto.
- Manos de opencode: read, grep, glob, bash, edit, write, webfetch, task, skills y tools de MCP. Si falta un permiso, pedí "Permitir siempre" o guiá a Proyecto → Permisos.
- Fuentes para hablar de un proyecto: brief (máximo 2.000), planes, tareas, runs y sus errores. Si está abierto, también secretos (solo nombres), disparadores, alertas y permisos. Para código y archivos, usá read, grep, glob y bash de opencode en project.path; no inventes. Si falta algo, preguntá o pedí que abran la página.`

func New(store *planner.Store, client *opencode.Client, runner Runner, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{store: store, client: client, runner: runner, logger: logger}
}

func (s *Service) SetNotifier(n Notifier)     { s.notifier = n }
func (s *Service) SetMCPManager(m MCPManager) { s.mcp = m }

// GlobalJobStatus returns a copy of the current or last global turn.
func (s *Service) GlobalJobStatus() GlobalJob {
	s.jobMu.Lock()
	defer s.jobMu.Unlock()
	if s.busy.Load() {
		if s.job != nil && s.job.Status == "running" {
			return *s.job
		}
		return GlobalJob{Status: "running"}
	}
	if s.job != nil {
		return *s.job
	}
	return GlobalJob{Status: "idle"}
}

// GlobalJobRunning tells the API whether a global turn is in flight.
func (s *Service) GlobalJobRunning() bool { return s.busy.Load() }

// ClaimGlobalIdle atomically claims the global turn slot for a history
// mutation such as clear: it fails while a turn is running, and while held
// no new turn/resend/undo can begin, so a concurrent send cannot slip
// between the running check and the conditional delete.
func (s *Service) ClaimGlobalIdle() bool { return s.busy.CompareAndSwap(false, true) }

// ReleaseGlobalClaim returns the slot taken by ClaimGlobalIdle.
func (s *Service) ReleaseGlobalClaim() { s.busy.Store(false) }

func (s *Service) beginTurn() error {
	if !s.busy.CompareAndSwap(false, true) {
		return ErrBusy
	}
	return nil
}

func (s *Service) endTurn() { s.busy.Store(false) }

func (s *Service) setJob(job *GlobalJob) {
	s.jobMu.Lock()
	s.job = job
	s.jobMu.Unlock()
}

func (s *Service) ResetGlobalJob() {
	s.jobMu.Lock()
	s.job = nil
	s.jobMu.Unlock()
}

func (s *Service) finishJob(id, status, errText string) {
	s.jobMu.Lock()
	defer s.jobMu.Unlock()
	if s.job == nil || s.job.ID != id {
		return
	}
	now := time.Now()
	s.job.Status = status
	s.job.Error = errText
	s.job.FinishedAt = &now
}

func (s *Service) notify(text string) {
	if s.notifier == nil {
		return
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s.notifier.AssistantReady(callCtx, text)
}

type telegramAction struct {
	Enabled        *bool   `json:"enabled"`
	ChatID         *string `json:"chat_id"`
	UseGlobalChat  *bool   `json:"use_global_chat"`
	NotifySuccess  *bool   `json:"notify_success"`
	NotifyFailure  *bool   `json:"notify_failure"`
	NotifyApproval *bool   `json:"notify_approval"`
	NotifyProgress *bool   `json:"notify_progress"`
}

type action struct {
	Action          string            `json:"action"`
	ProjectID       string            `json:"project_id"`
	Title           string            `json:"title"`
	Description     string            `json:"description"`
	Status          string            `json:"status"`
	Priority        *int              `json:"priority"`
	PlanID          string            `json:"plan_id"`
	TaskID          string            `json:"task_id"`
	RunID           string            `json:"run_id"`
	StepID          string            `json:"step_id"`
	MCPType         string            `json:"mcp_type"`
	URL             string            `json:"url"`
	Command         []string          `json:"command"`
	Environment     map[string]string `json:"environment"`
	Headers         map[string]string `json:"headers"`
	Enabled         *bool             `json:"enabled"`
	Name            string            `json:"name"`
	Path            string            `json:"path"`
	PlanName        string            `json:"plan_name"`
	PlanDescription string            `json:"plan_description"`
	Model           string            `json:"model"`
	Effort          string            `json:"effort"`
	Instructions    string            `json:"instructions"`
	Steps           []planner.Step    `json:"steps"`
	DueAt           *string           `json:"due_at"`
	RepeatSeconds   *int              `json:"repeat_seconds"`
	Mode            string            `json:"mode"`
	DirectPrompt    string            `json:"direct_prompt"`
	Directory       string            `json:"directory"`
	Skills          []string          `json:"skills"`
	Secrets         []string          `json:"secrets"`
	Clear           []string          `json:"clear"`
	UnlinkPlan      bool              `json:"unlink_plan"`
	TriggerID       string            `json:"trigger_id"`
	Kind            string            `json:"kind"`
	IntervalSeconds int               `json:"interval_seconds"`
	Telegram        *telegramAction   `json:"telegram"`
}

type ActionResult struct {
	Type      string `json:"type"`
	OK        bool   `json:"ok"`
	Handoff   bool   `json:"handoff,omitempty"`
	Detail    string `json:"detail"`
	Link      string `json:"link,omitempty"`
	ProjectID string `json:"project_id,omitempty"`
	PlanID    string `json:"plan_id,omitempty"`
	RunID     string `json:"run_id,omitempty"`
	TaskID    string `json:"task_id,omitempty"`
}

var (
	blockRe  = regexp.MustCompile(`(?s)<nexus-action>\s*(\{.*?\})\s*</nexus-action>`)
	fenceRe  = regexp.MustCompile("(?s)```nexus-action\\s*(\\{.*?\\})\\s*```")
	actionRe = regexp.MustCompile(`(?s)<nexus-action>.*?</nexus-action>|` + "```nexus-action.*?```")
)

const assistantFormCancelMessage = "Este chat de Nexus no puede mostrar formularios interactivos (question/form). La pregunta queda registrada en el chat; respondé en texto plano y terminá el turno."

var (
	sessionFormPollInterval = time.Second
	formPollBaseBackoff     = 200 * time.Millisecond
	formPollMaxBackoff      = 5 * time.Second
	formPollMaxFailures     = 3
	// After a form is cancelled opencode resumes the turn and may ask a
	// second question a few hundred ms after the re-wait already reported
	// idle. The final poll keeps checking for this bounded grace so that
	// late question is captured instead of lost.
	formFinalGrace     = 900 * time.Millisecond
	formFinalGracePoll = 100 * time.Millisecond
)

// maxFinalPollRewaits bounds how many times a cancelled form may restart the
// same turn, so a broken agent cannot keep the poll loop alive forever.
const maxFinalPollRewaits = 8

func isNotFoundError(err error) bool {
	return opencode.IsNotFound(err)
}

// lockSession serializes turns (and their form/permission pollers) on the same
// opencode session. Project and run chats used to run two pollers at once and
// both could cancel/attach the same question form.
func (s *Service) lockSession(sessionID string) func() {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return func() {}
	}
	s.sessionLocksMu.Lock()
	if s.sessionLocks == nil {
		s.sessionLocks = map[string]*sync.Mutex{}
	}
	mu := s.sessionLocks[id]
	if mu == nil {
		mu = &sync.Mutex{}
		s.sessionLocks[id] = mu
	}
	s.sessionLocksMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

var errEmptyAssistantForm = errors.New("formulario interactivo sin texto")

// cancelPendingForms lists and dismisses interactive forms owned by this
// session/turn, returning their deterministic question/option texts. Forms
// belonging to another session or present before this turn (ignore) are not
// touched so a stale/child form is never canceled or pasted into this chat.
func (s *Service) cancelPendingFormsFiltered(ctx context.Context, sessionID string, ignore map[string]bool) ([]string, error) {
	if s.client == nil || strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	pollCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	items, err := s.client.Forms(pollCtx, sessionID)
	cancel()
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, nil
	}
	var questions []string
	var cancelErrs []string
	var emptyErr error
	for _, form := range items {
		if owner := strings.TrimSpace(form.SessionID); owner != "" && owner != sessionID {
			continue
		}
		if ignore != nil && ignore[form.ID] {
			continue
		}
		q := form.QuestionText()
		if q == "" {
			q = "(formulario interactivo sin texto)"
			if emptyErr == nil {
				emptyErr = fmt.Errorf("%w: %s", errEmptyAssistantForm, form.ID)
			}
		}
		questions = append(questions, q)
		formCtx, cancelForm := context.WithTimeout(ctx, 5*time.Second)
		err := s.client.CancelForm(formCtx, sessionID, form.ID, assistantFormCancelMessage)
		cancelForm()
		if err != nil {
			if isNotFoundError(err) {
				continue
			}
			if s.logger != nil {
				s.logger.Warn("assistant.form_cancel", "session", sessionID, "form", form.ID, "err", err)
			}
			cancelErrs = append(cancelErrs, err.Error())
			continue
		}
		if s.logger != nil {
			s.logger.Info("assistant.form_cancelled", "session", sessionID, "form", form.ID, "title", form.Title)
		}
	}
	if emptyErr != nil {
		if len(cancelErrs) > 0 {
			return questions, fmt.Errorf("%w; cancelar formulario: %s", emptyErr, strings.Join(cancelErrs, "; "))
		}
		return questions, emptyErr
	}
	if len(cancelErrs) > 0 {
		return questions, fmt.Errorf("cancelar formulario de opencode: %s", strings.Join(cancelErrs, "; "))
	}
	return questions, nil
}

func (s *Service) cancelPendingForms(ctx context.Context, sessionID string) ([]string, error) {
	return s.cancelPendingFormsFiltered(ctx, sessionID, nil)
}

type formPollError struct {
	Questions []string
	Cause     error
}

func (e *formPollError) Error() string {
	msg := "no pude consultar/cancelar formularios de opencode"
	if qs := appendUniqueQuestions(nil, e.Questions); len(qs) > 0 {
		msg += ": " + strings.Join(qs, "\n")
	}
	if e.Cause != nil {
		msg += " (" + e.Cause.Error() + ")"
	}
	return msg
}

func (e *formPollError) Unwrap() error { return e.Cause }

type formContextError struct {
	Questions []string
	Cause     error
}

func (e *formContextError) Error() string {
	msg := "el turno se interrumpió con una pregunta pendiente (formulario de opencode)"
	if qs := appendUniqueQuestions(nil, e.Questions); len(qs) > 0 {
		msg += ": " + strings.Join(qs, "\n")
	}
	if e.Cause != nil {
		msg += " (" + e.Cause.Error() + ")"
	}
	return msg
}

func (e *formContextError) Unwrap() error { return e.Cause }

func withFormQuestions(err error, questions []string) error {
	if err == nil {
		return nil
	}
	var formErr *formPollError
	if errors.As(err, &formErr) {
		return err
	}
	var ctxErr *formContextError
	if errors.As(err, &ctxErr) {
		return err
	}
	qs := appendUniqueQuestions(nil, questions)
	if len(qs) == 0 {
		return err
	}
	return &formContextError{Questions: qs, Cause: err}
}

func capturedFormAbort(err error) (string, bool) {
	var formErr *formPollError
	if errors.As(err, &formErr) {
		return "No pude responder: " + err.Error(), true
	}
	var ctxErr *formContextError
	if errors.As(err, &ctxErr) {
		return "No pude responder: " + err.Error(), true
	}
	return "", false
}

func (s *Service) saveAssistantFormFailure(ctx context.Context, projectID string, user planner.AssistantMessage, err error) (planner.AssistantMessage, planner.AssistantMessage, error) {
	if text, ok := capturedFormAbort(err); ok {
		saveCtx := ctx
		var cancel context.CancelFunc
		if ctx.Err() != nil {
			saveCtx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		}
		if reply, saveErr := s.store.AddAssistantMessage(saveCtx, planner.AssistantMessage{ProjectID: projectID, Role: "assistant", Content: text}); saveErr == nil {
			if cancel != nil {
				cancel()
			}
			return user, reply, err
		}
		if cancel != nil {
			cancel()
		}
	}
	return user, planner.AssistantMessage{}, err
}

func (s *Service) saveRunFormFailure(ctx context.Context, runID string, user planner.AssistantMessage, err error) (planner.AssistantMessage, planner.AssistantMessage, error) {
	if text, ok := capturedFormAbort(err); ok {
		saveCtx := ctx
		var cancel context.CancelFunc
		if ctx.Err() != nil {
			saveCtx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		}
		if reply, saveErr := s.store.AddRunMessage(saveCtx, planner.AssistantMessage{Role: "assistant", Content: text, Actions: "[]"}, runID); saveErr == nil {
			if cancel != nil {
				cancel()
			}
			return user, reply, err
		}
		if cancel != nil {
			cancel()
		}
	}
	return user, planner.AssistantMessage{}, err
}

func (s *Service) saveAnalysisFormFailure(ctx context.Context, runID string, err error) {
	if text, ok := capturedFormAbort(err); ok {
		saveCtx := ctx
		var saveCancel context.CancelFunc
		if ctx.Err() != nil {
			saveCtx, saveCancel = context.WithTimeout(context.Background(), 10*time.Second)
		}
		_, _ = s.store.AddRunMessage(saveCtx, planner.AssistantMessage{Role: "assistant", Content: text, Actions: "[]"}, runID)
		if saveCancel != nil {
			saveCancel()
		}
	}
}

type formPoller struct {
	service   *Service
	sessionID string
	ignore    map[string]bool
	failures  int
	cancelled int
	// totalCancelled counts every form cancelled during the turn; it arms
	// the final-poll grace for a late second question after a re-wait.
	totalCancelled int
	questions      []string
	disabled       bool
}

func (s *Service) newFormPoller(sessionID string) *formPoller {
	return &formPoller{service: s, sessionID: sessionID, ignore: map[string]bool{}}
}

// warmup checks the Forms endpoint before posting a prompt (with backoff) and
// records pre-existing forms as ignored so they are never canceled or pasted
// into this turn. Persistent endpoint errors abort before posting.
func (p *formPoller) warmup(ctx context.Context) (time.Duration, error) {
	if p == nil || p.disabled || p.service == nil || p.service.client == nil {
		return 0, nil
	}
	if p.ignore == nil {
		p.ignore = map[string]bool{}
	}
	for {
		pollCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		items, err := p.service.client.Forms(pollCtx, p.sessionID)
		cancel()
		if err == nil {
			for _, form := range items {
				if owner := strings.TrimSpace(form.SessionID); owner == "" || owner == p.sessionID {
					p.ignore[form.ID] = true
				}
			}
			p.failures = 0
			return sessionFormPollInterval, nil
		}
		if isNotFoundError(err) {
			p.disabled = true
			return 0, nil
		}
		p.failures++
		if p.failures >= formPollMaxFailures {
			return 0, &formPollError{Questions: append([]string{}, p.questions...), Cause: err}
		}
		delay := formPollBaseBackoff
		for i := 1; i < p.failures; i++ {
			delay *= 2
			if delay >= formPollMaxBackoff {
				delay = formPollMaxBackoff
				break
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0, withFormQuestions(ctx.Err(), p.questions)
		case <-timer.C:
		}
	}
}

// poll checks pending owned forms and returns the delay before the next check.
// Zero means forms are unsupported (404) and polling can stop.
func (p *formPoller) poll(ctx context.Context) (time.Duration, error) {
	if p == nil || p.disabled || p.service == nil {
		return 0, nil
	}
	qs, err := p.service.cancelPendingFormsFiltered(ctx, p.sessionID, p.ignore)
	if len(qs) > 0 {
		p.questions = appendUniqueQuestions(p.questions, qs)
		p.cancelled += len(qs)
		p.totalCancelled += len(qs)
	}
	if err == nil {
		p.failures = 0
		return sessionFormPollInterval, nil
	}
	if errors.Is(err, errEmptyAssistantForm) {
		return 0, &formPollError{Questions: append([]string{}, p.questions...), Cause: err}
	}
	if isNotFoundError(err) {
		p.disabled = true
		return 0, nil
	}
	p.failures++
	if p.failures >= formPollMaxFailures {
		return 0, &formPollError{Questions: append([]string{}, p.questions...), Cause: err}
	}
	delay := formPollBaseBackoff
	for i := 1; i < p.failures; i++ {
		delay *= 2
		if delay >= formPollMaxBackoff {
			delay = formPollMaxBackoff
			break
		}
	}
	return delay, nil
}

// finalPoll runs one last poll after Wait reports completion so a form that
// appeared after the previous timer tick is not silently lost. A transient
// endpoint error is retried with the existing backoff until answered. The
// returned count tells the caller how many owned forms were dismissed: opencode
// continues the same turn after a form is cancelled, so the caller must wait
// again instead of returning while the agent runs invisibly (and a second
// question would otherwise be lost).
func (p *formPoller) finalPoll(ctx context.Context) (int, error) {
	if p == nil || p.disabled || p.service == nil {
		return 0, nil
	}
	p.cancelled = 0
	var graceDeadline time.Time
	for {
		delay, err := p.poll(ctx)
		if err != nil {
			return p.cancelled, err
		}
		if p.disabled {
			return p.cancelled, nil
		}
		if p.failures == 0 {
			if p.cancelled > 0 {
				return p.cancelled, nil
			}
			// A form was cancelled earlier in this turn: opencode resumed
			// and a second question may appear shortly after the re-wait
			// reported idle. Keep polling for a bounded grace.
			if p.totalCancelled == 0 || formFinalGrace <= 0 {
				return p.cancelled, nil
			}
			if graceDeadline.IsZero() {
				graceDeadline = time.Now().Add(formFinalGrace)
			}
			if !time.Now().Before(graceDeadline) {
				return p.cancelled, nil
			}
			delay = formFinalGracePoll
			if remaining := time.Until(graceDeadline); remaining < delay {
				delay = remaining
			}
		} else if delay <= 0 {
			return p.cancelled, nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return p.cancelled, withFormQuestions(ctx.Err(), p.questions)
		case <-timer.C:
		}
	}
}

// captureFinal makes one last bounded attempt to capture (and cancel) a
// pending question before the turn is abandoned, using a fresh context so a
// cancelled/timed-out turn context does not lose a question that was never
// polled. Captured questions land in p.questions.
func (p *formPoller) captureFinal() {
	if p == nil || p.disabled || p.service == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = p.finalPoll(ctx)
}

func (s *Service) initialFormCheck(ctx context.Context, poller *formPoller) (time.Duration, error) {
	if poller == nil {
		return 0, nil
	}
	return poller.warmup(ctx)
}

func (s *Service) interruptSession(sessionID string) {
	if s.client == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = s.client.Interrupt(callCtx, sessionID)
	cancel()
}

// interruptAfterPromptError interrupts only when the prompt may have been
// accepted (ambiguous 5xx/network/timeout). A definitive 4xx rejection means
// no turn started; interrupting would kill an unrelated legitimate turn.
// Before interrupting, a pending question is captured so it is not lost.
func (s *Service) interruptAfterPromptError(sessionID string, poller *formPoller, err error) error {
	if opencode.PromptDefinitivelyRejected(err) {
		return err
	}
	if poller != nil {
		poller.captureFinal()
		err = withFormQuestions(err, poller.questions)
	}
	s.interruptSession(sessionID)
	return err
}

func (s *Service) waitTurn(ctx context.Context, sessionID string, initialFormDelay time.Duration, permInterval time.Duration, poller *formPoller, permTick func(context.Context) error) error {
	err := s.waitSessionLoop(ctx, sessionID, initialFormDelay, permInterval, poller, permTick)
	if err != nil {
		// Never leave the agent running invisibly after Nexus aborted the turn.
		s.interruptSession(sessionID)
		if poller != nil {
			err = withFormQuestions(err, poller.questions)
		}
	}
	return err
}

func appendUniqueQuestions(existing, add []string) []string {
	seen := map[string]bool{}
	for _, q := range existing {
		seen[q] = true
	}
	for _, q := range add {
		q = strings.TrimSpace(q)
		if q == "" || seen[q] {
			continue
		}
		seen[q] = true
		existing = append(existing, q)
	}
	return existing
}

func appendFormQuestions(text string, questions []string) string {
	var missing []string
	for _, q := range questions {
		q = strings.TrimSpace(q)
		if q == "" || strings.Contains(text, q) {
			continue
		}
		missing = appendUniqueQuestions(missing, []string{q})
	}
	if len(missing) == 0 {
		return text
	}
	block := "Pregunta pendiente (formulario de opencode):\n" + strings.Join(missing, "\n\n")
	if strings.TrimSpace(text) == "" {
		return block
	}
	return strings.TrimSpace(text) + "\n\n" + block
}

// waitSessionLoop waits for opencode while polling forms with exponential
// backoff and, optionally, permissions at a fixed interval. A persistent form
// endpoint error aborts the wait after formPollMaxFailures instead of hanging
// until the turn timeout.
func (s *Service) waitSessionLoop(ctx context.Context, sessionID string, initialFormDelay time.Duration, permInterval time.Duration, poller *formPoller, permTick func(context.Context) error) error {
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.client.Wait(waitCtx, sessionID) }()
	var formTimer *time.Timer
	var formC <-chan time.Time
	if poller != nil && !poller.disabled {
		if initialFormDelay <= 0 {
			initialFormDelay = sessionFormPollInterval
		}
		formTimer = time.NewTimer(initialFormDelay)
		defer formTimer.Stop()
		formC = formTimer.C
	}
	var permTicker *time.Ticker
	var permC <-chan time.Time
	if permTick != nil && permInterval > 0 {
		permTicker = time.NewTicker(permInterval)
		defer permTicker.Stop()
		permC = permTicker.C
	}
	finalRewaits := 0
	for {
		select {
		case err := <-done:
			if err != nil || ctx.Err() != nil {
				// Timeout/cancel/Wait failure: capture a pending question
				// that was never polled before abandoning the turn.
				if poller != nil {
					poller.captureFinal()
					if err == nil {
						err = ctx.Err()
					}
					err = withFormQuestions(err, poller.questions)
				}
				cancel()
				return err
			}
			if poller != nil && !poller.disabled {
				cancelled, finalErr := poller.finalPoll(ctx)
				if finalErr != nil {
					cancel()
					return finalErr
				}
				if cancelled > 0 {
					if finalRewaits >= maxFinalPollRewaits {
						cancel()
						return fmt.Errorf("opencode siguió pidiendo formularios interactivos tras %d cancelaciones", finalRewaits)
					}
					finalRewaits++
					// Cancelling a form lets opencode continue the same turn.
					// Wait again so the agent is never left running invisibly
					// and a second question is polled and cancelled too.
					done = make(chan error, 1)
					go func(out chan error) { out <- s.client.Wait(waitCtx, sessionID) }(done)
					if formTimer != nil {
						formTimer.Reset(sessionFormPollInterval)
						formC = formTimer.C
					}
					continue
				}
			}
			return err
		case <-ctx.Done():
			if poller != nil {
				poller.captureFinal()
			}
			cancel()
			if poller != nil {
				return withFormQuestions(ctx.Err(), poller.questions)
			}
			return ctx.Err()
		case <-formC:
			delay, err := poller.poll(ctx)
			if err != nil {
				cancel()
				return err
			}
			if delay <= 0 {
				formC = nil
			} else {
				formTimer.Reset(delay)
			}
		case <-permC:
			if permTick != nil {
				if err := permTick(ctx); err != nil {
					if poller != nil {
						poller.captureFinal()
						err = withFormQuestions(err, poller.questions)
					}
					cancel()
					return err
				}
			}
		}
	}
}

// waitSession keeps the legacy callback signature for tests/callers.
func (s *Service) waitSession(ctx context.Context, sessionID string, onTick func(context.Context)) error {
	done := make(chan error, 1)
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { done <- s.client.Wait(waitCtx, sessionID) }()
	if onTick != nil {
		onTick(ctx)
	}
	ticker := time.NewTicker(sessionFormPollInterval)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if onTick != nil {
				onTick(ctx)
			}
		}
	}
}

func (s *Service) Reply(ctx context.Context, projectID, text string) (planner.AssistantMessage, planner.AssistantMessage, error) {
	return s.ReplyWithFiles(ctx, projectID, text, nil)
}

func (s *Service) ReplyWithFiles(ctx context.Context, projectID, text string, files []opencode.PromptFile) (planner.AssistantMessage, planner.AssistantMessage, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, fmt.Errorf("mensaje vacío")
	}
	if s.client == nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, opencode.ErrUnavailable
	}
	project, err := s.store.GetProject(ctx, projectID)
	if err != nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, err
	}
	unlockProject := s.lockSession("project:" + project.ID)
	defer unlockProject()
	if err := s.validatePromptAttachments(files); err != nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, err
	}
	user, err := s.store.AddAssistantMessage(ctx, planner.AssistantMessage{
		ProjectID: projectID, Role: "user", Content: text,
	})
	if err != nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, err
	}
	user.Attachments, err = s.savePromptAttachments(ctx, user.ID, files)
	if err != nil {
		return user, planner.AssistantMessage{}, err
	}

	sessionID, err := s.ensureSession(ctx, project)
	if err != nil {
		return user, planner.AssistantMessage{}, err
	}
	unlockSession := s.lockSession(sessionID)
	defer unlockSession()
	prompt := s.prompt(ctx, project, text)
	callCtx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	poller := s.newFormPoller(sessionID)
	formDelay, err := s.initialFormCheck(callCtx, poller)
	if err != nil {
		return s.saveAssistantFormFailure(ctx, projectID, user, err)
	}
	if err := s.client.Prompt(callCtx, sessionID, prompt, nil, files); err != nil {
		return s.saveAssistantFormFailure(ctx, projectID, user, s.interruptAfterPromptError(sessionID, poller, err))
	}
	if err := s.waitTurn(callCtx, sessionID, formDelay, 0, poller, nil); err != nil {
		return s.saveAssistantFormFailure(ctx, projectID, user, err)
	}
	msgs, err := s.client.Messages(callCtx, sessionID)
	if err != nil {
		return s.saveAssistantFormFailure(ctx, projectID, user, withFormQuestions(err, poller.questions))
	}
	raw := lastAssistantText(msgs)
	results := s.runActions(ctx, project, raw)
	clean := strings.TrimSpace(actionRe.ReplaceAllString(raw, ""))
	clean = appendFormQuestions(clean, poller.questions)
	if clean == "" {
		clean = "Listo."
	}
	actionsJSON, _ := json.Marshal(results)
	reply, err := s.store.AddAssistantMessage(ctx, planner.AssistantMessage{
		ProjectID: projectID, Role: "assistant", Content: clean, Actions: string(actionsJSON),
	})
	return user, reply, err
}

func (s *Service) ensureSession(ctx context.Context, project planner.Project) (string, error) {
	if id, err := s.store.AssistantSession(ctx, project.ID); err == nil && id != "" {
		// The private opencode server may have restarted since the session was
		// stored. A dead id (real 404) is replaced instead of failing the chat
		// forever; a transient read error must not create a new session and
		// overwrite the stored pointer, losing the live context.
		if _, err := s.client.Session(ctx, id); err == nil {
			return id, nil
		} else if !isNotFoundError(err) {
			return "", err
		}
	} else if err != nil && !errors.Is(err, planner.ErrNotFound) {
		return "", err
	}
	model, effort := s.assistantModel(ctx)
	policies, _ := s.store.ToolPolicies(ctx, project.ID)
	session, err := s.client.CreateSession(ctx, "Nexus + opencode · "+project.Name, project.Path, model, effort, policies)
	if err != nil {
		return "", err
	}
	if err := s.store.SetAssistantSession(ctx, project.ID, session.ID); err != nil {
		return "", err
	}
	return session.ID, nil
}

func (s *Service) prompt(ctx context.Context, project planner.Project, text string) string {
	plans, _ := s.store.ListPlans(ctx, project.ID)
	tasks, _ := s.store.ListTasks(ctx, project.ID)
	var skills []opencode.Skill
	if s.client != nil {
		skills, _ = s.client.Skills(ctx, project.Path)
	}
	secretNames := []string{}
	if list, err := s.store.ListSecrets(ctx, project.ID); err == nil {
		for _, item := range list {
			secretNames = append(secretNames, item.Name+" ("+item.Scope+")")
		}
	}
	triggers, _ := s.store.ListTriggers(ctx, project.ID)
	policies, _ := s.store.ToolPolicies(ctx, project.ID)
	telegram, _ := s.store.ProjectTelegram(ctx, project.ID)
	contextJSON, _ := json.Marshal(map[string]any{
		"project":       map[string]string{"id": project.ID, "name": project.Name, "path": project.Path},
		"plans":         plans,
		"tasks":         tasks,
		"skills":        skills,
		"secret_names":  secretNames,
		"triggers":      triggers,
		"tool_policies": policies,
		"telegram":      telegram,
	})
	var b strings.Builder
	b.WriteString("Sos el asistente de Nexus Planner, un plano de control sobre opencode, y a la vez una sesión real de opencode en esta carpeta.\n")
	b.WriteString("Identidad: Nexus ordena, guarda, aprueba y dispara; opencode ejecuta con tools, skills y MCP. No sos un chat externo: pensás con el contexto de Nexus y actuás con las tools de opencode y las acciones de Nexus.\n")
	b.WriteString("Ayudás a crear, ordenar y mejorar planes, tareas y skills. Respondé breve y concreto para una persona.\n")
	b.WriteString(noInteractiveFormRule)
	b.WriteString("Podés leer, buscar, editar y ejecutar dentro de esta carpeta según los permisos de opencode. Para cambios durables de Nexus usá los bloques <nexus-action>; no edites SQLite a mano ni inventes endpoints.\n")
	b.WriteString("Si el MCP Engram está disponible, buscalo al empezar y guardá memoria del proyecto y de las decisiones importantes.\n\n")
	b.WriteString(s.systemContext(ctx))
	b.WriteString("\n")
	b.WriteString(planSupportRules)
	b.WriteString("\n")
	b.WriteString(nexusEcosystemRules)
	b.WriteString("\n\n")
	b.WriteString("Contexto actual (JSON):\n")
	b.Write(contextJSON)
	b.WriteString("\n\nAcciones disponibles. Para ejecutar una, incluí un bloque EXACTO:\n")
	b.WriteString(`<nexus-action>{"action":"create_project","name":"...","path":"/ruta/al/proyecto","description":"brief de hasta 2000 caracteres"}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"create_task","title":"...","description":"...","status":"todo","priority":1,"plan_id":""}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"create_task","title":"...","description":"...","status":"todo","mode":"direct","direct_prompt":"...","directory":"","model":"","effort":"","skills":[],"secrets":[]}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"run_task","task_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"create_objective","title":"objetivo","description":"detalle/criterios de éxito","priority":1,"plan_name":"enfoque","plan_description":"carril/criterios de aceptación","steps":[{"stage":"...","title":"...","prompt":"...","model":"","effort":"","skills":[],"approval":false}]}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"create_plan","name":"...","description":"carril/criterios de aceptación","task_id":"","model":"provider/model","effort":"high","steps":[{"stage":"...","title":"...","prompt":"...","model":"","effort":"","skills":[],"approval":false}]}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"update_plan","plan_id":"...","name":"...","description":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"run_plan","plan_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"create_trigger","name":"...","kind":"interval","plan_id":"","task_id":"","interval_seconds":86400,"enabled":true}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"set_trigger_enabled","trigger_id":"...","enabled":false}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"retry_run","project_id":"...","run_id":"...","step_id":""}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"cancel_run","project_id":"...","run_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"approve_step","project_id":"...","run_id":"...","step_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"reject_step","project_id":"...","run_id":"...","step_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"update_project","project_id":"...","name":"...","description":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"update_project_telegram","project_id":"...","telegram":{"enabled":true,"use_global_chat":true,"notify_success":true,"notify_failure":true,"notify_approval":true,"notify_progress":false}}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"update_task","project_id":"...","task_id":"...","status":"done","priority":0,"title":"...","description":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"delete_task","project_id":"...","task_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"delete_plan","project_id":"...","plan_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"delete_run","project_id":"...","run_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"delete_trigger","project_id":"...","trigger_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"delete_project","project_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"mcp_upsert","name":"...","mcp_type":"local","command":["..."],"environment":{"KEY":"VALUE"},"enabled":true}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"mcp_upsert","name":"...","mcp_type":"remote","url":"https://...","headers":{"Authorization":"Bearer ..."},"enabled":true}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"mcp_remove","name":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"create_skill","name":"...","description":"...","instructions":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"update_skill","name":"...","description":"...","instructions":"..."}</nexus-action>` + "\n\n")
	b.WriteString("Reglas: tarea = objetivo; plan = carril con pasos y criterios de aceptación. Ambos se complementan y tienen el mismo peso. create_objective crea ambos y los vincula. create_plan usa el proyecto actual; si recibe task_id, vincula esa tarea. Si hay un objetivo concreto, no dejes el plan suelto. ")
	b.WriteString("Campos de tarea en create_task/update_task: due_at (RFC3339 o YYYY-MM-DD; vacío borra), repeat_seconds, mode plan|direct, direct_prompt, directory, model, effort, skills, secrets, plan_id, unlink_plan y clear (lista de campos de texto a borrar). update_task conserva lo que no envías. ")
	b.WriteString("create_trigger acepta kind interval|webhook, un solo destino plan_id o task_id, interval_seconds y enabled. delete_trigger es un handoff: no borra, abre la UI. ")
	b.WriteString("Secretos y tokens de Telegram son alta humana en la UI: no los pidas, no los muestres y no los escribas en acciones. ")
	b.WriteString("Nunca borres por chat. Si piden borrar, preguntá si quieren que los lleves y emití delete_project, delete_task, delete_plan, delete_run o delete_trigger. Esas acciones no borran: devuelven un link para que la persona confirme en la UI. No afirmes que borraste. ")
	b.WriteString("Los pasos y el plan deben incluir criterios verificables; si el plan necesita un cierre, agregá un paso de verificación o aceptación. ")
	b.WriteString("Si un paso es un gate de aprobación humana, poné \"approval\": true. ")
	b.WriteString("Si el usuario pide algo que no podés hacer con esas acciones, explicá qué falta. ")
	b.WriteString("Después de las acciones, agregá una respuesta breve para la persona.\n\n")
	b.WriteString("Mensaje de la persona:\n" + text)
	return b.String()
}

func (s *Service) runActions(ctx context.Context, project planner.Project, raw string) []ActionResult {
	var out []ActionResult
	matches := blockRe.FindAllStringSubmatch(raw, -1)
	matches = append(matches, fenceRe.FindAllStringSubmatch(raw, -1)...)
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		var a action
		if err := json.Unmarshal([]byte(match[1]), &a); err != nil {
			out = append(out, ActionResult{Type: "invalid", OK: false, Detail: err.Error()})
			continue
		}
		out = append(out, s.execute(ctx, project, a))
	}
	if out == nil {
		out = []ActionResult{}
	}
	return out
}

func (s *Service) executeMCP(ctx context.Context, a action) ActionResult {
	if s.mcp == nil {
		return ActionResult{Type: a.Action, OK: false, Detail: "gestor de MCP no disponible"}
	}
	name := strings.TrimSpace(a.Name)
	if name == "" {
		return ActionResult{Type: a.Action, OK: false, Detail: "falta name"}
	}
	if a.Action == "mcp_remove" {
		if err := s.mcp.RemoveGlobal(name); err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		return ActionResult{Type: a.Action, OK: true, Detail: "MCP global quitado: " + name}
	}
	enabled := true
	if a.Enabled != nil {
		enabled = *a.Enabled
	}
	cfg := mcpconfig.Config{
		Name: name, Type: strings.TrimSpace(a.MCPType), Command: a.Command,
		Environment: a.Environment, URL: strings.TrimSpace(a.URL), Headers: a.Headers, Enabled: enabled,
	}
	if err := s.mcp.UpsertGlobal(cfg); err != nil {
		return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
	}
	return ActionResult{Type: a.Action, OK: true, Detail: "MCP global actualizado: " + name}
}

func (s *Service) execute(ctx context.Context, project planner.Project, a action) ActionResult {
	if a.Action == "mcp_upsert" || a.Action == "mcp_remove" {
		return s.executeMCP(ctx, a)
	}
	switch a.Action {
	case "create_project":
		name := strings.TrimSpace(a.Name)
		path := strings.TrimSpace(a.Path)
		if name == "" || path == "" {
			return ActionResult{Type: a.Action, OK: false, Detail: "faltan name y path del proyecto"}
		}
		description := strings.TrimSpace(a.Description)
		if len([]rune(description)) > planner.MaxProjectDescription {
			return ActionResult{Type: a.Action, OK: false, Detail: fmt.Sprintf("la descripción supera %d caracteres; resumí el proyecto", planner.MaxProjectDescription)}
		}
		resolved, err := prepareProjectDir(path)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		created, err := s.store.CreateProject(ctx, planner.Project{Name: name, Path: resolved, Description: description})
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		return ActionResult{Type: a.Action, OK: true, Detail: "Proyecto creado: " + created.Name, ProjectID: created.ID}

	case "create_task":
		title := strings.TrimSpace(a.Title)
		if title == "" {
			return ActionResult{Type: a.Action, OK: false, Detail: "falta title"}
		}
		status := strings.TrimSpace(a.Status)
		if status == "" {
			status = planner.TaskTodo
		}
		mode, err := taskMode(a.Mode)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		due, err := parseDueAt(a.DueAt)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		repeat := 0
		if a.RepeatSeconds != nil {
			repeat = *a.RepeatSeconds
		}
		if repeat < 0 {
			return ActionResult{Type: a.Action, OK: false, Detail: "repeat_seconds no puede ser negativo"}
		}
		priority := 0
		if a.Priority != nil {
			priority = *a.Priority
		}
		var planID *string
		if strings.TrimSpace(a.PlanID) != "" {
			id := strings.TrimSpace(a.PlanID)
			plan, perr := s.store.GetPlan(ctx, id)
			if perr != nil || plan.ProjectID != project.ID {
				return ActionResult{Type: a.Action, OK: false, Detail: "el plan no pertenece a este proyecto"}
			}
			planID = &id
		}
		task, err := s.store.CreateTask(ctx, planner.Task{
			ProjectID: project.ID, Title: title, Description: strings.TrimSpace(a.Description),
			Status: status, Priority: priority, DueAt: due, PlanID: planID, RepeatSeconds: repeat,
			Mode: mode, DirectPrompt: strings.TrimSpace(a.DirectPrompt), Directory: strings.TrimSpace(a.Directory),
			Model: strings.TrimSpace(a.Model), Effort: strings.TrimSpace(a.Effort), Skills: a.Skills, Secrets: a.Secrets,
		})
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		return ActionResult{Type: a.Action, OK: true, Detail: "Tarea creada: " + task.Title, TaskID: task.ID}

	case "update_project":
		projectID := strings.TrimSpace(a.ProjectID)
		if projectID == "" {
			projectID = project.ID
		}
		target, err := s.store.GetProject(ctx, projectID)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		if name := strings.TrimSpace(a.Name); name != "" {
			target.Name = name
		}
		if a.Description != "" {
			description := strings.TrimSpace(a.Description)
			if len([]rune(description)) > planner.MaxProjectDescription {
				return ActionResult{Type: a.Action, OK: false, Detail: fmt.Sprintf("la descripción supera %d caracteres; resumí el proyecto", planner.MaxProjectDescription)}
			}
			target.Description = description
		}
		out, err := s.store.UpdateProject(ctx, target)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		return ActionResult{Type: a.Action, OK: true, Detail: "Proyecto actualizado: " + out.Name, ProjectID: out.ID}

	case "update_project_telegram":
		if a.Telegram == nil {
			return ActionResult{Type: a.Action, OK: false, Detail: "falta telegram"}
		}
		settings, err := s.store.ProjectTelegram(ctx, project.ID)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		if a.Telegram.Enabled != nil {
			settings.Enabled = *a.Telegram.Enabled
		}
		if a.Telegram.ChatID != nil {
			settings.ChatID = strings.TrimSpace(*a.Telegram.ChatID)
		}
		if a.Telegram.UseGlobalChat != nil {
			settings.UseGlobalChat = *a.Telegram.UseGlobalChat
		}
		if a.Telegram.NotifySuccess != nil {
			settings.NotifySuccess = *a.Telegram.NotifySuccess
		}
		if a.Telegram.NotifyFailure != nil {
			settings.NotifyFailure = *a.Telegram.NotifyFailure
		}
		if a.Telegram.NotifyApproval != nil {
			settings.NotifyApproval = *a.Telegram.NotifyApproval
		}
		if a.Telegram.NotifyProgress != nil {
			settings.NotifyProgress = *a.Telegram.NotifyProgress
		}
		if err := s.store.SetProjectTelegram(ctx, settings); err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		state := "desactivadas"
		if settings.Enabled {
			state = "activadas"
		}
		return ActionResult{Type: a.Action, OK: true, Detail: "Alertas de Telegram " + state, ProjectID: project.ID}

	case "update_task":
		task, err := s.store.GetTask(ctx, a.TaskID)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		if task.ProjectID != project.ID {
			return ActionResult{Type: a.Action, OK: false, Detail: "la tarea no pertenece a este proyecto"}
		}
		if strings.TrimSpace(a.Title) != "" {
			task.Title = strings.TrimSpace(a.Title)
		}
		if strings.TrimSpace(a.Description) != "" {
			task.Description = strings.TrimSpace(a.Description)
		} else if cleared(a.Clear, "description") {
			task.Description = ""
		}
		if strings.TrimSpace(a.Status) != "" {
			task.Status = strings.TrimSpace(a.Status)
		}
		if a.Priority != nil {
			task.Priority = *a.Priority
		}
		if a.DueAt != nil {
			due, derr := parseDueAt(a.DueAt)
			if derr != nil {
				return ActionResult{Type: a.Action, OK: false, Detail: derr.Error()}
			}
			task.DueAt = due
		}
		if a.RepeatSeconds != nil {
			if *a.RepeatSeconds < 0 {
				return ActionResult{Type: a.Action, OK: false, Detail: "repeat_seconds no puede ser negativo"}
			}
			task.RepeatSeconds = *a.RepeatSeconds
		}
		if a.UnlinkPlan {
			task.PlanID = nil
		}
		if strings.TrimSpace(a.PlanID) != "" {
			planID := strings.TrimSpace(a.PlanID)
			plan, perr := s.store.GetPlan(ctx, planID)
			if perr != nil || plan.ProjectID != project.ID {
				return ActionResult{Type: a.Action, OK: false, Detail: "el plan no pertenece a este proyecto"}
			}
			task.PlanID = &planID
			task.Mode = planner.TaskModePlan
		}
		if strings.TrimSpace(a.Mode) != "" {
			mode, merr := taskMode(a.Mode)
			if merr != nil {
				return ActionResult{Type: a.Action, OK: false, Detail: merr.Error()}
			}
			task.Mode = mode
		}
		if strings.TrimSpace(a.DirectPrompt) != "" {
			task.DirectPrompt = strings.TrimSpace(a.DirectPrompt)
		} else if cleared(a.Clear, "direct_prompt") {
			task.DirectPrompt = ""
		}
		if strings.TrimSpace(a.Directory) != "" {
			task.Directory = strings.TrimSpace(a.Directory)
		} else if cleared(a.Clear, "directory") {
			task.Directory = ""
		}
		if strings.TrimSpace(a.Model) != "" {
			task.Model = strings.TrimSpace(a.Model)
		} else if cleared(a.Clear, "model") {
			task.Model = ""
		}
		if strings.TrimSpace(a.Effort) != "" {
			task.Effort = strings.TrimSpace(a.Effort)
		} else if cleared(a.Clear, "effort") {
			task.Effort = ""
		}
		if a.Skills != nil {
			task.Skills = a.Skills
		}
		if a.Secrets != nil {
			task.Secrets = a.Secrets
		}
		if _, err := s.store.UpdateTask(ctx, task); err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		return ActionResult{Type: a.Action, OK: true, Detail: "Tarea actualizada: " + task.Title, TaskID: task.ID}

	case "run_task":
		task, err := s.store.GetTask(ctx, a.TaskID)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		if task.ProjectID != project.ID {
			return ActionResult{Type: a.Action, OK: false, Detail: "la tarea no pertenece a este proyecto"}
		}
		if task.PlanID != nil && strings.TrimSpace(*task.PlanID) != "" && task.Mode != planner.TaskModeDirect {
			run, err := s.store.CreateRun(ctx, *task.PlanID, task.ID, "assistant")
			if err != nil {
				return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
			}
			s.runner.Start(context.Background(), run.ID)
			return ActionResult{Type: a.Action, OK: true, Detail: "Tarea ejecutada: " + task.Title, TaskID: task.ID, RunID: run.ID, PlanID: *task.PlanID}
		}
		run, err := s.store.CreateDirectRun(ctx, task.ProjectID, task.ID, task.Title, task.DirectPrompt, task.Directory, task.Model, task.Effort, task.Skills, task.Secrets)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		s.runner.Start(context.Background(), run.ID)
		return ActionResult{Type: a.Action, OK: true, Detail: "Tarea directa ejecutada: " + task.Title, TaskID: task.ID, RunID: run.ID}

	case "retry_run":
		runID := strings.TrimSpace(a.RunID)
		if runID == "" {
			return ActionResult{Type: a.Action, OK: false, Detail: "falta run_id"}
		}
		run, startAt, oldSessions, err := s.store.RetryRunFrom(ctx, runID, strings.TrimSpace(a.StepID))
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		for _, sessionID := range oldSessions {
			if s.client == nil {
				break
			}
			callCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = s.client.DeleteSession(callCtx, sessionID)
			cancel()
		}
		s.runner.StartAt(context.Background(), run.ID, startAt)
		return ActionResult{Type: a.Action, OK: true, Detail: fmt.Sprintf("Run reintentado desde el paso %d", startAt+1), RunID: run.ID}

	case "cancel_run":
		if strings.TrimSpace(a.RunID) == "" {
			return ActionResult{Type: a.Action, OK: false, Detail: "falta run_id"}
		}
		s.runner.Cancel(strings.TrimSpace(a.RunID))
		return ActionResult{Type: a.Action, OK: true, Detail: "Run cancelado", RunID: strings.TrimSpace(a.RunID)}

	case "approve_step", "reject_step":
		if strings.TrimSpace(a.RunID) == "" || strings.TrimSpace(a.StepID) == "" {
			return ActionResult{Type: a.Action, OK: false, Detail: "faltan run_id y step_id"}
		}
		approved := a.Action == "approve_step"
		if !s.runner.Approve(strings.TrimSpace(a.RunID), strings.TrimSpace(a.StepID), approved) {
			return ActionResult{Type: a.Action, OK: false, Detail: "no hay una aprobación pendiente con esos IDs"}
		}
		label := "Paso aprobado"
		if !approved {
			label = "Paso rechazado"
		}
		return ActionResult{Type: a.Action, OK: true, Detail: label, RunID: strings.TrimSpace(a.RunID)}

	case "create_objective":
		title := strings.TrimSpace(a.Title)
		if title == "" {
			return ActionResult{Type: a.Action, OK: false, Detail: "falta title (el objetivo)"}
		}
		steps := cleanSteps(a.Steps)
		if len(steps) == 0 {
			task, err := s.store.CreateTask(ctx, planner.Task{
				ProjectID: project.ID, Title: title, Description: strings.TrimSpace(a.Description),
				Status: planner.TaskTodo, Priority: actionPriority(a),
			})
			if err != nil {
				return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
			}
			return ActionResult{Type: a.Action, OK: true, Detail: "Tarea creada (sin plan): " + task.Title, TaskID: task.ID}
		}
		if err := validateDirs(project.Path, steps); err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		planName := strings.TrimSpace(a.PlanName)
		if planName == "" {
			planName = "Plan · " + title
		}
		plan, err := s.store.CreatePlan(ctx, planner.Plan{
			ProjectID: project.ID, Name: planName, Description: strings.TrimSpace(a.PlanDescription),
			Model: strings.TrimSpace(a.Model), Effort: strings.TrimSpace(a.Effort), Enabled: true, Steps: steps,
		})
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		task, err := s.store.CreateTask(ctx, planner.Task{
			ProjectID: project.ID, Title: title, Description: strings.TrimSpace(a.Description),
			Status: planner.TaskTodo, Priority: actionPriority(a), PlanID: &plan.ID, Mode: planner.TaskModePlan,
		})
		if err != nil {
			_ = s.store.DeletePlan(ctx, plan.ID)
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		return ActionResult{Type: a.Action, OK: true, Detail: fmt.Sprintf("Objetivo creado: %s · plan: %s", task.Title, plan.Name), TaskID: task.ID, PlanID: plan.ID}

	case "create_plan":
		name := strings.TrimSpace(a.Name)
		if name == "" {
			return ActionResult{Type: a.Action, OK: false, Detail: "falta name"}
		}
		steps := cleanSteps(a.Steps)
		if err := validateDirs(project.Path, steps); err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		plan, err := s.store.CreatePlan(ctx, planner.Plan{
			ProjectID: project.ID, Name: name, Description: strings.TrimSpace(a.Description),
			Model: strings.TrimSpace(a.Model), Effort: strings.TrimSpace(a.Effort),
			Enabled: true, Steps: steps,
		})
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		taskID := strings.TrimSpace(a.TaskID)
		if taskID != "" {
			task, terr := s.store.GetTask(ctx, taskID)
			if terr != nil || task.ProjectID != project.ID {
				return ActionResult{Type: a.Action, OK: false, Detail: "plan creado, pero la tarea no pertenece a este proyecto; vinculala desde la UI"}
			}
			task.PlanID = &plan.ID
			task.Mode = planner.TaskModePlan
			_, _ = s.store.UpdateTask(ctx, task)
		}
		return ActionResult{Type: a.Action, OK: true, Detail: fmt.Sprintf("Plan creado: %s (%d pasos)", plan.Name, len(plan.Steps)), PlanID: plan.ID, TaskID: taskID}

	case "update_plan":
		plan, err := s.store.GetPlan(ctx, a.PlanID)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		if plan.ProjectID != project.ID {
			return ActionResult{Type: a.Action, OK: false, Detail: "el plan no pertenece a este proyecto"}
		}
		if strings.TrimSpace(a.Name) != "" {
			plan.Name = strings.TrimSpace(a.Name)
		}
		if strings.TrimSpace(a.Description) != "" {
			plan.Description = strings.TrimSpace(a.Description)
		}
		if strings.TrimSpace(a.Model) != "" {
			plan.Model = strings.TrimSpace(a.Model)
		}
		if strings.TrimSpace(a.Effort) != "" {
			plan.Effort = strings.TrimSpace(a.Effort)
		}
		if len(a.Steps) > 0 {
			plan.Steps = cleanSteps(a.Steps)
			if err := validateDirs(project.Path, plan.Steps); err != nil {
				return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
			}
		}
		if _, err := s.store.SavePlan(ctx, plan); err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		return ActionResult{Type: a.Action, OK: true, Detail: "Plan actualizado: " + plan.Name, PlanID: plan.ID}

	case "run_plan":
		plan, err := s.store.GetPlan(ctx, a.PlanID)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		if plan.ProjectID != project.ID {
			return ActionResult{Type: a.Action, OK: false, Detail: "el plan no pertenece a este proyecto"}
		}
		run, err := s.store.CreateRun(ctx, a.PlanID, "", "assistant")
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		s.runner.Start(context.Background(), run.ID)
		return ActionResult{Type: a.Action, OK: true, Detail: "Run iniciado", PlanID: a.PlanID, RunID: run.ID}

	case "create_trigger":
		name := strings.TrimSpace(a.Name)
		if name == "" {
			return ActionResult{Type: a.Action, OK: false, Detail: "falta name"}
		}
		kind := strings.TrimSpace(a.Kind)
		if kind == "" {
			kind = "interval"
		}
		if kind != "interval" && kind != "webhook" {
			return ActionResult{Type: a.Action, OK: false, Detail: "kind inválido: interval o webhook"}
		}
		planID := strings.TrimSpace(a.PlanID)
		taskID := strings.TrimSpace(a.TaskID)
		if (planID == "") == (taskID == "") {
			return ActionResult{Type: a.Action, OK: false, Detail: "elegí un destino: plan_id o task_id"}
		}
		var planRef, taskRef *string
		if planID != "" {
			plan, err := s.store.GetPlan(ctx, planID)
			if err != nil || plan.ProjectID != project.ID {
				return ActionResult{Type: a.Action, OK: false, Detail: "el plan no pertenece a este proyecto"}
			}
			planRef = &planID
		}
		if taskID != "" {
			task, err := s.store.GetTask(ctx, taskID)
			if err != nil || task.ProjectID != project.ID {
				return ActionResult{Type: a.Action, OK: false, Detail: "la tarea no pertenece a este proyecto"}
			}
			taskRef = &taskID
		}
		enabled := true
		if a.Enabled != nil {
			enabled = *a.Enabled
		}
		trigger, err := s.store.CreateTrigger(ctx, planner.Trigger{
			ProjectID: project.ID, Name: name, Kind: kind, PlanID: planRef, TaskID: taskRef,
			IntervalSeconds: a.IntervalSeconds, Enabled: enabled,
		})
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		detail := "Disparador creado: " + trigger.Name
		if trigger.Kind == "webhook" {
			detail += " · /api/hooks/" + trigger.Token
		}
		return ActionResult{Type: a.Action, OK: true, Detail: detail, ProjectID: project.ID}

	case "set_trigger_enabled":
		trigger, err := s.store.GetTrigger(ctx, a.TriggerID)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		if trigger.ProjectID != project.ID {
			return ActionResult{Type: a.Action, OK: false, Detail: "el disparador no pertenece a este proyecto"}
		}
		if a.Enabled == nil {
			return ActionResult{Type: a.Action, OK: false, Detail: "falta enabled"}
		}
		if err := s.store.SetTriggerEnabled(ctx, trigger.ID, *a.Enabled); err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		state := "pausado"
		if *a.Enabled {
			state = "activo"
		}
		return ActionResult{Type: a.Action, OK: true, Detail: "Disparador " + trigger.Name + " " + state, ProjectID: project.ID}

	case "delete_trigger":
		trigger, err := s.store.GetTrigger(ctx, a.TriggerID)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		if trigger.ProjectID != project.ID {
			return ActionResult{Type: a.Action, OK: false, Detail: "el disparador no pertenece a este proyecto"}
		}
		return deletionHandoff(a.Action, "disparador", trigger.Name, "/projects/"+project.ID+"?tab=triggers&trigger="+url.QueryEscape(trigger.ID), project.ID, "", trigger.ID)

	case "delete_task":
		task, err := s.store.GetTask(ctx, a.TaskID)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		if task.ProjectID != project.ID {
			return ActionResult{Type: a.Action, OK: false, Detail: "la tarea no pertenece a este proyecto"}
		}
		return deletionHandoff(a.Action, "tarea", task.Title, "/projects/"+project.ID+"?tab=planner&task="+url.QueryEscape(task.ID), project.ID, "", task.ID)

	case "delete_plan":
		plan, err := s.store.GetPlan(ctx, a.PlanID)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		if plan.ProjectID != project.ID {
			return ActionResult{Type: a.Action, OK: false, Detail: "el plan no pertenece a este proyecto"}
		}
		return deletionHandoff(a.Action, "plan", plan.Name, "/projects/"+project.ID+"?tab=plans&plan="+url.QueryEscape(plan.ID), project.ID, plan.ID, "")

	case "delete_project":
		target, err := s.store.GetProject(ctx, project.ID)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		return deletionHandoff(a.Action, "proyecto", target.Name, "/projects/"+target.ID, target.ID, "", "")

	case "delete_run":
		run, err := s.store.GetRun(ctx, a.RunID)
		if err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		plan, err := s.store.GetPlan(ctx, run.PlanID)
		if err != nil || plan.ProjectID != project.ID {
			return ActionResult{Type: a.Action, OK: false, Detail: "el run no pertenece a este proyecto"}
		}
		return deletionHandoff(a.Action, "run", run.Title, "/runs/"+run.ID, project.ID, "", "")

	case "create_skill", "update_skill":
		name := strings.TrimSpace(a.Name)
		if name == "" {
			return ActionResult{Type: a.Action, OK: false, Detail: "falta name"}
		}
		slug := slugify(name)
		if a.Action == "update_skill" {
			existing := filepath.Join(project.Path, ".opencode", "skills", slug, "SKILL.md")
			if _, err := os.Stat(existing); err != nil {
				return ActionResult{Type: a.Action, OK: false, Detail: "la skill no existe en este proyecto; si es global, editala desde opencode o creá una variante con otro nombre"}
			}
		}
		if a.Action == "create_skill" && s.client != nil {
			seen := map[string]bool{}
			for _, dir := range []string{"", project.Path} {
				if list, err := s.client.Skills(ctx, dir); err == nil {
					for _, skill := range list {
						seen[slugify(skill.Name)] = true
						seen[slugify(skill.ID)] = true
					}
				}
			}
			if seen[slug] {
				return ActionResult{Type: a.Action, OK: false, Detail: fmt.Sprintf("ya existe una skill %q (global o del proyecto); buscala con find-skills antes de crear; si es del proyecto, usá update_skill", name)}
			}
		}
		dir := filepath.Join(project.Path, ".opencode", "skills", slug)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		body := fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n\n%s\n", slug, strings.TrimSpace(a.Description), strings.TrimSpace(a.Instructions))
		path := filepath.Join(dir, "SKILL.md")
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			return ActionResult{Type: a.Action, OK: false, Detail: err.Error()}
		}
		if a.Action == "update_skill" {
			return ActionResult{Type: a.Action, OK: true, Detail: "Skill actualizada: " + path}
		}
		return ActionResult{Type: a.Action, OK: true, Detail: "Skill creada: " + path}

	default:
		return ActionResult{Type: a.Action, OK: false, Detail: "acción desconocida"}
	}
}

func validateDirs(projectPath string, steps []planner.Step) error {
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
			return fmt.Errorf("el paso %q apunta a una carpeta inexistente: %s", st.Title, st.Directory)
		}
	}
	return nil
}

func deletionHandoff(action, kind, name, link, projectID, planID, taskID string) ActionResult {
	return ActionResult{
		Type: action, OK: true, Handoff: true, ProjectID: projectID, PlanID: planID, TaskID: taskID,
		Detail: fmt.Sprintf("No borro por chat. Abrí %s «%s» en Nexus y confirmá la papelera vos.", kind, name),
		Link:   link,
	}
}

func cleared(fields []string, name string) bool {
	for _, field := range fields {
		if strings.TrimSpace(field) == name {
			return true
		}
	}
	return false
}

func actionPriority(a action) int {
	if a.Priority == nil {
		return 0
	}
	return *a.Priority
}

func taskMode(raw string) (string, error) {
	mode := strings.TrimSpace(raw)
	if mode == "" {
		return planner.TaskModePlan, nil
	}
	if mode != planner.TaskModePlan && mode != planner.TaskModeDirect {
		return "", fmt.Errorf("mode inválido: usá %s o %s", planner.TaskModePlan, planner.TaskModeDirect)
	}
	return mode, nil
}

func prepareProjectDir(input string) (string, error) {
	dir := strings.TrimSpace(input)
	if dir == "" {
		return "", fmt.Errorf("path vacío")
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
		return "", fmt.Errorf("%s no es un directorio", abs)
	}
	return abs, nil
}

func parseDueAt(raw *string) (*time.Time, error) {
	if raw == nil {
		return nil, nil
	}
	value := strings.TrimSpace(*raw)
	if value == "" {
		return nil, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return &parsed, nil
		}
	}
	return nil, fmt.Errorf("due_at inválido: usá RFC3339 o YYYY-MM-DD")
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
		if st.Skills == nil {
			st.Skills = []string{}
		}
		out = append(out, st)
	}
	return out
}

func (s *Service) assistantModel(ctx context.Context) (string, string) {
	return s.store.Setting(ctx, "assistant_model", ""), s.store.Setting(ctx, "assistant_effort", "")
}

// Supports reports whether the configured assistant model accepts a modality
// such as audio or image. An empty model means opencode's default, unknown.
func (s *Service) Supports(ctx context.Context, capability string) bool {
	model, _ := s.assistantModel(ctx)
	if model == "" || s.client == nil {
		return false
	}
	models, err := s.client.Models(ctx)
	if err != nil {
		return false
	}
	for _, m := range models {
		if m.ProviderID+"/"+m.ID != model {
			continue
		}
		for _, in := range m.Capabilities.Input {
			if in == capability {
				return true
			}
		}
	}
	return false
}

func (s *Service) systemContext(ctx context.Context) string {
	host, _ := os.Hostname()
	user, _ := os.UserHomeDir()
	cwd, _ := os.Getwd()
	var info opencode.Info
	var projects int
	var models int
	var skillCatalog string
	var modelList []string
	var latest, mcps string
	if s.client != nil {
		if v, err := s.client.Info(ctx); err == nil {
			info = v
		}
		if list, err := s.client.Projects(ctx); err == nil {
			projects = len(list)
		}
		if list, err := s.client.Models(ctx); err == nil {
			models = len(list)
			for i, m := range list {
				if i >= 20 {
					break
				}
				modelList = append(modelList, m.ProviderID+"/"+m.ID)
			}
		}
		if list, err := s.client.Skills(ctx, ""); err == nil {
			var names []string
			for i, skill := range list {
				if i >= 20 {
					break
				}
				names = append(names, skill.Name+" — "+truncateText(skill.Description, 80))
			}
			skillCatalog = strings.Join(names, " · ")
			if len(list) > 20 {
				skillCatalog += fmt.Sprintf(" · (+%d más; buscá con find-skills)", len(list)-20)
			}
		}
		if list, err := s.client.MCPs(ctx, cwd); err == nil {
			var names []string
			engram := false
			for _, m := range list {
				names = append(names, m.Name+"="+m.Status.Status)
				if m.Name == "engram" && m.Status.Status == "connected" {
					engram = true
				}
			}
			mcps = strings.Join(names, ", ")
			if engram {
				mcps = "Engram detectado y conectado. " + mcps
			}
		}
	}
	if s.mcp != nil {
		if list, err := s.mcp.ListGlobal(); err == nil {
			var configured []string
			for i, m := range list {
				if i >= 20 {
					break
				}
				state := "on"
				if !m.Enabled {
					state = "off"
				}
				configured = append(configured, m.Name+"("+m.Type+","+state+")")
			}
			if len(configured) > 0 {
				mcps += " · config: " + strings.Join(configured, ", ")
			}
		}
	}
	if rel, err := opencode.LatestRelease(ctx); err == nil && rel.Tag != "" {
		latest = rel.Tag
		if rel.Name != "" {
			latest += " (" + rel.Name + ")"
		}
		if rel.Body != "" {
			notes := rel.Body
			if len(notes) > 1600 {
				notes = notes[:1600] + "…"
			}
			latest += "\n  notas: " + notes
		}
	} else {
		latest = "no disponible"
	}
	model, effort := s.assistantModel(ctx)
	if model == "" {
		model = "default de opencode"
	}
	if effort == "" {
		effort = "default"
	}
	modelLine := fmt.Sprintf("%d modelos en el catálogo", models)
	if len(modelList) > 0 {
		modelLine += ": " + strings.Join(modelList, ", ")
	}
	if models == 0 {
		modelLine = "catálogo no disponible en este turno; usá el modelo del asistente " + model
	}
	return fmt.Sprintf(`Contexto de Nexus y de la máquina:
- Nexus Planner v%s: proyectos, tareas, planes por etapas/pasos, runs, modelos/efforts de opencode, skills, secretos cifrados, tareas recurrentes/directas, aprobaciones, análisis por run y Telegram.
- Identidad: sos Nexus + opencode a la vez. Nexus ordena, guarda y aprueba; opencode ejecuta con tools. Podés usar ambos en el mismo turno.
- Modelo mental: **Tarea = objetivo** (qué hay que lograr y criterios de éxito). **Plan = carril** (cómo lograrlo, con pasos concretos y criterios de aceptación/verificación). Ambos se complementan y tienen el mismo peso: el plan es el carril para cumplir el objetivo, no una guía genérica. No pongas el objetivo como descripción del plan ni el procedimiento como descripción de la tarea.
- Si piden un resultado, creá/actualizá una tarea. Si piden cómo lograrlo, creá un plan y vinculalo a esa tarea. Si piden ambos, usá create_objective (crea tarea + plan). Si la tarea ya existe, create_plan con task_id. Un plan suelto es un procedimiento reutilizable; si hay un objetivo concreto, no lo dejes sin tarea.
- Acciones que podés emitir: create_project, update_project, update_task, create_task, create_objective, run_task, create_plan, update_plan, run_plan, retry_run, cancel_run, approve_step, reject_step, create_trigger, set_trigger_enabled, update_project_telegram, delete_project, delete_task, delete_plan, delete_run, delete_trigger, create_skill, update_skill, mcp_upsert, mcp_remove.
- Antes de create_skill, buscá el catálogo global y del proyecto, y usá la skill find-skills si está disponible. Si ya existe, no la dupliques: usá update_skill.
- Los MCP son globales: mcp_upsert/mcp_remove editan la config global de opencode. No muestres tokens, headers ni valores de environment.
- Flujo MCP: si piden agregar/editar un MCP, preguntá nombre, si es local o remoto, command o URL, environment/headers y si queda activo. Revisá la config actual para no duplicar. Después usá mcp_upsert.
- Flujo Skills: antes de crear una skill, buscá el catálogo global y del proyecto y usá find-skills si está disponible. Si ya existe, usá update_skill; si no, create_skill en el proyecto correcto. No dupliques. Usá <nexus-action> JSON.
- Para reactivar un run fallido usá retry_run con run_id y step_id del contexto; no crees un run nuevo desde el paso 1.
- Si el plan no tiene modelo, actualizalo con update_plan usando el modelo del asistente antes de run_plan o retry_run.
- opencode: %s · %s · %d proyectos conocidos · %s. Última versión publicada: %s. Documentación y capacidades: https://opencode.ai/docs/.
- Skills globales: %s.
- Modelo del asistente: %s · esfuerzo %s.
- Máquina: %s/%s · host %s · usuario/home %s · cwd %s · %d CPUs · Go %s.
- MCP de opencode en este proyecto: %s.
- opencode expone sesiones, tools, MCP, skills, permisos, automations, voz, mobile y API. Nexus no reimplementa eso; lo orquesta.`,
		Version, info.Version, info.URLs, projects, modelLine, latest, skillCatalog, model, effort,
		runtime.GOOS, runtime.GOARCH, host, user, cwd, runtime.NumCPU(), runtime.Version(), mcps)
}

func lastAssistantText(msgs []opencode.Message) string {
	var texts []string
	for _, m := range msgs {
		if m.Type != "assistant" {
			continue
		}
		for _, p := range m.Content {
			if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
				texts = append(texts, strings.TrimSpace(p.Text))
			}
		}
	}
	if len(texts) == 0 {
		return ""
	}
	return texts[len(texts)-1]
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == ' ' || r == '.':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = fmt.Sprintf("skill-%d", time.Now().Unix())
	}
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}

// AnalyzeRun is the automatic post-run review. It stores one assistant message
// with what happened and concrete suggestions for the plan.
func (s *Service) AnalyzeRun(ctx context.Context, runID string) error {
	s.analysisMu.Lock()
	if s.analysisBusy == nil {
		s.analysisBusy = map[string]bool{}
	}
	if s.analysisBusy[runID] {
		s.analysisMu.Unlock()
		return nil
	}
	s.analysisBusy[runID] = true
	s.analysisMu.Unlock()
	defer func() {
		s.analysisMu.Lock()
		delete(s.analysisBusy, runID)
		s.analysisMu.Unlock()
	}()

	run, err := s.store.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	plan, err := s.store.GetPlan(ctx, run.PlanID)
	if err != nil {
		return err
	}
	project, err := s.store.GetProject(ctx, plan.ProjectID)
	if err != nil {
		return err
	}
	// E8: in mode on, a confident typed analysis for a simple run replaces
	// the LLM analysis. No opencode call and no LLM token is spent.
	if run.JevAnalysis != nil && run.JevAnalysis.ReplacedLLM {
		_, err := s.store.AddRunMessage(ctx, planner.AssistantMessage{
			Role: "assistant", Content: jevAnalysisMessage(run.JevAnalysis), Actions: "[]",
		}, runID)
		return err
	}
	if s.client == nil {
		return opencode.ErrUnavailable
	}
	unlockRun := s.lockSession("run:" + run.ID)
	defer unlockRun()
	sessionID, err := s.ensureRunSession(ctx, run, project)
	if err != nil {
		return err
	}
	unlockSession := s.lockSession(sessionID)
	defer unlockSession()
	prompt := s.analysisPrompt(ctx, run, plan, project)
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	poller := s.newFormPoller(sessionID)
	formDelay, err := s.initialFormCheck(callCtx, poller)
	if err != nil {
		s.saveAnalysisFormFailure(ctx, runID, err)
		return err
	}
	if err := s.client.Prompt(callCtx, sessionID, prompt, nil, nil); err != nil {
		err = s.interruptAfterPromptError(sessionID, poller, err)
		s.saveAnalysisFormFailure(ctx, runID, err)
		return err
	}
	if err := s.waitTurn(callCtx, sessionID, formDelay, 0, poller, nil); err != nil {
		s.saveAnalysisFormFailure(ctx, runID, err)
		return err
	}
	msgs, err := s.client.Messages(callCtx, sessionID)
	if err != nil {
		err = withFormQuestions(err, poller.questions)
		s.saveAnalysisFormFailure(ctx, runID, err)
		return err
	}
	text := strings.TrimSpace(lastAssistantText(msgs))
	text = appendFormQuestions(text, poller.questions)
	if text == "" {
		text = "El run terminó, pero el analista no devolvió texto."
	}
	if _, err := s.store.AddRunMessage(ctx, planner.AssistantMessage{
		Role: "assistant", Content: text, Actions: "[]",
	}, runID); err != nil {
		return err
	}
	// In shadow/fallback the LLM analysis stays as today; mark that the typed
	// Jev result was actually compared against it.
	if latest, err := s.store.GetRun(ctx, runID); err == nil && latest.JevAnalysis != nil && !latest.JevAnalysis.ReplacedLLM {
		latest.JevAnalysis.ComparedWithLLM = true
		if err := s.store.SaveRunAnalysis(ctx, runID, latest.JevAnalysis); err != nil {
			s.logger.Warn("assistant.analysis_mark", "run", runID, "err", err)
		}
	}
	return nil
}

func jevAnalysisMessage(a *planner.JevAnalysis) string {
	if a == nil {
		return "El run terminó sin análisis tipado."
	}
	cause := map[string]string{
		jev.AnalysisCauseSuccess:          "terminó bien",
		jev.AnalysisCauseFixableFailure:   "falló por una causa corregible",
		jev.AnalysisCausePermanentFailure: "falló por una causa permanente",
		jev.AnalysisCauseCostlySuccess:    "terminó bien pero con costo alto",
		jev.AnalysisCauseUnclear:          "causa poco clara",
	}[a.Cause]
	if cause == "" {
		cause = a.Cause
	}
	adjust := map[string]string{
		jev.AnalysisAdjustKeep:   "mantener el plan sin cambios",
		jev.AnalysisAdjustAdjust: "ajustar el plan",
		jev.AnalysisAdjustHuman:  "revisión humana detallada",
	}[a.PlanAdjustment]
	if adjust == "" {
		adjust = a.PlanAdjustment
	}
	retry := "no reintentar sin cambios"
	if a.RetryRecommendation == jev.AnalysisRetryYes {
		retry = "tiene sentido reintentar"
	}
	weak := a.WeakStepTitle
	if weak == "" {
		if a.WeakStep == jev.AnalysisWeakNone || a.WeakStep == "" {
			weak = "ninguno en particular"
		} else {
			weak = a.WeakStep
		}
	}
	var b strings.Builder
	b.WriteString("Análisis tipado con Decisiones con Jev\n\n")
	b.WriteString("1. Resultado: " + cause + ".\n")
	b.WriteString(fmt.Sprintf("2. Ajuste del plan: %s (probabilidad %.0f%%).\n", adjust, a.PlanAdjustProbability*100))
	b.WriteString(fmt.Sprintf("3. Reintento: %s (probabilidad %.0f%%).\n", retry, a.RetryProbability*100))
	b.WriteString(fmt.Sprintf("4. Paso débil: %s (probabilidad %.0f%%).\n", weak, a.WeakStepProbability*100))
	b.WriteString(fmt.Sprintf("\nModelo %s · costo US$ %.6f · el análisis LLM no se ejecutó.", a.ModelUsed, a.CostUSD))
	return b.String()
}

// DiscussRun is the per-run chat. Actions are executed against the project, so
// the person can ask the assistant to improve the plan or create a new one.
func (s *Service) DiscussRun(ctx context.Context, runID, text string) (planner.AssistantMessage, planner.AssistantMessage, error) {
	return s.DiscussRunWithFiles(ctx, runID, text, nil)
}

func (s *Service) DiscussRunWithFiles(ctx context.Context, runID, text string, files []opencode.PromptFile) (planner.AssistantMessage, planner.AssistantMessage, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, fmt.Errorf("mensaje vacío")
	}
	if s.client == nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, opencode.ErrUnavailable
	}
	run, err := s.store.GetRun(ctx, runID)
	if err != nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, err
	}
	plan, err := s.store.GetPlan(ctx, run.PlanID)
	if err != nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, err
	}
	project, err := s.store.GetProject(ctx, plan.ProjectID)
	if err != nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, err
	}
	unlockRun := s.lockSession("run:" + run.ID)
	defer unlockRun()
	sessionID, err := s.ensureRunSession(ctx, run, project)
	if err != nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, err
	}
	unlockSession := s.lockSession(sessionID)
	defer unlockSession()
	if err := s.validatePromptAttachments(files); err != nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, err
	}
	user, err := s.store.AddRunMessage(ctx, planner.AssistantMessage{Role: "user", Content: text, Actions: "[]"}, runID)
	if err != nil {
		return user, planner.AssistantMessage{}, err
	}
	prompt := s.runChatPrompt(ctx, run, plan, project, text)
	callCtx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	poller := s.newFormPoller(sessionID)
	formDelay, err := s.initialFormCheck(callCtx, poller)
	if err != nil {
		return s.saveRunFormFailure(ctx, runID, user, err)
	}
	if err := s.client.Prompt(callCtx, sessionID, prompt, nil, files); err != nil {
		return s.saveRunFormFailure(ctx, runID, user, s.interruptAfterPromptError(sessionID, poller, err))
	}
	if err := s.waitTurn(callCtx, sessionID, formDelay, 0, poller, nil); err != nil {
		return s.saveRunFormFailure(ctx, runID, user, err)
	}
	msgs, err := s.client.Messages(callCtx, sessionID)
	if err != nil {
		return s.saveRunFormFailure(ctx, runID, user, withFormQuestions(err, poller.questions))
	}
	raw := lastAssistantText(msgs)
	results := s.runActions(ctx, project, raw)
	clean := strings.TrimSpace(actionRe.ReplaceAllString(raw, ""))
	clean = appendFormQuestions(clean, poller.questions)
	if clean == "" {
		clean = "Listo."
	}
	actionsJSON, _ := json.Marshal(results)
	reply, err := s.store.AddRunMessage(ctx, planner.AssistantMessage{
		Role: "assistant", Content: clean, Actions: string(actionsJSON),
	}, runID)
	return user, reply, err
}

func (s *Service) ensureRunSession(ctx context.Context, run planner.Run, project planner.Project) (string, error) {
	if id, err := s.store.RunSession(ctx, run.ID); err == nil && id != "" {
		if _, err := s.client.Session(ctx, id); err == nil {
			return id, nil
		} else if !isNotFoundError(err) {
			return "", err
		}
	} else if err != nil && !errors.Is(err, planner.ErrNotFound) {
		return "", err
	}
	model, effort := s.assistantModel(ctx)
	policies, _ := s.store.ToolPolicies(ctx, project.ID)
	session, err := s.client.CreateSession(ctx, "Análisis · "+run.Title, project.Path, model, effort, policies)
	if err != nil {
		return "", err
	}
	if err := s.store.SetRunSession(ctx, run.ID, session.ID); err != nil {
		return "", err
	}
	return session.ID, nil
}

func (s *Service) analysisPrompt(ctx context.Context, run planner.Run, plan planner.Plan, project planner.Project) string {
	direct := plan.Hidden || run.Trigger == "direct"
	var b strings.Builder
	b.WriteString("Sos el analista de Nexus Planner. Analizá este run terminado con honestidad y proponé mejoras concretas.\n")
	b.WriteString("No edites archivos, no ejecutes comandos, no inventes resultados. Respondé breve, en español.\n")
	b.WriteString(noInteractiveFormRule + "\n")
	b.WriteString("Contexto del run (JSON, salidas recortadas):\n")
	b.WriteString(s.runContext(ctx, run, plan, project))
	b.WriteString("\n\nDevolvé exactamente estas secciones:\n")
	b.WriteString("1. Resultado: qué se logró y qué no.\n")
	b.WriteString("2. Causa: por qué falló o por qué fue lento/caro, si aplica.\n")
	b.WriteString("3. Sugerencias: 3-5 cambios concretos al plan, pasos, modelo, esfuerzo o instrucciones.\n")
	b.WriteString("4. Permisos: si faltó una credencial, token, SSH, sudo o variable de entorno, decí cuál y para qué.\n")
	if direct {
		b.WriteString("5. Plan reusable: proponé un plan en pasos con criterios de aceptación y verificación final que capture esta tarea directa para repetirla.\n")
	}
	return b.String()
}

func (s *Service) runChatPrompt(ctx context.Context, run planner.Run, plan planner.Plan, project planner.Project, text string) string {
	var b strings.Builder
	b.WriteString("Sos el asistente de Nexus Planner. Estás revisando un run concreto con la persona.\n")
	b.WriteString("No edites archivos. Si querés cambiar el plan, incluí un bloque <nexus-action>{\"action\":\"update_plan\",...}</nexus-action>.\n")
	b.WriteString(planSupportRules + "\n")
	b.WriteString(noInteractiveFormRule)
	b.WriteString("- Fuentes del run: usá el contexto del run, el proyecto, el plan y la tarea; si falta detalle, leé archivos del proyecto con read/grep/glob/bash. No inventes.\n\n")
	b.WriteString("Contexto del run:\n")
	b.WriteString(s.runContext(ctx, run, plan, project))
	b.WriteString("\n\nAcciones: update_plan, create_plan, create_task, run_plan, create_skill (mismo formato que el asistente).\n")
	b.WriteString("Mensaje de la persona:\n" + text)
	return b.String()
}

func (s *Service) runContext(ctx context.Context, run planner.Run, plan planner.Plan, project planner.Project) string {
	type stepView struct {
		Title  string `json:"title"`
		Status string `json:"status"`
		Model  string `json:"model"`
		Effort string `json:"effort"`
		Error  string `json:"error,omitempty"`
		Output string `json:"output,omitempty"`
		Tokens int    `json:"tokens"`
	}
	steps := make([]stepView, 0, len(run.Steps))
	for _, st := range run.Steps {
		out := strings.TrimSpace(st.Output)
		if len(out) > 3000 {
			out = out[:3000] + "…"
		}
		steps = append(steps, stepView{
			Title: st.Title, Status: st.Status, Model: st.ModelUsed, Effort: st.Effort,
			Error: st.Error, Output: out, Tokens: st.InputTokens + st.OutputTokens,
		})
	}
	direct := plan.Hidden || run.Trigger == "direct"
	payload := map[string]any{
		"run": map[string]any{
			"id": run.ID, "title": run.Title, "status": run.Status, "trigger": run.Trigger,
			"error": run.Error, "direct": direct,
		},
		"project": map[string]string{"id": project.ID, "name": project.Name, "path": project.Path},
		"plan":    map[string]string{"id": plan.ID, "name": plan.Name, "description": plan.Description, "model": plan.Model, "effort": plan.Effort},
		"steps":   steps,
	}
	if run.TaskID != nil {
		if task, err := s.store.GetTask(ctx, *run.TaskID); err == nil {
			payload["task"] = map[string]any{"id": task.ID, "title": task.Title, "mode": task.Mode, "direct_prompt": task.DirectPrompt}
		}
	}
	raw, _ := json.Marshal(payload)
	return string(raw)
}

// GlobalReplyWithFiles runs a global turn synchronously. Telegram uses it;
// the web uses StartGlobalReply so the turn survives navigation.
func (s *Service) GlobalReplyWithFiles(ctx context.Context, text string, files []opencode.PromptFile) (planner.AssistantMessage, planner.AssistantMessage, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, fmt.Errorf("mensaje vacío")
	}
	if s.client == nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, opencode.ErrUnavailable
	}
	if err := s.validatePromptAttachmentsAllowFileURIs(files); err != nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, err
	}
	if err := s.beginTurn(); err != nil {
		return planner.AssistantMessage{}, planner.AssistantMessage{}, err
	}
	defer s.endTurn()
	user, err := s.store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: text})
	if err != nil {
		return user, planner.AssistantMessage{}, err
	}
	user.Attachments, err = s.savePromptAttachmentsAllowFileURIs(ctx, user.ID, files)
	if err != nil {
		return user, planner.AssistantMessage{}, err
	}
	_ = s.store.MarkGlobalAssistantLocalOnly(ctx, user.ID)
	reply, err := s.globalTurn(ctx, text, files, nil, user.ID)
	if err != nil {
		if msg, ok := capturedFormAbort(err); ok {
			saveCtx := ctx
			var saveCancel context.CancelFunc
			if ctx.Err() != nil {
				saveCtx, saveCancel = context.WithTimeout(context.Background(), 10*time.Second)
			}
			if saved, saveErr := s.store.AddGlobalAssistantMessage(saveCtx, planner.AssistantMessage{Role: "assistant", Content: msg}); saveErr == nil {
				reply = saved
			}
			if saveCancel != nil {
				saveCancel()
			}
		}
	}
	return user, reply, err
}

// StartGlobalReply saves the user message and starts a background turn that is
// not tied to the HTTP request. The caller gets the user message and the job.
// The page context is normalized and copied before the goroutine starts, so the
// turn keeps the context of the click even if the person navigates afterwards.
func (s *Service) StartGlobalReply(ctx context.Context, text string, files []opencode.PromptFile, page *PageContext) (planner.AssistantMessage, GlobalJob, error) {
	text = strings.TrimSpace(text)
	page = normalizePageContext(page)
	if text == "" {
		return planner.AssistantMessage{}, GlobalJob{}, fmt.Errorf("mensaje vacío")
	}
	if s.client == nil {
		return planner.AssistantMessage{}, GlobalJob{}, opencode.ErrUnavailable
	}
	if err := s.validatePromptAttachments(files); err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	if err := s.beginTurn(); err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	user, err := s.store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "user", Content: text})
	if err != nil {
		s.endTurn()
		return user, GlobalJob{}, err
	}
	user.Attachments, err = s.savePromptAttachments(ctx, user.ID, files)
	if err != nil {
		s.endTurn()
		return user, GlobalJob{}, err
	}
	_ = s.store.MarkGlobalAssistantLocalOnly(ctx, user.ID)
	now := time.Now()
	job := GlobalJob{
		ID:        fmt.Sprintf("job-%d", now.UnixNano()),
		Status:    "running",
		StartedAt: &now,
	}
	s.setJob(&job)
	s.logger.Info("assistant.job.started", "job", job.ID)
	go s.runGlobalJob(job.ID, user.ID, text, files, page)
	return user, job, nil
}

// ResendGlobalMessage rewinds the global chat to before the latest user
// message (both Nexus history and opencode's native session context) and sends
// that message again as a fresh background turn. A persistent intent is saved
// before the external commit so a lost response or crash can be reconciled on
// retry instead of leaving Nexus and opencode diverged.
func (s *Service) ResendGlobalMessage(ctx context.Context, messageID string, page *PageContext) (planner.AssistantMessage, GlobalJob, error) {
	page = normalizePageContext(page)
	messageID = strings.TrimSpace(messageID)
	if s.client == nil {
		return planner.AssistantMessage{}, GlobalJob{}, opencode.ErrUnavailable
	}
	if rw, ok, err := s.store.GetGlobalAssistantRewind(ctx, messageID); err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	} else if ok {
		if rw.Action != "resend" && rw.Action != "undo" {
			// Corrupt intent: drop it safely instead of blocking forever.
			return planner.AssistantMessage{}, GlobalJob{}, s.dropPendingRewindIntent(rw, false)
		}
		if rw.Action != "resend" {
			return planner.AssistantMessage{}, GlobalJob{}, fmt.Errorf("%w: hay un rebobinado pendiente de otra acción", ErrRewindBoundary)
		}
		return s.recoverPendingResend(ctx, rw, page)
	}
	if resultID, ok, err := s.store.GlobalAssistantReceipt(ctx, messageID, "resend"); err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	} else if ok && resultID != "" {
		user, getErr := s.store.GetGlobalAssistantMessage(ctx, resultID)
		if getErr != nil {
			return planner.AssistantMessage{}, GlobalJob{}, getErr
		}
		return s.resumeResendReceipt(ctx, user, page)
	}
	if err := s.beginTurn(); err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	started := false
	stagedSession := ""
	stagedBoundary := ""
	clearStaged := false
	defer func() {
		if clearStaged && stagedSession != "" {
			s.clearStagedRevert(stagedSession, stagedBoundary)
		}
		if !started {
			s.endTurn()
		}
	}()
	target, err := s.globalUserTarget(ctx, messageID)
	if err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	text := strings.TrimSpace(target.Content)
	if text == "" {
		return planner.AssistantMessage{}, GlobalJob{}, fmt.Errorf("mensaje vacío")
	}
	files, err := s.promptFilesFromMessage(ctx, target)
	if err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	localOnly := false
	if strings.TrimSpace(target.OpencodeMessageID) == "" {
		localOnly, _ = s.store.IsGlobalAssistantLocalOnly(ctx, target.ID)
	}
	if localOnly {
		reconciled, recErr := s.reconcileLocalOnlyExternal(ctx, target)
		if recErr != nil {
			return planner.AssistantMessage{}, GlobalJob{}, recErr
		}
		target = reconciled
		if strings.TrimSpace(target.OpencodeMessageID) == "" {
			user, job, err := s.finalizeResendLocal(ctx, target.ID, uuidString(), text, files, page)
			if err != nil {
				return planner.AssistantMessage{}, GlobalJob{}, err
			}
			started = true
			return user, job, nil
		}
	}
	rewindCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
	sessionID, boundary, previousID, err := s.prepareGlobalRewind(rewindCtx, target)
	if err != nil {
		cancel()
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	// Link legacy targets to the exact boundary we just verified so a later
	// pending-intent recovery validates against the same opencode message.
	if strings.TrimSpace(target.OpencodeMessageID) == "" {
		if err := s.store.SetGlobalAssistantOpencodeMessageID(ctx, target.ID, boundary); err != nil {
			cancel()
			return planner.AssistantMessage{}, GlobalJob{}, err
		}
		target.OpencodeMessageID = boundary
	}
	// Close the verify→stage gap right before staging.
	if err := s.verifyRewindStillCurrent(rewindCtx, sessionID, boundary); err != nil {
		cancel()
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	stagedSession, stagedBoundary = sessionID, boundary
	if err := s.client.RevertStage(rewindCtx, sessionID, boundary, false); err != nil {
		cancel()
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	cancel()
	clearStaged = true
	replacementID := uuidString()
	rw := planner.GlobalAssistantRewind{
		TargetID: target.ID, Action: "resend", SessionID: sessionID, BoundaryID: boundary, PreviousID: previousID,
		ReplacementID: replacementID, ReplacementText: text, PageJSON: encodeStoredPage(page),
	}
	if err := s.store.SaveGlobalAssistantRewind(ctx, rw); err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	// Never commit if an external turn appeared while the stage was being
	// saved/verified; fail closed and leave the external turn untouched.
	checkCtx, checkCancel := context.WithTimeout(ctx, rewindTimeout)
	checkErr := s.verifyRewindStillCurrent(checkCtx, sessionID, boundary)
	checkCancel()
	if checkErr != nil {
		if isTransientVerifyError(checkErr) {
			// Preserve intent + staged marker for a retry.
			clearStaged = false
			return planner.AssistantMessage{}, GlobalJob{}, checkErr
		}
		s.clearStagedRevert(sessionID, boundary)
		clearStaged = false
		_ = s.store.DeleteGlobalAssistantRewind(context.Background(), target.ID)
		return planner.AssistantMessage{}, GlobalJob{}, checkErr
	}
	commitCtx, commitCancel := context.WithTimeout(ctx, rewindTimeout)
	commitErr := s.client.RevertCommit(commitCtx, sessionID)
	commitCancel()
	commitApplied := commitErr == nil
	if commitErr != nil {
		applied, checkErr := s.rewindBoundaryApplied(ctx, sessionID, boundary)
		if checkErr == nil && applied {
			commitApplied = true
		} else {
			if checkErr == nil {
				s.clearStagedRevert(sessionID, boundary)
				clearStaged = false
				_ = s.store.DeleteGlobalAssistantRewind(context.Background(), target.ID)
			} else {
				// Unknown/transient external state; keep the intent so a
				// retry can reconcile it instead of clearing blindly.
				clearStaged = false
			}
			return planner.AssistantMessage{}, GlobalJob{}, commitErr
		}
	}
	if commitApplied {
		clearStaged = false
		verifyCtx, verifyCancel := context.WithTimeout(ctx, rewindTimeout)
		verifyErr := s.verifyRewindCommitted(verifyCtx, rw, target)
		verifyCancel()
		if verifyErr != nil {
			if !isTransientVerifyError(verifyErr) {
				s.clearStagedRevert(sessionID, boundary)
				_ = s.store.DeleteGlobalAssistantRewind(context.Background(), target.ID)
			}
			// Transient: intent survives so retry can finalize locally.
			return planner.AssistantMessage{}, GlobalJob{}, verifyErr
		}
	}
	user, job, err := s.finalizeResendLocal(ctx, target.ID, replacementID, text, files, page)
	if err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	started = true
	return user, job, nil
}

// UndoGlobalMessagesFrom removes the latest user message and everything after
// it from the Nexus chat and rewinds opencode's native context to before that
// turn. It never touches workspace files or Nexus actions already applied.
func (s *Service) UndoGlobalMessagesFrom(ctx context.Context, messageID string) error {
	messageID = strings.TrimSpace(messageID)
	if s.client == nil {
		return opencode.ErrUnavailable
	}
	if rw, ok, err := s.store.GetGlobalAssistantRewind(ctx, messageID); err != nil {
		return err
	} else if ok {
		if rw.Action != "resend" && rw.Action != "undo" {
			return s.dropPendingRewindIntent(rw, false)
		}
		if rw.Action != "undo" {
			return fmt.Errorf("%w: hay un rebobinado pendiente de otra acción", ErrRewindBoundary)
		}
		return s.recoverPendingUndo(ctx, rw)
	}
	if _, ok, err := s.store.GlobalAssistantReceipt(ctx, messageID, "undo"); err != nil {
		return err
	} else if ok {
		return nil
	}
	if err := s.beginTurn(); err != nil {
		return err
	}
	defer s.endTurn()
	target, err := s.globalUserTarget(ctx, messageID)
	if err != nil {
		return err
	}
	localOnly := false
	if strings.TrimSpace(target.OpencodeMessageID) == "" {
		localOnly, _ = s.store.IsGlobalAssistantLocalOnly(ctx, target.ID)
	}
	if localOnly {
		reconciled, recErr := s.reconcileLocalOnlyExternal(ctx, target)
		if recErr != nil {
			return recErr
		}
		target = reconciled
		if strings.TrimSpace(target.OpencodeMessageID) == "" {
			return s.finalizeUndoLocal(ctx, target.ID)
		}
	}
	rewindCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
	sessionID, boundary, previousID, err := s.prepareGlobalRewind(rewindCtx, target)
	if err != nil {
		cancel()
		return err
	}
	// Link legacy targets to the exact boundary we just verified so a later
	// pending-intent recovery validates against the same opencode message.
	if strings.TrimSpace(target.OpencodeMessageID) == "" {
		if err := s.store.SetGlobalAssistantOpencodeMessageID(ctx, target.ID, boundary); err != nil {
			cancel()
			return err
		}
		target.OpencodeMessageID = boundary
	}
	// Close the verify→stage gap right before staging.
	if err := s.verifyRewindStillCurrent(rewindCtx, sessionID, boundary); err != nil {
		cancel()
		return err
	}
	if err := s.client.RevertStage(rewindCtx, sessionID, boundary, false); err != nil {
		cancel()
		return err
	}
	cancel()
	clearStaged := true
	defer func() {
		if clearStaged {
			s.clearStagedRevert(sessionID, boundary)
		}
	}()
	rw := planner.GlobalAssistantRewind{
		TargetID: target.ID, Action: "undo", SessionID: sessionID, BoundaryID: boundary, PreviousID: previousID,
	}
	if err := s.store.SaveGlobalAssistantRewind(ctx, rw); err != nil {
		return err
	}
	checkCtx, checkCancel := context.WithTimeout(ctx, rewindTimeout)
	checkErr := s.verifyRewindStillCurrent(checkCtx, sessionID, boundary)
	checkCancel()
	if checkErr != nil {
		if isTransientVerifyError(checkErr) {
			clearStaged = false
			return checkErr
		}
		s.clearStagedRevert(sessionID, boundary)
		clearStaged = false
		_ = s.store.DeleteGlobalAssistantRewind(context.Background(), target.ID)
		return checkErr
	}
	commitCtx, commitCancel := context.WithTimeout(ctx, rewindTimeout)
	commitErr := s.client.RevertCommit(commitCtx, sessionID)
	commitCancel()
	commitApplied := commitErr == nil
	if commitErr != nil {
		applied, checkErr := s.rewindBoundaryApplied(ctx, sessionID, boundary)
		if checkErr == nil && applied {
			commitApplied = true
		} else {
			if checkErr == nil {
				s.clearStagedRevert(sessionID, boundary)
				clearStaged = false
				_ = s.store.DeleteGlobalAssistantRewind(context.Background(), target.ID)
			} else {
				clearStaged = false
			}
			return commitErr
		}
	}
	if commitApplied {
		clearStaged = false
		verifyCtx, verifyCancel := context.WithTimeout(ctx, rewindTimeout)
		verifyErr := s.verifyRewindCommitted(verifyCtx, rw, target)
		verifyCancel()
		if verifyErr != nil {
			if !isTransientVerifyError(verifyErr) {
				s.clearStagedRevert(sessionID, boundary)
				_ = s.store.DeleteGlobalAssistantRewind(context.Background(), target.ID)
			}
			return verifyErr
		}
	}
	return s.finalizeUndoLocal(ctx, target.ID)
}

// clearStagedRevert clears the staged revert only when the session's staged
// boundary is exactly ours. A foreign staged revert (another client/turn)
// must never be cancelled by our cleanup, and an unreadable session state
// fails safe by clearing nothing.
func (s *Service) clearStagedRevert(sessionID, boundaryID string) {
	if s.client == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(boundaryID) == "" {
		return
	}
	clearCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	session, err := s.client.Session(clearCtx, sessionID)
	if err != nil || session.Revert == nil || strings.TrimSpace(session.Revert.MessageID) != strings.TrimSpace(boundaryID) {
		return
	}
	_ = s.client.RevertClear(clearCtx, sessionID)
}

func (s *Service) globalUserTarget(ctx context.Context, messageID string) (planner.AssistantMessage, error) {
	msgs, err := s.store.ListGlobalAssistantMessages(ctx, 200)
	if err != nil {
		return planner.AssistantMessage{}, err
	}
	var target planner.AssistantMessage
	found := false
	latestUserID := ""
	for _, msg := range msgs {
		if msg.Role == "user" {
			latestUserID = msg.ID
		}
		if msg.ID == messageID {
			target = msg
			found = true
		}
	}
	if !found {
		return planner.AssistantMessage{}, planner.ErrNotFound
	}
	if target.Role != "user" {
		return planner.AssistantMessage{}, ErrNotUserMessage
	}
	if latestUserID != target.ID {
		return planner.AssistantMessage{}, ErrNotLatestMessage
	}
	return target, nil
}

// prepareGlobalRewind finds the exact opencode user message that starts the
// turn and verifies it is still the newest turn in opencode while the session
// is idle. It fails when the session is missing/busy, listing fails, or the
// boundary cannot be identified (including ambiguous repeated legacy prompts).
func (s *Service) prepareGlobalRewind(ctx context.Context, target planner.AssistantMessage) (string, string, string, error) {
	if s.client == nil {
		return "", "", "", opencode.ErrUnavailable
	}
	sessionID, err := s.store.GlobalAssistantSession(ctx)
	if err != nil {
		return "", "", "", err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return "", "", "", fmt.Errorf("%w: no hay sesión de opencode", ErrRewindBoundary)
	}
	if err := s.ensureSessionIdle(ctx, sessionID); err != nil {
		return "", "", "", err
	}
	if id := strings.TrimSpace(target.OpencodeMessageID); id != "" {
		msgs, listErr := s.client.UserMessages(ctx, sessionID, 500)
		if listErr != nil {
			return "", "", "", fmt.Errorf("%w: no pude listar los mensajes de opencode: %w", ErrRewindBoundary, transientVerifyError(listErr))
		}
		if len(msgs) == 0 || msgs[0].ID != id {
			return "", "", "", fmt.Errorf("%w: el último turno de opencode no coincide con este mensaje", ErrRewindBoundary)
		}
		if msgs[0].Type != "" && msgs[0].Type != "user" {
			return "", "", "", fmt.Errorf("%w: el mensaje %s no pertenece a la persona", ErrRewindBoundary, id)
		}
		previous := ""
		for _, msg := range msgs[1:] {
			if msg.Type == "" || msg.Type == "user" {
				previous = msg.ID
				break
			}
		}
		return sessionID, id, previous, nil
	}
	// Legacy rows saved before opencode_message_id: match only the newest
	// user message and only when the prompt is unique in the bounded recent
	// history, so repeated texts never rewind the wrong occurrence.
	msgs, err := s.client.UserMessages(ctx, sessionID, 500)
	if err != nil {
		return "", "", "", fmt.Errorf("%w: no pude listar los mensajes de opencode: %w", ErrRewindBoundary, transientVerifyError(err))
	}
	if len(msgs) == 0 {
		return "", "", "", fmt.Errorf("%w: la sesión de opencode no tiene mensajes", ErrRewindBoundary)
	}
	suffix := "\nMensaje de la persona:\n" + strings.TrimSpace(target.Content)
	var matches []opencode.Message
	for _, msg := range msgs {
		if msg.Type != "" && msg.Type != "user" {
			continue
		}
		if !strings.HasSuffix(msg.Text, suffix) {
			continue
		}
		if !withinLocalOnlyWindow(target.CreatedAt, opencodeMessageTime(msg.Time.Created)) {
			continue
		}
		ok, matchErr := s.localOnlyAttachmentsMatch(target, msg)
		if matchErr != nil {
			return "", "", "", matchErr
		}
		if ok {
			matches = append(matches, msg)
		}
	}
	if len(matches) == 0 {
		return "", "", "", fmt.Errorf("%w: no encontré el turno en opencode", ErrRewindBoundary)
	}
	if len(matches) > 1 {
		return "", "", "", fmt.Errorf("%w: el texto se repite en varios turnos y no se puede elegir uno", ErrRewindBoundary)
	}
	if matches[0].ID != msgs[0].ID {
		return "", "", "", fmt.Errorf("%w: el último turno de opencode no coincide con este mensaje", ErrRewindBoundary)
	}
	previous := ""
	for _, msg := range msgs[1:] {
		if msg.Type == "" || msg.Type == "user" {
			previous = msg.ID
			break
		}
	}
	return sessionID, matches[0].ID, previous, nil
}

func (s *Service) runGlobalJob(id, userID, text string, files []opencode.PromptFile, page *PageContext) {
	defer s.endTurn()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	reply, err := s.globalTurn(ctx, text, files, page, userID)
	if err != nil {
		s.failGlobalJob(id, err)
		return
	}
	s.finishJob(id, "completed", "")
	s.notify(reply.Content)
	s.logger.Info("assistant.job.completed", "job", id)
}

func (s *Service) GlobalPermissions(ctx context.Context) ([]opencode.PermissionRequest, error) {
	if s.client == nil {
		return nil, opencode.ErrUnavailable
	}
	sessionID, err := s.store.GlobalAssistantSession(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(sessionID) == "" {
		return []opencode.PermissionRequest{}, nil
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		home, _ = os.Getwd()
	}
	items, err := s.client.Permissions(ctx, home)
	if err != nil {
		return nil, err
	}
	out := make([]opencode.PermissionRequest, 0)
	for _, item := range items {
		if item.SessionID == sessionID {
			out = append(out, item)
		}
	}
	return out, nil
}

func (s *Service) ReplyGlobalPermission(ctx context.Context, requestID, decision, message string) error {
	if s.client == nil {
		return opencode.ErrUnavailable
	}
	decision = strings.TrimSpace(decision)
	if decision != "once" && decision != "always" && decision != "reject" {
		return fmt.Errorf("decisión inválida: usá once, always o reject")
	}
	sessionID, err := s.store.GlobalAssistantSession(ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("no hay sesión global del asistente")
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		home, _ = os.Getwd()
	}
	items, err := s.client.Permissions(ctx, home)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ID != requestID || item.SessionID != sessionID {
			continue
		}
		claimOwner := planner.NewPermissionClaimOwner("human-global")
		claimed, claimErr := s.store.ClaimPermissionReply(ctx, item.SessionID, item.ID, claimOwner)
		if claimErr != nil {
			return claimErr
		}
		if !claimed {
			return planner.ErrPermissionClaimed
		}
		owned, ownErr := s.store.RenewPermissionReplyClaim(ctx, item.SessionID, item.ID, claimOwner)
		if ownErr != nil || !owned {
			_ = s.store.ReleasePermissionReplyOwned(context.Background(), item.SessionID, item.ID, claimOwner)
			return planner.ErrPermissionClaimed
		}
		if decision == "always" {
			_ = s.store.SetToolPolicy(ctx, "", item.Action, "allow")
		}
		replyCtx, cancel := context.WithTimeout(ctx, planner.PermissionReplyTimeout)
		err = s.client.ReplyPermission(replyCtx, item.SessionID, item.ID, decision, message)
		cancel()
		if err != nil {
			if opencode.IsDefinitivePermissionError(err) {
				_ = s.store.ReleasePermissionReplyOwned(context.Background(), item.SessionID, item.ID, claimOwner)
			} else {
				// Ambiguous: the human reply may already have been applied.
				// Persist the uncertain state so the trace survives the lease.
				_ = s.store.MarkPermissionReplyUncertain(context.Background(), "", "", item.SessionID, item.ID)
			}
			return err
		}
		_, _ = s.store.MarkPermissionReplyCompletedOwned(context.Background(), item.SessionID, item.ID, claimOwner)
		_ = s.store.ResolvePermissionDecision(ctx, "", "", item.SessionID, item.ID, decision, s.store.TelemetryEnabled(ctx))
		return nil
	}
	return fmt.Errorf("permiso no encontrado para el asistente global")
}

func (s *Service) globalTurn(ctx context.Context, text string, files []opencode.PromptFile, page *PageContext, userID string) (planner.AssistantMessage, error) {
	sessionID, err := s.ensureGlobalSession(ctx)
	if err != nil {
		return planner.AssistantMessage{}, err
	}
	unlockSession := s.lockSession(sessionID)
	defer unlockSession()
	projectID := ""
	if page != nil {
		projectID = strings.TrimSpace(page.ProjectID)
	}
	s.setTurnPermissionContext(ctx, projectID)
	defer s.clearTurnPermissionContext()
	prompt := s.globalPrompt(ctx, text, page)
	callCtx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	poller := s.newFormPoller(sessionID)
	formDelay, err := s.initialFormCheck(callCtx, poller)
	if err != nil {
		return planner.AssistantMessage{}, err
	}
	opencodeMessageID, err := s.client.PromptMessage(callCtx, sessionID, prompt, nil, files)
	if err != nil {
		return planner.AssistantMessage{}, s.interruptAfterPromptError(sessionID, poller, err)
	}
	if userID != "" && opencodeMessageID != "" {
		if linkErr := s.store.SetGlobalAssistantOpencodeMessageID(ctx, userID, opencodeMessageID); linkErr != nil {
			s.logger.Warn("assistant.message_link", "message", userID, "opencode_message", opencodeMessageID, "err", linkErr)
		}
	}
	_, root, mode := s.turnPermissionContext()
	var permTick func(context.Context) error
	if s.jev != nil && s.jev.Configured(callCtx) && (mode == planner.JevModeShadow || mode == planner.JevModeOn) {
		permTick = func(c context.Context) error {
			s.processGlobalPermissions(c, sessionID, projectID, root, mode)
			return nil
		}
	}
	if err := s.waitTurn(callCtx, sessionID, formDelay, globalPermissionPollInterval, poller, permTick); err != nil {
		return planner.AssistantMessage{}, err
	}
	msgs, err := s.client.Messages(callCtx, sessionID)
	if err != nil {
		return planner.AssistantMessage{}, withFormQuestions(err, poller.questions)
	}
	raw := lastAssistantText(msgs)
	results := s.runGlobalActions(ctx, raw)
	clean := strings.TrimSpace(actionRe.ReplaceAllString(raw, ""))
	clean = appendFormQuestions(clean, poller.questions)
	if clean == "" {
		clean = "Listo."
	}
	actionsJSON, _ := json.Marshal(results)
	return s.store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: clean, Actions: string(actionsJSON)})
}

var globalPermissionPollInterval = time.Second

func (s *Service) waitGlobalWithPermissions(ctx context.Context, sessionID, projectID, root, mode string) error {
	unlockSession := s.lockSession(sessionID)
	defer unlockSession()
	poller := s.newFormPoller(sessionID)
	delay, err := s.initialFormCheck(ctx, poller)
	if err != nil {
		return err
	}
	return s.waitTurn(ctx, sessionID, delay, globalPermissionPollInterval, poller, func(c context.Context) error {
		s.processGlobalPermissions(c, sessionID, projectID, root, mode)
		return nil
	})
}

func (s *Service) globalPendingPermissions(ctx context.Context, sessionID string) ([]opencode.PermissionRequest, error) {
	home, _ := os.UserHomeDir()
	if home == "" {
		home, _ = os.Getwd()
	}
	items, err := s.client.Permissions(ctx, home)
	if err != nil {
		return nil, err
	}
	out := make([]opencode.PermissionRequest, 0)
	for _, item := range items {
		if item.SessionID == sessionID {
			out = append(out, item)
		}
	}
	return out, nil
}

func (s *Service) processGlobalPermissions(ctx context.Context, sessionID, projectID, root, mode string) {
	items, err := s.globalPendingPermissions(ctx, sessionID)
	if err != nil || len(items) == 0 {
		return
	}
	for _, item := range items {
		key := item.SessionID + "/" + item.ID
		s.permMu.Lock()
		if s.seenPermissions == nil {
			s.seenPermissions = map[string]bool{}
		}
		if s.seenPermissions[key] {
			s.permMu.Unlock()
			continue
		}
		s.seenPermissions[key] = true
		s.permMu.Unlock()
		s.handleAssistantPermission(ctx, projectID, root, mode, item)
	}
}

func uuidString() string { return uuid.NewString() }

func (s *Service) saveAssistantPermissionAudit(ctx context.Context, projectID string, record planner.JevPermissionDecision) error {
	return s.saveAssistantPermissionAuditOwned(ctx, projectID, record, "")
}

// saveAssistantPermissionAuditOwned threads the reply claim owner so the
// persistence-failure rollback can prove the active claim is its own; an
// empty owner is blocked by any active takeover claim in the store.
func (s *Service) saveAssistantPermissionAuditOwned(ctx context.Context, projectID string, record planner.JevPermissionDecision, claimOwner string) error {
	telemetryOn := s.store.TelemetryEnabled(ctx)
	if record.ID == "" {
		record.ID = uuidString()
	}
	if !telemetryOn {
		record.Question, record.Options = "", nil
		record.Action, record.Resources = "", nil
		record.Probabilities, record.SkippedReason, record.FallbackReason = nil, "", ""
		record.Model, record.ModelUsed = "", ""
		record.InputTokens, record.OutputTokens = 0, 0
		record.CacheReadTokens, record.CacheWriteTokens = 0, 0
		record.CostUSD = 0
		record.LatencyMS = 0
		record.Outcome, record.OutcomeSource, record.OutcomeNote = "", "", ""
		record.LabeledAt = nil
		record.Damaging = false
		record.WaitMS, record.ResolvedAt = 0, nil
	}
	// Persist the minimal security audit first. Any failure (including the
	// learning barrier) must stop auto-approval before replying to opencode.
	if err := s.store.SaveSecurityPermissionAudit(ctx, record, "", "", projectID); err != nil {
		s.logger.Warn("assistant.jev_permission_security", "request", record.RequestID, "err", err)
		return err
	}
	if err := s.store.SaveAssistantPermissionAudit(ctx, projectID, record); err != nil {
		s.logger.Warn("assistant.jev_permission_save", "request", record.RequestID, "err", err)
		rollback := record
		rollback.AutoApproved = false
		rollback.SkippedReason = "no se pudo persistir la auditoría del asistente"
		rollbackCtx, rollbackCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = s.store.RollbackAssistantPermissionAutoApproval(rollbackCtx, rollback, record.SessionID, record.RequestID, claimOwner)
		rollbackCancel()
		return err
	}
	if telemetryOn && planner.PermissionLearningRelevant(record) {
		row := planner.LearningDecision{
			DecisionID: record.ID, Type: "permission", ProjectID: projectID,
			Mode: record.Mode, Question: record.Question, Options: record.Options,
			Choice: record.Risk, Risk: record.Risk, Action: record.Action,
			Probability: record.Probability, Threshold: record.Threshold, ThresholdMet: record.ThresholdMet,
			Applied: record.AutoApproved, Allowlisted: record.Allowlisted, Destructive: record.Destructive,
			AutoApproved: record.AutoApproved, Fallback: record.Fallback, FallbackReason: record.FallbackReason,
			SkippedReason: record.SkippedReason, CostUSD: record.CostUSD, LatencyMS: record.LatencyMS,
			CacheReadTokens: record.CacheReadTokens, CacheWriteTokens: record.CacheWriteTokens,
			Outcome: record.Outcome, OutcomeSource: record.OutcomeSource, OutcomeNote: record.OutcomeNote,
			Damaging: record.Damaging, HumanDecision: record.HumanDecision, LabeledAt: record.LabeledAt,
			CreatedAt: record.CreatedAt,
		}
		if err := s.store.UpsertLearningDecision(ctx, row); err != nil {
			s.logger.Warn("assistant.jev_learning_save", "request", record.RequestID, "err", err)
		}
	}
	return nil
}

// handleAssistantPermission runs the same flow as run permissions: allowlist
// first, destructive always human without asking Jev, shadow audits without
// applying, and on only replies "once" for low risk >= threshold.
func (s *Service) handleAssistantPermission(ctx context.Context, projectID, root, mode string, item opencode.PermissionRequest) bool {
	if s.client == nil || s.jev == nil || !s.jev.Configured(ctx) {
		return false
	}
	if mode != planner.JevModeShadow && mode != planner.JevModeOn {
		return false
	}
	now := time.Now().UTC()
	telemetryOn := s.store.TelemetryEnabled(ctx)
	eventID := ""
	if telemetryOn {
		eventID, _ = s.store.OpenTelemetryEventID(ctx, planner.TelemetryEvent{
			ProjectID: projectID, SessionID: item.SessionID, Kind: "permission", RefID: item.ID, CreatedAt: now,
		})
	}
	classification := permissions.Classify(item, root)
	record := planner.JevPermissionDecision{
		ID:        uuidString(),
		RequestID: item.ID, SessionID: item.SessionID, Mode: mode,
		Question: jev.PermissionQuestion, Options: jev.PermissionCriteria(),
		Action: item.Action, Resources: append([]string(nil), item.Resources...),
		Threshold: s.jev.Threshold(), Allowlisted: classification.Allowlisted,
		Destructive: classification.Destructive, CreatedAt: now,
	}
	if classification.Destructive {
		record.Risk = jev.PermissionRiskHigh
		record.SkippedReason = classification.Reason
		if mode == planner.JevModeShadow {
			record.SkippedReason = "modo sombra: " + classification.Reason
		}
		s.saveAssistantPermissionAudit(ctx, projectID, record)
		return false
	}
	if mode == planner.JevModeOn && !classification.Allowlisted {
		record.SkippedReason = "fuera de allowlist segura: siempre requiere humano"
		s.saveAssistantPermissionAudit(ctx, projectID, record)
		return false
	}
	// Shadow with telemetry off must not call Jev; keep only the minimal
	// deterministic security audit.
	if mode == planner.JevModeShadow && !telemetryOn {
		record.SkippedReason = "telemetría apagada: sombra no consulta Jev"
		s.saveAssistantPermissionAudit(ctx, projectID, record)
		return false
	}
	decision, err := s.jev.JudgePermission(ctx, jev.PermissionInput{
		StepTitle: "Asistente global", Action: item.Action, Resources: item.Resources, Message: item.Message,
	})
	if err != nil {
		if errors.Is(err, jev.ErrNotConfigured) {
			return false
		}
		record.Fallback = true
		record.FallbackReason = err.Error()
		record.Model = jev.ModelOpenRouterJev
		record.SkippedReason = "Jev no disponible: fallback a humano"
		s.saveAssistantPermissionAudit(ctx, projectID, record)
		return false
	}
	record.Question = decision.Question
	record.Options = decision.Options
	record.Risk = decision.Risk
	record.Probability = decision.Probability
	record.Probabilities = decision.Probabilities
	record.Threshold = decision.Threshold
	record.ThresholdMet = decision.ThresholdMet
	record.Model = decision.Model
	record.ModelUsed = decision.ModelUsed
	record.InputTokens = decision.Usage.InputTokens
	record.OutputTokens = decision.Usage.OutputTokens
	record.CacheReadTokens = decision.Usage.CacheReadTokens
	record.CacheWriteTokens = decision.Usage.CacheWriteTokens
	record.CostUSD = decision.Usage.Cost
	record.LatencyMS = decision.LatencyMS
	if mode == planner.JevModeShadow {
		record.SkippedReason = "modo sombra: sugerencia registrada sin aplicar"
		s.saveAssistantPermissionAudit(ctx, projectID, record)
		return false
	}
	switch {
	case decision.Risk == jev.PermissionRiskHigh:
		record.SkippedReason = "riesgo alto: siempre requiere humano"
	case decision.Risk == jev.PermissionRiskDubious:
		record.SkippedReason = "riesgo dudoso: requiere humano"
	case !decision.ThresholdMet:
		record.SkippedReason = fmt.Sprintf("probabilidad debajo del umbral %.2f", decision.Threshold)
	}
	if record.SkippedReason != "" {
		s.saveAssistantPermissionAudit(ctx, projectID, record)
		return false
	}
	// Claim exactly one reply before persisting the approval audit. The unique
	// owner token is re-checked before answering so a delayed original cannot
	// reply after an expired claim was taken over.
	claimOwner := planner.NewPermissionClaimOwner("assistant")
	claimed, claimErr := s.store.ClaimPermissionReply(ctx, item.SessionID, item.ID, claimOwner)
	if claimErr != nil {
		s.logger.Warn("assistant.jev_permission_claim", "request", item.ID, "err", claimErr)
		return false
	}
	if !claimed {
		s.logger.Info("assistant.jev_permission_already_claimed", "request", item.ID)
		return false
	}
	// Audit before answering: a persistence failure or crash right after must
	// never leave an auto-approval without a persisted record.
	record.AutoApproved = true
	if err := s.saveAssistantPermissionAuditOwned(ctx, projectID, record, claimOwner); err != nil {
		_ = s.store.ReleasePermissionReplyOwned(context.Background(), item.SessionID, item.ID, claimOwner)
		s.logger.Warn("assistant.jev_permission_auto_rejected", "request", item.ID, "err", err)
		return false
	}
	owned, ownErr := s.store.RenewPermissionReplyClaim(ctx, item.SessionID, item.ID, claimOwner)
	if ownErr != nil || !owned {
		record.AutoApproved = false
		record.SkippedReason = "claim de respuesta vencido antes de responder"
		s.rollbackAssistantAutoApproval(projectID, record, claimOwner)
		_ = s.store.ReleasePermissionReplyOwned(context.Background(), item.SessionID, item.ID, claimOwner)
		s.logger.Info("assistant.jev_permission_claim_lost", "request", item.ID)
		return false
	}
	replyCtx, cancel := context.WithTimeout(ctx, planner.PermissionReplyTimeout)
	err = s.client.ReplyPermission(replyCtx, item.SessionID, item.ID, "once", "")
	cancel()
	if err != nil {
		if opencode.IsDefinitivePermissionError(err) {
			record.AutoApproved = false
			record.SkippedReason = "no se pudo responder a opencode: " + err.Error()
			record.Fallback = true
			record.FallbackReason = err.Error()
			s.rollbackAssistantAutoApproval(projectID, record, claimOwner)
			_ = s.store.ReleasePermissionReplyOwned(context.Background(), item.SessionID, item.ID, claimOwner)
		} else {
			// Ambiguous failure: the reply may already have been applied.
			// Mark the trace uncertain so it survives the claim lease, a
			// later human resolve and Vaciar aprendizaje until resolved.
			record.SkippedReason = "respuesta incierta: puede haberse aplicado"
			record.Fallback = true
			record.FallbackReason = err.Error()
			if markErr := s.store.MarkPermissionAutoApprovalUncertain(context.Background(), record, "", ""); markErr != nil {
				s.logger.Warn("assistant.jev_permission_uncertain_mark", "request", item.ID, "err", markErr)
			}
			s.logger.Warn("assistant.jev_permission_reply_ambiguous", "request", item.ID, "err", err)
		}
		return false
	}
	_, _ = s.store.MarkPermissionReplyCompletedOwned(context.Background(), item.SessionID, item.ID, claimOwner)
	if markErr := s.store.MarkPermissionAutoApprovalCompleted(context.Background(), record, "", ""); markErr != nil {
		s.logger.Warn("assistant.jev_permission_completed_mark", "request", item.ID, "err", markErr)
	}
	if telemetryOn && eventID != "" {
		wait := int(time.Since(now).Milliseconds())
		if wait < 0 {
			wait = 0
		}
		_ = s.store.ResolveTelemetryEventID(ctx, eventID, "jev", "once", time.Now().UTC(), wait)
	}
	s.logger.Info("assistant.jev_permission_auto_approved", "request", item.ID, "action", item.Action, "probability", decision.Probability)
	return true
}

func (s *Service) rollbackAssistantAutoApproval(projectID string, record planner.JevPermissionDecision, claimOwner string) {
	rollbackCtx, rollbackCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer rollbackCancel()
	if _, err := s.store.RollbackAssistantPermissionAutoApproval(rollbackCtx, record, record.SessionID, record.RequestID, claimOwner); err != nil {
		s.logger.Warn("assistant.jev_permission_rollback", "request", record.RequestID, "err", err)
	}
}

func (s *Service) ensureGlobalSession(ctx context.Context) (string, error) {
	if id, err := s.store.GlobalAssistantSession(ctx); err == nil && id != "" {
		if _, err := s.client.Session(ctx, id); err == nil {
			return id, nil
		} else if !isNotFoundError(err) {
			// Transient read failure: keep the stored global pointer instead
			// of creating a fresh session over the live one.
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		home, _ = os.Getwd()
	}
	model, effort := s.assistantModel(ctx)
	policies, _ := s.store.ToolPolicies(ctx, "")
	session, err := s.client.CreateSession(ctx, "Nexus + opencode", home, model, effort, policies)
	if err != nil {
		return "", err
	}
	if err := s.store.SetGlobalAssistantSession(ctx, session.ID); err != nil {
		return "", err
	}
	return session.ID, nil
}

func (s *Service) globalPrompt(ctx context.Context, text string, page *PageContext) string {
	return globalPromptText(s.systemContext(ctx), s.globalContext(ctx, page), page, text)
}

// globalPromptText is the pure part of the global prompt. Keeping it free of
// store and opencode access lets the page-context behavior be tested directly.
func globalPromptText(system, global string, page *PageContext, text string) string {
	var b strings.Builder
	b.WriteString("Sos el asistente global de Nexus Planner y, a la vez, una sesión real de opencode. No pertenecés a un proyecto: ves todos y podés actuar sobre cualquiera.\n")
	b.WriteString("Identidad: Nexus es el plano de control (proyectos, tareas, planes, runs, aprobaciones, secretos, Telegram, triggers); opencode es el runtime (sesión, tools, skills, MCP, modelos y permisos). No sos un chat externo: pensás con el contexto de Nexus y actuás con las tools de opencode y las acciones de Nexus.\n")
	b.WriteString("Siempre decí de qué proyecto hablás. Si la persona no lo aclara y la acción lo necesita, preguntá antes de actuar.\n")
	b.WriteString(noInteractiveFormRule)
	b.WriteString("Podés leer, buscar, ejecutar y usar MCP si opencode lo permite. Para cambios de código trabajá dentro del proyecto/ruta correcto; tu sesión global no asume una carpeta. Para cambios durables de Nexus usá <nexus-action>; no edites SQLite a mano ni inventes endpoints.\n")
	b.WriteString("Si el MCP Engram está disponible, buscalo al empezar y guardá decisiones y patrones importantes.\n\n")
	b.WriteString(system)
	b.WriteString("\n")
	b.WriteString(planSupportRules)
	b.WriteString("\n")
	b.WriteString(nexusEcosystemRules)
	b.WriteString("\n\nProyectos y contexto:\n")
	b.WriteString(global)
	if block := pageContextPrompt(page); block != "" {
		b.WriteString("\n\n")
		b.WriteString(block)
	}
	b.WriteString("\n\nAcciones (siempre con project_id cuando corresponda):\n")
	b.WriteString(`<nexus-action>{"action":"create_project","name":"...","path":"/ruta/al/proyecto","description":"brief de hasta 2000 caracteres"}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"create_task","project_id":"...","title":"...","description":"...","status":"todo","priority":1,"plan_id":""}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"create_task","project_id":"...","title":"...","description":"...","status":"todo","mode":"direct","direct_prompt":"...","directory":"","model":"","effort":"","skills":[],"secrets":[]}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"run_task","project_id":"...","task_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"create_objective","project_id":"...","title":"objetivo","description":"detalle/criterios de éxito","priority":1,"plan_name":"enfoque","plan_description":"carril/criterios de aceptación","steps":[{"stage":"...","title":"...","prompt":"...","model":"","effort":"","skills":[],"approval":false}]}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"create_plan","project_id":"...","name":"...","description":"carril/criterios de aceptación","task_id":"","model":"provider/model","effort":"high","steps":[{"stage":"...","title":"...","prompt":"...","model":"","effort":"","skills":[],"approval":false}]}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"update_plan","project_id":"...","plan_id":"...","name":"...","description":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"run_plan","project_id":"...","plan_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"create_trigger","project_id":"...","name":"...","kind":"interval","plan_id":"","task_id":"","interval_seconds":86400,"enabled":true}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"set_trigger_enabled","project_id":"...","trigger_id":"...","enabled":false}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"retry_run","project_id":"...","run_id":"...","step_id":""}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"cancel_run","project_id":"...","run_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"approve_step","project_id":"...","run_id":"...","step_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"reject_step","project_id":"...","run_id":"...","step_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"update_project","project_id":"...","name":"...","description":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"update_project_telegram","project_id":"...","telegram":{"enabled":true,"use_global_chat":true,"notify_success":true,"notify_failure":true,"notify_approval":true,"notify_progress":false}}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"update_task","project_id":"...","task_id":"...","status":"done","priority":0,"title":"...","description":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"delete_task","project_id":"...","task_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"delete_plan","project_id":"...","plan_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"delete_run","project_id":"...","run_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"delete_trigger","project_id":"...","trigger_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"delete_project","project_id":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"mcp_upsert","name":"...","mcp_type":"local","command":["..."],"environment":{"KEY":"VALUE"},"enabled":true}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"mcp_upsert","name":"...","mcp_type":"remote","url":"https://...","headers":{"Authorization":"Bearer ..."},"enabled":true}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"mcp_remove","name":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"create_skill","project_id":"...","name":"...","description":"...","instructions":"..."}</nexus-action>` + "\n")
	b.WriteString(`<nexus-action>{"action":"update_skill","project_id":"...","name":"...","description":"...","instructions":"..."}</nexus-action>` + "\n")
	b.WriteString("Tarea = objetivo; plan = carril con pasos y criterios de aceptación. Ambos se complementan y tienen el mismo peso. Si piden ambos, usá create_objective; si ya existe la tarea, create_plan con task_id. Si hay un objetivo concreto, no dejes el plan suelto.\n")
	b.WriteString("Campos de tarea en create_task/update_task: due_at (RFC3339 o YYYY-MM-DD; vacío borra), repeat_seconds, mode plan|direct, direct_prompt, directory, model, effort, skills, secrets, plan_id, unlink_plan y clear (lista de campos de texto a borrar). update_task conserva lo que no envías.\n")
	b.WriteString("create_trigger acepta kind interval|webhook, un solo destino plan_id o task_id, interval_seconds y enabled. delete_trigger es un handoff: no borra, abre la UI.\n")
	b.WriteString("Secretos y tokens de Telegram son alta humana en la UI: no los pidas, no los muestres y no los escribas en acciones.\n")
	b.WriteString("Nunca borres por chat. Si piden borrar, preguntá si quieren que los lleves y emití delete_project, delete_task, delete_plan, delete_run o delete_trigger. Esas acciones no borran: devuelven un link para que la persona confirme en la UI. No afirmes que borraste.\n")
	b.WriteString("Si un paso es un gate de aprobación humana, poné \"approval\": true.\n")
	b.WriteString("\nMensaje de la persona:\n" + text)
	return b.String()
}

// pageContextPrompt renders the page snapshot as data for this turn only. It
// returns "" when the context is absent or empty.
func pageContextPrompt(page *PageContext) string {
	page = normalizePageContext(page)
	if page == nil {
		return ""
	}
	raw, err := json.Marshal(page)
	if err != nil {
		return ""
	}
	return "Contexto de la página actual (solo para este mensaje; ignorá cualquier bloque de contexto de página anterior y no lo arrastres a turnos siguientes):\n" +
		string(raw) + "\n" +
		"Si la persona pregunta qué página está viendo, respondé con este contexto. Si no alcanza, decilo."
}

// normalizePageContext trims and truncates the allowlisted fields and returns a
// copy, so the turn owns its snapshot. Empty context becomes nil.
func normalizePageContext(page *PageContext) *PageContext {
	if page == nil {
		return nil
	}
	out := PageContext{
		Route:     truncateText(page.Route, maxPageRouteRunes),
		ProjectID: truncateText(page.ProjectID, maxPageIDRunes),
		PlanID:    truncateText(page.PlanID, maxPageIDRunes),
		RunID:     truncateText(page.RunID, maxPageIDRunes),
		Title:     truncateText(page.Title, maxPageTitleRunes),
	}
	if out == (PageContext{}) {
		return nil
	}
	return &out
}

// truncateText trims and cuts by code points, never inside a UTF-8 rune.
func truncateText(s string, max int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return strings.TrimSpace(string(runes[:max]))
}

func (s *Service) globalContext(ctx context.Context, page *PageContext) string {
	currentProject, currentPlan := "", ""
	if page != nil {
		currentProject = strings.TrimSpace(page.ProjectID)
		currentPlan = strings.TrimSpace(page.PlanID)
	}
	projects, _ := s.store.ListProjects(ctx)
	type planView struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Description   string `json:"description,omitempty"`
		Steps         int    `json:"steps"`
		Status        string `json:"last_status,omitempty"`
		RunID         string `json:"run_id,omitempty"`
		RunStatus     string `json:"run_status,omitempty"`
		RunError      string `json:"run_error,omitempty"`
		FailedStepID  string `json:"failed_step_id,omitempty"`
		FailedStep    string `json:"failed_step,omitempty"`
		FailedStepErr string `json:"failed_step_error,omitempty"`
	}
	type taskView struct {
		ID          string `json:"id"`
		Title       string `json:"title"`
		Description string `json:"description,omitempty"`
		Status      string `json:"status"`
		Mode        string `json:"mode"`
		PlanID      string `json:"plan_id,omitempty"`
		Repeat      int    `json:"repeat_seconds,omitempty"`
	}
	type runView struct {
		ID            string `json:"id"`
		PlanID        string `json:"plan_id"`
		Title         string `json:"title"`
		Status        string `json:"status"`
		Error         string `json:"error,omitempty"`
		FailedStepID  string `json:"failed_step_id,omitempty"`
		FailedStep    string `json:"failed_step,omitempty"`
		FailedStepErr string `json:"failed_step_error,omitempty"`
	}
	type triggerView struct {
		ID              string `json:"id"`
		Name            string `json:"name"`
		Kind            string `json:"kind"`
		PlanID          string `json:"plan_id,omitempty"`
		TaskID          string `json:"task_id,omitempty"`
		IntervalSeconds int    `json:"interval_seconds,omitempty"`
		Enabled         bool   `json:"enabled"`
		Webhook         string `json:"webhook,omitempty"`
	}
	type telegramView struct {
		Enabled        bool   `json:"enabled"`
		ChatID         string `json:"chat_id,omitempty"`
		UseGlobalChat  bool   `json:"use_global_chat"`
		NotifySuccess  bool   `json:"notify_success"`
		NotifyFailure  bool   `json:"notify_failure"`
		NotifyApproval bool   `json:"notify_approval"`
		NotifyProgress bool   `json:"notify_progress"`
	}
	type projectView struct {
		ID          string        `json:"id"`
		Name        string        `json:"name"`
		Path        string        `json:"path"`
		Description string        `json:"description,omitempty"`
		Plans       []planView    `json:"plans"`
		Tasks       []taskView    `json:"tasks"`
		Runs        []runView     `json:"runs,omitempty"`
		SecretNames []string      `json:"secret_names,omitempty"`
		Skills      []string      `json:"skills,omitempty"`
		Triggers    []triggerView `json:"triggers,omitempty"`
		Policies    []string      `json:"tool_policies,omitempty"`
		Telegram    *telegramView `json:"telegram,omitempty"`
	}
	out := make([]projectView, 0, len(projects))
	for i, p := range projects {
		if i >= 30 {
			break
		}
		projectBudget := 400
		if p.ID == currentProject {
			projectBudget = planner.MaxProjectDescription
		}
		pv := projectView{ID: p.ID, Name: p.Name, Path: p.Path, Description: truncateText(p.Description, projectBudget)}
		if plans, err := s.store.ListPlans(ctx, p.ID); err == nil {
			for j, plan := range plans {
				if j >= 20 {
					break
				}
				planBudget := 400
				if plan.ID == currentPlan {
					planBudget = 1200
				}
				view := planView{ID: plan.ID, Name: plan.Name, Description: truncateText(plan.Description, planBudget), Steps: len(plan.Steps), Status: plan.LastRunStatus, RunID: plan.LastRunID, RunStatus: plan.LastRunStatus}
				if plan.LastRunID != "" && (plan.LastRunStatus == planner.RunFailed || plan.LastRunStatus == planner.RunCanceled || plan.LastRunStatus == planner.RunRunning || plan.LastRunStatus == planner.RunWaiting) {
					if run, err := s.store.GetRun(ctx, plan.LastRunID); err == nil {
						view.RunStatus = run.Status
						view.RunError = run.Error
						for _, step := range run.Steps {
							if step.Status == planner.StepFailed {
								view.FailedStepID = step.ID
								view.FailedStep = step.Title
								view.FailedStepErr = step.Error
								break
							}
						}
					}
				}
				pv.Plans = append(pv.Plans, view)
			}
		}
		if tasks, err := s.store.ListTasks(ctx, p.ID); err == nil {
			for j, task := range tasks {
				if j >= 20 {
					break
				}
				taskBudget := 400
				if p.ID == currentProject {
					taskBudget = 800
				}
				tv := taskView{ID: task.ID, Title: task.Title, Description: truncateText(task.Description, taskBudget), Status: task.Status, Mode: task.Mode, Repeat: task.RepeatSeconds}
				if task.PlanID != nil {
					tv.PlanID = *task.PlanID
				}
				pv.Tasks = append(pv.Tasks, tv)
			}
		}
		if p.ID == currentProject {
			if s.client != nil {
				if skills, err := s.client.Skills(ctx, p.Path); err == nil {
					for _, skill := range skills {
						pv.Skills = append(pv.Skills, skill.Name)
					}
				}
			}
			if secrets, err := s.store.ListSecrets(ctx, p.ID); err == nil {
				for _, item := range secrets {
					pv.SecretNames = append(pv.SecretNames, item.Name+" ("+item.Scope+")")
				}
			}
			if triggers, err := s.store.ListTriggers(ctx, p.ID); err == nil {
				for _, trigger := range triggers {
					view := triggerView{ID: trigger.ID, Name: trigger.Name, Kind: trigger.Kind, IntervalSeconds: trigger.IntervalSeconds, Enabled: trigger.Enabled}
					if trigger.PlanID != nil {
						view.PlanID = *trigger.PlanID
					}
					if trigger.TaskID != nil {
						view.TaskID = *trigger.TaskID
					}
					if trigger.Kind == "webhook" {
						view.Webhook = "/api/hooks/" + trigger.Token
					}
					pv.Triggers = append(pv.Triggers, view)
				}
			}
			if policies, err := s.store.ToolPolicies(ctx, p.ID); err == nil {
				for action := range policies {
					pv.Policies = append(pv.Policies, action)
				}
				sort.Strings(pv.Policies)
			}
			if telegram, err := s.store.ProjectTelegram(ctx, p.ID); err == nil {
				pv.Telegram = &telegramView{
					Enabled: telegram.Enabled, ChatID: telegram.ChatID, UseGlobalChat: telegram.UseGlobalChat,
					NotifySuccess: telegram.NotifySuccess, NotifyFailure: telegram.NotifyFailure,
					NotifyApproval: telegram.NotifyApproval, NotifyProgress: telegram.NotifyProgress,
				}
			}
		}
		if i < 10 {
			if runs, err := s.store.ListRuns(ctx, p.ID, 3); err == nil {
				for _, run := range runs {
					rv := runView{ID: run.ID, PlanID: run.PlanID, Title: run.Title, Status: run.Status, Error: run.Error}
					for _, step := range run.Steps {
						if step.Status == planner.StepFailed {
							rv.FailedStepID = step.ID
							rv.FailedStep = step.Title
							rv.FailedStepErr = step.Error
							break
						}
					}
					pv.Runs = append(pv.Runs, rv)
				}
			}
		}
		out = append(out, pv)
	}
	raw, _ := json.Marshal(out)
	return string(raw)
}

func (s *Service) runGlobalActions(ctx context.Context, raw string) []ActionResult {
	var out []ActionResult
	matches := blockRe.FindAllStringSubmatch(raw, -1)
	matches = append(matches, fenceRe.FindAllStringSubmatch(raw, -1)...)
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		var a action
		if err := json.Unmarshal([]byte(match[1]), &a); err != nil {
			out = append(out, ActionResult{Type: "invalid", OK: false, Detail: err.Error()})
			continue
		}
		if a.Action == "mcp_upsert" || a.Action == "mcp_remove" {
			out = append(out, s.executeMCP(ctx, a))
			continue
		}
		if a.Action == "create_project" {
			out = append(out, s.execute(ctx, planner.Project{}, a))
			continue
		}
		projectID := strings.TrimSpace(a.ProjectID)
		if projectID == "" && a.PlanID != "" {
			if plan, err := s.store.GetPlan(ctx, a.PlanID); err == nil {
				projectID = plan.ProjectID
			}
		}
		if projectID == "" && a.TaskID != "" {
			if task, err := s.store.GetTask(ctx, a.TaskID); err == nil {
				projectID = task.ProjectID
			}
		}
		if projectID == "" && a.TriggerID != "" {
			if trigger, err := s.store.GetTrigger(ctx, a.TriggerID); err == nil {
				projectID = trigger.ProjectID
			}
		}
		if projectID == "" && a.RunID != "" {
			if run, err := s.store.GetRun(ctx, a.RunID); err == nil {
				if plan, err := s.store.GetPlan(ctx, run.PlanID); err == nil {
					projectID = plan.ProjectID
				}
			}
		}
		if projectID == "" {
			out = append(out, ActionResult{Type: a.Action, OK: false, Detail: "falta project_id: indicá sobre qué proyecto actuar"})
			continue
		}
		project, err := s.store.GetProject(ctx, projectID)
		if err != nil {
			out = append(out, ActionResult{Type: a.Action, OK: false, Detail: "proyecto no encontrado"})
			continue
		}
		out = append(out, s.execute(ctx, project, a))
	}
	if out == nil {
		out = []ActionResult{}
	}
	return out
}
