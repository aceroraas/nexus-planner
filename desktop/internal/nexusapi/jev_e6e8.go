package nexusapi

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// JevAnalysis mirrors the typed post-run analysis stored on a run.
type JevAnalysis struct {
	ID                    string  `json:"id,omitempty"`
	Mode                  string  `json:"mode,omitempty"`
	Cause                 string  `json:"cause,omitempty"`
	CauseProbability      float64 `json:"cause_probability,omitempty"`
	PlanAdjustment        string  `json:"plan_adjustment,omitempty"`
	PlanAdjustProbability float64 `json:"plan_adjustment_probability,omitempty"`
	RetryRecommendation   string  `json:"retry_recommendation,omitempty"`
	RetryProbability      float64 `json:"retry_probability,omitempty"`
	WeakStep              string  `json:"weak_step,omitempty"`
	WeakStepProbability   float64 `json:"weak_step_probability,omitempty"`
	WeakStepIndex         int     `json:"weak_step_index,omitempty"`
	WeakStepTitle         string  `json:"weak_step_title,omitempty"`
	Threshold             float64 `json:"threshold"`
	ThresholdMet          bool    `json:"threshold_met"`
	SimpleRun             bool    `json:"simple_run,omitempty"`
	ReplacedLLM           bool    `json:"replaced_llm,omitempty"`
	ComparedWithLLM       bool    `json:"compared_with_llm,omitempty"`
	SkippedReason         string  `json:"skipped_reason,omitempty"`
	Fallback              bool    `json:"fallback"`
	FallbackReason        string  `json:"fallback_reason,omitempty"`
	Model                 string  `json:"model,omitempty"`
	ModelUsed             string  `json:"model_used,omitempty"`
	InputTokens           int     `json:"input_tokens,omitempty"`
	OutputTokens          int     `json:"output_tokens,omitempty"`
	CostUSD               float64 `json:"cost_usd,omitempty"`
	LatencyMS             int     `json:"latency_ms,omitempty"`
	CreatedAt             string  `json:"created_at"`
	Outcome               string  `json:"outcome,omitempty"`
	OutcomeSource         string  `json:"outcome_source,omitempty"`
	OutcomeNote           string  `json:"outcome_note,omitempty"`
	Damaging              bool    `json:"damaging,omitempty"`
}

type CalibrationBucket struct {
	Label                   string  `json:"label"`
	Min                     float64 `json:"min"`
	Max                     float64 `json:"max"`
	Total                   int     `json:"total"`
	Labeled                 int     `json:"labeled"`
	Hits                    int     `json:"hits"`
	FalsePositives          int     `json:"false_positives"`
	FalseNegatives          int     `json:"false_negatives"`
	HumanGateHits           int     `json:"human_gate_hits"`
	DamagingFalsePositives  int     `json:"damaging_false_positives"`
	DestructiveAutoApproved int     `json:"destructive_auto_approved"`
	Inconclusive            int     `json:"inconclusive"`
	Unlabeled               int     `json:"unlabeled"`
	Fallbacks               int     `json:"fallbacks"`
	LowTotal                int     `json:"low_total,omitempty"`
	LowLabeled              int     `json:"low_labeled,omitempty"`
	LowNearThresholdLabeled int     `json:"low_near_threshold_labeled,omitempty"`
	LowFalsePositives       int     `json:"low_false_positives,omitempty"`
	LowDamagingFP           int     `json:"low_damaging_false_positives,omitempty"`
	CostUSD                 float64 `json:"cost_usd"`
	AvgLatencyMS            float64 `json:"avg_latency_ms"`
	LatencySamples          int     `json:"latency_samples,omitempty"`
	FPUpper95               float64 `json:"fp_upper_95"`
}

type CalibrationType struct {
	Type                    string              `json:"type"`
	Total                   int                 `json:"total"`
	Labeled                 int                 `json:"labeled"`
	Hits                    int                 `json:"hits"`
	FalsePositives          int                 `json:"false_positives"`
	FalseNegatives          int                 `json:"false_negatives"`
	HumanGateHits           int                 `json:"human_gate_hits"`
	DamagingFalsePositives  int                 `json:"damaging_false_positives"`
	DestructiveAutoApproved int                 `json:"destructive_auto_approved"`
	Inconclusive            int                 `json:"inconclusive"`
	Unlabeled               int                 `json:"unlabeled"`
	Fallbacks               int                 `json:"fallbacks"`
	FallbacksByReason       map[string]int      `json:"fallbacks_by_reason"`
	CostUSD                 float64             `json:"cost_usd"`
	AvgLatencyMS            float64             `json:"avg_latency_ms"`
	FPUpper95               float64             `json:"fp_upper_95"`
	NearThreshold           int                 `json:"near_threshold"`
	NearThresholdLabeled    int                 `json:"near_threshold_labeled"`
	LowTotal                int                 `json:"low_total,omitempty"`
	LowLabeled              int                 `json:"low_labeled,omitempty"`
	LowNearThresholdLabeled int                 `json:"low_near_threshold_labeled,omitempty"`
	LowFalsePositives       int                 `json:"low_false_positives,omitempty"`
	LowDamagingFP           int                 `json:"low_damaging_false_positives,omitempty"`
	Buckets                 []CalibrationBucket `json:"buckets"`
}

