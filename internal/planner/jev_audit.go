package planner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// JevAuditRecord is the safe, secret-free projection used by calibration and
// JSONL export. It deliberately excludes prompts, outputs, commands,
// resources and messages: only identifiers, answers, probabilities, costs and
// ground-truth outcome labels leave the daemon.
type JevAuditRecord struct {
	DecisionID string `json:"decision_id"`
	Type       string `json:"type"`

	ProjectID string `json:"project_id,omitempty"`
	PlanID    string `json:"plan_id,omitempty"`
	RunID     string `json:"run_id,omitempty"`
	StepID    string `json:"step_id,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`

	Mode           string             `json:"mode,omitempty"`
	Question       string             `json:"question,omitempty"`
	Choice         string             `json:"choice,omitempty"`
	Options        map[string]string  `json:"options,omitempty"`
	Risk           string             `json:"risk,omitempty"`
	Probability    float64            `json:"probability,omitempty"`
	Probabilities  map[string]float64 `json:"probabilities,omitempty"`
	Threshold      float64            `json:"threshold"`
	ThresholdMet   bool               `json:"threshold_met"`
	Applied        bool               `json:"applied"`
	Allowlisted    bool               `json:"allowlisted,omitempty"`
	Destructive    bool               `json:"destructive,omitempty"`
	AutoApproved   bool               `json:"auto_approved,omitempty"`
	Fallback       bool               `json:"fallback"`
	SkippedReason  string             `json:"skipped_reason,omitempty"`
	FallbackReason string             `json:"fallback_reason,omitempty"`
	Model          string             `json:"model,omitempty"`
	ModelUsed      string             `json:"model_used,omitempty"`
	InputTokens    int                `json:"input_tokens,omitempty"`
	OutputTokens   int                `json:"output_tokens,omitempty"`
	CostUSD        float64            `json:"cost_usd,omitempty"`
	LatencyMS      int                `json:"latency_ms,omitempty"`
	CreatedAt      time.Time          `json:"created_at"`

	FailureClass        string  `json:"failure_class,omitempty"`
	FailureProbability  float64 `json:"failure_probability,omitempty"`
	FailureThresholdMet bool    `json:"failure_threshold_met,omitempty"`

	AnalysisCause       string `json:"analysis_cause,omitempty"`
	AnalysisRetry       string `json:"analysis_retry,omitempty"`
	AnalysisWeakStep    string `json:"analysis_weak_step,omitempty"`
	AnalysisWeakTitle   string `json:"analysis_weak_step_title,omitempty"`
	AnalysisReplacedLLM bool   `json:"analysis_replaced_llm,omitempty"`

	Outcome       string     `json:"outcome,omitempty"`
	OutcomeSource string     `json:"outcome_source,omitempty"`
	LabeledAt     *time.Time `json:"labeled_at,omitempty"`
	OutcomeNote   string     `json:"outcome_note,omitempty"`
	Damaging      bool       `json:"damaging,omitempty"`
	HumanDecision string     `json:"human_decision,omitempty"`
	RetryOutcome  string     `json:"retry_outcome,omitempty"`
}

func ensureRunStepJevIDs(rs *RunStep) {
	for i := range rs.JevDecisions {
		if rs.JevDecisions[i].ID == "" {
			rs.JevDecisions[i].ID = newID()
		}
	}
	if rs.JevDecision != nil && rs.JevDecision.ID == "" {
		rs.JevDecision.ID = newID()
	}
	if rs.JevRouting != nil && rs.JevRouting.ID == "" {
		rs.JevRouting.ID = newID()
	}
	for i := range rs.JevPermissions {
		if rs.JevPermissions[i].ID == "" {
			rs.JevPermissions[i].ID = newID()
		}
	}
}

func cloneTimePtr(t time.Time) *time.Time {
	u := t
	return &u
}

