// Package runner executes a plan: one opencode session per step, sequentially,
// with the previous step's result as context. It stores every transition so the
// UI can show the run as it happens.
package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"nexus/internal/jev"
	"nexus/internal/opencode"
	"nexus/internal/permissions"
	"nexus/internal/planner"
	"nexus/internal/vault"
)

// JevJudge is the optional Decisiones con Jev capability. The runner only
// calls it when a step's resolved mode is shadow or on; without a configured
// key the service answers ErrNotConfigured and nothing is recorded.
type JevJudge interface {
	JudgeStep(ctx context.Context, input jev.StepInput) (jev.Decision, error)
	Threshold() float64
}

// JevRouter is implemented by the Jev service in Entrega 5.
type JevRouter interface {
	JudgeRoute(ctx context.Context, input jev.RouteInput) (jev.RouteDecision, error)
}

// JevPermissionJudge is implemented by the Jev service in Entrega 4.
type JevPermissionJudge interface {
	JudgePermission(ctx context.Context, input jev.PermissionInput) (jev.PermissionDecision, error)
}

// JevAnalyzer is implemented by the Jev service in Entrega 8.
type JevAnalyzer interface {
	AnalyzeRun(ctx context.Context, input jev.RunAnalysisInput) (jev.RunAnalysisDecision, error)
}

type permissionReplier interface {
	ReplyPermission(ctx context.Context, sessionID, requestID, decision, message string) error
}

type OpenCode interface {
	CreateSession(ctx context.Context, title, directory, model, effort string, policies map[string]string) (opencode.Session, error)
	Prompt(ctx context.Context, sessionID, text string, skills []string, files []opencode.PromptFile) error
	Wait(ctx context.Context, sessionID string) error
	Session(ctx context.Context, sessionID string) (opencode.Session, error)
	Messages(ctx context.Context, sessionID string) ([]opencode.Message, error)
	Interrupt(ctx context.Context, sessionID string) error
}

const (
	// MaxJevRetriesPerStep and MaxJevRetriesPerRun are hard caps independent
	// of Jev: they stop retry/escalate loops even if Jev keeps asking again.
	MaxJevRetriesPerStep = 2
	MaxJevRetriesPerRun  = 5
)

var (
	errRunCanceled   = errors.New("cancelado")
	errStepRejected  = errors.New("paso rechazado")
	errSessionFailed = errors.New("la sesión terminó con error")
)

type Runner struct {
	store         *planner.Store
	oc            OpenCode
	logger        *slog.Logger
	defaultModel  string
	strongModel   string
	economicModel string
	stepTimeout   time.Duration

	mu           sync.Mutex
	cancels      map[string]context.CancelFunc
	startAt      map[string]int
	approvals    map[string]chan bool
	notify       func(ctx context.Context, projectID, runID, stepID, title string)
	onStep       func(ctx context.Context, projectID, runID, runTitle, stepTitle string, position, total int, status, detail string)
	onPermission func(ctx context.Context, projectID, runID, stepID, stepTitle string, req opencode.PermissionRequest)
	onComplete   func(ctx context.Context, runID string)
	onFinished   func(ctx context.Context, projectID, runID, title, status, detail string)
	vault        *vault.Vault
	dataDir      string
	jev          JevJudge
}

// SetJev wires the optional Jev decision service for shadow/audit judgments.
func (r *Runner) SetJev(j JevJudge) { r.jev = j }

// SetStrongModel configures the escalation target used when Jev chooses
// "escalate" in mode on. Empty disables escalation (audited as skipped)
// instead of guessing a possibly weaker plan/default model.
func (r *Runner) SetStrongModel(model string) { r.strongModel = strings.TrimSpace(model) }

// SetEconomicModel configures the economic model suggested by Jev routing.
func (r *Runner) SetEconomicModel(model string) { r.economicModel = strings.TrimSpace(model) }

func New(store *planner.Store, oc OpenCode, defaultModel string, stepTimeout time.Duration, logger *slog.Logger) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	if stepTimeout <= 0 {
		stepTimeout = 30 * time.Minute
	}
	return &Runner{
		store:        store,
		oc:           oc,
		logger:       logger,
		defaultModel: defaultModel,
		stepTimeout:  stepTimeout,
		cancels:      make(map[string]context.CancelFunc),
		startAt:      make(map[string]int),
		approvals:    make(map[string]chan bool),
	}
}

// Start launches the run in the background and returns at once.
func (r *Runner) Start(parent context.Context, runID string) {
	r.StartAt(parent, runID, 0)
}

// StartAt launches a run from a specific step position. Completed or failed
// steps before startAt are kept in the history but not executed again.
func (r *Runner) StartAt(parent context.Context, runID string, startAt int) {
	ctx, cancel := context.WithCancel(parent)
	r.mu.Lock()
	if _, exists := r.cancels[runID]; exists {
		r.mu.Unlock()
		cancel()
		r.logger.Warn("run.already_running", "run", runID)
		return
	}
	if startAt < 0 {
		startAt = 0
	}
	r.cancels[runID] = cancel
	r.startAt[runID] = startAt
	r.mu.Unlock()
	go func() {
		defer func() {
			r.mu.Lock()
			delete(r.cancels, runID)
			delete(r.startAt, runID)
			r.mu.Unlock()
			cancel()
		}()
		r.execute(ctx, runID)
	}()
}

// Running reports whether the process currently owns a live run.
func (r *Runner) Running(runID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.cancels[runID]
	return ok
}

// SetOnFinished wires the run-finished notification (Telegram alerts, etc.).
func (r *Runner) SetOnFinished(fn func(ctx context.Context, projectID, runID, title, status, detail string)) {
	r.onFinished = fn
}

// SetSecrets binds the encrypted project secrets the runner materializes for a
// step. Without it, a step that declares secrets fails honestly.
func (r *Runner) SetSecrets(v *vault.Vault, dataDir string) {
	r.vault = v
	r.dataDir = dataDir
}

// SetOnStep wires step progress notifications (Telegram, chat, etc.).
func (r *Runner) SetOnStep(fn func(ctx context.Context, projectID, runID, runTitle, stepTitle string, position, total int, status, detail string)) {
	r.onStep = fn
}

// SetOnPermission wires tool-level permission notifications (Telegram, chat).
func (r *Runner) SetOnPermission(fn func(ctx context.Context, projectID, runID, stepID, stepTitle string, req opencode.PermissionRequest)) {
	r.onPermission = fn
}

// SetOnComplete wires the post-run analysis (assistant suggestions).
func (r *Runner) SetOnComplete(fn func(ctx context.Context, runID string)) {
	r.onComplete = fn
}

// SetNotifier wires the human-gate notification (Telegram, chat, etc.).
func (r *Runner) SetNotifier(fn func(ctx context.Context, projectID, runID, stepID, title string)) {
	r.notify = fn
}

// Approve resolves the human gate of one run step.
func (r *Runner) Approve(runID, stepID string, approved bool) bool {
	key := runID + "/" + stepID
	r.mu.Lock()
	ch, ok := r.approvals[key]
	r.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case ch <- approved:
		return true
	default:
		return false
	}
}

func (r *Runner) Cancel(runID string) {
	r.mu.Lock()
	cancel := r.cancels[runID]
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *Runner) Stop() {
	r.mu.Lock()
	for _, cancel := range r.cancels {
		cancel()
	}
	r.mu.Unlock()
}