type CalibrationFallback struct {
	Type   string `json:"type,omitempty"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

type CalibrationBaseline struct {
	RunsTotal         int     `json:"runs_total"`
	RunsCompleted     int     `json:"runs_completed"`
	RunsFailed        int     `json:"runs_failed"`
	RunsCanceled      int     `json:"runs_canceled"`
	StepsTotal        int     `json:"steps_total"`
	StepsCompleted    int     `json:"steps_completed"`
	StepsFailed       int     `json:"steps_failed"`
	InputTokens       int     `json:"input_tokens"`
	CacheReadTokens   int     `json:"cache_read_tokens"`
	CacheWriteTokens  int     `json:"cache_write_tokens"`
	OutputTokens      int     `json:"output_tokens"`
	ReasoningTokens   int     `json:"reasoning_tokens"`
	CostUSD           float64 `json:"cost_usd"`
	AvgStepDurationMS float64 `json:"avg_step_duration_ms"`
	StepSuccessRate   float64 `json:"step_success_rate"`
}

type ActivationCriterion struct {
	MinPermissionDecisions       int      `json:"min_permission_decisions"`
	MinOtherTypeDecisions        int      `json:"min_other_type_decisions"`
	MinNearThresholdDecisions    int      `json:"min_near_threshold_decisions"`
	NearThresholdLow             float64  `json:"near_threshold_low"`
	MaxPermissionFalsePositives  int      `json:"max_permission_false_positives"`
	MaxDamagingFalsePositives    int      `json:"max_damaging_false_positives"`
	MaxDestructiveAutoApproved   int      `json:"max_destructive_auto_approved"`
	MaxJudgmentFalsePositiveRate float64  `json:"max_judgment_false_positive_rate"`
	RequiresManualActivation     bool     `json:"requires_manual_activation"`
	Ready                        bool     `json:"ready"`
	Reasons                      []string `json:"reasons"`
}

type CalibrationReport struct {
	GeneratedAt       string                `json:"generated_at"`
	ProjectID         string                `json:"project_id,omitempty"`
	TelemetryEnabled  bool                  `json:"telemetry_enabled"`
	Explicit          string                `json:"explicit,omitempty"`
	DerivedFromJev    bool                  `json:"derived_from_jev"`
	WindowStart       *time.Time            `json:"window_start,omitempty"`
	RetentionDays     int                   `json:"retention_days"`
	LastPurgeAt       *time.Time            `json:"last_purge_at,omitempty"`
	Threshold         float64               `json:"threshold"`
	Records           int                   `json:"records"`
	Types             []CalibrationType     `json:"types"`
	FallbacksByReason []CalibrationFallback `json:"fallbacks_by_reason"`
	Baseline          *CalibrationBaseline  `json:"baseline,omitempty"`
	Criterion         ActivationCriterion   `json:"criterion"`
	ReadyForOn        bool                  `json:"ready_for_on"`
	Notes             []string              `json:"notes"`
}

type TelemetryState struct {
	Enabled         bool       `json:"enabled"`
	Explicit        string     `json:"explicit,omitempty"`
	DerivedFromJev  bool       `json:"derived_from_jev"`
	WindowStart     *time.Time `json:"window_start,omitempty"`
	RetentionDays   int        `json:"retention_days"`
	MaxLearningRows int        `json:"max_learning_rows"`
	LastPurgeAt     *time.Time `json:"last_purge_at,omitempty"`
	SimpleRecords   int        `json:"simple_records"`
	LearnedOutcomes int        `json:"learned_outcomes"`
	SecurityRecords int        `json:"security_records"`
}

type JevPlanReview struct {
	ID             string            `json:"id,omitempty"`
	PlanID         string            `json:"plan_id,omitempty"`
	ProjectID      string            `json:"project_id,omitempty"`
	Mode           string            `json:"mode,omitempty"`
	Question       string            `json:"question"`
	Options        map[string]string `json:"options,omitempty"`
	Choice         string            `json:"choice,omitempty"`
	Probability    float64           `json:"probability,omitempty"`
	Threshold      float64           `json:"threshold"`
	ThresholdMet   bool              `json:"threshold_met"`
	Fallback       bool              `json:"fallback"`
	FallbackReason string            `json:"fallback_reason,omitempty"`
	SkippedReason  string            `json:"skipped_reason,omitempty"`
	CostUSD        float64           `json:"cost_usd,omitempty"`
	LatencyMS      int               `json:"latency_ms,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	Outcome        string            `json:"outcome,omitempty"`
	OutcomeSource  string            `json:"outcome_source,omitempty"`
	OutcomeNote    string            `json:"outcome_note,omitempty"`
	Damaging       bool              `json:"damaging,omitempty"`
}

