// Package planner owns the durable model of Nexus Planner: projects, tasks,
// plans, the steps a plan executes and the runs that happened.
package planner

import "time"

// Task statuses of the planner table (not the old task funnel).
const (
	TaskModePlan   = "plan"
	TaskModeDirect = "direct"
)

// Jev Ready modes. Empty on plan/step means inherit from the parent layer;
// the project layer always stores one of off/shadow/on.
const (
	JevModeOff    = "off"
	JevModeShadow = "shadow"
	JevModeOn     = "on"
)

// Ground-truth outcomes attached to a Jev decision after the fact. They never
// come from Jev's own proposed action: they come from the run result or from a
// human/post-hoc label.
const (
	JevOutcomeCorrect      = "correct"
	JevOutcomeIncorrect    = "incorrect"
	JevOutcomeInconclusive = "inconclusive"
	JevOutcomeHumanGateHit = "human_gate_hit"

	JevOutcomeSourceRunResult = "run_result"
	JevOutcomeSourceHuman     = "human"
	JevOutcomeSourcePostHoc   = "post_hoc"
)

// Permission reply states recorded on a JevPermissionDecision. Empty means
// the reply has not been attempted yet (or a legacy record predates the
// field). Uncertain means the reply may already have been applied (ambiguous
// timeout/network failure, or a crash reconciled on Open): the auto-approval
// trace must survive the claim lease, a human resolve and Vaciar aprendizaje
// until a human decision resolves it. Completed means the reply is known to
// have been applied. NotApplied means a definitive failure proved the reply
// was not applied, so AutoApproved was rolled back.
const (
	PermissionReplyStateUncertain  = "uncertain"
	PermissionReplyStateCompleted  = "completed"
	PermissionReplyStateNotApplied = "not_applied"
)

// MaxProjectDescription is the compact brief budget for a project. The runner
// sends this text with every step, so it must stay short enough to be useful
// without repeating a full repository survey on every step.
const MaxProjectDescription = 2000

const (
	TaskInbox    = "inbox"
	TaskTodo     = "todo"
	TaskDoing    = "doing"
	TaskWaiting  = "waiting"
	TaskDone     = "done"
	TaskCanceled = "canceled"
)

// Run statuses.
const (
	RunQueued    = "queued"
	RunRunning   = "running"
	RunWaiting   = "waiting_approval"
	RunCompleted = "completed"
	RunFailed    = "failed"
	RunCanceled  = "canceled"
)

// Step run statuses.
const (
	StepPending   = "pending"
	StepRunning   = "running"
	StepWaiting   = "waiting_approval"
	StepCompleted = "completed"
	StepFailed    = "failed"
	StepSkipped   = "skipped"
)

