package planner

import (
	"context"
	"encoding/json"
	"strings"
)

// sanitizeLegacyTelemetry rewrites pre-existing telemetry rows that were
// stored before the write-time sanitizers existed. It is idempotent and runs
// on every Open, so rows inserted by an older daemon (or by an older binary in
// the same data directory) are cleaned before export/reporting.
func (s *Store) sanitizeLegacyTelemetry(ctx context.Context) error {
	if err := s.sanitizeLegacyLearning(ctx); err != nil {
		return err
	}
	if err := s.sanitizeLegacyPlanReviews(ctx); err != nil {
		return err
	}
	if err := s.sanitizeLegacyAssistantAudits(ctx); err != nil {
		return err
	}
	if err := s.sanitizeLegacySecurityAudits(ctx); err != nil {
		return err
	}
	if err := s.sanitizeLegacyRuns(ctx); err != nil {
		return err
	}
	if err := s.sanitizeLegacyRunSteps(ctx); err != nil {
		return err
	}
	if err := s.sanitizeLegacyFallbacks(ctx); err != nil {
		return err
	}
	if err := s.sanitizeLegacyEvents(ctx); err != nil {
		return err
	}
	if err := s.sanitizeLegacyAttempts(ctx); err != nil {
		return err
	}
	if err := s.sanitizeLegacyClaims(ctx); err != nil {
		return err
	}
	if err := s.sanitizeLegacyAggregates(ctx); err != nil {
		return err
	}
	if err := s.sanitizeLegacyBaseline(ctx); err != nil {
		return err
	}
	if err := s.sanitizeLegacyCompacted(ctx); err != nil {
		return err
	}
	return nil
}

// redactMalformedJSON redacts a stored JSON payload that no longer parses.
// Malformed rows must not keep raw secrets forever just because the struct
// unmarshal failed; the redacted text replaces the payload in place.
func redactMalformedJSON(raw string) string {
	return RedactJevText(raw)
}