func (r *Runner) execute(ctx context.Context, runID string) {
	r.mu.Lock()
	startAt := r.startAt[runID]
	delete(r.startAt, runID)
	r.mu.Unlock()
	run, err := r.store.GetRun(ctx, runID)
	if err != nil {
		r.logger.Error("run.load", "run", runID, "err", err)
		return
	}
	plan, err := r.store.GetPlan(ctx, run.PlanID)
	if err != nil {
		_ = r.store.FinishRun(ctx, runID, planner.RunFailed, "plan: "+err.Error())
		return
	}
	project, err := r.store.GetProject(ctx, plan.ProjectID)
	if err != nil {
		_ = r.store.FinishRun(ctx, runID, planner.RunFailed, "project: "+err.Error())
		return
	}
	var task *planner.Task
	if run.TaskID != nil && strings.TrimSpace(*run.TaskID) != "" {
		if t, err := r.store.GetTask(ctx, *run.TaskID); err == nil {
			task = &t
		}
	}

	run.Status = planner.RunRunning
	if err := r.store.UpdateRun(ctx, run); err != nil {
		r.logger.Error("run.running", "run", runID, "err", err)
		return
	}

	lastOutput := ""
	failure := ""
	retriesRun := 0
	stepReruns := map[string]int{}
	escalatedSteps := map[string]bool{}

outer:
	for i := range run.Steps {
		rs := &run.Steps[i]
		if i < startAt {
			if rs.Output != "" {
				lastOutput = rs.Output
			}
			continue
		}
		if rs.Status == planner.StepCompleted {
			lastOutput = rs.Output
			continue
		}
		if ctx.Err() != nil {
			r.finishStepCanceled(ctx, rs)
			failure = "cancelado"
			break
		}
		explicitModel := strings.TrimSpace(rs.Model) != "" || strings.TrimSpace(plan.Model) != ""
		baseModel := strings.TrimSpace(rs.Model)
		if baseModel == "" {
			baseModel = strings.TrimSpace(plan.Model)
		}
		if baseModel == "" {
			baseModel = r.defaultModel
		}
		effort := strings.TrimSpace(rs.Effort)
		if effort == "" {
			effort = strings.TrimSpace(plan.Effort)
		}
		activeModel := r.routeStep(ctx, plan, rs, baseModel, explicitModel)

	attempts:
		for {
			if ctx.Err() != nil {
				r.finishStepCanceled(ctx, rs)
				failure = "cancelado"
				break outer
			}
			rs.Attempt++
			rs.Status = planner.StepRunning
			now := time.Now().UTC()
			rs.StartedAt = &now
			_ = r.store.UpdateRunStep(ctx, *rs)
			r.emitStep(plan.ProjectID, run.ID, run.Title, rs.Title, i+1, len(run.Steps), "running", "")

			attemptErr := r.runStepAttempt(ctx, plan, project, &run, task, rs, i, len(run.Steps), lastOutput, activeModel, effort)
			if errors.Is(attemptErr, errRunCanceled) {
				// finishStepCanceled may already have run with a detail
				// (e.g. a captured question form); do not overwrite it.
				if rs.Status != planner.StepFailed || !strings.HasPrefix(rs.Error, "cancelado") {
					r.finishStepCanceled(ctx, rs)
				}
				r.recordAttemptTelemetry(ctx, plan, project, run.ID, rs)
				failure = "cancelado"
				break outer
			}
			// Un rechazo humano del gate previo al paso es terminal: Jev no
			// juzga, no registra y no puede anular la decisión de la persona.
			if errors.Is(attemptErr, errStepRejected) {
				r.failStep(rs, errStepRejected)
				r.recordAttemptTelemetry(ctx, plan, project, run.ID, rs)
				failure = rs.Title + ": rechazado"
				break outer
			}
			var formFail *stepFormError
			if errors.As(attemptErr, &formFail) {
				r.failStep(rs, formFail)
				failure = rs.Title + ": " + formFail.Error()
				break outer
			}
			attemptFailure := ""
			if attemptErr != nil {
				if rs.Status != planner.StepFailed || rs.Error != attemptErr.Error() {
					r.failStep(rs, attemptErr)
				}
				attemptFailure = rs.Title + ": " + attemptErr.Error()
			}

			outcome := r.judgeStep(ctx, rs)
			dec := outcome.Decision
			rerun := false
			stopRun := false
			failedStep := rs.Status == planner.StepFailed
			if dec != nil && outcome.Mode == planner.JevModeOn {
				switch {
				case dec.Fallback:
					// Fallback: keep current behavior below.
				case !dec.ThresholdMet:
					dec.SkippedReason = fmt.Sprintf("probabilidad debajo del umbral %.2f", dec.Threshold)
				case dec.Choice == jev.StepActionContinue:
					if failedStep && dec.FailureClass != jev.FailureClassTransient {
						dec.SkippedReason = failureRetrySkipReason(dec)
						break
					}
					dec.Applied = true
					if rs.Status != planner.StepCompleted {
						rs.Status = planner.StepCompleted
						rs.Error = ""
						finished := time.Now().UTC()
						rs.FinishedAt = &finished
						_ = r.store.UpdateRunStep(ctx, *rs)
					}
					attemptFailure = ""
				case dec.Choice == jev.StepActionRetry:
					switch {
					case failedStep && dec.FailureClass != jev.FailureClassTransient:
						dec.SkippedReason = failureRetrySkipReason(dec)
					case !r.canRerun(rs.ID, stepReruns, retriesRun):
						dec.SkippedReason = retryCapReason(rs.ID, retriesRun, stepReruns)
					default:
						dec.Applied = true
						stepReruns[rs.ID]++
						retriesRun++
						attemptFailure = ""
						rerun = true
					}
				case dec.Choice == jev.StepActionEscalate:
					target := r.escalationTarget(activeModel)
					switch {
					case failedStep && dec.FailureClass != jev.FailureClassTransient:
						dec.SkippedReason = failureRetrySkipReason(dec)
					case escalatedSteps[rs.ID]:
						dec.SkippedReason = "este paso ya fue escalado una vez"
					case !r.canRerun(rs.ID, stepReruns, retriesRun):
						dec.SkippedReason = retryCapReason(rs.ID, retriesRun, stepReruns)
					case target == "":
						dec.SkippedReason = "no hay un modelo más fuerte configurado (NEXUS_JEV_STRONG_MODEL)"
					default:
						dec.Applied = true
						escalatedSteps[rs.ID] = true
						activeModel = target
						stepReruns[rs.ID]++
						retriesRun++
						attemptFailure = ""
						rerun = true
					}
				case dec.Choice == jev.StepActionHuman:
					dec.Applied = true
					r.syncLastDecision(rs)
					_ = r.store.UpdateRunStep(ctx, *rs)
					_, gateWaitMS, gateErr := r.gateStep(ctx, plan, &run, rs, "jev_human")
					dec.WaitMS = gateWaitMS
					if gateErr != nil {
						if errors.Is(gateErr, errRunCanceled) {
							dec.HumanDecision = "canceled"
						} else {
							dec.HumanDecision = "rejected"
						}
						if errors.Is(gateErr, errStepRejected) {
							r.failStep(rs, errStepRejected)
							failure = rs.Title + ": rechazado"
						} else {
							r.failStep(rs, gateErr)
							failure = rs.Title + ": " + gateErr.Error()
						}
						stopRun = true
					} else {
						dec.HumanDecision = "approved"
						rs.Status = planner.StepCompleted
						rs.Error = ""
						finished := time.Now().UTC()
						rs.FinishedAt = &finished
						attemptFailure = ""
					}
				default:
					dec.SkippedReason = "opción desconocida: " + dec.Choice
				}
			}
			r.syncLastDecision(rs)
			if dec != nil {
				if err := r.store.UpdateRunStep(ctx, *rs); err != nil {
					r.logger.Warn("run.jev_decision_save", "step", rs.ID, "err", err)
				}
			}
			if stopRun {
				r.recordAttemptTelemetry(ctx, plan, project, run.ID, rs)
				break outer
			}
			if rerun {
				r.recordAttemptTelemetry(ctx, plan, project, run.ID, rs)
				resetStepForRerun(rs)
				_ = r.store.UpdateRunStep(ctx, *rs)
				continue attempts
			}
			r.recordAttemptTelemetry(ctx, plan, project, run.ID, rs)
			if attemptFailure != "" {
				failure = attemptFailure
				break outer
			}
			if rs.Status == planner.StepCompleted {
				lastOutput = rs.Output
			}
			break attempts
		}
	}

	status := planner.RunCompleted
	if failure != "" {
		status = planner.RunFailed
		if ctx.Err() != nil {
			status = planner.RunCanceled
		}
	}
	r.finalizeRun(context.Background(), plan, project, runID, status)
	_ = r.store.FinishRun(context.Background(), runID, status, failure)
	if status == planner.RunFailed {
		for i := range run.Steps {
			if run.Steps[i].Status == planner.StepFailed {
				r.emitStep(plan.ProjectID, run.ID, run.Title, run.Steps[i].Title, i+1, len(run.Steps), "failed", run.Steps[i].Error)
				break
			}
		}
	}
	if r.onComplete != nil && status != planner.RunCanceled {
		go r.onComplete(context.Background(), runID)
	}
	if r.onFinished != nil && status != planner.RunCanceled {
		go r.onFinished(context.Background(), plan.ProjectID, runID, run.Title, status, failure)
	}
}

