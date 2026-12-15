package nexusapi

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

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
	CostUSD          float64            `json:"cost_usd,omitempty"`
	LatencyMS        int                `json:"latency_ms,omitempty"`
	CreatedAt        time.Time          `json:"created_at"`
	Attempt          int                `json:"attempt,omitempty"`
	CacheReadTokens  int                `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int                `json:"cache_write_tokens,omitempty"`
	Outcome          string             `json:"outcome,omitempty"`
	OutcomeSource    string             `json:"outcome_source,omitempty"`
	LabeledAt        *time.Time         `json:"labeled_at,omitempty"`
	OutcomeNote      string             `json:"outcome_note,omitempty"`
	Damaging         bool               `json:"damaging,omitempty"`
}

type JevPermissionDecision struct {
	ID               string             `json:"id,omitempty"`
	RequestID        string             `json:"request_id"`
	SessionID        string             `json:"session_id,omitempty"`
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
	SkippedReason    string             `json:"skipped_reason,omitempty"`
	Fallback         bool               `json:"fallback"`
	FallbackReason   string             `json:"fallback_reason,omitempty"`
	Model            string             `json:"model,omitempty"`
	ModelUsed        string             `json:"model_used,omitempty"`
	InputTokens      int                `json:"input_tokens,omitempty"`
	OutputTokens     int                `json:"output_tokens,omitempty"`
	CostUSD          float64            `json:"cost_usd,omitempty"`
	LatencyMS        int                `json:"latency_ms,omitempty"`
	CreatedAt        time.Time          `json:"created_at"`
	Attempt          int                `json:"attempt,omitempty"`
	CacheReadTokens  int                `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int                `json:"cache_write_tokens,omitempty"`
	HumanDecision    string             `json:"human_decision,omitempty"`
	ResolvedAt       *time.Time         `json:"resolved_at,omitempty"`
	WaitMS           int                `json:"wait_ms,omitempty"`
	Outcome          string             `json:"outcome,omitempty"`
	OutcomeSource    string             `json:"outcome_source,omitempty"`
	LabeledAt        *time.Time         `json:"labeled_at,omitempty"`
	OutcomeNote      string             `json:"outcome_note,omitempty"`
	Damaging         bool               `json:"damaging,omitempty"`
}

type PlanStepHistory struct {
	StepID          string         `json:"step_id"`
	Title           string         `json:"title"`
	Model           string         `json:"model,omitempty"`
	Runs            int            `json:"runs"`
	Completed       int            `json:"completed"`
	Failed          int            `json:"failed"`
	AvgCostUSD      float64        `json:"avg_cost_usd"`
	AvgInputTokens  int            `json:"avg_input_tokens"`
	AvgOutputTokens int            `json:"avg_output_tokens"`
	Decisions       map[string]int `json:"decisions"`
	Fallbacks       int            `json:"fallbacks"`
	Retries         int            `json:"retries"`
	Escalations     int            `json:"escalations"`
	Routing         map[string]int `json:"routing"`
	LastChoice      string         `json:"last_choice,omitempty"`
	LastProbability float64        `json:"last_probability,omitempty"`
}

type PlanHistory struct {
	PlanID            string            `json:"plan_id"`
	PlanName          string            `json:"plan_name"`
	PlanDescription   string            `json:"plan_description,omitempty"`
	TotalRuns         int               `json:"total_runs"`
	CompletedRuns     int               `json:"completed_runs"`
	FailedRuns        int               `json:"failed_runs"`
	CanceledRuns      int               `json:"canceled_runs"`
	TotalCostUSD      float64           `json:"total_cost_usd"`
	AvgCostCompleted  float64           `json:"avg_cost_completed_usd"`
	TotalJevCostUSD   float64           `json:"total_jev_cost_usd"`
	TotalInputTokens  int               `json:"total_input_tokens"`
	TotalOutputTokens int               `json:"total_output_tokens"`
	Steps             []PlanStepHistory `json:"steps"`
	Signals           []string          `json:"signals"`
}

type PlanReviewSuggestion struct {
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

type PlanReview struct {
	History    PlanHistory           `json:"history"`
	Issues     []string              `json:"issues"`
	Suggestion *PlanReviewSuggestion `json:"suggestion,omitempty"`
}

// ReviewPlan asks the daemon for the bounded plan-history review and Jev's
// advisory suggestion (POST /api/plans/{id}/review).
func (c *Client) ReviewPlan(ctx context.Context, planID string) (PlanReview, error) {
	var out PlanReview
	err := c.do(ctx, http.MethodPost, "/api/plans/"+url.PathEscape(planID)+"/review", map[string]string{}, &out)
	if out.Issues == nil {
		out.Issues = []string{}
	}
	if out.History.Steps == nil {
		out.History.Steps = []PlanStepHistory{}
	}
	if out.History.Signals == nil {
		out.History.Signals = []string{}
	}
	return out, err
}