// SaveRunAnalysis stores or replaces the typed run analysis result.
func (s *Store) SaveRunAnalysis(ctx context.Context, runID string, analysis *JevAnalysis) error {
	if analysis == nil {
		return nil
	}
	if analysis.ID == "" {
		analysis.ID = newID()
	}
	if analysis.CreatedAt.IsZero() {
		analysis.CreatedAt = now()
	}
	raw, err := json.Marshal(analysis)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE runs SET jev_analysis=? WHERE id=?`, string(raw), runID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SaveAssistantPermissionAudit persists one global-assistant permission audit.
func (s *Store) SaveAssistantPermissionAudit(ctx context.Context, projectID string, rec JevPermissionDecision) error {
	if rec.ID == "" {
		rec.ID = newID()
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now()
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	sessionID := rec.SessionID
	return s.execAssistantAudit(ctx, rec.ID, projectID, sessionID, raw, rec.CreatedAt)
}

func (s *Store) execAssistantAudit(ctx context.Context, id, projectID, sessionID string, raw []byte, createdAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO assistant_permission_audits(id,project_id,session_id,record,created_at)
		VALUES(?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, session_id=excluded.session_id, record=excluded.record, created_at=excluded.created_at`,
		id, projectID, sessionID, string(raw), stamp(createdAt))
	return err
}

type runScope struct {
	RunID     string
	PlanID    string
	ProjectID string
}