type Project struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Path        string    `json:"path"`
	Description string    `json:"description"`
	JevMode     string    `json:"jev_mode"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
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

type Plan struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"project_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Enabled     bool      `json:"enabled"`
	Hidden      bool      `json:"-"`
	Model       string    `json:"model"`
	Effort      string    `json:"effort"`
	JevMode     string    `json:"jev_mode,omitempty"`
	Steps       []Step    `json:"steps"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`

	// Latest run, read-only projection for the planner table.
	LastRunID     string     `json:"last_run_id,omitempty"`
	LastRunStatus string     `json:"last_run_status,omitempty"`
	LastRunAt     *time.Time `json:"last_run_at,omitempty"`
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
	PriorInputTokens      int                     `json:"prior_input_tokens,omitempty"`
	PriorOutputTokens     int                     `json:"prior_output_tokens,omitempty"`
	PriorCacheReadTokens  int                     `json:"prior_cache_read_tokens,omitempty"`
	PriorCacheWriteTokens int                     `json:"prior_cache_write_tokens,omitempty"`
	PriorReasoningTokens  int                     `json:"prior_reasoning_tokens,omitempty"`
	PriorCostUSD          float64                 `json:"prior_cost_usd,omitempty"`
	PriorSessionIDs       []string                `json:"prior_session_ids,omitempty"`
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

// JevDecision is the audited judgment attached to a run step. In shadow mode
// Applied is false: Jev's proposed action is recorded without changing the
// run. Fallback decisions record why Jev could not be used.
type JevDecision struct {
	ID               string             `json:"id,omitempty"`
	Mode             string             `json:"mode,omitempty"`
	Question         string             `json:"question"`
	Options          map[string]string  `json:"options,omitempty"`
	Choice           string             `json:"choice,omitempty"`
	Probability      float64            `json:"probability,omitempty"`
	Probabilities    map[string]float64 `json:"probabilities,omitempty"`
	Threshold        float64            `json:"threshold"`
	ThresholdMet     bool               `json:"threshold_met"`
	WouldAction      string             `json:"would_action,omitempty"`
	Applied          bool               `json:"applied"`
	SkippedReason    string             `json:"skipped_reason,omitempty"`
	Fallback         bool               `json:"fallback"`
	FallbackReason   string             `json:"fallback_reason,omitempty"`
	Model            string             `json:"model,omitempty"`
	ModelUsed        string             `json:"model_used,omitempty"`
	InputTokens      int                `json:"input_tokens,omitempty"`
	OutputTokens     int                `json:"output_tokens,omitempty"`
	CacheReadTokens  int                `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int                `json:"cache_write_tokens,omitempty"`
	CostUSD          float64            `json:"cost_usd,omitempty"`
	LatencyMS        int                `json:"latency_ms,omitempty"`
	CreatedAt        time.Time          `json:"created_at"`
	Attempt          int                `json:"attempt,omitempty"`
	// Failure classification (E4): set only for failed steps when Jev answered.
	FailureClass         string     `json:"failure_class,omitempty"`
	FailureProbability   float64    `json:"failure_probability,omitempty"`
	FailureThresholdMet  bool       `json:"failure_threshold_met,omitempty"`
	FailureOutcome       string     `json:"failure_outcome,omitempty"`
	FailureOutcomeSource string     `json:"failure_outcome_source,omitempty"`
	FailureLabeledAt     *time.Time `json:"failure_labeled_at,omitempty"`
	FailureDamaging      bool       `json:"failure_damaging,omitempty"`
	// Ground-truth outcome (E6). Never derived from Jev's own action alone.
	Outcome       string     `json:"outcome,omitempty"`
	OutcomeSource string     `json:"outcome_source,omitempty"`
	LabeledAt     *time.Time `json:"labeled_at,omitempty"`
	OutcomeNote   string     `json:"outcome_note,omitempty"`
	Damaging      bool       `json:"damaging,omitempty"`
	RetryOutcome  string     `json:"retry_outcome,omitempty"`
	HumanDecision string     `json:"human_decision,omitempty"`
	WaitMS        int        `json:"wait_ms,omitempty"`
}