func (r *Runner) finalizeRun(ctx context.Context, plan planner.Plan, project planner.Project, runID, status string) {
	if !r.store.TelemetryEnabled(ctx) {
		return
	}
	if err := r.store.ApplyRunOutcomes(ctx, runID, status); err != nil {
		r.logger.Warn("run.jev_outcomes", "run", runID, "err", err)
	}
	if status != planner.RunCanceled && status != planner.RunQueued && status != planner.RunRunning && r.jev != nil {
		mode := strings.TrimSpace(plan.JevMode)
		if mode == "" {
			mode = strings.TrimSpace(project.JevMode)
		}
		if mode == planner.JevModeShadow || mode == planner.JevModeOn {
			if analyzer, ok := r.jev.(JevAnalyzer); ok {
				run, err := r.store.GetRun(ctx, runID)
				if err != nil {
					r.logger.Warn("run.jev_analysis_load", "run", runID, "err", err)
				} else {
					decision, err := analyzer.AnalyzeRun(ctx, buildRunAnalysisInput(run, plan, project))
					now := time.Now().UTC()
					var record planner.JevAnalysis
					if err != nil {
						if !errors.Is(err, jev.ErrNotConfigured) {
							record = planner.JevAnalysis{
								Mode: mode, Threshold: r.jev.Threshold(), Fallback: true,
								FallbackReason: err.Error(), Model: jev.ModelOpenRouterJev, CreatedAt: now,
							}
						}
					} else {
						simple := simpleRunForAnalysis(run)
						record = planner.JevAnalysis{
							Mode: mode, Cause: decision.Cause, CauseProbability: decision.CauseProbability,
							CauseProbabilities: decision.CauseProbabilities,
							PlanAdjustment:     decision.PlanAdjustment, PlanAdjustProbability: decision.PlanAdjustmentProbability,
							PlanAdjustProbabilities: decision.PlanAdjustmentProbabilities,
							RetryRecommendation:     decision.RetryRecommendation, RetryProbability: decision.RetryProbability,
							RetryProbabilities: decision.RetryProbabilities,
							WeakStep:           decision.WeakStep, WeakStepProbability: decision.WeakStepProbability,
							WeakStepProbabilities: decision.WeakStepProbabilities,
							WeakStepIndex:         decision.WeakStepIndex, WeakStepTitle: decision.WeakStepTitle,
							Options: decision.Options, Threshold: decision.Threshold, ThresholdMet: decision.ThresholdMet,
							SimpleRun: simple, Model: decision.Model, ModelUsed: decision.ModelUsed,
							InputTokens: decision.Usage.InputTokens, OutputTokens: decision.Usage.OutputTokens,
							CacheReadTokens: decision.Usage.CacheReadTokens, CacheWriteTokens: decision.Usage.CacheWriteTokens,
							CostUSD: decision.Usage.Cost, LatencyMS: decision.LatencyMS, CreatedAt: now,
						}
						switch {
						case mode == planner.JevModeShadow:
							record.SkippedReason = "modo sombra: resultado tipado guardado para comparar contra el análisis LLM"
						case !decision.ThresholdMet:
							record.SkippedReason = fmt.Sprintf("probabilidad debajo del umbral %.2f: fallback al análisis LLM", decision.Threshold)
						case !simple:
							record.SkippedReason = "run no simple: fallback al análisis LLM"
						default:
							record.ReplacedLLM = true
						}
					}
					if record.Mode != "" {
						if err := r.store.SaveRunAnalysis(ctx, runID, &record); err != nil {
							r.logger.Warn("run.jev_analysis_save", "run", runID, "err", err)
						} else if err := r.store.ApplyRunOutcomes(ctx, runID, status); err != nil {
							r.logger.Warn("run.jev_outcomes", "run", runID, "err", err)
						}
					}
				}
			}
		}
	}
	run, err := r.store.GetRun(ctx, runID)
	if err != nil {
		r.logger.Warn("run.learning_load", "run", runID, "err", err)
		return
	}
	// FinishRun runs right after finalizeRun; pass the final status in-memory so
	// baseline/learning see the real outcome.
	run.Status = status
	if err := r.store.RecordRunLearning(ctx, project.ID, plan.ID, run); err != nil {
		r.logger.Warn("run.learning_save", "run", runID, "err", err)
	}
	if err := r.store.RecordRunBaseline(ctx, project.ID, run); err != nil {
		r.logger.Warn("run.baseline_save", "run", runID, "err", err)
	}
}

func simpleRunForAnalysis(run planner.Run) bool {
	if len(run.Steps) == 0 || len(run.Steps) > 4 {
		return false
	}
	totalOutput := 0
	for _, st := range run.Steps {
		switch st.Status {
		case planner.StepCompleted, planner.StepFailed, planner.StepSkipped:
		default:
			return false
		}
		totalOutput += len(st.Output)
	}
	return totalOutput <= 12000
}

func buildRunAnalysisInput(run planner.Run, plan planner.Plan, project planner.Project) jev.RunAnalysisInput {
	in := jev.RunAnalysisInput{
		RunID: run.ID, RunTitle: run.Title, RunStatus: run.Status, RunError: run.Error,
		PlanName: plan.Name, PlanDescription: plan.Description, ProjectName: project.Name,
		Direct: plan.Hidden || run.Trigger == "direct",
	}
	for _, st := range run.Steps {
		model := strings.TrimSpace(st.ModelUsed)
		if model == "" {
			model = st.Model
		}
		in.Steps = append(in.Steps, jev.RunAnalysisStep{
			Position: st.Position, Title: st.Title, Status: st.Status, Model: model,
			Error: st.Error, Output: st.Output, InputTokens: st.InputTokens,
			OutputTokens: st.OutputTokens, CacheReadTokens: st.CacheReadTokens,
			CacheWriteTokens: st.CacheWriteTokens, ReasoningTokens: st.ReasoningTokens,
			CostUSD: st.CostUSD,
		})
		in.TotalInputTokens += st.InputTokens + st.PriorInputTokens
		in.TotalOutputTokens += st.OutputTokens + st.PriorOutputTokens
		in.TotalCacheReadTokens += st.CacheReadTokens + st.PriorCacheReadTokens
		in.TotalCacheWriteTokens += st.CacheWriteTokens + st.PriorCacheWriteTokens
		in.TotalReasoningTokens += st.ReasoningTokens + st.PriorReasoningTokens
		in.TotalCostUSD += st.CostUSD + st.PriorCostUSD
	}
	return in
}

func (r *Runner) runStepAttempt(ctx context.Context, plan planner.Plan, project planner.Project, run *planner.Run, task *planner.Task, rs *planner.RunStep, index, total int, lastOutput, model, effort string) error {
	dir, err := resolveDir(project.Path, rs.Directory)
	if err != nil {
		return err
	}
	if rs.Approval {
		if _, _, err := r.gateStep(ctx, plan, run, rs, "step_approval"); err != nil {
			return err
		}
		rs.Status = planner.StepRunning
		_ = r.store.UpdateRunStep(ctx, *rs)
	}

	title := fmt.Sprintf("%s · %s", plan.Name, rs.Title)
	// Reload per step: "permitir siempre" en un paso aplica a los siguientes.
	policies, _ := r.store.ToolPolicies(ctx, plan.ProjectID)
	callCtx, callCancel := context.WithTimeout(ctx, 2*time.Minute)
	session, serr := r.oc.CreateSession(callCtx, title, dir, model, effort, policies)
	callCancel()
	if serr != nil {
		return fmt.Errorf("crear sesión opencode: %w", serr)
	}
	rs.SessionID = session.ID
	_ = r.store.UpdateRunStep(ctx, *rs)

	files, notes, cleanup, secErr := r.materializeSecrets(ctx, plan.ProjectID, run.ID, rs.ID, rs.Secrets)
	if secErr != nil {
		return secErr
	}
	if task != nil {
		for _, a := range task.Attachments {
			if a.ID == "" {
				continue
			}
			path := r.store.AttachmentPath(a.ID)
			if _, statErr := os.Stat(path); statErr == nil {
				files = append(files, opencode.PromptFile{URI: "file://" + path, Name: a.Name})
			}
		}
	}
	prompt := composePrompt(plan, project, *rs, index, total, lastOutput, notes, task)
	formPoller := &runnerFormPoller{sessionID: session.ID, run: r, ignore: map[string]bool{}}
	promptCtx, promptCancel := context.WithTimeout(ctx, 2*time.Minute)
	_, formErr := formPoller.warmup(promptCtx)
	promptCancel()
	if formErr != nil {
		cleanup()
		return formErr
	}
	promptCtx, promptCancel = context.WithTimeout(ctx, 2*time.Minute)
	perr := r.oc.Prompt(promptCtx, session.ID, prompt, rs.Skills, files)
	promptCancel()
	if perr != nil {
		cleanup()
		if opencode.PromptDefinitivelyRejected(perr) {
			// Rejected before any turn started: interrupting would kill an
			// unrelated legitimate turn on this session.
			return fmt.Errorf("enviar prompt: %w", perr)
		}
		// The HTTP response may be lost after opencode accepted the prompt;
		// capture a pending question, then interrupt so the agent cannot
		// keep running invisibly.
		formPoller.captureFinal()
		_ = r.oc.Interrupt(context.Background(), session.ID)
		if len(formPoller.questions) > 0 {
			return &stepFormError{Questions: append([]string{}, formPoller.questions...), Cause: perr}
		}
		return fmt.Errorf("enviar prompt: %w", perr)
	}

	werr := r.waitStepWithPoller(ctx, session.ID, project.Path, plan.ProjectID, run.ID, rs, formPoller)
	cleanup()
	if ctx.Err() != nil {
		var formFail *stepFormError
		if errors.As(werr, &formFail) && len(formFail.Questions) > 0 {
			r.finishStepCanceled(ctx, rs, (&stepFormError{Questions: formFail.Questions}).Error())
		} else if formPoller != nil && len(formPoller.questions) > 0 {
			r.finishStepCanceled(ctx, rs, (&stepFormError{Questions: formPoller.questions}).Error())
		} else {
			r.finishStepCanceled(ctx, rs)
		}
		return errRunCanceled
	}
	if werr != nil {
		_ = r.oc.Interrupt(context.Background(), session.ID)
		var formFail *stepFormError
		if errors.As(werr, &formFail) {
			return formFail
		}
		return fmt.Errorf("esperar la sesión: %w", werr)
	}

	readCtx, readCancel := context.WithTimeout(ctx, 30*time.Second)
	info, ierr := r.oc.Session(readCtx, session.ID)
	readCancel()
	if ierr == nil {
		rs.InputTokens = info.Tokens.Input
		rs.OutputTokens = info.Tokens.Output
		rs.CostUSD = info.Cost
		if r.store.TelemetryEnabled(ctx) {
			rs.CacheReadTokens = info.Tokens.Cache.Read
			rs.CacheWriteTokens = info.Tokens.Cache.Write
			rs.ReasoningTokens = info.Tokens.Reasoning
		}
		if info.Model != nil {
			rs.ModelUsed = info.Model.ProviderID + "/" + info.Model.ID
			if info.Model.Variant != "" {
				rs.ModelUsed += "#" + info.Model.Variant
			}
		}
	}
	readCtx, readCancel = context.WithTimeout(ctx, 30*time.Second)
	msgs, merr := r.oc.Messages(readCtx, session.ID)
	readCancel()
	if merr != nil {
		return fmt.Errorf("leer la sesión: %w", merr)
	}
	output := opencode.Output(msgs)
	rs.Output = truncate(output, 64<<10)
	if failedMessage(msgs) {
		rs.Status = planner.StepFailed
		rs.Error = errSessionFailed.Error()
		finished := time.Now().UTC()
		rs.FinishedAt = &finished
		_ = r.store.UpdateRunStep(ctx, *rs)
		return errSessionFailed
	}

	rs.Status = planner.StepCompleted
	finished := time.Now().UTC()
	rs.FinishedAt = &finished
	_ = r.store.UpdateRunStep(ctx, *rs)
	return nil
}

