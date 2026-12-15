package nexusapi

import (
	"context"
	"net/http"
	"net/url"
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
	Label                  string  `json:"label"`
	Min                    float64 `json:"min"`
	Max                    float64 `json:"max"`
	Total                  int     `json:"total"`
	Labeled                int     `json:"labeled"`
	Hits                   int     `json:"hits"`
	FalsePositives         int     `json:"false_positives"`
	DamagingFalsePositives int     `json:"damaging_false_positives"`
	Inconclusive           int     `json:"inconclusive"`
	Unlabeled              int     `json:"unlabeled"`
	CostUSD                float64 `json:"cost_usd"`
	FPUpper95              float64 `json:"fp_upper_95"`
}

type CalibrationType struct {
	Type                    string              `json:"type"`
	Total                   int                 `json:"total"`
	Labeled                 int                 `json:"labeled"`
	Hits                    int                 `json:"hits"`
	FalsePositives          int                 `json:"false_positives"`
	DamagingFalsePositives  int                 `json:"damaging_false_positives"`
	DestructiveAutoApproved int                 `json:"destructive_auto_approved"`
	Inconclusive            int                 `json:"inconclusive"`
	Unlabeled               int                 `json:"unlabeled"`
	CostUSD                 float64             `json:"cost_usd"`
	FPUpper95               float64             `json:"fp_upper_95"`
	NearThreshold           int                 `json:"near_threshold"`
	NearThresholdLabeled    int                 `json:"near_threshold_labeled"`
	Buckets                 []CalibrationBucket `json:"buckets"`
}

type ActivationCriterion struct {
	MinPermissionDecisions     int      `json:"min_permission_decisions"`
	MinOtherTypeDecisions      int      `json:"min_other_type_decisions"`
	MinNearThresholdDecisions  int      `json:"min_near_threshold_decisions"`
	NearThresholdLow           float64  `json:"near_threshold_low"`
	MaxDamagingFalsePositives  int      `json:"max_damaging_false_positives"`
	MaxDestructiveAutoApproved int      `json:"max_destructive_auto_approved"`
	RequiresManualActivation   bool     `json:"requires_manual_activation"`
	Ready                      bool     `json:"ready"`
	Reasons                    []string `json:"reasons"`
}

type CalibrationReport struct {
	GeneratedAt string              `json:"generated_at"`
	ProjectID   string              `json:"project_id,omitempty"`
	Records     int                 `json:"records"`
	Types       []CalibrationType   `json:"types"`
	Criterion   ActivationCriterion `json:"criterion"`
	ReadyForOn  bool                `json:"ready_for_on"`
	Notes       []string            `json:"notes"`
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
	if out.Criterion.Reasons == nil {
		out.Criterion.Reasons = []string{}
	}
	if out.Notes == nil {
		out.Notes = []string{}
	}
	return out, err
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
