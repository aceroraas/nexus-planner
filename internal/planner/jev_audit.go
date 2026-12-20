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
	*analysis = sanitizeRunAnalysis(*analysis)
	raw, err := json.Marshal(analysis)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if staleForLearningClear(learningClearTime(ctx, tx), analysis.CreatedAt) {
		return nil
	}
	res, err := tx.ExecContext(ctx, `UPDATE runs SET jev_analysis=? WHERE id=?`, string(raw), runID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// SaveAssistantPermissionAudit persists one global-assistant permission audit.
// Its barrier check and insert are atomic; callers that auto-approve must fail
// closed when this persistence fails.
func (s *Store) SaveAssistantPermissionAudit(ctx context.Context, projectID string, rec JevPermissionDecision) error {
	if rec.ID == "" {
		rec.ID = newID()
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now()
	}
	stampPermissionIdentity(&rec)
	rec = sanitizePermissionDecision(rec)
	projectID = RedactJevText(projectID)
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if staleForLearningClear(learningClearTime(ctx, tx), rec.CreatedAt) {
		var existing string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM assistant_permission_audits WHERE id=?`, rec.ID).Scan(&existing); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: auditoría del asistente rechazada", ErrLearningBarrier)
			}
			return err
		}
	}
	// First human decision final: a late save with no decision or a
	// different one never overwrites the stored human decision; the same
	// decision re-saves idempotently keeping the original resolution.
	{
		var existingRaw, existingSessionHash, existingRequestHash string
		err := tx.QueryRowContext(ctx, `SELECT record,session_hash,request_hash FROM assistant_permission_audits WHERE id=?`, rec.ID).
			Scan(&existingRaw, &existingSessionHash, &existingRequestHash)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			var existing JevPermissionDecision
			if json.Unmarshal([]byte(existingRaw), &existing) == nil {
				if isPermissionClaimHash(existingSessionHash, permissionRawHashPrefix) {
					rec.SessionHash = existingSessionHash
				}
				if isPermissionClaimHash(existingRequestHash, permissionRawHashPrefix) {
					rec.RequestHash = existingRequestHash
				}
				if strings.TrimSpace(existing.HumanDecision) != "" {
					if strings.TrimSpace(rec.HumanDecision) != strings.TrimSpace(existing.HumanDecision) {
						return nil
					}
					rec.ResolvedAt = existing.ResolvedAt
					if existing.WaitMS != 0 {
						rec.WaitMS = existing.WaitMS
					}
					raw, err = json.Marshal(rec)
					if err != nil {
						return err
					}
				} else if existing.ResolvedAt != nil && strings.TrimSpace(rec.HumanDecision) == "" && rec.ResolvedAt == nil {
					return nil
				}
			}
		}
	}
	sessionID := rec.SessionID
	if _, err := tx.ExecContext(ctx, `INSERT INTO assistant_permission_audits(id,project_id,session_id,session_hash,request_hash,record,created_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, session_id=excluded.session_id, session_hash=excluded.session_hash, request_hash=excluded.request_hash, record=excluded.record, created_at=excluded.created_at`,
		rec.ID, projectID, sessionID, rec.SessionHash, rec.RequestHash, string(raw), stamp(rec.CreatedAt)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) execAssistantAudit(ctx context.Context, id, projectID, sessionID string, raw []byte, createdAt time.Time) error {
	id, projectID, sessionID = RedactJevText(id), RedactJevText(projectID), RedactJevText(sessionID)
	var stored JevPermissionDecision
	_ = json.Unmarshal(raw, &stored)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if staleForLearningClear(learningClearTime(ctx, tx), createdAt) {
		return fmt.Errorf("%w: auditoría legacy del asistente rechazada", ErrLearningBarrier)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO assistant_permission_audits(id,project_id,session_id,session_hash,request_hash,record,created_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, session_id=excluded.session_id, session_hash=excluded.session_hash, request_hash=excluded.request_hash, record=excluded.record, created_at=excluded.created_at`,
		id, projectID, sessionID, stored.SessionHash, stored.RequestHash, string(raw), stamp(createdAt)); err != nil {
		return err
	}
	return tx.Commit()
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
	runCanceled := runStatus == RunCanceled
	// Merge human replies recorded in the security layer while the run was
	// waiting. The runner's in-memory step snapshot may overwrite concurrent
	// API updates, so the security audit is the source of truth at close.
	// Keyed by record id, never by redacted request id: distinct ids can
	// redact to the same placeholder and must not merge human decisions.
	secHuman := map[string]JevPermissionDecision{}
	var secHumanList []JevPermissionDecision
	srows, serr := s.db.QueryContext(ctx, `SELECT id,session_id,request_id,session_hash,request_hash,record,human_decision,resolved_at FROM security_permission_audits WHERE run_id=?`, RedactJevText(runID))
	if serr == nil {
		for srows.Next() {
			var id, sid, rid, sessionHash, requestHash, raw, human string
			var resolved sql.NullString
			if err := srows.Scan(&id, &sid, &rid, &sessionHash, &requestHash, &raw, &human, &resolved); err != nil {
				continue
			}
			var rec JevPermissionDecision
			if json.Unmarshal([]byte(raw), &rec) == nil {
				overlaySecurityColumns(&rec, human, resolved)
			}
			if rec.ID == "" {
				rec.ID = id
			}
			if rec.SessionID == "" {
				rec.SessionID = sid
			}
			if rec.RequestID == "" {
				rec.RequestID = rid
			}
			if rec.SessionHash == "" {
				rec.SessionHash = sessionHash
			}
			if rec.RequestHash == "" {
				rec.RequestHash = requestHash
			}
			if rec.HumanDecision != "" {
				secHuman[rec.ID] = rec
				secHumanList = append(secHumanList, rec)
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
		stepCanceled := runCanceled && rs.Status == StepFailed && strings.EqualFold(strings.TrimSpace(rs.Error), "cancelado")
		for j := range rs.JevDecisions {
			d := &rs.JevDecisions[j]
			if stepCanceled || d.Fallback || d.Choice == "" {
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
				if next, ok := attemptByStep[RedactJevText(rs.ID)][d.Attempt+1]; ok {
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
		if r := rs.JevRouting; r != nil && !stepCanceled && !r.Fallback && r.Choice != "" && r.Outcome == "" {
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
				sec, ok := secHuman[p.ID]
				if !ok {
					// Legacy step record without the security record id:
					// strong identity match only, or a unique alias match.
					var alias *JevPermissionDecision
					aliasCount := 0
					for i := range secHumanList {
						switch permissionIdentityFromRecord(*p).matchRecord(secHumanList[i]) {
						case permissionMatchStrong:
							sec, ok = secHumanList[i], true
						case permissionMatchAlias:
							alias, aliasCount = &secHumanList[i], aliasCount+1
						}
					}
					if !ok && aliasCount == 1 {
						sec, ok = *alias, true
					}
				}
				if ok {
					p.HumanDecision = sec.HumanDecision
					p.ResolvedAt = sec.ResolvedAt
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
			if stepCanceled || runCanceled || p.Fallback || p.ID == "" || p.Outcome != "" || !p.AutoApproved {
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
	if a := run.JevAnalysis; a != nil && !runCanceled && !a.Fallback && a.Cause != "" && a.Outcome == "" {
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

// LabelJevDecision writes a human/post-hoc outcome beside one decision. The
// learned layer is canonical: when the row exists it is updated in place
// preserving all metrics/metadata, even if the run, plan or simple telemetry
// records were deleted or cleared. Simple/embedded records are kept in sync
// only as a best-effort projection, and a missing learned row is created from
// the surviving simple record.
func (s *Store) LabelJevDecision(ctx context.Context, decisionID, outcome, source, note string, damaging bool) (string, error) {
	decisionID = strings.TrimSpace(decisionID)
	if decisionID == "" {
		return "", fmt.Errorf("decision_id requerido")
	}
	if !s.TelemetryEnabled(ctx) {
		return "", ErrTelemetryDisabled
	}
	nowTime := now()
	note = RedactJevText(note)
	applyLabel := func(row LearningDecision) LearningDecision {
		row.Outcome = outcome
		row.OutcomeSource = source
		row.LabeledAt = cloneTimePtr(nowTime)
		row.OutcomeNote = note
		row.Damaging = damaging
		return row
	}
	kind := ""
	foundSimple := false
	var simpleRow *LearningDecision
	var simpleFailure *LearningDecision

	// 1) Runs/steps/analysis embedded snapshots (best effort sync).
	scopes, err := s.runScopes(ctx, "")
	if err != nil {
		return "", err
	}
	for _, sc := range scopes {
		run, err := s.GetRun(ctx, sc.RunID)
		if err != nil {
			return "", err
		}
		attempts, _ := s.StepAttempts(ctx, run.ID)
		attemptByStep := map[string]map[int]TelemetryStepAttempt{}
		for _, a := range attempts {
			if attemptByStep[a.StepID] == nil {
				attemptByStep[a.StepID] = map[int]TelemetryStepAttempt{}
			}
			attemptByStep[a.StepID][a.Attempt] = a
		}
		metricFor := func(rs *RunStep, attempt int) TelemetryStepAttempt {
			byAttempt := attemptByStep[RedactJevText(rs.ID)]
			if len(byAttempt) == 0 {
				m := TelemetryStepAttempt{
					InputTokens:      rs.InputTokens + rs.PriorInputTokens,
					OutputTokens:     rs.OutputTokens + rs.PriorOutputTokens,
					CacheReadTokens:  rs.CacheReadTokens + rs.PriorCacheReadTokens,
					CacheWriteTokens: rs.CacheWriteTokens + rs.PriorCacheWriteTokens,
					ReasoningTokens:  rs.ReasoningTokens + rs.PriorReasoningTokens,
					CostUSD:          rs.CostUSD + rs.PriorCostUSD,
					HumanWaitMS:      rs.HumanWaitMS,
					PermissionWaitMS: rs.PermissionWaitMS,
				}
				if rs.StartedAt != nil {
					end := now()
					if rs.FinishedAt != nil {
						end = *rs.FinishedAt
					}
					if ms := int(end.Sub(*rs.StartedAt).Milliseconds()); ms > 0 {
						m.DurationMS = ms
					}
				}
				return m
			}
			if a, ok := byAttempt[attempt]; ok {
				return a
			}
			if attempt <= 0 && len(byAttempt) == 1 {
				for _, a := range byAttempt {
					return a
				}
			}
			return TelemetryStepAttempt{}
		}
		for i := range run.Steps {
			rs := &run.Steps[i]
			changed := false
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
					foundSimple = true
					m := metricFor(rs, d.Attempt)
					row := LearningDecision{
						DecisionID: d.ID, Type: "step", ProjectID: sc.ProjectID, RunID: run.ID, StepID: rs.ID, PlanID: sc.PlanID,
						Mode: d.Mode, Question: d.Question, Options: d.Options, Choice: d.Choice, Probability: d.Probability,
						Threshold: d.Threshold, ThresholdMet: d.ThresholdMet, Applied: d.Applied, Fallback: d.Fallback,
						FallbackReason: d.FallbackReason, SkippedReason: d.SkippedReason, CostUSD: d.CostUSD, LatencyMS: d.LatencyMS,
						CacheReadTokens: d.CacheReadTokens, CacheWriteTokens: d.CacheWriteTokens, Outcome: outcome,
						OutcomeSource: source, OutcomeNote: note, Damaging: damaging, HumanDecision: d.HumanDecision,
						RetryOutcome: d.RetryOutcome, LabeledAt: d.LabeledAt, CreatedAt: d.CreatedAt,
						Attempt: d.Attempt, StepInputTokens: m.InputTokens, StepCacheReadTokens: m.CacheReadTokens,
						StepCacheWriteTokens: m.CacheWriteTokens, StepOutputTokens: m.OutputTokens, StepReasoningTokens: m.ReasoningTokens,
						StepCostUSD: m.CostUSD, StepDurationMS: m.DurationMS, HumanWaitMS: m.HumanWaitMS, PermissionWaitMS: m.PermissionWaitMS,
					}
					if simpleRow == nil {
						r := row
						simpleRow = &r
					}
					if d.FailureClass != "" && d.FailureProbability > 0 {
						failureRow := LearningDecision{
							DecisionID: d.ID + "#failure", Type: "failure", ProjectID: sc.ProjectID, RunID: run.ID, StepID: rs.ID, PlanID: sc.PlanID,
							Mode: d.Mode, Question: "failure_transient", Options: map[string]string{"transient": "Fallo transitorio o recuperable", "permanent": "Fallo permanente o no recuperable"},
							Choice: d.FailureClass, Probability: d.FailureProbability, Threshold: d.Threshold,
							ThresholdMet: d.FailureThresholdMet, Applied: d.Applied, Fallback: d.Fallback, FallbackReason: d.FallbackReason,
							SkippedReason: d.SkippedReason, Outcome: d.FailureOutcome, OutcomeSource: d.FailureOutcomeSource,
							OutcomeNote: d.OutcomeNote, Damaging: d.FailureDamaging || d.Damaging, LabeledAt: d.FailureLabeledAt,
							CreatedAt: d.CreatedAt, Attempt: d.Attempt, StepInputTokens: m.InputTokens, StepCacheReadTokens: m.CacheReadTokens,
							StepCacheWriteTokens: m.CacheWriteTokens, StepOutputTokens: m.OutputTokens, StepReasoningTokens: m.ReasoningTokens,
							StepCostUSD: m.CostUSD, StepDurationMS: m.DurationMS, HumanWaitMS: m.HumanWaitMS, PermissionWaitMS: m.PermissionWaitMS,
						}
						if simpleFailure == nil {
							fr := failureRow
							simpleFailure = &fr
						}
					}
				} else if d.ID != "" && d.ID+"#failure" == decisionID {
					d.FailureOutcome = outcome
					d.FailureOutcomeSource = source
					d.FailureLabeledAt = cloneTimePtr(nowTime)
					d.FailureDamaging = damaging
					changed = true
					kind = "failure"
					foundSimple = true
					if d.FailureClass != "" && d.FailureProbability > 0 {
						m := metricFor(rs, d.Attempt)
						failureRow := LearningDecision{
							DecisionID: d.ID + "#failure", Type: "failure", ProjectID: sc.ProjectID, RunID: run.ID, StepID: rs.ID, PlanID: sc.PlanID,
							Mode: d.Mode, Question: "failure_transient", Options: map[string]string{"transient": "Fallo transitorio o recuperable", "permanent": "Fallo permanente o no recuperable"},
							Choice: d.FailureClass, Probability: d.FailureProbability, Threshold: d.Threshold,
							ThresholdMet: d.FailureThresholdMet, Applied: d.Applied, Fallback: d.Fallback, FallbackReason: d.FallbackReason,
							SkippedReason: d.SkippedReason, Outcome: outcome, OutcomeSource: source, OutcomeNote: note,
							Damaging: damaging, LabeledAt: d.FailureLabeledAt, CreatedAt: d.CreatedAt, Attempt: d.Attempt,
							StepInputTokens: m.InputTokens, StepCacheReadTokens: m.CacheReadTokens, StepCacheWriteTokens: m.CacheWriteTokens,
							StepOutputTokens: m.OutputTokens, StepReasoningTokens: m.ReasoningTokens, StepCostUSD: m.CostUSD,
							StepDurationMS: m.DurationMS, HumanWaitMS: m.HumanWaitMS, PermissionWaitMS: m.PermissionWaitMS,
						}
						if simpleRow == nil {
							r := failureRow
							simpleRow = &r
						}
					}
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
				foundSimple = true
				if simpleRow == nil {
					m := metricFor(rs, r.Attempt)
					row := LearningDecision{
						DecisionID: r.ID, Type: "route", ProjectID: sc.ProjectID, RunID: run.ID, StepID: rs.ID, PlanID: sc.PlanID,
						Mode: r.Mode, Question: r.Question, Options: r.Options, Choice: r.Choice, Probability: r.Probability,
						Threshold: r.Threshold, ThresholdMet: r.ThresholdMet, Applied: r.Applied, Fallback: r.Fallback,
						FallbackReason: r.FallbackReason, SkippedReason: r.SkippedReason, CostUSD: r.CostUSD, LatencyMS: r.LatencyMS,
						CacheReadTokens: r.CacheReadTokens, CacheWriteTokens: r.CacheWriteTokens, Outcome: outcome,
						OutcomeSource: source, OutcomeNote: note, Damaging: damaging, LabeledAt: r.LabeledAt, CreatedAt: r.CreatedAt,
						Attempt: r.Attempt, StepInputTokens: m.InputTokens, StepCacheReadTokens: m.CacheReadTokens,
						StepCacheWriteTokens: m.CacheWriteTokens, StepOutputTokens: m.OutputTokens, StepReasoningTokens: m.ReasoningTokens,
						StepCostUSD: m.CostUSD, StepDurationMS: m.DurationMS, HumanWaitMS: m.HumanWaitMS, PermissionWaitMS: m.PermissionWaitMS,
					}
					if r.Probability > 0 || r.Fallback {
						simpleRow = &row
					}
				}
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
					foundSimple = true
					if simpleRow == nil && PermissionLearningRelevant(*p) {
						m := metricFor(rs, p.Attempt)
						row := learningFromPermission(sc.ProjectID, sc.PlanID, run.ID, rs.ID, *p)
						row.Attempt = p.Attempt
						row.StepInputTokens, row.StepCacheReadTokens = m.InputTokens, m.CacheReadTokens
						row.StepCacheWriteTokens, row.StepOutputTokens = m.CacheWriteTokens, m.OutputTokens
						row.StepReasoningTokens, row.StepCostUSD = m.ReasoningTokens, m.CostUSD
						row.StepDurationMS, row.HumanWaitMS, row.PermissionWaitMS = m.DurationMS, m.HumanWaitMS, m.PermissionWaitMS
						simpleRow = &row
					}
				}
			}
			if changed {
				if err := s.UpdateRunStep(ctx, *rs); err != nil {
					return "", err
				}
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
			kind = "analysis"
			foundSimple = true
			if simpleRow == nil {
				row := LearningDecision{
					DecisionID: a.ID, Type: "analysis", ProjectID: sc.ProjectID, RunID: run.ID, PlanID: sc.PlanID,
					Mode: a.Mode, Question: "analysis", Choice: a.PlanAdjustment, Probability: a.PlanAdjustProbability,
					Threshold: a.Threshold, ThresholdMet: a.ThresholdMet, Applied: a.ReplacedLLM, Fallback: a.Fallback,
					FallbackReason: a.FallbackReason, SkippedReason: a.SkippedReason, CostUSD: a.CostUSD,
					LatencyMS: a.LatencyMS, CacheReadTokens: a.CacheReadTokens, CacheWriteTokens: a.CacheWriteTokens,
					Outcome: outcome, OutcomeSource: source, OutcomeNote: note, Damaging: damaging, LabeledAt: a.LabeledAt,
					CreatedAt: a.CreatedAt, RetryOutcome: a.RetryRecommendation, HumanDecision: a.Cause,
				}
				simpleRow = &row
			}
		}
	}

	// 2) Persisted plan reviews (simple record). A fallback review may have
	// lost this row when telemetry was cleared while its learned row survived;
	// the learned layer below still resolves it.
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
		reviewRow = sanitizePlanReview(reviewRow)
		raw, _ := json.Marshal(reviewRow)
		if _, err := s.db.ExecContext(ctx, `UPDATE telemetry_plan_reviews SET record=? WHERE id=?`, string(raw), reviewRow.ID); err != nil {
			return "", err
		}
		kind = "review"
		foundSimple = true
		if simpleRow == nil {
			row := LearningDecision{
				DecisionID: reviewRow.ID, Type: "review", ProjectID: reviewRow.ProjectID, PlanID: reviewRow.PlanID,
				Mode: reviewRow.Mode, Question: reviewRow.Question, Options: reviewRow.Options, Choice: reviewRow.Choice,
				Probability: reviewRow.Probability, Threshold: reviewRow.Threshold, ThresholdMet: reviewRow.ThresholdMet,
				Fallback: reviewRow.Fallback, FallbackReason: reviewRow.FallbackReason, SkippedReason: reviewRow.SkippedReason,
				CostUSD: reviewRow.CostUSD, LatencyMS: reviewRow.LatencyMS,
				CacheReadTokens: reviewRow.CacheReadTokens, CacheWriteTokens: reviewRow.CacheWriteTokens,
				Outcome: outcome, OutcomeSource: source, OutcomeNote: note, Damaging: damaging,
				LabeledAt: reviewRow.LabeledAt, CreatedAt: reviewRow.CreatedAt,
			}
			simpleRow = &row
		}
	}

	// 3) Security permission audit (minimal layer; never stores outcomes) and
	// legacy assistant audits (full simple record, updated in sync).
	rows, err = s.db.QueryContext(ctx, `SELECT project_id,run_id,step_id,record,human_decision,resolved_at FROM security_permission_audits`)
	if err != nil {
		return "", err
	}
	var secRec JevPermissionDecision
	var secPID, secRun, secStep string
	foundSec := false
	for rows.Next() {
		var pid, runID, stepID, raw, human string
		var resolved sql.NullString
		if err := rows.Scan(&pid, &runID, &stepID, &raw, &human, &resolved); err != nil {
			rows.Close()
			return "", err
		}
		var rec JevPermissionDecision
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			continue
		}
		overlaySecurityColumns(&rec, human, resolved)
		if rec.ID == decisionID {
			secRec = rec
			secPID, secRun, secStep = pid, runID, stepID
			foundSec = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	if foundSec {
		if simpleRow == nil && PermissionLearningRelevant(secRec) {
			secRec.Outcome = outcome
			secRec.OutcomeSource = source
			secRec.LabeledAt = cloneTimePtr(nowTime)
			secRec.OutcomeNote = note
			secRec.Damaging = damaging
			row := learningFromPermission(secPID, "", secRun, secStep, secRec)
			simpleRow = &row
		}
		foundSimple = true
		kind = "permission"
	}

	rows, err = s.db.QueryContext(ctx, `SELECT id,project_id,session_id,record FROM assistant_permission_audits`)
	if err != nil {
		return "", err
	}
	var matchID, matchProjectID, matchSessionID string
	var matchRec JevPermissionDecision
	foundLegacy := false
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
			foundLegacy = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	if foundLegacy {
		matchRec.Outcome = outcome
		matchRec.OutcomeSource = source
		matchRec.LabeledAt = cloneTimePtr(nowTime)
		matchRec.OutcomeNote = note
		matchRec.Damaging = damaging
		matchRec = sanitizePermissionDecision(matchRec)
		updated, err := json.Marshal(matchRec)
		if err != nil {
			return "", err
		}
		if err := s.execAssistantAudit(ctx, matchID, matchProjectID, matchSessionID, updated, matchRec.CreatedAt); err != nil {
			return "", err
		}
		foundSimple = true
		if kind == "" {
			kind = "permission"
		}
		if simpleRow == nil && PermissionLearningRelevant(matchRec) {
			row := learningFromPermission(matchProjectID, "", "", "", matchRec)
			simpleRow = &row
		}
	}

	// 4) Learned layer is canonical. Updating it directly preserves step
	// metrics and metadata even after simple telemetry was cleared or the run
	// and plan were deleted.
	learned, hasLearned, err := s.LookupLearningDecision(ctx, decisionID)
	if err != nil {
		return "", err
	}
	if hasLearned {
		updated := applyLabel(learned)
		if err := s.UpsertLearningDecision(ctx, updated); err != nil {
			return "", err
		}
		if updated.Type == "step" {
			if failureRow, ok, lookupErr := s.LookupLearningDecision(ctx, updated.DecisionID+"#failure"); lookupErr == nil && ok {
				failureRow = applyLabel(failureRow)
				if err := s.UpsertLearningDecision(ctx, failureRow); err != nil {
					return "", err
				}
			}
		}
		return updated.Type, nil
	}
	if simpleRow == nil {
		if foundSimple && kind != "" {
			return kind, nil
		}
		return "", ErrNotFound
	}
	if err := s.UpsertLearningDecision(ctx, *simpleRow); err != nil {
		return "", err
	}
	if simpleFailure != nil {
		if err := s.UpsertLearningDecision(ctx, *simpleFailure); err != nil {
			return "", err
		}
	}
	if kind == "" {
		kind = simpleRow.Type
	}
	return kind, nil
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
	for i := range out {
		out[i] = sanitizeAuditRecord(out[i])
	}
	return out, nil
}

// GetAssistantPermissionAudit returns the latest audit for one request, if
// any. Matching is by raw-id identity hash, so two requests whose ids
// redact to the same placeholder never return each other's audit. Legacy
// alias-only audits are returned only when exactly one candidate exists;
// several alias candidates are ambiguous (raw id irrecoverable) and fail
// closed with not-found instead of returning the newest guess.
func (s *Store) GetAssistantPermissionAudit(ctx context.Context, projectID, requestID string) (JevPermissionDecision, bool, error) {
	identity := permissionIdentityFromRaw("", requestID)
	rows, err := s.db.QueryContext(ctx, `SELECT id,session_id,session_hash,request_hash,record FROM assistant_permission_audits WHERE project_id=? ORDER BY created_at DESC`,
		RedactJevText(projectID))
	if err != nil {
		return JevPermissionDecision{}, false, err
	}
	defer rows.Close()
	var strong, alias []JevPermissionDecision
	for rows.Next() {
		var id, sid, sessionHash, requestHash, raw string
		if err := rows.Scan(&id, &sid, &sessionHash, &requestHash, &raw); err != nil {
			return JevPermissionDecision{}, false, err
		}
		var rec JevPermissionDecision
		if json.Unmarshal([]byte(raw), &rec) != nil {
			continue
		}
		if rec.ID == "" {
			rec.ID = id
		}
		if rec.SessionID == "" {
			rec.SessionID = sid
		}
		if rec.SessionHash == "" {
			rec.SessionHash = sessionHash
		}
		if rec.RequestHash == "" {
			rec.RequestHash = requestHash
		}
		switch identity.matchRecord(rec) {
		case permissionMatchStrong:
			strong = append(strong, rec)
		case permissionMatchAlias:
			alias = append(alias, rec)
		}
	}
	if err := rows.Err(); err != nil {
		return JevPermissionDecision{}, false, err
	}
	if len(strong) > 0 {
		return sanitizePermissionDecision(strong[0]), true, nil
	}
	if len(alias) == 1 {
		return sanitizePermissionDecision(alias[0]), true, nil
	}
	return JevPermissionDecision{}, false, nil
}