func (r *Runner) gateStep(ctx context.Context, plan planner.Plan, run *planner.Run, rs *planner.RunStep, kind string) (bool, int, error) {
	start := time.Now()
	rs.Status = planner.StepWaiting
	_ = r.store.UpdateRunStep(ctx, *rs)
	run.Status = planner.RunWaiting
	if err := r.store.UpdateRun(ctx, *run); err != nil {
		return false, 0, err
	}
	if r.notify != nil {
		go r.notify(context.Background(), plan.ProjectID, run.ID, rs.ID, rs.Title)
	}
	ch := make(chan bool, 1)
	key := run.ID + "/" + rs.ID
	r.mu.Lock()
	r.approvals[key] = ch
	r.mu.Unlock()
	var approved bool
	select {
	case <-ctx.Done():
		approved = false
	case approved = <-ch:
	}
	r.mu.Lock()
	delete(r.approvals, key)
	r.mu.Unlock()
	waitMS := int(time.Since(start).Milliseconds())
	if waitMS < 0 {
		waitMS = 0
	}
	canceled := ctx.Err() != nil
	decision := "rejected"
	if approved {
		decision = "approved"
	} else if canceled {
		decision = "canceled"
	}
	auditCtx := ctx
	if canceled {
		auditCtx = context.Background()
	}
	if r.store.TelemetryEnabled(auditCtx) {
		rs.HumanWaitMS += waitMS
		nowTime := time.Now().UTC()
		_ = r.store.RecordTelemetryEvent(auditCtx, planner.TelemetryEvent{
			ProjectID: plan.ProjectID, RunID: run.ID, StepID: rs.ID, Kind: kind,
			Actor: "human", Decision: decision, WaitMS: waitMS, CreatedAt: nowTime, ResolvedAt: &nowTime,
		})
		_ = r.store.UpdateRunStep(auditCtx, *rs)
	}
	if canceled {
		return false, waitMS, errRunCanceled
	}
	if !approved {
		return false, waitMS, errStepRejected
	}
	run.Status = planner.RunRunning
	if err := r.store.UpdateRun(ctx, *run); err != nil {
		return false, waitMS, err
	}
	return true, waitMS, nil
}

func (r *Runner) canRerun(stepID string, stepReruns map[string]int, retriesRun int) bool {
	return stepReruns[stepID] < MaxJevRetriesPerStep && retriesRun < MaxJevRetriesPerRun
}

func retryCapReason(stepID string, retriesRun int, stepReruns map[string]int) string {
	if stepReruns[stepID] >= MaxJevRetriesPerStep {
		return fmt.Sprintf("tope de %d reintentos por paso alcanzado", MaxJevRetriesPerStep)
	}
	if retriesRun >= MaxJevRetriesPerRun {
		return fmt.Sprintf("tope de %d reintentos por run alcanzado", MaxJevRetriesPerRun)
	}
	return "no se puede reintentar"
}

func resetStepForRerun(rs *planner.RunStep) {
	rs.PriorInputTokens += rs.InputTokens
	rs.PriorOutputTokens += rs.OutputTokens
	rs.PriorCacheReadTokens += rs.CacheReadTokens
	rs.PriorCacheWriteTokens += rs.CacheWriteTokens
	rs.PriorReasoningTokens += rs.ReasoningTokens
	rs.PriorCostUSD += rs.CostUSD
	if rs.SessionID != "" {
		rs.PriorSessionIDs = append(rs.PriorSessionIDs, rs.SessionID)
	}
	rs.Status = planner.StepPending
	rs.SessionID = ""
	rs.Output = ""
	rs.Error = ""
	rs.ModelUsed = ""
	rs.InputTokens = 0
	rs.OutputTokens = 0
	rs.CacheReadTokens = 0
	rs.CacheWriteTokens = 0
	rs.ReasoningTokens = 0
	rs.CostUSD = 0
	rs.HumanWaitMS = 0
	rs.PermissionWaitMS = 0
	rs.StartedAt = nil
	rs.FinishedAt = nil
}

// escalationTarget only uses the explicitly configured strong model. Falling
// back to the plan/default model can silently downgrade a step that was
// already running on its own stronger model.
func (r *Runner) escalationTarget(current string) string {
	strong := strings.TrimSpace(r.strongModel)
	current = strings.TrimSpace(current)
	if strong != "" && strong != current {
		return strong
	}
	return ""
}

type judgeOutcome struct {
	Mode     string
	Decision *planner.JevDecision
}

func (r *Runner) syncLastDecision(rs *planner.RunStep) {
	if len(rs.JevDecisions) == 0 {
		return
	}
	last := rs.JevDecisions[len(rs.JevDecisions)-1]
	rs.JevDecision = &last
}

// judgeStep records Jev's judgment when the snapshot mode is shadow or on.
// Shadow never applies it. Mode on may apply it in execute after honoring the
// threshold, retry caps and human gate. A provider error is recorded as a
// fallback; no key configured means no trace at all.
func (r *Runner) judgeStep(ctx context.Context, rs *planner.RunStep) judgeOutcome {
	if r.jev == nil || ctx.Err() != nil {
		return judgeOutcome{}
	}
	mode := strings.TrimSpace(rs.JevMode)
	if mode != planner.JevModeShadow && mode != planner.JevModeOn {
		return judgeOutcome{}
	}
	if !r.store.TelemetryEnabled(ctx) {
		return judgeOutcome{}
	}
	decision, err := r.jev.JudgeStep(ctx, jev.StepInput{
		Title:            rs.Title,
		Objective:        rs.Prompt,
		Output:           rs.Output,
		Error:            rs.Error,
		InputTokens:      rs.InputTokens,
		OutputTokens:     rs.OutputTokens,
		CacheReadTokens:  rs.CacheReadTokens,
		CacheWriteTokens: rs.CacheWriteTokens,
		ReasoningTokens:  rs.ReasoningTokens,
		CostUSD:          rs.CostUSD,
	})
	now := time.Now().UTC()
	var record planner.JevDecision
	if err != nil {
		if errors.Is(err, jev.ErrNotConfigured) {
			return judgeOutcome{}
		}
		record = planner.JevDecision{
			Mode:           mode,
			Question:       jev.StepQuestion,
			Options:        jev.StepCriteria(),
			Threshold:      r.jev.Threshold(),
			Fallback:       true,
			FallbackReason: err.Error(),
			Model:          jev.ModelOpenRouterJev,
			CreatedAt:      now,
			Attempt:        rs.Attempt,
		}
	} else {
		record = planner.JevDecision{
			Mode:                mode,
			Question:            decision.Question,
			Options:             decision.Options,
			Choice:              decision.Choice,
			Probability:         decision.Probability,
			Probabilities:       decision.Probabilities,
			Threshold:           decision.Threshold,
			ThresholdMet:        decision.ThresholdMet,
			WouldAction:         decision.Choice,
			Applied:             false,
			Fallback:            false,
			Model:               decision.Model,
			ModelUsed:           decision.ModelUsed,
			InputTokens:         decision.Usage.InputTokens,
			OutputTokens:        decision.Usage.OutputTokens,
			CacheReadTokens:     decision.Usage.CacheReadTokens,
			CacheWriteTokens:    decision.Usage.CacheWriteTokens,
			CostUSD:             decision.Usage.Cost,
			LatencyMS:           decision.LatencyMS,
			CreatedAt:           now,
			Attempt:             rs.Attempt,
			FailureClass:        decision.FailureClass,
			FailureProbability:  decision.FailureProbability,
			FailureThresholdMet: decision.FailureThresholdMet,
		}
	}
	rs.JevDecisions = append(rs.JevDecisions, record)
	r.syncLastDecision(rs)
	return judgeOutcome{Mode: mode, Decision: &rs.JevDecisions[len(rs.JevDecisions)-1]}
}

type permissionLister interface {
	Permissions(context.Context, string) ([]opencode.PermissionRequest, error)
}

type formManager interface {
	Forms(context.Context, string) ([]opencode.Form, error)
	CancelForm(context.Context, string, string, string) error
}

const stepFormCancelMessage = "No hay interfaz para responder formularios interactivos (question) durante la ejecución del paso. La pregunta se cancela y el paso falla para revisión humana."

var (
	permissionPollInterval = 2 * time.Second
	runnerFormBaseBackoff  = 200 * time.Millisecond
	runnerFormMaxBackoff   = 5 * time.Second
	runnerFormMaxFailures  = 3
	// A question form may appear a few hundred ms after Wait already
	// reported idle; the final poll keeps checking for this bounded grace.
	runnerFormFinalGrace     = 900 * time.Millisecond
	runnerFormFinalGracePoll = 100 * time.Millisecond
)

func formErrorNotFound(err error) bool {
	return opencode.IsNotFound(err)
}

type stepFormError struct {
	Questions []string
	Cause     error
}