// JevRouting is the audited model-routing suggestion made before a step.
type JevRouting struct {
	ID               string             `json:"id,omitempty"`
	Mode             string             `json:"mode,omitempty"`
	Question         string             `json:"question"`
	Options          map[string]string  `json:"options,omitempty"`
	Choice           string             `json:"choice,omitempty"`
	Probability      float64            `json:"probability,omitempty"`
	Probabilities    map[string]float64 `json:"probabilities,omitempty"`
	Threshold        float64            `json:"threshold"`
	ThresholdMet     bool               `json:"threshold_met"`
	PreviousModel    string             `json:"previous_model,omitempty"`
	RoutedModel      string             `json:"routed_model,omitempty"`
	Applied          bool               `json:"applied"`
	SkippedReason    string             `json:"skipped_reason,omitempty"`
	Fallback         bool               `json:"fallback"`
	FallbackReason   string             `json:"fallback_reason,omitempty"`
	Model            string             `json:"model,omitempty"`
	ModelUsed        string             `json:"model_used,omitempty"`
	InputTokens      int                `json:"input_tokens,omitempty"`
	OutputTokens     int                `json:"output_tokens,omitempty"`
	CacheReadTokens  int                `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int                `json:"cache_write_tokens,omitempty"`
	CostUSD          float64            `json:"cost_usd,omitempty"`
	LatencyMS        int                `json:"latency_ms,omitempty"`
	CreatedAt        time.Time          `json:"created_at"`
	Attempt          int                `json:"attempt,omitempty"`
	// Ground-truth outcome (E6).
	Outcome       string     `json:"outcome,omitempty"`
	OutcomeSource string     `json:"outcome_source,omitempty"`
	LabeledAt     *time.Time `json:"labeled_at,omitempty"`
	OutcomeNote   string     `json:"outcome_note,omitempty"`
	Damaging      bool       `json:"damaging,omitempty"`
}

// JevPermissionDecision audits a tool-level permission pre-classification.
// AutoApproved can only be true for low risk above threshold and never for a
// destructively-classified request.
type JevPermissionDecision struct {
	ID        string `json:"id,omitempty"`
	RequestID string `json:"request_id"`
	SessionID string `json:"session_id,omitempty"`
	// SessionHash/RequestHash are the raw-id identity hashes (see
	// permission_identity.go). RequestID/SessionID are stored redacted and
	// distinct secret/path-like ids can redact to the same placeholder;
	// the hashes keep those permissions distinct in every layer. Legacy
	// records may carry the alias hash of the redacted form instead.
	SessionHash      string             `json:"session_hash,omitempty"`
	RequestHash      string             `json:"request_hash,omitempty"`
	Mode             string             `json:"mode,omitempty"`
	Question         string             `json:"question"`
	Options          map[string]string  `json:"options,omitempty"`
	Action           string             `json:"action"`
	Resources        []string           `json:"resources,omitempty"`
	Risk             string             `json:"risk,omitempty"`
	Probability      float64            `json:"probability,omitempty"`
	Probabilities    map[string]float64 `json:"probabilities,omitempty"`
	Threshold        float64            `json:"threshold"`
	ThresholdMet     bool               `json:"threshold_met"`
	Allowlisted      bool               `json:"allowlisted"`
	Destructive      bool               `json:"destructive"`
	AutoApproved     bool               `json:"auto_approved"`
	ReplyState       string             `json:"reply_state,omitempty"`
	SkippedReason    string             `json:"skipped_reason,omitempty"`
	Fallback         bool               `json:"fallback"`
	FallbackReason   string             `json:"fallback_reason,omitempty"`
	Model            string             `json:"model,omitempty"`
	ModelUsed        string             `json:"model_used,omitempty"`
	InputTokens      int                `json:"input_tokens,omitempty"`
	OutputTokens     int                `json:"output_tokens,omitempty"`
	CacheReadTokens  int                `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int                `json:"cache_write_tokens,omitempty"`
	CostUSD          float64            `json:"cost_usd,omitempty"`
	LatencyMS        int                `json:"latency_ms,omitempty"`
	CreatedAt        time.Time          `json:"created_at"`
	Attempt          int                `json:"attempt,omitempty"`
	HumanDecision    string             `json:"human_decision,omitempty"`
	ResolvedAt       *time.Time         `json:"resolved_at,omitempty"`
	WaitMS           int                `json:"wait_ms,omitempty"`
	// Ground-truth outcome (E6): allowed is not the same as correct.
	Outcome       string     `json:"outcome,omitempty"`
	OutcomeSource string     `json:"outcome_source,omitempty"`
	LabeledAt     *time.Time `json:"labeled_at,omitempty"`
	OutcomeNote   string     `json:"outcome_note,omitempty"`
	Damaging      bool       `json:"damaging,omitempty"`
}