func (s *Store) sanitizeLegacyLearning(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT decision_id,decision_type,project_id,source_run_id,source_step_id,source_plan_id,mode,question,options,choice,risk,action,fallback_reason,skipped_reason,outcome,outcome_source,outcome_note,human_decision,retry_outcome FROM jev_learning_outcomes`)
	if err != nil {
		return err
	}
	type legacyRow struct {
		id, kind, project, runID, stepID, planID       string
		mode, question, options, choice, risk, action  string
		fallbackReason, skippedReason, outcome, source string
		outcomeNote, humanDecision, retryOutcome       string
	}
	var list []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.kind, &r.project, &r.runID, &r.stepID, &r.planID, &r.mode, &r.question, &r.options, &r.choice, &r.risk, &r.action, &r.fallbackReason, &r.skippedReason, &r.outcome, &r.source, &r.outcomeNote, &r.humanDecision, &r.retryOutcome); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, r := range list {
		var opts map[string]string
		if r.options != "" && r.options != "null" && r.options != "{}" {
			_ = json.Unmarshal([]byte(r.options), &opts)
		}
		clean := sanitizeLearningDecision(LearningDecision{
			DecisionID: r.id, Type: r.kind, ProjectID: r.project, RunID: r.runID, StepID: r.stepID, PlanID: r.planID,
			Mode: r.mode, Question: r.question, Options: opts, Choice: r.choice, Risk: r.risk, Action: r.action,
			FallbackReason: r.fallbackReason, SkippedReason: r.skippedReason,
			Outcome: r.outcome, OutcomeSource: r.source, OutcomeNote: r.outcomeNote,
			HumanDecision: r.humanDecision, RetryOutcome: r.retryOutcome,
		})
		optionsRaw := r.options
		if len(opts) > 0 {
			raw, _ := json.Marshal(clean.Options)
			optionsRaw = string(raw)
		} else if r.options != "" && r.options != "null" && r.options != "{}" {
			// Malformed JSON still gets secret redaction instead of leaking raw.
			optionsRaw = RedactJevText(r.options)
		}
		if clean.DecisionID == r.id && clean.Type == r.kind && clean.ProjectID == r.project &&
			clean.RunID == r.runID && clean.StepID == r.stepID && clean.PlanID == r.planID &&
			clean.Mode == r.mode && clean.Question == r.question && optionsRaw == r.options &&
			clean.Choice == r.choice && clean.Risk == r.risk && clean.Action == r.action &&
			clean.FallbackReason == r.fallbackReason && clean.SkippedReason == r.skippedReason &&
			clean.Outcome == r.outcome && clean.OutcomeSource == r.source &&
			clean.OutcomeNote == r.outcomeNote && clean.HumanDecision == r.humanDecision &&
			clean.RetryOutcome == r.retryOutcome {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE jev_learning_outcomes SET decision_id=?,decision_type=?,project_id=?,source_run_id=?,source_step_id=?,source_plan_id=?,mode=?,question=?,options=?,choice=?,risk=?,action=?,fallback_reason=?,skipped_reason=?,outcome=?,outcome_source=?,outcome_note=?,human_decision=?,retry_outcome=? WHERE decision_id=?`,
			clean.DecisionID, clean.Type, clean.ProjectID, clean.RunID, clean.StepID, clean.PlanID,
			clean.Mode, clean.Question, optionsRaw, clean.Choice, clean.Risk, clean.Action,
			clean.FallbackReason, clean.SkippedReason, clean.Outcome, clean.OutcomeSource,
			clean.OutcomeNote, clean.HumanDecision, clean.RetryOutcome, r.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) sanitizeLegacyPlanReviews(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id,plan_id,project_id,record FROM telemetry_plan_reviews`)
	if err != nil {
		return err
	}
	type legacyRow struct{ id, planID, projectID, raw string }
	var list []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.planID, &r.projectID, &r.raw); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range list {
		var r JevPlanReview
		if json.Unmarshal([]byte(item.raw), &r) != nil {
			newID, planID, projectID := RedactJevText(item.id), RedactJevText(item.planID), RedactJevText(item.projectID)
			record := redactMalformedJSON(item.raw)
			if record == item.raw && newID == item.id && planID == item.planID && projectID == item.projectID {
				continue
			}
			if _, err := s.db.ExecContext(ctx, `UPDATE telemetry_plan_reviews SET id=?,plan_id=?,project_id=?,record=? WHERE id=?`,
				newID, planID, projectID, record, item.id); err != nil {
				return err
			}
			continue
		}
		r = sanitizePlanReview(r)
		newID := RedactJevText(item.id)
		if r.ID != "" {
			newID = r.ID
		}
		r.ID = newID
		planID := RedactJevText(item.planID)
		if r.PlanID != "" {
			planID = r.PlanID
		} else {
			r.PlanID = planID
		}
		projectID := RedactJevText(item.projectID)
		if r.ProjectID != "" {
			projectID = r.ProjectID
		} else {
			r.ProjectID = projectID
		}
		raw, err := json.Marshal(r)
		if err != nil || (string(raw) == item.raw && newID == item.id && planID == item.planID && projectID == item.projectID) {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE telemetry_plan_reviews SET id=?,plan_id=?,project_id=?,record=? WHERE id=?`,
			newID, planID, projectID, string(raw), item.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) sanitizeLegacyAssistantAudits(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,session_id,session_hash,request_hash,record FROM assistant_permission_audits`)
	if err != nil {
		return err
	}
	type legacyRow struct{ id, projectID, sessionID, sessionHash, requestHash, raw string }
	var list []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.projectID, &r.sessionID, &r.sessionHash, &r.requestHash, &r.raw); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range list {
		var rec JevPermissionDecision
		if json.Unmarshal([]byte(item.raw), &rec) != nil {
			newID, projectID, sessionID := RedactJevText(item.id), RedactJevText(item.projectID), RedactJevText(item.sessionID)
			record := redactMalformedJSON(item.raw)
			sessionHash := item.sessionHash
			if !isPermissionIDHash(sessionHash) && item.sessionID != "" {
				sessionHash = permissionRawIDHash(item.sessionID)
			}
			if record == item.raw && newID == item.id && projectID == item.projectID && sessionID == item.sessionID && sessionHash == item.sessionHash {
				continue
			}
			if _, err := s.db.ExecContext(ctx, `UPDATE assistant_permission_audits SET id=?,project_id=?,session_id=?,session_hash=?,record=? WHERE id=?`,
				newID, projectID, sessionID, sessionHash, record, item.id); err != nil {
				return err
			}
			continue
		}
		// Stamp raw identity before redacting: distinct ids that redact to
		// the same placeholder keep distinct hashes; already-redacted ids
		// degrade to the legacy alias.
		if rec.SessionID == "" {
			rec.SessionID = item.sessionID
		}
		if rec.SessionHash == "" {
			rec.SessionHash = item.sessionHash
		}
		if rec.RequestHash == "" {
			rec.RequestHash = item.requestHash
		}
		stampPermissionIdentity(&rec)
		rec = sanitizePermissionDecision(rec)
		newID := RedactJevText(item.id)
		if rec.ID != "" {
			newID = rec.ID
		}
		rec.ID = newID
		projectID := RedactJevText(item.projectID)
		sessionID := RedactJevText(item.sessionID)
		if rec.SessionID != "" {
			sessionID = rec.SessionID
		} else {
			rec.SessionID = sessionID
		}
		raw, err := json.Marshal(rec)
		if err != nil || (string(raw) == item.raw && newID == item.id && projectID == item.projectID && sessionID == item.sessionID &&
			rec.SessionHash == item.sessionHash && rec.RequestHash == item.requestHash) {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE assistant_permission_audits SET id=?,project_id=?,session_id=?,session_hash=?,request_hash=?,record=? WHERE id=?`,
			newID, projectID, sessionID, rec.SessionHash, rec.RequestHash, string(raw), item.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) sanitizeLegacySecurityAudits(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,run_id,step_id,session_id,request_id,session_hash,request_hash,record,human_decision FROM security_permission_audits`)
	if err != nil {
		return err
	}
	type legacyRow struct {
		id, projectID, runID, stepID, sessionID, requestID, sessionHash, requestHash, raw, human string
	}
	var list []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.projectID, &r.runID, &r.stepID, &r.sessionID, &r.requestID, &r.sessionHash, &r.requestHash, &r.raw, &r.human); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range list {
		var rec JevPermissionDecision
		if json.Unmarshal([]byte(item.raw), &rec) != nil {
			newID := RedactJevText(item.id)
			projectID, runID, stepID := RedactJevText(item.projectID), RedactJevText(item.runID), RedactJevText(item.stepID)
			sessionID, requestID := RedactJevText(item.sessionID), RedactJevText(item.requestID)
			record, human := redactMalformedJSON(item.raw), RedactJevText(item.human)
			sessionHash, requestHash := item.sessionHash, item.requestHash
			if !isPermissionIDHash(sessionHash) && item.sessionID != "" {
				sessionHash = permissionRawIDHash(item.sessionID)
			}
			if !isPermissionIDHash(requestHash) && item.requestID != "" {
				requestHash = permissionRawIDHash(item.requestID)
			}
			if record == item.raw && human == item.human && newID == item.id && projectID == item.projectID &&
				runID == item.runID && stepID == item.stepID && sessionID == item.sessionID && requestID == item.requestID &&
				sessionHash == item.sessionHash && requestHash == item.requestHash {
				continue
			}
			if _, err := s.db.ExecContext(ctx, `UPDATE security_permission_audits SET id=?,project_id=?,run_id=?,step_id=?,session_id=?,request_id=?,session_hash=?,request_hash=?,record=?,human_decision=?,updated_at=? WHERE id=?`,
				newID, projectID, runID, stepID, sessionID, requestID, sessionHash, requestHash, record, human, stamp(now()), item.id); err != nil {
				return err
			}
			continue
		}
		if rec.SessionID == "" {
			rec.SessionID = item.sessionID
		}
		if rec.RequestID == "" {
			rec.RequestID = item.requestID
		}
		if rec.SessionHash == "" {
			rec.SessionHash = item.sessionHash
		}
		if rec.RequestHash == "" {
			rec.RequestHash = item.requestHash
		}
		stampPermissionIdentity(&rec)
		rec = sanitizePermissionDecision(rec)
		newID := RedactJevText(item.id)
		if rec.ID != "" {
			newID = rec.ID
		}
		rec.ID = newID
		projectID := RedactJevText(item.projectID)
		runID := RedactJevText(item.runID)
		stepID := RedactJevText(item.stepID)
		sessionID := RedactJevText(item.sessionID)
		if rec.SessionID != "" {
			sessionID = rec.SessionID
		} else {
			rec.SessionID = sessionID
		}
		requestID := RedactJevText(item.requestID)
		if rec.RequestID != "" {
			requestID = rec.RequestID
		} else {
			rec.RequestID = requestID
		}
		raw, err := encodeSecurityPermission(rec)
		if err != nil {
			continue
		}
		human := RedactJevText(item.human)
		if string(raw) == item.raw && human == item.human && newID == item.id &&
			projectID == item.projectID && runID == item.runID && stepID == item.stepID &&
			sessionID == item.sessionID && requestID == item.requestID &&
			rec.SessionHash == item.sessionHash && rec.RequestHash == item.requestHash {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE security_permission_audits SET id=?,project_id=?,run_id=?,step_id=?,session_id=?,request_id=?,session_hash=?,request_hash=?,record=?,human_decision=?,updated_at=? WHERE id=?`,
			newID, projectID, runID, stepID, sessionID, requestID, rec.SessionHash, rec.RequestHash, string(raw), human, stamp(now()), item.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) sanitizeLegacyRuns(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id,jev_analysis FROM runs WHERE jev_analysis<>''`)
	if err != nil {
		return err
	}
	type legacyRow struct{ id, raw string }
	var list []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.raw); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range list {
		var a JevAnalysis
		if json.Unmarshal([]byte(item.raw), &a) != nil {
			record := redactMalformedJSON(item.raw)
			if record == item.raw {
				continue
			}
			if _, err := s.db.ExecContext(ctx, `UPDATE runs SET jev_analysis=? WHERE id=?`, record, item.id); err != nil {
				return err
			}
			continue
		}
		a = sanitizeRunAnalysis(a)
		raw, err := json.Marshal(a)
		if err != nil || string(raw) == item.raw {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE runs SET jev_analysis=? WHERE id=?`, string(raw), item.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) sanitizeLegacyRunSteps(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id,session_id,step_id,jev_decision,jev_routing,jev_permissions FROM run_steps WHERE jev_decision<>'' OR jev_routing<>'' OR (jev_permissions<>'' AND jev_permissions<>'[]') OR session_id<>'' OR step_id<>''`)
	if err != nil {
		return err
	}
	type legacyRow struct{ id, sessionID, stepID, decision, routing, permissions string }
	var list []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.sessionID, &r.stepID, &r.decision, &r.routing, &r.permissions); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range list {
		sessionID, stepID := RedactJevText(item.sessionID), RedactJevText(item.stepID)
		decisionRaw, routingRaw, permissionsRaw := item.decision, item.routing, item.permissions
		if strings.TrimSpace(decisionRaw) != "" && decisionRaw != "null" {
			if strings.HasPrefix(strings.TrimSpace(decisionRaw), "[") {
				var list []JevDecision
				if json.Unmarshal([]byte(decisionRaw), &list) == nil {
					for i := range list {
						list[i] = sanitizeJevDecision(list[i])
					}
					if raw, err := json.Marshal(list); err == nil {
						decisionRaw = string(raw)
					}
				} else {
					decisionRaw = redactMalformedJSON(decisionRaw)
				}
			} else {
				var d JevDecision
				if json.Unmarshal([]byte(decisionRaw), &d) == nil {
					d = sanitizeJevDecision(d)
					if raw, err := json.Marshal(d); err == nil {
						decisionRaw = string(raw)
					}
				} else {
					decisionRaw = redactMalformedJSON(decisionRaw)
				}
			}
		}
		if strings.TrimSpace(routingRaw) != "" && routingRaw != "null" {
			var r JevRouting
			if json.Unmarshal([]byte(routingRaw), &r) == nil {
				r = sanitizeJevRouting(r)
				if raw, err := json.Marshal(r); err == nil {
					routingRaw = string(raw)
				}
			} else {
				routingRaw = redactMalformedJSON(routingRaw)
			}
		}
		if strings.TrimSpace(permissionsRaw) != "" && permissionsRaw != "[]" && permissionsRaw != "null" {
			var perms []JevPermissionDecision
			if json.Unmarshal([]byte(permissionsRaw), &perms) == nil {
				if len(perms) > 0 {
					for i := range perms {
						stampPermissionIdentity(&perms[i])
						perms[i] = sanitizePermissionDecision(perms[i])
					}
					if raw, err := json.Marshal(perms); err == nil {
						permissionsRaw = string(raw)
					}
				}
			} else {
				permissionsRaw = redactMalformedJSON(permissionsRaw)
			}
		}
		if decisionRaw == item.decision && routingRaw == item.routing && permissionsRaw == item.permissions && sessionID == item.sessionID && stepID == item.stepID {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE run_steps SET session_id=?,step_id=?,jev_decision=?,jev_routing=?,jev_permissions=? WHERE id=?`,
			sessionID, stepID, decisionRaw, routingRaw, permissionsRaw, item.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) sanitizeLegacyFallbacks(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT project_id,decision_type,reason,count FROM jev_calibration_fallbacks`)
	if err != nil {
		return err
	}
	type legacyRow struct {
		project, kind, reason string
		count                 int
	}
	var list []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.project, &r.kind, &r.reason, &r.count); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range list {
		project, kind := RedactJevText(r.project), RedactJevText(r.kind)
		clean := sanitizeFallbackReason(r.reason)
		if clean == "" {
			clean = "sin motivo"
		}
		if clean == r.reason && project == r.project && kind == r.kind {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM jev_calibration_fallbacks WHERE project_id=? AND decision_type=? AND reason=?`, r.project, r.kind, r.reason); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO jev_calibration_fallbacks(project_id,decision_type,reason,count) VALUES(?,?,?,?)
			ON CONFLICT(project_id,decision_type,reason) DO UPDATE SET count = count + excluded.count`, project, kind, clean, r.count); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) sanitizeLegacyEvents(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,run_id,step_id,session_id,session_hash,kind,actor,ref_id,ref_hash,decision FROM telemetry_events`)
	if err != nil {
		return err
	}
	type legacyRow struct {
		id, projectID, runID, stepID, sessionID, sessionHash, kind, actor, refID, refHash, decision string
	}
	var list []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.projectID, &r.runID, &r.stepID, &r.sessionID, &r.sessionHash, &r.kind, &r.actor, &r.refID, &r.refHash, &r.decision); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range list {
		e := sanitizeTelemetryEvent(TelemetryEvent{
			ID: item.id, ProjectID: item.projectID, RunID: item.runID, StepID: item.stepID,
			SessionID: item.sessionID, SessionHash: item.sessionHash, Kind: item.kind, Actor: item.actor,
			RefID: item.refID, RefHash: item.refHash, Decision: item.decision,
		})
		if e.ID == item.id && e.ProjectID == item.projectID && e.RunID == item.runID && e.StepID == item.stepID &&
			e.SessionID == item.sessionID && e.SessionHash == item.sessionHash && e.Kind == item.kind && e.Actor == item.actor &&
			e.RefID == item.refID && e.RefHash == item.refHash && e.Decision == item.decision {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE telemetry_events SET id=?,project_id=?,run_id=?,step_id=?,session_id=?,session_hash=?,kind=?,actor=?,ref_id=?,ref_hash=?,decision=? WHERE id=?`,
			e.ID, e.ProjectID, e.RunID, e.StepID, e.SessionID, e.SessionHash, e.Kind, e.Actor, e.RefID, e.RefHash, e.Decision, item.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) sanitizeLegacyAttempts(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id,run_id,step_id,project_id,plan_id,status,model_used FROM telemetry_step_attempts`)
	if err != nil {
		return err
	}
	type legacyRow struct{ id, runID, stepID, projectID, planID, status, model string }
	var list []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.runID, &r.stepID, &r.projectID, &r.planID, &r.status, &r.model); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range list {
		clean := legacyRow{
			id: RedactJevText(item.id), runID: RedactJevText(item.runID), stepID: RedactJevText(item.stepID),
			projectID: RedactJevText(item.projectID), planID: RedactJevText(item.planID),
			status: RedactJevText(item.status), model: RedactJevText(item.model),
		}
		if clean == item {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE telemetry_step_attempts SET id=?,run_id=?,step_id=?,project_id=?,plan_id=?,status=?,model_used=? WHERE id=?`,
			clean.id, clean.runID, clean.stepID, clean.projectID, clean.planID, clean.status, clean.model, item.id); err != nil {
			return err
		}
	}
	return nil
}

// --- identity tables ---------------------------------------------------------
//
// Claims, calibration aggregates, baseline/seen and compacted tombstones key
// rows by identity (project/run/decision/session/request). Legacy claim rows
// may carry raw identity (paths, tokens); they are rewritten to the raw-id
// hash so distinct identities never collide. Aggregates/baseline still
// rewrite to the redacted form and can collide, so merges preserve totals/state:
// aggregates and baseline sum, a completed claim beats an active one, and
// seen/compacted keep the earliest timestamp. Each rewrite runs in one
// transaction so a live writer cannot interleave with the delete/insert.

func (s *Store) sanitizeLegacyClaims(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// created_at may not exist on older schemas; preserve it when present.
	hasCreatedAt := false
	if prows, perr := tx.QueryContext(ctx, `PRAGMA table_info(permission_reply_claims)`); perr == nil {
		for prows.Next() {
			var cid, notnull, pk int
			var name, typ string
			var dflt any
			if prows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk) == nil && name == "created_at" {
				hasCreatedAt = true
			}
		}
		prows.Close()
	}
	selectCols := `claim_key,owner,session_id,request_id,active,claimed_at`
	if hasCreatedAt {
		selectCols += `,created_at`
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+selectCols+` FROM permission_reply_claims`)
	if err != nil {
		return err
	}
	type claim struct {
		key, owner, sessionID, requestID, claimedAt, createdAt string
		active                                                 int
	}
	var list []claim
	for rows.Next() {
		var c claim
		dest := []any{&c.key, &c.owner, &c.sessionID, &c.requestID, &c.active, &c.claimedAt}
		if hasCreatedAt {
			dest = append(dest, &c.createdAt)
		}
		if err := rows.Scan(dest...); err != nil {
			rows.Close()
			return err
		}
		list = append(list, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	cleanOf := func(c claim) claim {
		// Canonical claim form is the raw-id hash (see permissionClaimKey).
		// Distinct raw ids that redact to the same placeholder therefore
		// keep distinct claims and never merge; only rows whose raw form
		// is already gone (placeholder columns/key) degrade to the legacy
		// alias and may merge fail-closed. Per part, a raw value still
		// present in the claim key wins over a placeholder column.
		part := func(column, keyPart string) string {
			if isPermissionIDHash(column) {
				return column
			}
			if (column == "" || permissionIDHasPlaceholder(column)) &&
				keyPart != "" && !permissionIDHasPlaceholder(keyPart) {
				return permissionClaimIDPart(keyPart)
			}
			return permissionClaimIDPart(column)
		}
		left, right, hasKeyParts := strings.Cut(c.key, "/")
		if !hasKeyParts {
			left, right = "", ""
		}
		sessionID, requestID := part(c.sessionID, left), part(c.requestID, right)
		key := sessionID + "/" + requestID
		if c.sessionID == "" && c.requestID == "" && !hasKeyParts {
			if isPermissionIDHash(c.key) {
				key = c.key
			} else {
				key = permissionClaimIDPart(c.key)
			}
			sessionID, requestID = "", ""
		}
		return claim{key: key, owner: permissionClaimOwnerHash(c.owner), sessionID: sessionID, requestID: requestID, active: c.active, claimedAt: c.claimedAt, createdAt: c.createdAt}
	}
	groups := map[string][]claim{}
	var order []string
	for _, c := range list {
		clean := cleanOf(c)
		if _, ok := groups[clean.key]; !ok {
			order = append(order, clean.key)
		}
		groups[clean.key] = append(groups[clean.key], c)
	}
	for _, key := range order {
		group := groups[key]
		changed := len(group) > 1
		winner := cleanOf(group[0])
		for _, c := range group {
			clean := cleanOf(c)
			if clean != c {
				changed = true
			}
			// A completed claim is a permanent duplicate guard and beats an
			// active one; among equals the freshest lease wins.
			if clean.active < winner.active || (clean.active == winner.active && clean.claimedAt > winner.claimedAt) {
				winner = clean
			}
		}
		if !changed {
			continue
		}
		for _, c := range group {
			if _, err := tx.ExecContext(ctx, `DELETE FROM permission_reply_claims WHERE claim_key=?`, c.key); err != nil {
				return err
			}
		}
		insertCols := `claim_key,owner,session_id,request_id,active,claimed_at`
		insertArgs := []any{winner.key, winner.owner, winner.sessionID, winner.requestID, winner.active, winner.claimedAt}
		if hasCreatedAt {
			insertCols += `,created_at`
			insertArgs = append(insertArgs, winner.createdAt)
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(insertArgs)), ",")
		if _, err := tx.ExecContext(ctx, `INSERT INTO permission_reply_claims(`+insertCols+`) VALUES(`+placeholders+`)`, insertArgs...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) sanitizeLegacyAggregates(ctx context.Context) error {
	const cols = `project_id,decision_type,bucket,total,labeled,hits,false_positives,false_negatives,human_gate_hits,damaging_false_positives,destructive_auto_approved,inconclusive,unlabeled,fallbacks,cost_usd,latency_ms_sum,latency_count,near_threshold,near_threshold_labeled,low_total,low_labeled,low_near_threshold_labeled,low_false_positives,low_damaging_false_positives`
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT `+cols+` FROM jev_calibration_aggregates`)
	if err != nil {
		return err
	}
	type aggregate struct {
		project, kind, bucket string
		ints                  [20]int
		cost                  float64
	}
	var list []aggregate
	for rows.Next() {
		var a aggregate
		dest := []any{&a.project, &a.kind, &a.bucket}
		for i := range a.ints {
			if i == 11 { // cost_usd sits between fallbacks and latency_ms_sum
				dest = append(dest, &a.cost)
			}
			dest = append(dest, &a.ints[i])
		}
		if err := rows.Scan(dest...); err != nil {
			rows.Close()
			return err
		}
		list = append(list, a)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	type key struct{ project, kind, bucket string }
	groups := map[key][]aggregate{}
	var order []key
	for _, a := range list {
		k := key{RedactJevText(a.project), RedactJevText(a.kind), RedactJevText(a.bucket)}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], a)
	}
	for _, k := range order {
		group := groups[k]
		changed := len(group) > 1
		merged := aggregate{project: k.project, kind: k.kind, bucket: k.bucket}
		for _, a := range group {
			if a.project != k.project || a.kind != k.kind || a.bucket != k.bucket {
				changed = true
			}
			for i := range merged.ints {
				merged.ints[i] += a.ints[i]
			}
			merged.cost += a.cost
		}
		if !changed {
			continue
		}
		for _, a := range group {
			if _, err := tx.ExecContext(ctx, `DELETE FROM jev_calibration_aggregates WHERE project_id=? AND decision_type=? AND bucket=?`, a.project, a.kind, a.bucket); err != nil {
				return err
			}
		}
		args := []any{merged.project, merged.kind, merged.bucket}
		for i := range merged.ints {
			if i == 11 {
				args = append(args, merged.cost)
			}
			args = append(args, merged.ints[i])
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO jev_calibration_aggregates(`+cols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) sanitizeLegacyBaseline(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Baseline totals merge by redacted project identity.
	rows, err := tx.QueryContext(ctx, `SELECT project_id,runs_total,runs_completed,runs_failed,runs_canceled,steps_total,steps_completed,steps_failed,input_tokens,cache_read_tokens,cache_write_tokens,output_tokens,reasoning_tokens,cost_usd,duration_ms_sum,duration_count,updated_at FROM jev_calibration_baseline`)
	if err != nil {
		return err
	}
	type baseline struct {
		project, updatedAt string
		ints               [14]int
		cost               float64
	}
	var baselines []baseline
	for rows.Next() {
		var b baseline
		dest := []any{&b.project}
		for i := range b.ints {
			if i == 12 { // cost_usd sits between reasoning_tokens and duration_ms_sum
				dest = append(dest, &b.cost)
			}
			dest = append(dest, &b.ints[i])
		}
		dest = append(dest, &b.updatedAt)
		if err := rows.Scan(dest...); err != nil {
			rows.Close()
			return err
		}
		baselines = append(baselines, b)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	groups := map[string][]baseline{}
	var order []string
	for _, b := range baselines {
		k := RedactJevText(b.project)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], b)
	}
	for _, k := range order {
		group := groups[k]
		changed := len(group) > 1
		merged := baseline{project: k}
		for _, b := range group {
			if b.project != k {
				changed = true
			}
			for i := range merged.ints {
				merged.ints[i] += b.ints[i]
			}
			merged.cost += b.cost
			if b.updatedAt > merged.updatedAt {
				merged.updatedAt = b.updatedAt
			}
		}
		if !changed {
			continue
		}
		for _, b := range group {
			if _, err := tx.ExecContext(ctx, `DELETE FROM jev_calibration_baseline WHERE project_id=?`, b.project); err != nil {
				return err
			}
		}
		args := []any{merged.project}
		for i := range merged.ints {
			if i == 12 {
				args = append(args, merged.cost)
			}
			args = append(args, merged.ints[i])
		}
		args = append(args, merged.updatedAt)
		if _, err := tx.ExecContext(ctx, `INSERT INTO jev_calibration_baseline(project_id,runs_total,runs_completed,runs_failed,runs_canceled,steps_total,steps_completed,steps_failed,input_tokens,cache_read_tokens,cache_write_tokens,output_tokens,reasoning_tokens,cost_usd,duration_ms_sum,duration_count,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, args...); err != nil {
			return err
		}
	}
	// Seen runs merge by redacted run identity, keeping the earliest sighting.
	srows, err := tx.QueryContext(ctx, `SELECT run_id,project_id,created_at FROM jev_calibration_baseline_seen`)
	if err != nil {
		return err
	}
	type seen struct{ runID, project, createdAt string }
	var seens []seen
	for srows.Next() {
		var v seen
		if err := srows.Scan(&v.runID, &v.project, &v.createdAt); err != nil {
			srows.Close()
			return err
		}
		seens = append(seens, v)
	}
	if err := srows.Err(); err != nil {
		srows.Close()
		return err
	}
	srows.Close()
	seenGroups := map[string][]seen{}
	var seenOrder []string
	for _, v := range seens {
		k := RedactJevText(v.runID)
		if _, ok := seenGroups[k]; !ok {
			seenOrder = append(seenOrder, k)
		}
		seenGroups[k] = append(seenGroups[k], v)
	}
	for _, k := range seenOrder {
		group := seenGroups[k]
		changed := len(group) > 1
		winner := seen{runID: k, project: RedactJevText(group[0].project), createdAt: group[0].createdAt}
		for _, v := range group {
			if v.runID != k || RedactJevText(v.project) != v.project {
				changed = true
			}
			if v.createdAt < winner.createdAt {
				winner = seen{runID: k, project: RedactJevText(v.project), createdAt: v.createdAt}
			}
		}
		if !changed {
			continue
		}
		for _, v := range group {
			if _, err := tx.ExecContext(ctx, `DELETE FROM jev_calibration_baseline_seen WHERE run_id=?`, v.runID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO jev_calibration_baseline_seen(run_id,project_id,created_at) VALUES(?,?,?)`, winner.runID, winner.project, winner.createdAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) sanitizeLegacyCompacted(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT decision_id,compacted_at FROM jev_learning_compacted`)
	if err != nil {
		return err
	}
	type tombstone struct{ id, at string }
	var list []tombstone
	for rows.Next() {
		var v tombstone
		if err := rows.Scan(&v.id, &v.at); err != nil {
			rows.Close()
			return err
		}
		list = append(list, v)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	groups := map[string][]tombstone{}
	var order []string
	for _, v := range list {
		k := RedactJevText(v.id)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], v)
	}
	for _, k := range order {
		group := groups[k]
		changed := len(group) > 1
		earliest := group[0].at
		for _, v := range group {
			if v.id != k {
				changed = true
			}
			if v.at < earliest {
				earliest = v.at
			}
		}
		if !changed {
			continue
		}
		for _, v := range group {
			if _, err := tx.ExecContext(ctx, `DELETE FROM jev_learning_compacted WHERE decision_id=?`, v.id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO jev_learning_compacted(decision_id,compacted_at) VALUES(?,?)`, k, earliest); err != nil {
			return err
		}
	}
	return tx.Commit()
}