func (s *Store) runScopes(ctx context.Context, projectID string) ([]runScope, error) {
	query := `SELECT r.id,r.plan_id,p.project_id FROM runs r JOIN plans p ON p.id=r.plan_id`
	args := []any{}
	if strings.TrimSpace(projectID) != "" {
		query += ` WHERE p.project_id=?`
		args = append(args, projectID)
	}
	query += ` ORDER BY r.started_at ASC`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runScope
	for rows.Next() {
		var sc runScope
		if err := rows.Scan(&sc.RunID, &sc.PlanID, &sc.ProjectID); err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

// ApplyRunOutcomes attaches ground-truth outcomes derived from the final run
// result to decisions that do not have one yet. It never overwrites human or
// post-hoc labels. For permissions, an auto-approved request followed by a
// failed run is marked as a damaging false positive.
func (s *Store) ApplyRunOutcomes(ctx context.Context, runID, runStatus string) error {
	run, err := s.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	attempts, _ := s.StepAttempts(ctx, runID)
	attemptByStep := map[string]map[int]TelemetryStepAttempt{}
	for _, a := range attempts {
		if attemptByStep[a.StepID] == nil {
			attemptByStep[a.StepID] = map[int]TelemetryStepAttempt{}
		}
		attemptByStep[a.StepID][a.Attempt] = a
	}
	nowTime := now()
	// Merge human replies recorded in the security layer while the run was
	// waiting. The runner's in-memory step snapshot may overwrite concurrent
	// API updates, so the security audit is the source of truth at close.
	secHuman := map[string]JevPermissionDecision{}
	secResolved := map[string]*time.Time{}
	srows, serr := s.db.QueryContext(ctx, `SELECT record,resolved_at FROM security_permission_audits WHERE run_id=?`, runID)
	if serr == nil {
		for srows.Next() {
			var raw string
			var resolved sql.NullString
			if err := srows.Scan(&raw, &resolved); err != nil {
				continue
			}
			var rec JevPermissionDecision
			if json.Unmarshal([]byte(raw), &rec) == nil && rec.RequestID != "" && rec.HumanDecision != "" {
				secHuman[rec.RequestID] = rec
				if parsed := parseStampPtr(resolved); parsed != nil {
					secResolved[rec.RequestID] = parsed
				}
			}
		}
		if err := srows.Err(); err == nil {
			// rows consumed
		}
		srows.Close()
	}
	for i := range run.Steps {
		rs := &run.Steps[i]
		before, _ := json.Marshal(*rs)
		ensureRunStepJevIDs(rs)
		for j := range rs.JevDecisions {
			d := &rs.JevDecisions[j]
			if d.Fallback || d.Choice == "" {
				continue
			}
			if d.Outcome == "" {
				outcome := JevOutcomeInconclusive
				switch {
				case rs.Status == StepCompleted:
					if d.Applied || d.Choice == "continue" {
						outcome = JevOutcomeCorrect
					} else {
						outcome = JevOutcomeIncorrect
					}
				case rs.Status == StepFailed:
					if d.Applied {
						outcome = JevOutcomeIncorrect
					} else if d.Choice == "continue" {
						outcome = JevOutcomeIncorrect
					} else {
						outcome = JevOutcomeCorrect
					}
				}
				d.Outcome = outcome
				d.OutcomeSource = JevOutcomeSourceRunResult
				d.LabeledAt = cloneTimePtr(nowTime)
			}
			if (d.Choice == "retry" || d.Choice == "escalate") && d.Applied && d.RetryOutcome == "" {
				if next, ok := attemptByStep[rs.ID][d.Attempt+1]; ok {
					if next.Status == StepCompleted {
						d.RetryOutcome = "worked"
					} else {
						d.RetryOutcome = "failed"
					}
				} else if rs.Status == StepCompleted {
					d.RetryOutcome = "worked"
				} else if rs.Status == StepFailed {
					d.RetryOutcome = "failed"
				}
			}
			if d.FailureClass != "" && d.FailureOutcome == "" && d.FailureProbability > 0 {
				failureOutcome := JevOutcomeInconclusive
				if d.FailureClass == "transient" {
					if rs.Status == StepCompleted {
						failureOutcome = JevOutcomeCorrect
					} else if rs.Status == StepFailed {
						failureOutcome = JevOutcomeIncorrect
					}
				} else if d.FailureClass == "permanent" {
					if rs.Status == StepFailed {
						failureOutcome = JevOutcomeCorrect
					} else if rs.Status == StepCompleted {
						failureOutcome = JevOutcomeIncorrect
					}
				}
				d.FailureOutcome = failureOutcome
				d.FailureOutcomeSource = JevOutcomeSourceRunResult
				d.FailureLabeledAt = cloneTimePtr(nowTime)
			}
		}
		if r := rs.JevRouting; r != nil && !r.Fallback && r.Choice != "" && r.Outcome == "" {
			r.Outcome = JevOutcomeInconclusive
			switch rs.Status {
			case StepCompleted:
				r.Outcome = JevOutcomeCorrect
			case StepFailed:
				r.Outcome = JevOutcomeIncorrect
			}
			r.OutcomeSource = JevOutcomeSourceRunResult
			r.LabeledAt = cloneTimePtr(nowTime)
		}
		for k := range rs.JevPermissions {
			p := &rs.JevPermissions[k]
			if p.HumanDecision == "" {
				if sec, ok := secHuman[p.RequestID]; ok {
					p.HumanDecision = sec.HumanDecision
					p.ResolvedAt = secResolved[p.RequestID]
					if sec.WaitMS > 0 {
						p.WaitMS = sec.WaitMS
					}
				}
			}
			if p.Outcome == "" && p.HumanDecision != "" && p.Risk != "" {
				outcome, note := humanPermissionOutcome(p.Risk, p.HumanDecision)
				p.Outcome = outcome
				p.OutcomeSource = JevOutcomeSourceHuman
				p.LabeledAt = cloneTimePtr(nowTime)
				p.OutcomeNote = note
				continue
			}
			if p.Fallback || p.ID == "" || p.Outcome != "" || !p.AutoApproved {
				continue
			}
			switch runStatus {
			case RunCompleted:
				if rs.Status == StepCompleted {
					p.Outcome = JevOutcomeCorrect
				} else {
					p.Outcome = JevOutcomeIncorrect
				}
			case RunFailed:
				p.Outcome = JevOutcomeIncorrect
				p.Damaging = true
				p.OutcomeNote = "run fallido después del auto-aprobado"
			default:
				p.Outcome = JevOutcomeInconclusive
			}
			p.OutcomeSource = JevOutcomeSourceRunResult
			p.LabeledAt = cloneTimePtr(nowTime)
		}
		after, _ := json.Marshal(*rs)
		if string(before) != string(after) {
			if err := s.UpdateRunStep(ctx, *rs); err != nil {
				return err
			}
		}
	}
	if a := run.JevAnalysis; a != nil && !a.Fallback && a.Cause != "" && a.Outcome == "" {
		outcome := JevOutcomeInconclusive
		if a.Cause == "unclear" {
			outcome = JevOutcomeInconclusive
		} else if runStatus == RunCompleted {
			if a.Cause == "success" || a.Cause == "costly_success" {
				outcome = JevOutcomeCorrect
			} else {
				outcome = JevOutcomeIncorrect
			}
		} else if runStatus == RunFailed {
			if a.Cause == "fixable_failure" || a.Cause == "permanent_failure" {
				outcome = JevOutcomeCorrect
			} else {
				outcome = JevOutcomeIncorrect
			}
		}
		a.Outcome = outcome
		a.OutcomeSource = JevOutcomeSourceRunResult
		a.LabeledAt = cloneTimePtr(nowTime)
		if err := s.SaveRunAnalysis(ctx, runID, a); err != nil {
			return err
		}
	}
	return nil
}

// LabelJevDecision writes a human/post-hoc outcome beside one decision. It
// searches runs, persisted plan reviews and assistant permission audits, and
// updates the learned layer. It refuses new links while telemetry is off.
func (s *Store) LabelJevDecision(ctx context.Context, decisionID, outcome, source, note string, damaging bool) (string, error) {
	decisionID = strings.TrimSpace(decisionID)
	if decisionID == "" {
		return "", fmt.Errorf("decision_id requerido")
	}
	if !s.TelemetryEnabled(ctx) {
		return "", ErrTelemetryDisabled
	}
	nowTime := now()
	scopes, err := s.runScopes(ctx, "")
	if err != nil {
		return "", err
	}
	for _, sc := range scopes {
		run, err := s.GetRun(ctx, sc.RunID)
		if err != nil {
			return "", err
		}
		for i := range run.Steps {
			rs := &run.Steps[i]
			changed := false
			kind := ""
			for j := range rs.JevDecisions {
				d := &rs.JevDecisions[j]
				if d.ID == decisionID {
					d.Outcome = outcome
					d.OutcomeSource = source
					d.LabeledAt = cloneTimePtr(nowTime)
					d.OutcomeNote = note
					d.Damaging = damaging
					if d.FailureClass != "" && d.FailureProbability > 0 {
						d.FailureOutcome = outcome
						d.FailureOutcomeSource = source
						d.FailureLabeledAt = cloneTimePtr(nowTime)
						d.FailureDamaging = damaging
					}
					changed = true
					kind = "step"
				}
			}
			if r := rs.JevRouting; r != nil && r.ID == decisionID {
				r.Outcome = outcome
				r.OutcomeSource = source
				r.LabeledAt = cloneTimePtr(nowTime)
				r.OutcomeNote = note
				r.Damaging = damaging
				changed = true
				kind = "route"
			}
			for k := range rs.JevPermissions {
				p := &rs.JevPermissions[k]
				if p.ID == decisionID {
					p.Outcome = outcome
					p.OutcomeSource = source
					p.LabeledAt = cloneTimePtr(nowTime)
					p.OutcomeNote = note
					p.Damaging = damaging
					changed = true
					kind = "permission"
				}
			}
			if changed {
				if err := s.UpdateRunStep(ctx, *rs); err != nil {
					return "", err
				}
				if err := s.RecordRunLearning(ctx, sc.ProjectID, sc.PlanID, run); err != nil {
					return "", err
				}
				return kind, nil
			}
		}
		if a := run.JevAnalysis; a != nil && a.ID == decisionID {
			a.Outcome = outcome
			a.OutcomeSource = source
			a.LabeledAt = cloneTimePtr(nowTime)
			a.OutcomeNote = note
			a.Damaging = damaging
			if err := s.SaveRunAnalysis(ctx, run.ID, a); err != nil {
				return "", err
			}
			if err := s.RecordRunLearning(ctx, sc.ProjectID, sc.PlanID, run); err != nil {
				return "", err
			}
			return "analysis", nil
		}
	}
	// Persisted plan reviews.
	rows, err := s.db.QueryContext(ctx, `SELECT id,plan_id,project_id,record FROM telemetry_plan_reviews`)
	if err != nil {
		return "", err
	}
	var reviewRow JevPlanReview
	foundReview := false
	for rows.Next() {
		var id, planID, projectID, raw string
		if err := rows.Scan(&id, &planID, &projectID, &raw); err != nil {
			rows.Close()
			return "", err
		}
		var r JevPlanReview
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			continue
		}
		if r.ID == decisionID {
			reviewRow = r
			reviewRow.PlanID, reviewRow.ProjectID = planID, projectID
			foundReview = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	if foundReview {
		reviewRow.Outcome = outcome
		reviewRow.OutcomeSource = source
		reviewRow.LabeledAt = cloneTimePtr(nowTime)
		reviewRow.OutcomeNote = note
		reviewRow.Damaging = damaging
		raw, _ := json.Marshal(reviewRow)
		if _, err := s.db.ExecContext(ctx, `UPDATE telemetry_plan_reviews SET record=? WHERE id=?`, string(raw), reviewRow.ID); err != nil {
			return "", err
		}
		if err := s.UpsertLearningDecision(ctx, LearningDecision{
			DecisionID: reviewRow.ID, Type: "review", ProjectID: reviewRow.ProjectID, PlanID: reviewRow.PlanID,
			Mode: reviewRow.Mode, Question: reviewRow.Question, Options: reviewRow.Options, Choice: reviewRow.Choice,
			Probability: reviewRow.Probability, Threshold: reviewRow.Threshold, ThresholdMet: reviewRow.ThresholdMet,
			Fallback: reviewRow.Fallback, FallbackReason: reviewRow.FallbackReason, SkippedReason: reviewRow.SkippedReason,
			CostUSD: reviewRow.CostUSD, LatencyMS: reviewRow.LatencyMS,
			CacheReadTokens: reviewRow.CacheReadTokens, CacheWriteTokens: reviewRow.CacheWriteTokens,
			Outcome: outcome, OutcomeSource: source, OutcomeNote: note, Damaging: damaging,
			LabeledAt: reviewRow.LabeledAt, CreatedAt: reviewRow.CreatedAt,
		}); err != nil {
			return "", err
		}
		return "review", nil
	}
	// Security permission audit (assistant and run).
	rows, err = s.db.QueryContext(ctx, `SELECT project_id,run_id,step_id,session_id,request_id,record FROM security_permission_audits`)
	if err != nil {
		return "", err
	}
	var secPID, secRun, secStep, secRaw string
	foundSec := false
	for rows.Next() {
		var pid, runID, stepID, sessionID, reqID, raw string
		if err := rows.Scan(&pid, &runID, &stepID, &sessionID, &reqID, &raw); err != nil {
			rows.Close()
			return "", err
		}
		var rec JevPermissionDecision
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			continue
		}
		if rec.ID == decisionID {
			secPID, secRun, secStep, secRaw = pid, runID, stepID, raw
			_ = sessionID
			_ = reqID
			foundSec = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	if foundSec {
		var rec JevPermissionDecision
		_ = json.Unmarshal([]byte(secRaw), &rec)
		// The security audit stays minimal (no improvement outcome fields);
		// the ground-truth label belongs to the learned layer only. Preserve
		// the full learned metadata already saved when it exists.
		row := LearningDecision{
			DecisionID: rec.ID, Type: "permission", ProjectID: secPID, RunID: secRun, StepID: secStep, PlanID: "",
			Mode: rec.Mode, Question: rec.Question, Options: rec.Options, Choice: rec.Risk, Risk: rec.Risk,
			Action: rec.Action, Probability: rec.Probability, Threshold: rec.Threshold, ThresholdMet: rec.ThresholdMet,
			Applied: rec.AutoApproved, Allowlisted: rec.Allowlisted, Destructive: rec.Destructive, AutoApproved: rec.AutoApproved,
			Fallback: rec.Fallback, FallbackReason: rec.FallbackReason, SkippedReason: rec.SkippedReason,
			CostUSD: rec.CostUSD, LatencyMS: rec.LatencyMS, Outcome: outcome, OutcomeSource: source,
			OutcomeNote: note, Damaging: damaging, HumanDecision: rec.HumanDecision, LabeledAt: rec.LabeledAt, CreatedAt: rec.CreatedAt,
		}
		if existing, ok, lookupErr := s.LookupLearningDecision(ctx, rec.ID); lookupErr == nil && ok {
			if row.Mode == "" {
				row.Mode = existing.Mode
			}
			if row.Question == "" {
				row.Question = existing.Question
			}
			if len(row.Options) == 0 {
				row.Options = existing.Options
			}
			if row.Action == "" {
				row.Action = existing.Action
			}
			if row.Risk == "" {
				row.Risk = existing.Risk
			}
			if row.Probability == 0 {
				row.Probability = existing.Probability
			}
			if row.Threshold == 0 {
				row.Threshold = existing.Threshold
			}
			if rec.ThresholdMet {
				row.ThresholdMet = true
			} else {
				row.ThresholdMet = existing.ThresholdMet
			}
			row.Fallback = existing.Fallback
			row.FallbackReason = existing.FallbackReason
			row.SkippedReason = existing.SkippedReason
			row.CostUSD = existing.CostUSD
			row.LatencyMS = existing.LatencyMS
			row.Allowlisted, row.Destructive, row.AutoApproved = existing.Allowlisted, existing.Destructive, existing.AutoApproved
			if !existing.CreatedAt.IsZero() {
				row.CreatedAt = existing.CreatedAt
			}
		}
		if err := s.UpsertLearningDecision(ctx, row); err != nil {
			return "", err
		}
		return "permission", nil
	}
	// Legacy assistant audit table (kept for databases from before E6).
	rows, err = s.db.QueryContext(ctx, `SELECT id,project_id,session_id,record FROM assistant_permission_audits`)
	if err != nil {
		return "", err
	}
	var matchID, matchProjectID, matchSessionID string
	var matchRec JevPermissionDecision
	found := false
	for rows.Next() {
		var id, projectID, sessionID, raw string
		if err := rows.Scan(&id, &projectID, &sessionID, &raw); err != nil {
			rows.Close()
			return "", err
		}
		var rec JevPermissionDecision
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			continue
		}
		if rec.ID == decisionID {
			matchID, matchProjectID, matchSessionID, matchRec = id, projectID, sessionID, rec
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	if !found {
		return "", ErrNotFound
	}
	matchRec.Outcome = outcome
	matchRec.OutcomeSource = source
	matchRec.LabeledAt = cloneTimePtr(nowTime)
	matchRec.OutcomeNote = note
	matchRec.Damaging = damaging
	updated, err := json.Marshal(matchRec)
	if err != nil {
		return "", err
	}
	if err := s.execAssistantAudit(ctx, matchID, matchProjectID, matchSessionID, updated, matchRec.CreatedAt); err != nil {
		return "", err
	}
	return "permission", nil
}

// ListJevAuditRecords returns the safe projection of every Jev decision of a
// project (or all projects when projectID is empty), including assistant
// permission audits.
func (s *Store) ListJevAuditRecords(ctx context.Context, projectID string) ([]JevAuditRecord, error) {
	scopes, err := s.runScopes(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := []JevAuditRecord{}
	for _, sc := range scopes {
		run, err := s.GetRun(ctx, sc.RunID)
		if err != nil {
			return nil, err
		}
		for _, rs := range run.Steps {
			for _, d := range rs.JevDecisions {
				if d.ID == "" {
					continue
				}
				rec := JevAuditRecord{
					DecisionID: d.ID, Type: "step", ProjectID: sc.ProjectID, PlanID: sc.PlanID,
					RunID: sc.RunID, StepID: rs.ID, Mode: d.Mode, Question: d.Question,
					Choice: d.Choice, Options: d.Options, Probability: d.Probability, Probabilities: d.Probabilities,
					Threshold: d.Threshold, ThresholdMet: d.ThresholdMet, Applied: d.Applied,
					Fallback: d.Fallback, SkippedReason: d.SkippedReason, FallbackReason: d.FallbackReason,
					Model: d.Model, ModelUsed: d.ModelUsed, InputTokens: d.InputTokens, OutputTokens: d.OutputTokens,
					CostUSD: d.CostUSD, LatencyMS: d.LatencyMS, CreatedAt: d.CreatedAt,
					FailureClass: d.FailureClass, FailureProbability: d.FailureProbability, FailureThresholdMet: d.FailureThresholdMet,
					Outcome: d.Outcome, OutcomeSource: d.OutcomeSource, LabeledAt: d.LabeledAt,
					OutcomeNote: d.OutcomeNote, Damaging: d.Damaging,
				}
				out = append(out, rec)
			}
			if r := rs.JevRouting; r != nil && r.ID != "" {
				out = append(out, JevAuditRecord{
					DecisionID: r.ID, Type: "route", ProjectID: sc.ProjectID, PlanID: sc.PlanID,
					RunID: sc.RunID, StepID: rs.ID, Mode: r.Mode, Question: r.Question,
					Choice: r.Choice, Options: r.Options, Probability: r.Probability, Probabilities: r.Probabilities,
					Threshold: r.Threshold, ThresholdMet: r.ThresholdMet, Applied: r.Applied,
					Fallback: r.Fallback, SkippedReason: r.SkippedReason, FallbackReason: r.FallbackReason,
					Model: r.Model, ModelUsed: r.ModelUsed, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
					CostUSD: r.CostUSD, LatencyMS: r.LatencyMS, CreatedAt: r.CreatedAt,
					Outcome: r.Outcome, OutcomeSource: r.OutcomeSource, LabeledAt: r.LabeledAt,
					OutcomeNote: r.OutcomeNote, Damaging: r.Damaging,
				})
			}
			for _, p := range rs.JevPermissions {
				if p.ID == "" {
					continue
				}
				out = append(out, JevAuditRecord{
					DecisionID: p.ID, Type: "permission", ProjectID: sc.ProjectID, PlanID: sc.PlanID,
					RunID: sc.RunID, StepID: rs.ID, RequestID: p.RequestID, SessionID: p.SessionID,
					Mode: p.Mode, Question: p.Question, Choice: p.Risk, Options: p.Options, Risk: p.Risk,
					Probability: p.Probability, Probabilities: p.Probabilities, Threshold: p.Threshold,
					ThresholdMet: p.ThresholdMet, Applied: p.AutoApproved, Allowlisted: p.Allowlisted,
					Destructive: p.Destructive, AutoApproved: p.AutoApproved, Fallback: p.Fallback,
					SkippedReason: p.SkippedReason, FallbackReason: p.FallbackReason,
					Model: p.Model, ModelUsed: p.ModelUsed, InputTokens: p.InputTokens, OutputTokens: p.OutputTokens,
					CostUSD: p.CostUSD, LatencyMS: p.LatencyMS, CreatedAt: p.CreatedAt,
					Outcome: p.Outcome, OutcomeSource: p.OutcomeSource, LabeledAt: p.LabeledAt,
					OutcomeNote: p.OutcomeNote, Damaging: p.Damaging,
				})
			}
		}
		if a := run.JevAnalysis; a != nil && a.ID != "" {
			out = append(out, JevAuditRecord{
				DecisionID: a.ID, Type: "analysis", ProjectID: sc.ProjectID, PlanID: sc.PlanID,
				RunID: sc.RunID, Mode: a.Mode, Question: "analysis", Choice: a.PlanAdjustment,
				Probability: a.PlanAdjustProbability, Probabilities: a.PlanAdjustProbabilities,
				Threshold: a.Threshold, ThresholdMet: a.ThresholdMet, Applied: a.ReplacedLLM,
				Fallback: a.Fallback, SkippedReason: a.SkippedReason, FallbackReason: a.FallbackReason,
				Model: a.Model, ModelUsed: a.ModelUsed, InputTokens: a.InputTokens, OutputTokens: a.OutputTokens,
				CostUSD: a.CostUSD, LatencyMS: a.LatencyMS, CreatedAt: a.CreatedAt,
				AnalysisCause: a.Cause, AnalysisRetry: a.RetryRecommendation,
				AnalysisWeakStep: a.WeakStep, AnalysisWeakTitle: a.WeakStepTitle,
				AnalysisReplacedLLM: a.ReplacedLLM,
				Outcome:             a.Outcome, OutcomeSource: a.OutcomeSource, LabeledAt: a.LabeledAt,
				OutcomeNote: a.OutcomeNote, Damaging: a.Damaging,
			})
		}
	}
	query := `SELECT id,project_id,session_id,record,created_at FROM assistant_permission_audits`
	args := []any{}
	if strings.TrimSpace(projectID) != "" {
		query += ` WHERE project_id=?`
		args = append(args, projectID)
	}
	query += ` ORDER BY created_at ASC`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, pid, sessionID, raw string
		var created string
		if err := rows.Scan(&id, &pid, &sessionID, &raw, &created); err != nil {
			return nil, err
		}
		var p JevPermissionDecision
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return nil, err
		}
		if p.ID == "" {
			p.ID = id
		}
		createdAt := parseStamp(created)
		if !p.CreatedAt.IsZero() {
			createdAt = p.CreatedAt
		}
		out = append(out, JevAuditRecord{
			DecisionID: p.ID, Type: "permission", ProjectID: pid, RequestID: p.RequestID,
			SessionID: sessionID, Mode: p.Mode, Question: p.Question, Choice: p.Risk, Options: p.Options,
			Risk: p.Risk, Probability: p.Probability, Probabilities: p.Probabilities,
			Threshold: p.Threshold, ThresholdMet: p.ThresholdMet, Applied: p.AutoApproved,
			Allowlisted: p.Allowlisted, Destructive: p.Destructive, AutoApproved: p.AutoApproved,
			Fallback: p.Fallback, SkippedReason: p.SkippedReason, FallbackReason: p.FallbackReason,
			Model: p.Model, ModelUsed: p.ModelUsed, InputTokens: p.InputTokens, OutputTokens: p.OutputTokens,
			CostUSD: p.CostUSD, LatencyMS: p.LatencyMS, CreatedAt: createdAt,
			Outcome: p.Outcome, OutcomeSource: p.OutcomeSource, LabeledAt: p.LabeledAt,
			OutcomeNote: p.OutcomeNote, Damaging: p.Damaging,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// GetAssistantPermissionAudit returns the latest audit for one request, if any.
func (s *Store) GetAssistantPermissionAudit(ctx context.Context, projectID, requestID string) (JevPermissionDecision, bool, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT record FROM assistant_permission_audits WHERE project_id=? AND record LIKE ? ORDER BY created_at DESC LIMIT 1`,
		projectID, `%"request_id":"`+requestID+`"%`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return JevPermissionDecision{}, false, nil
	}
	if err != nil {
		return JevPermissionDecision{}, false, err
	}
	var rec JevPermissionDecision
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return JevPermissionDecision{}, false, err
	}
	return rec, true, nil
}