// JevAnalysis is the typed, closed-question post-run review (E8). It is stored
// once on the run and can replace the free-form LLM analysis only when Jev is
// in mode on, above threshold, for a simple run.
type JevAnalysis struct {
	ID                      string                       `json:"id,omitempty"`
	Mode                    string                       `json:"mode,omitempty"`
	Cause                   string                       `json:"cause,omitempty"`
	CauseProbability        float64                      `json:"cause_probability,omitempty"`
	CauseProbabilities      map[string]float64           `json:"cause_probabilities,omitempty"`
	PlanAdjustment          string                       `json:"plan_adjustment,omitempty"`
	PlanAdjustProbability   float64                      `json:"plan_adjustment_probability,omitempty"`
	PlanAdjustProbabilities map[string]float64           `json:"plan_adjustment_probabilities,omitempty"`
	RetryRecommendation     string                       `json:"retry_recommendation,omitempty"`
	RetryProbability        float64                      `json:"retry_probability,omitempty"`
	RetryProbabilities      map[string]float64           `json:"retry_probabilities,omitempty"`
	WeakStep                string                       `json:"weak_step,omitempty"`
	WeakStepProbability     float64                      `json:"weak_step_probability,omitempty"`
	WeakStepProbabilities   map[string]float64           `json:"weak_step_probabilities,omitempty"`
	WeakStepIndex           int                          `json:"weak_step_index,omitempty"`
	WeakStepTitle           string                       `json:"weak_step_title,omitempty"`
	Options                 map[string]map[string]string `json:"options,omitempty"`
	Threshold               float64                      `json:"threshold"`
	ThresholdMet            bool                         `json:"threshold_met"`
	SimpleRun               bool                         `json:"simple_run,omitempty"`
	ReplacedLLM             bool                         `json:"replaced_llm,omitempty"`
	ComparedWithLLM         bool                         `json:"compared_with_llm,omitempty"`
	SkippedReason           string                       `json:"skipped_reason,omitempty"`
	Fallback                bool                         `json:"fallback"`
	FallbackReason          string                       `json:"fallback_reason,omitempty"`
	Model                   string                       `json:"model,omitempty"`
	ModelUsed               string                       `json:"model_used,omitempty"`
	InputTokens             int                          `json:"input_tokens,omitempty"`
	OutputTokens            int                          `json:"output_tokens,omitempty"`
	CacheReadTokens         int                          `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens        int                          `json:"cache_write_tokens,omitempty"`
	CostUSD                 float64                      `json:"cost_usd,omitempty"`
	LatencyMS               int                          `json:"latency_ms,omitempty"`
	CreatedAt               time.Time                    `json:"created_at"`
	// Ground-truth outcome (E6).
	Outcome       string     `json:"outcome,omitempty"`
	OutcomeSource string     `json:"outcome_source,omitempty"`
	LabeledAt     *time.Time `json:"labeled_at,omitempty"`
	OutcomeNote   string     `json:"outcome_note,omitempty"`
	Damaging      bool       `json:"damaging,omitempty"`
}

// JevPlanReview is a persisted plan review decision (E6). It records the
// advice and real provider usage; outcomes can be labelled post-hoc.
type JevPlanReview struct {
	ID               string             `json:"id,omitempty"`
	PlanID           string             `json:"plan_id,omitempty"`
	ProjectID        string             `json:"project_id,omitempty"`
	Mode             string             `json:"mode,omitempty"`
	Question         string             `json:"question"`
	Options          map[string]string  `json:"options,omitempty"`
	Choice           string             `json:"choice,omitempty"`
	Probability      float64            `json:"probability,omitempty"`
	Probabilities    map[string]float64 `json:"probabilities,omitempty"`
	Threshold        float64            `json:"threshold"`
	ThresholdMet     bool               `json:"threshold_met"`
	Applied          bool               `json:"applied"`
	SkippedReason    string             `json:"skipped_reason,omitempty"`
	Fallback         bool               `json:"fallback"`
	FallbackReason   string             `json:"fallback_reason,omitempty"`
	Model            string             `json:"model,omitempty"`
	ModelUsed        string             `json:"model_used,omitempty"`
	InputTokens      int                `json:"input_tokens,omitempty"`
	OutputTokens     int                `json:"output_tokens,omitempty"`
	CacheReadTokens  int                `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int                `json:"cache_write_tokens,omitempty"`
	CostUSD          float64            `json:"cost_usd,omitempty"`
	LatencyMS        int                `json:"latency_ms,omitempty"`
	CreatedAt        time.Time          `json:"created_at"`
	Outcome          string             `json:"outcome,omitempty"`
	OutcomeSource    string             `json:"outcome_source,omitempty"`
	LabeledAt        *time.Time         `json:"labeled_at,omitempty"`
	OutcomeNote      string             `json:"outcome_note,omitempty"`
	Damaging         bool               `json:"damaging,omitempty"`
}

type Channel struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Kind      string    `json:"kind"`
	Token     string    `json:"-"`
	ChatID    string    `json:"chat_id"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type SecretMeta struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Name      string    `json:"name"`
	Scope     string    `json:"scope"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Trigger struct {
	ID              string     `json:"id"`
	ProjectID       string     `json:"project_id"`
	Name            string     `json:"name"`
	Kind            string     `json:"kind"` // interval | webhook
	PlanID          *string    `json:"plan_id,omitempty"`
	TaskID          *string    `json:"task_id,omitempty"`
	IntervalSeconds int        `json:"interval_seconds"`
	Token           string     `json:"-"`
	Enabled         bool       `json:"enabled"`
	NextRunAt       *time.Time `json:"next_run_at,omitempty"`
	LastRunAt       *time.Time `json:"last_run_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type TelegramChannel struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Token     string    `json:"-"`
	ChatID    string    `json:"chat_id"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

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

// JevConfig is the single, global configuration of Decisiones con Jev.
// KeyEnc is ciphertext from the vault and is never serialized to API clients.
type JevConfig struct {
	Provider    string     `json:"provider"`
	Model       string     `json:"model"`
	KeyEnc      string     `json:"-"`
	Threshold   float64    `json:"threshold"`
	Activated   bool       `json:"activated"`
	Status      string     `json:"status"`
	Error       string     `json:"error,omitempty"`
	LatencyMS   int        `json:"latency_ms"`
	LastCheckAt *time.Time `json:"last_check_at,omitempty"`
	UpdatedAt   time.Time  `json:"updated_at"`
}