func (e *stepFormError) Error() string {
	msg := "el paso pidió una pregunta interactiva (question) sin interfaz; se cancela para revisión humana"
	if len(e.Questions) > 0 {
		msg += ": " + strings.Join(e.Questions, "\n")
	}
	if e.Cause != nil {
		msg += " (" + e.Cause.Error() + ")"
	}
	return msg
}

func (e *stepFormError) Unwrap() error { return e.Cause }

// cancelStepForms dismisses interactive forms (opencode's question tool)
// because a run step has no UI to answer them. It returns the deterministic
// question texts and any error so callers fail the step for human review
// instead of silently completing it.
func (r *Runner) cancelStepFormsFiltered(ctx context.Context, sessionID string, ignore map[string]bool) ([]string, error) {
	forms, ok := r.oc.(formManager)
	if !ok || strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	pollCtx, pollCancel := context.WithTimeout(ctx, 5*time.Second)
	items, err := forms.Forms(pollCtx, sessionID)
	pollCancel()
	if err != nil {
		return nil, err
	}
	var questions []string
	var cancelErr error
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
		}
		questions = append(questions, q)
		formCtx, formCancel := context.WithTimeout(ctx, 5*time.Second)
		err := forms.CancelForm(formCtx, sessionID, form.ID, stepFormCancelMessage)
		formCancel()
		if err != nil && !formErrorNotFound(err) {
			if r.logger != nil {
				r.logger.Warn("runner.form_cancel", "session", sessionID, "form", form.ID, "err", err)
			}
			if cancelErr == nil {
				cancelErr = err
			}
			continue
		}
		if err == nil && r.logger != nil {
			r.logger.Info("runner.form_cancelled", "session", sessionID, "form", form.ID, "title", form.Title)
		}
	}
	return questions, cancelErr
}

func (r *Runner) cancelStepForms(ctx context.Context, sessionID string) ([]string, error) {
	return r.cancelStepFormsFiltered(ctx, sessionID, nil)
}

type runnerFormPoller struct {
	sessionID string
	run       *Runner
	ignore    map[string]bool
	failures  int
	questions []string
	disabled  bool
}