type PermissionClassification struct {
	Label       string `json:"label"`
	Order       int    `json:"order"`
	Allowlisted bool   `json:"allowlisted"`
	Destructive bool   `json:"destructive"`
	Reason      string `json:"reason"`
}

// JevCalibration reads the calibration report, all projects when projectID is
// empty (GET /api/jev/calibration).
func (c *Client) JevCalibration(ctx context.Context, projectID string) (CalibrationReport, error) {
	path := "/api/jev/calibration"
	if projectID != "" {
		path += "?project_id=" + url.QueryEscape(projectID)
	}
	var out CalibrationReport
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	if out.Types == nil {
		out.Types = []CalibrationType{}
	}
	if out.FallbacksByReason == nil {
		out.FallbacksByReason = []CalibrationFallback{}
	}
	if out.Criterion.Reasons == nil {
		out.Criterion.Reasons = []string{}
	}
	if out.Notes == nil {
		out.Notes = []string{}
	}
	return out, err
}

func (c *Client) Telemetry(ctx context.Context) (TelemetryState, error) {
	var out TelemetryState
	err := c.do(ctx, http.MethodGet, "/api/telemetry", nil, &out)
	return out, err
}

func (c *Client) UpdateTelemetry(ctx context.Context, enabled bool) (TelemetryState, error) {
	var out TelemetryState
	err := c.do(ctx, http.MethodPut, "/api/telemetry", map[string]bool{"enabled": enabled}, &out)
	return out, err
}

func (c *Client) ClearTelemetry(ctx context.Context) (int64, TelemetryState, error) {
	var out struct {
		Cleared int64          `json:"cleared"`
		State   TelemetryState `json:"state"`
	}
	err := c.do(ctx, http.MethodDelete, "/api/telemetry", nil, &out)
	return out.Cleared, out.State, err
}

func (c *Client) ClearLearning(ctx context.Context) (TelemetryState, error) {
	var out struct {
		State TelemetryState `json:"state"`
	}
	err := c.do(ctx, http.MethodDelete, "/api/telemetry/learning", map[string]bool{"confirm": true}, &out)
	return out.State, err
}

func (c *Client) PlanReviews(ctx context.Context, planID string) ([]JevPlanReview, error) {
	var out struct {
		Data []JevPlanReview `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/api/plans/"+url.PathEscape(planID)+"/reviews", nil, &out)
	if out.Data == nil {
		out.Data = []JevPlanReview{}
	}
	return out.Data, err
}

// LabelJevDecision writes a human/post-hoc ground-truth outcome beside one
// decision (POST /api/jev/decisions/{id}/outcome).
func (c *Client) LabelJevDecision(ctx context.Context, decisionID, outcome, source, note string, damaging bool) error {
	body := map[string]any{
		"outcome":  outcome,
		"source":   source,
		"note":     note,
		"damaging": damaging,
	}
	return c.do(ctx, http.MethodPost, "/api/jev/decisions/"+url.PathEscape(decisionID)+"/outcome", body, nil)
}

// ClassifyPermission asks the deterministic, key-free classifier for a
// permission request (POST /api/permissions/classify). It only labels/orders.
func (c *Client) ClassifyPermission(ctx context.Context, projectID, action string, resources []string, message string) (PermissionClassification, error) {
	body := map[string]any{
		"project_id": projectID,
		"action":     action,
		"resources":  resources,
	}
	if message != "" {
		body["message"] = message
	}
	var out struct {
		Classification PermissionClassification `json:"classification"`
	}
	err := c.do(ctx, http.MethodPost, "/api/permissions/classify", body, &out)
	return out.Classification, err
}