func appendUniqueRunnerQuestions(existing, add []string) []string {
	seen := make(map[string]bool, len(existing))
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

// warmup checks the Forms endpoint before posting the prompt, with backoff,
// and records pre-existing forms as ignored. Persistent failures fail the step
// before an invisible prompt can be posted.
func (p *runnerFormPoller) warmup(ctx context.Context) (time.Duration, error) {
	if p == nil || p.disabled || p.run == nil {
		return 0, nil
	}
	forms, ok := p.run.oc.(formManager)
	if !ok {
		return 0, nil
	}
	if p.ignore == nil {
		p.ignore = map[string]bool{}
	}
	for {
		pollCtx, pollCancel := context.WithTimeout(ctx, 5*time.Second)
		items, err := forms.Forms(pollCtx, p.sessionID)
		pollCancel()
		if err == nil {
			for _, form := range items {
				if owner := strings.TrimSpace(form.SessionID); owner == "" || owner == p.sessionID {
					p.ignore[form.ID] = true
				}
			}
			p.failures = 0
			return 0, nil
		}
		if formErrorNotFound(err) {
			p.disabled = true
			return 0, nil
		}
		p.failures++
		if p.failures >= runnerFormMaxFailures {
			return 0, &stepFormError{Questions: p.questions, Cause: fmt.Errorf("no pude consultar/cancelar formularios de opencode: %w", err)}
		}
		delay := runnerFormBaseBackoff
		for i := 1; i < p.failures; i++ {
			delay *= 2
			if delay >= runnerFormMaxBackoff {
				delay = runnerFormMaxBackoff
				break
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0, ctx.Err()
		case <-timer.C:
		}
	}
}

func (p *runnerFormPoller) poll(ctx context.Context) (time.Duration, error) {
	if p == nil || p.disabled {
		return 0, nil
	}
	qs, err := p.run.cancelStepFormsFiltered(ctx, p.sessionID, p.ignore)
	if len(qs) > 0 {
		p.questions = appendUniqueRunnerQuestions(p.questions, qs)
	}
	if err != nil {
		if formErrorNotFound(err) {
			p.disabled = true
			if len(p.questions) > 0 {
				return 0, &stepFormError{Questions: p.questions}
			}
			return 0, nil
		}
		p.failures++
		if p.failures >= runnerFormMaxFailures {
			return 0, &stepFormError{Questions: p.questions, Cause: fmt.Errorf("no pude consultar/cancelar formularios de opencode: %w", err)}
		}
		delay := runnerFormBaseBackoff
		for i := 1; i < p.failures; i++ {
			delay *= 2
			if delay >= runnerFormMaxBackoff {
				delay = runnerFormMaxBackoff
				break
			}
		}
		return delay, nil
	}
	p.failures = 0
	// Once any interactive question was seen (even if the first cancel call
	// errored), never let the step finish silently: fail for human review.
	if len(p.questions) > 0 {
		return 0, &stepFormError{Questions: p.questions}
	}
	return permissionPollInterval, nil
}

// finalPoll checks once more after Wait reports completion so a form that
// appeared after the last timer tick fails the step instead of being lost.
// It keeps polling for a bounded grace: a question may appear a few hundred
// ms after Wait already reported idle.
func (p *runnerFormPoller) finalPoll(ctx context.Context) error {
	if p == nil || p.disabled {
		return nil
	}
	var graceDeadline time.Time
	for {
		delay, err := p.poll(ctx)
		if err != nil {
			return err
		}
		if p.disabled {
			return nil
		}
		if p.failures == 0 {
			if runnerFormFinalGrace <= 0 {
				return nil
			}
			if graceDeadline.IsZero() {
				graceDeadline = time.Now().Add(runnerFormFinalGrace)
			}
			if !time.Now().Before(graceDeadline) {
				return nil
			}
			delay = runnerFormFinalGracePoll
			if remaining := time.Until(graceDeadline); remaining < delay {
				delay = remaining
			}
		} else if delay <= 0 {
			return nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			if len(p.questions) > 0 {
				return &stepFormError{Questions: append([]string{}, p.questions...), Cause: ctx.Err()}
			}
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// captureFinal makes one last bounded attempt to capture a pending question
// before the step is abandoned, with a fresh context so cancellation or the
// step timeout does not lose a question that was never polled.
func (p *runnerFormPoller) captureFinal() {
	if p == nil || p.disabled {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = p.finalPoll(ctx)
}

func (r *Runner) waitStep(ctx context.Context, sessionID, directory, projectID, runID string, rs *planner.RunStep) error {
	var poller *runnerFormPoller
	if _, can := r.oc.(formManager); can {
		poller = &runnerFormPoller{sessionID: sessionID, run: r, ignore: map[string]bool{}}
	}
	return r.waitStepWithPoller(ctx, sessionID, directory, projectID, runID, rs, poller)
}

func (r *Runner) waitStepWithPoller(ctx context.Context, sessionID, directory, projectID, runID string, rs *planner.RunStep, poller *runnerFormPoller) error {
	lister, canListPermissions := r.oc.(permissionLister)
	_, canCancelForms := r.oc.(formManager)
	if !canListPermissions && !canCancelForms {
		waitCtx, cancel := context.WithTimeout(ctx, r.stepTimeout)
		defer cancel()
		return r.oc.Wait(waitCtx, sessionID)
	}
	waitCtx, cancel := context.WithTimeout(ctx, r.stepTimeout)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.oc.Wait(waitCtx, sessionID) }()
	seen := map[string]bool{}
	var formPoller *runnerFormPoller
	var formTimer *time.Timer
	var formC <-chan time.Time
	if canCancelForms {
		if poller == nil {
			poller = &runnerFormPoller{sessionID: sessionID, run: r, ignore: map[string]bool{}}
		}
		formPoller = poller
		delay, err := formPoller.poll(waitCtx)
		if err != nil {
			cancel()
			return err
		}
		if delay > 0 {
			formTimer = time.NewTimer(delay)
			defer formTimer.Stop()
			formC = formTimer.C
		}
	}
	ticker := time.NewTicker(permissionPollInterval)
	defer ticker.Stop()
	telemetryOn := r.store.TelemetryEnabled(ctx)
	eventIDs := []string{}
	finishWait := func() {
		if !telemetryOn {
			return
		}
		for _, id := range eventIDs {
			qctx, qcancel := context.WithTimeout(context.Background(), 2*time.Second)
			wait := r.store.TelemetryEventWaitMS(qctx, id)
			qcancel()
			if wait > 0 {
				rs.PermissionWaitMS += wait
			}
		}
	}
	for {
		select {
		case err := <-done:
			finishWait()
			if formPoller != nil {
				if waitCtx.Err() == nil && err == nil {
					if finalErr := formPoller.finalPoll(waitCtx); finalErr != nil {
						cancel()
						return finalErr
					}
				} else {
					// Timeout/cancel/Wait failure: capture a pending
					// question that was never polled before abandoning.
					formPoller.captureFinal()
				}
			}
			if formPoller != nil && len(formPoller.questions) > 0 {
				return &stepFormError{Questions: formPoller.questions, Cause: err}
			}
			return err
		case <-ctx.Done():
			finishWait()
			if formPoller != nil {
				formPoller.captureFinal()
			}
			if formPoller != nil && len(formPoller.questions) > 0 {
				return &stepFormError{Questions: formPoller.questions, Cause: ctx.Err()}
			}
			return ctx.Err()
		case <-formC:
			delay, err := formPoller.poll(waitCtx)
			if err != nil {
				cancel()
				return err
			}
			if delay <= 0 {
				formC = nil
			} else {
				formTimer.Reset(delay)
			}
		case <-ticker.C:
			if !canListPermissions {
				continue
			}
			items, err := lister.Permissions(ctx, directory)
			if err != nil {
				continue
			}
			nowTime := time.Now()
			for _, item := range items {
				if item.SessionID != sessionID || seen[item.ID] {
					continue
				}
				seen[item.ID] = true
				eventID := ""
				if telemetryOn {
					id, err := r.store.OpenTelemetryEventID(ctx, planner.TelemetryEvent{
						ProjectID: projectID, RunID: runID, StepID: rs.ID, SessionID: sessionID,
						Kind: "permission", RefID: item.ID, CreatedAt: nowTime.UTC(),
					})
					if err == nil && id != "" {
						eventID = id
						eventIDs = append(eventIDs, id)
					}
				}
				if r.autoApprovePermission(ctx, directory, runID, rs, item) {
					if telemetryOn && eventID != "" {
						_ = r.store.ResolveTelemetryEventID(ctx, eventID, "jev", "once", nowTime.UTC(), 0)
					}
					continue
				}
				if r.onPermission != nil {
					go r.onPermission(context.Background(), projectID, runID, rs.ID, rs.Title, item)
				}
			}
		}
	}
}

func failureRetrySkipReason(d *planner.JevDecision) string {
	if d.FailureClass == jev.FailureClassPermanent {
		if d.FailureProbability > 0 {
			return fmt.Sprintf("Jev clasificó el fallo como permanente (probabilidad %.2f)", d.FailureProbability)
		}
		return "Jev clasificó el fallo como permanente"
	}
	return "sin clasificación de fallo transitorio de Jev"
}

// routeStep asks Jev for an economic/strong model suggestion before the step
// starts. Shadow only records the suggestion; on applies it when configured
// and above threshold. It runs once per step (not per retry attempt).
func (r *Runner) routeStep(ctx context.Context, plan planner.Plan, rs *planner.RunStep, current string, explicitModel bool) string {
	if r.jev == nil || ctx.Err() != nil {
		return current
	}
	mode := strings.TrimSpace(rs.JevMode)
	if mode != planner.JevModeShadow && mode != planner.JevModeOn {
		return current
	}
	if !r.store.TelemetryEnabled(ctx) {
		return current
	}
	router, ok := r.jev.(JevRouter)
	if !ok {
		return current
	}
	decision, err := router.JudgeRoute(ctx, jev.RouteInput{
		PlanName:        plan.Name,
		PlanDescription: plan.Description,
		Stage:           rs.Stage,
		Title:           rs.Title,
		Objective:       rs.Prompt,
	})
	now := time.Now().UTC()
	var record planner.JevRouting
	if err != nil {
		if errors.Is(err, jev.ErrNotConfigured) {
			return current
		}
		record = planner.JevRouting{
			Mode: mode, Question: jev.RouteQuestion, Options: jev.RouteCriteria(),
			Threshold: r.jev.Threshold(), Fallback: true, FallbackReason: err.Error(),
			SkippedReason: "Jev no disponible: fallback al modelo actual",
			Model:         jev.ModelOpenRouterJev, PreviousModel: current, CreatedAt: now, Attempt: rs.Attempt + 1,
		}
	} else {
		record = planner.JevRouting{
			Mode: mode, Question: decision.Question, Options: decision.Options,
			Choice: decision.Choice, Probability: decision.Probability,
			Probabilities: decision.Probabilities, Threshold: decision.Threshold,
			ThresholdMet: decision.ThresholdMet, PreviousModel: current,
			Model: decision.Model, ModelUsed: decision.ModelUsed,
			InputTokens: decision.Usage.InputTokens, OutputTokens: decision.Usage.OutputTokens,
			CacheReadTokens: decision.Usage.CacheReadTokens, CacheWriteTokens: decision.Usage.CacheWriteTokens,
			CostUSD: decision.Usage.Cost, LatencyMS: decision.LatencyMS, CreatedAt: now, Attempt: rs.Attempt + 1,
		}
		target := ""
		switch decision.Choice {
		case jev.RouteEconomic:
			target = r.economicModel
		case jev.RouteStrong:
			target = r.strongModel
		}
		record.RoutedModel = target
		switch {
		case mode == planner.JevModeShadow:
			record.SkippedReason = "modo sombra: sugerencia registrada sin aplicar"
		case !decision.ThresholdMet:
			record.SkippedReason = fmt.Sprintf("probabilidad debajo del umbral %.2f", decision.Threshold)
		case explicitModel:
			record.SkippedReason = "modelo fijado explícitamente en paso/plan: el explícito gana"
		case target == "":
			record.SkippedReason = "modelo destino no configurado (NEXUS_JEV_ECONOMIC_MODEL / NEXUS_JEV_STRONG_MODEL)"
		case target == current:
			record.SkippedReason = "el paso ya usa ese modelo"
		default:
			record.Applied = true
			current = target
		}
	}
	rs.JevRouting = &record
	if err := r.store.UpdateRunStep(context.Background(), *rs); err != nil {
		r.logger.Warn("run.jev_routing_save", "step", rs.ID, "err", err)
	}
	return current
}

func (r *Runner) appendPermissionDecision(ctx context.Context, projectID, runID string, rs *planner.RunStep, record planner.JevPermissionDecision) error {
	return r.appendPermissionDecisionOwned(ctx, projectID, runID, rs, record, "")
}

func (r *Runner) appendPermissionDecisionOwned(ctx context.Context, projectID, runID string, rs *planner.RunStep, record planner.JevPermissionDecision, claimOwner string) error {
	if record.ID == "" {
		record.ID = uuid.NewString()
	}
	if !r.store.TelemetryEnabled(ctx) {
		// Minimal security audit when telemetry is off: only classification,
		// risk/probability and auto-approval; never raw resources or improvement
		// metrics/outcome.
		record.Question = ""
		record.Options = nil
		record.Action = ""
		record.Resources = nil
		record.Probabilities = nil
		record.SkippedReason = ""
		record.FallbackReason = ""
		record.Model = ""
		record.ModelUsed = ""
		record.InputTokens, record.OutputTokens = 0, 0
		record.CacheReadTokens, record.CacheWriteTokens = 0, 0
		record.CostUSD = 0
		record.LatencyMS = 0
		record.Outcome, record.OutcomeSource, record.OutcomeNote = "", "", ""
		record.LabeledAt = nil
		record.Damaging = false
		record.WaitMS, record.ResolvedAt = 0, nil
	}
	// Security audit first: if persistence fails (barrier or DB error), do not
	// mutate the embedded step or let a caller auto-approve.
	if err := r.store.SaveSecurityPermissionAudit(ctx, record, runID, rs.ID, projectID); err != nil {
		r.logger.Warn("run.jev_permission_security", "step", rs.ID, "err", err)
		return err
	}
	next := *rs
	next.JevPermissions = append([]planner.JevPermissionDecision(nil), rs.JevPermissions...)
	idx := -1
	for i := range next.JevPermissions {
		existing := next.JevPermissions[i]
		// Match by record id or raw-id identity hash, never by the
		// redacted request id alone: distinct ids can share a placeholder.
		sameRequest := record.RequestID != "" &&
			((existing.RequestHash != "" && existing.RequestHash == planner.PermissionRawIDHash(record.RequestID)) ||
				(existing.RequestHash == "" && existing.RequestID == record.RequestID &&
					existing.SessionID == record.SessionID))
		if (record.ID != "" && existing.ID == record.ID) || sameRequest {
			idx = i
			break
		}
	}
	if idx >= 0 {
		next.JevPermissions[idx] = record
	} else {
		next.JevPermissions = append(next.JevPermissions, record)
	}
	if err := r.store.UpdateRunStep(ctx, next); err != nil {
		r.logger.Warn("run.jev_permission_save", "step", rs.ID, "err", err)
		// Roll back the security audit conditionally so a failed persistence
		// never leaves a ghost auto-approval, without ever overwriting a human
		// takeover. If the learning barrier raced us, the wipe has already
		// removed the security row and nothing is resurrected.
		rollback := record
		rollback.AutoApproved = false
		rollback.SkippedReason = "no se pudo persistir el permiso en el paso"
		rollbackCtx, rollbackCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _, _ = r.store.RollbackPermissionAutoApproval(rollbackCtx, rollback, runID, rs.ID, record.SessionID, record.RequestID, claimOwner)
		rollbackCancel()
		return err
	}
	*rs = next
	return nil
}

// autoApprovePermission implements the E4 permission pre-classification.
// Safety is a deterministic allowlist first: unknown/destructive commands or
// paths go to a human WITHOUT asking Jev. Only allowlisted operations can be
// classified by Jev, and even then only low risk >= threshold replies "once".
// In shadow mode every permission is classified and audited but never applied.
func (r *Runner) autoApprovePermission(ctx context.Context, projectRoot, runID string, rs *planner.RunStep, item opencode.PermissionRequest) bool {
	mode := strings.TrimSpace(rs.JevMode)
	if (mode != planner.JevModeOn && mode != planner.JevModeShadow) || r.jev == nil {
		return false
	}
	judge, ok := r.jev.(JevPermissionJudge)
	if !ok {
		return false
	}
	replier, ok := r.oc.(permissionReplier)
	if !ok && mode == planner.JevModeOn {
		return false
	}
	if checker, ok := judge.(interface{ Configured(context.Context) bool }); ok && !checker.Configured(ctx) {
		return false
	}
	projectID := ""
	if strings.TrimSpace(runID) != "" {
		if run, err := r.store.GetRun(ctx, runID); err == nil {
			if plan, err := r.store.GetPlan(ctx, run.PlanID); err == nil {
				projectID = plan.ProjectID
			}
		}
	}
	now := time.Now().UTC()
	classification := permissions.Classify(item, projectRoot)
	allowlisted := classification.Allowlisted
	destructive := classification.Destructive
	record := planner.JevPermissionDecision{
		ID: uuid.NewString(), RequestID: item.ID, SessionID: item.SessionID, Mode: mode, Question: jev.PermissionQuestion, Options: jev.PermissionCriteria(),
		Action: item.Action, Resources: append([]string(nil), item.Resources...),
		Threshold: r.jev.Threshold(), Allowlisted: allowlisted, Destructive: destructive, CreatedAt: now, Attempt: rs.Attempt,
	}
	// A destructively-classified request is always human and never sent to Jev
	// for a verdict (§ allowlist first), in every mode. Shadow still audits the
	// deterministic classification without applying anything.
	if destructive {
		record.Risk = jev.PermissionRiskHigh
		record.SkippedReason = classification.Reason
		if mode == planner.JevModeShadow {
			record.SkippedReason = "modo sombra: " + classification.Reason
		}
		r.logger.Warn("jev.permission_destructive_human", "run", runID, "step", rs.ID, "action", item.Action)
		r.appendPermissionDecision(ctx, projectID, runID, rs, record)
		return false
	}
	// Mode on: anything outside the deterministic allowlist is always human
	// and never sent to Jev for a verdict.
	if mode == planner.JevModeOn && !allowlisted {
		record.SkippedReason = "fuera de allowlist segura: siempre requiere humano"
		r.appendPermissionDecision(ctx, projectID, runID, rs, record)
		return false
	}
	// Shadow is a pure improvement measurement. With telemetry off it must not
	// call Jev at all; keep only the deterministic minimal security audit.
	if mode == planner.JevModeShadow && !r.store.TelemetryEnabled(ctx) {
		record.SkippedReason = "telemetría apagada: sombra no consulta Jev"
		r.appendPermissionDecision(ctx, projectID, runID, rs, record)
		return false
	}
	decision, err := judge.JudgePermission(ctx, jev.PermissionInput{
		StepTitle: rs.Title, Action: item.Action, Resources: item.Resources, Message: item.Message,
	})
	if err != nil {
		if errors.Is(err, jev.ErrNotConfigured) {
			return false
		}
		record.Fallback = true
		record.FallbackReason = err.Error()
		record.Model = jev.ModelOpenRouterJev
		record.SkippedReason = "Jev no disponible: fallback a humano"
		r.appendPermissionDecision(ctx, projectID, runID, rs, record)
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
		r.appendPermissionDecision(ctx, projectID, runID, rs, record)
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
		r.appendPermissionDecision(ctx, projectID, runID, rs, record)
		return false
	}
	// Claim exactly one reply before persisting the approval audit. The owner
	// token is unique to this attempt and is re-checked immediately before
	// answering opencode so a delayed original cannot reply after a takeover.
	claimOwner := planner.NewPermissionClaimOwner("runner")
	claimed, claimErr := r.store.ClaimPermissionReply(ctx, item.SessionID, item.ID, claimOwner)
	if claimErr != nil {
		r.logger.Warn("run.jev_permission_claim", "run", runID, "step", rs.ID, "err", claimErr)
		return false
	}
	if !claimed {
		r.logger.Info("run.jev_permission_already_claimed", "run", runID, "step", rs.ID, "request", item.ID)
		return false
	}
	// Persist the audit before replying to opencode: a crash or persistence
	// failure after the reply must never leave an auto-approval without a record.
	record.AutoApproved = true
	if err := r.appendPermissionDecisionOwned(ctx, projectID, runID, rs, record, claimOwner); err != nil {
		_ = r.store.ReleasePermissionReplyOwned(context.Background(), item.SessionID, item.ID, claimOwner)
		r.logger.Warn("run.jev_permission_auto_rejected", "run", runID, "step", rs.ID, "err", err)
		return false
	}
	owned, ownErr := r.store.RenewPermissionReplyClaim(ctx, item.SessionID, item.ID, claimOwner)
	if ownErr != nil || !owned {
		r.rollbackLostPermissionClaim(context.Background(), projectID, runID, rs, item, record, claimOwner)
		r.logger.Info("run.jev_permission_claim_lost", "run", runID, "step", rs.ID, "request", item.ID)
		return false
	}
	replyCtx, cancel := context.WithTimeout(ctx, planner.PermissionReplyTimeout)
	err = replier.ReplyPermission(replyCtx, item.SessionID, item.ID, "once", "")
	cancel()
	if err != nil {
		if opencode.IsDefinitivePermissionError(err) {
			// Definitive rejection (4xx): opencode did not apply the reply, so
			// clearing the auto-approval trace and releasing the claim is safe.
			record.AutoApproved = false
			record.SkippedReason = "no se pudo responder a opencode: " + err.Error()
			record.Fallback = true
			record.FallbackReason = err.Error()
			r.rollbackAutoApprovedPermission(runID, rs, record, claimOwner)
			_ = r.store.ReleasePermissionReplyOwned(context.Background(), item.SessionID, item.ID, claimOwner)
		} else {
			// Ambiguous failure (timeout, network, 5xx): the reply may already
			// have been applied. Mark the trace uncertain so it survives the
			// claim lease, a later human resolve and Vaciar aprendizaje
			// until a human decision resolves it.
			record.SkippedReason = "respuesta incierta: puede haberse aplicado"
			record.Fallback = true
			record.FallbackReason = err.Error()
			if markErr := r.store.MarkPermissionAutoApprovalUncertain(context.Background(), record, runID, rs.ID); markErr != nil {
				r.logger.Warn("run.jev_permission_uncertain_mark", "run", runID, "step", rs.ID, "request", item.ID, "err", markErr)
			}
			for i := range rs.JevPermissions {
				if rs.JevPermissions[i].ID == record.ID {
					rs.JevPermissions[i].ReplyState = planner.PermissionReplyStateUncertain
					rs.JevPermissions[i].SkippedReason = record.SkippedReason
					rs.JevPermissions[i].Fallback = true
					rs.JevPermissions[i].FallbackReason = record.FallbackReason
				}
			}
			r.logger.Warn("run.jev_permission_reply_ambiguous", "run", runID, "step", rs.ID, "request", item.ID, "err", err)
		}
		return false
	}
	_, _ = r.store.MarkPermissionReplyCompletedOwned(context.Background(), item.SessionID, item.ID, claimOwner)
	if markErr := r.store.MarkPermissionAutoApprovalCompleted(context.Background(), record, runID, rs.ID); markErr != nil {
		r.logger.Warn("run.jev_permission_completed_mark", "run", runID, "step", rs.ID, "request", item.ID, "err", markErr)
	}
	for i := range rs.JevPermissions {
		if rs.JevPermissions[i].ID == record.ID {
			rs.JevPermissions[i].ReplyState = planner.PermissionReplyStateCompleted
		}
	}
	r.logger.Info("jev.permission_auto_approved", "run", runID, "step", rs.ID, "action", item.Action, "probability", decision.Probability)
	return true
}

func (r *Runner) rollbackAutoApprovedPermission(runID string, rs *planner.RunStep, record planner.JevPermissionDecision, claimOwner string) bool {
	rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	uploadSession, uploadRequest := record.SessionID, record.RequestID
	applied, stepChanged, err := r.store.RollbackPermissionAutoApproval(rollbackCtx, record, runID, rs.ID, uploadSession, uploadRequest, claimOwner)
	if err != nil {
		r.logger.Warn("run.jev_permission_rollback", "run", runID, "step", rs.ID, "err", err)
		return false
	}
	if stepChanged {
		for i := range rs.JevPermissions {
			p := &rs.JevPermissions[i]
			sameRequest := record.RequestID != "" &&
				((p.RequestHash != "" && p.RequestHash == planner.PermissionRawIDHash(record.RequestID)) ||
					(p.RequestHash == "" && p.RequestID == record.RequestID && p.SessionID == record.SessionID))
			if !((record.ID != "" && p.ID == record.ID) || sameRequest) {
				continue
			}
			if !p.AutoApproved || p.HumanDecision != "" || p.ResolvedAt != nil {
				continue
			}
			p.AutoApproved = false
			p.ReplyState = planner.PermissionReplyStateNotApplied
			if record.SkippedReason != "" {
				p.SkippedReason = record.SkippedReason
			}
			if record.Fallback {
				p.Fallback = true
				p.FallbackReason = record.FallbackReason
			}
		}
	}
	return applied
}

func (r *Runner) rollbackLostPermissionClaim(ctx context.Context, projectID, runID string, rs *planner.RunStep, item opencode.PermissionRequest, record planner.JevPermissionDecision, claimOwner string) {
	record.AutoApproved = false
	record.SkippedReason = "claim de respuesta vencido antes de responder"
	r.rollbackAutoApprovedPermission(runID, rs, record, claimOwner)
	releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = r.store.ReleasePermissionReplyOwned(releaseCtx, item.SessionID, item.ID, claimOwner)
}

func (r *Runner) recordAttemptTelemetry(ctx context.Context, plan planner.Plan, project planner.Project, runID string, rs *planner.RunStep) {
	// Cancellation cancels the run context; the attempt row still belongs to
	// the run history and baseline, so persist it with a live context.
	if ctx == nil || ctx.Err() != nil {
		ctx = context.Background()
	}
	if !r.store.TelemetryEnabled(ctx) {
		return
	}
	duration := 0
	if rs.StartedAt != nil {
		end := time.Now()
		if rs.FinishedAt != nil {
			end = *rs.FinishedAt
		}
		duration = int(end.Sub(*rs.StartedAt).Milliseconds())
		if duration < 0 {
			duration = 0
		}
	}
	if err := r.store.RecordStepAttempt(ctx, planner.TelemetryStepAttempt{
		RunID: runID, StepID: rs.ID, ProjectID: project.ID, PlanID: plan.ID, Attempt: rs.Attempt,
		Status: rs.Status, ModelUsed: rs.ModelUsed, InputTokens: rs.InputTokens,
		CacheReadTokens: rs.CacheReadTokens, CacheWriteTokens: rs.CacheWriteTokens,
		OutputTokens: rs.OutputTokens, ReasoningTokens: rs.ReasoningTokens, CostUSD: rs.CostUSD,
		DurationMS: duration, HumanWaitMS: rs.HumanWaitMS, PermissionWaitMS: rs.PermissionWaitMS,
		StartedAt: rs.StartedAt, FinishedAt: rs.FinishedAt,
	}); err != nil {
		r.logger.Warn("run.telemetry_attempt", "step", rs.ID, "err", err)
	}
}

func (r *Runner) emitStep(projectID, runID, runTitle, stepTitle string, position, total int, status, detail string) {
	if r.onStep == nil {
		return
	}
	go r.onStep(context.Background(), projectID, runID, runTitle, stepTitle, position, total, status, detail)
}

func (r *Runner) failStep(rs *planner.RunStep, err error) {
	rs.Status = planner.StepFailed
	rs.Error = truncate(err.Error(), 2000)
	finished := time.Now().UTC()
	rs.FinishedAt = &finished
	_ = r.store.UpdateRunStep(context.Background(), *rs)
	r.logger.Warn("run.step_failed", "step", rs.ID, "err", err)
}

func (r *Runner) finishStepCanceled(ctx context.Context, rs *planner.RunStep, details ...string) {
	if rs.SessionID != "" {
		_ = r.oc.Interrupt(context.Background(), rs.SessionID)
	}
	rs.Status = planner.StepFailed
	rs.Error = "cancelado"
	for _, detail := range details {
		if detail = strings.TrimSpace(detail); detail != "" {
			rs.Error = truncate(rs.Error+": "+detail, 2000)
		}
	}
	finished := time.Now().UTC()
	rs.FinishedAt = &finished
	_ = r.store.UpdateRunStep(context.Background(), *rs)
}

func resolveDir(projectPath, stepDir string) (string, error) {
	dir := strings.TrimSpace(stepDir)
	if dir == "" {
		dir = projectPath
	} else if !filepath.IsAbs(dir) {
		dir = filepath.Join(projectPath, dir)
	}
	dir = filepath.Clean(dir)
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("carpeta %q: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("carpeta %q no es un directorio", dir)
	}
	return dir, nil
}

var secretSuffixPattern = regexp.MustCompile(`^[A-Z0-9_]*[A-Z0-9][A-Z0-9_]*$`)

// validateSecretName keeps the name safe to use as a file name under
// data/run-secrets. It also rejects path traversal and shell metacharacters.
func validateSecretName(name string) error {
	if len(name) > 128 {
		return fmt.Errorf("nombre de secreto inválido: %q", name)
	}
	var suffix string
	switch {
	case strings.HasPrefix(name, "NEXUS_GLOBAL_"):
		suffix = strings.TrimPrefix(name, "NEXUS_GLOBAL_")
	case strings.HasPrefix(name, "NEXUS_"):
		suffix = strings.TrimPrefix(name, "NEXUS_")
	default:
		return fmt.Errorf("nombre de secreto inválido: %q", name)
	}
	if suffix == "" || !secretSuffixPattern.MatchString(suffix) {
		return fmt.Errorf("nombre de secreto inválido: %q", name)
	}
	return nil
}

func (r *Runner) materializeSecrets(ctx context.Context, projectID, runID, stepID string, names []string) ([]opencode.PromptFile, []string, func(), error) {
	noop := func() {}
	if len(names) == 0 {
		return nil, nil, noop, nil
	}
	if r.vault == nil || r.dataDir == "" {
		return nil, nil, noop, fmt.Errorf("el paso pide secretos pero el vault no está configurado")
	}
	dir := filepath.Join(r.dataDir, "run-secrets", runID, stepID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, noop, err
	}
	files := make([]opencode.PromptFile, 0, len(names))
	notes := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if err := validateSecretName(name); err != nil {
			_ = os.RemoveAll(dir)
			return nil, nil, noop, err
		}
		enc, err := r.store.SecretValue(ctx, projectID, name)
		if err != nil {
			_ = os.RemoveAll(dir)
			return nil, nil, noop, fmt.Errorf("falta el secreto %s en el proyecto", name)
		}
		plain, err := r.vault.Decrypt(enc)
		if err != nil {
			_ = os.RemoveAll(dir)
			return nil, nil, noop, fmt.Errorf("no se pudo descifrar %s", name)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(plain), 0o600); err != nil {
			_ = os.RemoveAll(dir)
			return nil, nil, noop, err
		}
		files = append(files, opencode.PromptFile{URI: "file://" + path, Name: name})
		notes = append(notes, name+" -> "+path)
	}
	return files, notes, func() { _ = os.RemoveAll(dir) }, nil
}

func composePrompt(plan planner.Plan, project planner.Project, step planner.RunStep, index, total int, previous string, secretNotes []string, task *planner.Task) string {
	var b strings.Builder
	b.WriteString("Eres un paso de un plan ejecutado por Nexus Planner sobre opencode.\n")
	b.WriteString(fmt.Sprintf("Proyecto: %s (%s)\n", project.Name, project.Path))
	if strings.TrimSpace(project.Description) != "" {
		b.WriteString("Contexto del proyecto (breve; no lo explores entero):\n")
		b.WriteString(truncateRunes(strings.TrimSpace(project.Description), planner.MaxProjectDescription))
		b.WriteString("\n")
	}
	b.WriteString(fmt.Sprintf("Plan (carril para cumplir el objetivo): %s\n", plan.Name))
	if strings.TrimSpace(plan.Description) != "" {
		b.WriteString("Estrategia y criterios de aceptación del plan:\n")
		b.WriteString(plan.Description)
		b.WriteString("\n")
	}
	if task != nil {
		b.WriteString("Objetivo de la tarea: " + task.Title + "\n")
		if strings.TrimSpace(task.Description) != "" {
			b.WriteString("Detalle y criterios de aceptación del objetivo:\n")
			b.WriteString(truncate(strings.TrimSpace(task.Description), 8000))
			b.WriteString("\n")
		}
		b.WriteString("El objetivo y el plan son complementarios y tienen el mismo peso: el objetivo define qué lograr y el éxito; el plan define el carril, los pasos y sus criterios de aceptación. No descartes uno por el otro. Si hay una tensión real entre ambos, resolvela de forma explícita y dejá constancia en el resumen.\n")
	}
	b.WriteString(fmt.Sprintf("Paso %d de %d", index+1, total))
	if step.Stage != "" {
		b.WriteString(" · etapa " + step.Stage)
	}
	b.WriteString("\nTítulo: " + step.Title + "\n\n")
	b.WriteString("Instrucción del paso:\n")
	if strings.TrimSpace(step.Prompt) != "" {
		b.WriteString(step.Prompt)
	} else {
		b.WriteString(step.Title)
	}
	b.WriteString("\n")
	if len(step.Skills) > 0 {
		b.WriteString("\nSkills adjuntas a este paso: " + strings.Join(step.Skills, ", ") + "\n")
	}
	if strings.TrimSpace(previous) != "" {
		b.WriteString("\nResultado del paso anterior (contexto, no lo repitas):\n")
		b.WriteString(truncate(previous, 8000))
		b.WriteString("\n")
	}
	if len(secretNotes) > 0 {
		b.WriteString("\nCredenciales adjuntas como archivos temporales (no las imprimas ni las copies al repo):\n")
		for _, note := range secretNotes {
			b.WriteString("- " + note + "\n")
		}
	}
	b.WriteString("\nAlcance: ejecutá solo este paso. No hagas un relevamiento general del proyecto ni de otros repos salvo que la instrucción lo pida.\n")
	b.WriteString("Trabajá en la carpeta actual. No pidas confirmación para tareas normales del proyecto. ")
	b.WriteString("No uses herramientas interactivas de preguntas/formularios (question): nadie puede responderlas durante el paso. Si falta un dato o necesitás una decisión humana, no lo asumas ni sigas a ciegas: explicá la duda y terminá el turno para revisión humana. Si usás un formulario igual, se cancela y el paso falla para revisión humana. ")
	b.WriteString("Al terminar, resumí en pocas líneas qué hiciste, qué archivos tocaste y qué queda pendiente.\n")
	return b.String()
}

func failedMessage(msgs []opencode.Message) bool {
	for _, m := range msgs {
		if m.Error != nil && m.Error.Message != "" {
			return true
		}
		if m.Finish == "error" {
			return true
		}
	}
	return false
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "\n… (recortado)"
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n… (recortado)"
}
