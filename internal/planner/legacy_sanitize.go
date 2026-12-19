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
	return nil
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
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,session_id,record FROM assistant_permission_audits`)
	if err != nil {
		return err
	}
	type legacyRow struct{ id, projectID, sessionID, raw string }
	var list []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.projectID, &r.sessionID, &r.raw); err != nil {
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
			continue
		}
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
		if err != nil || (string(raw) == item.raw && newID == item.id && projectID == item.projectID && sessionID == item.sessionID) {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE assistant_permission_audits SET id=?,project_id=?,session_id=?,record=? WHERE id=?`,
			newID, projectID, sessionID, string(raw), item.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) sanitizeLegacySecurityAudits(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,run_id,step_id,session_id,request_id,record,human_decision FROM security_permission_audits`)
	if err != nil {
		return err
	}
	type legacyRow struct {
		id, projectID, runID, stepID, sessionID, requestID, raw, human string
	}
	var list []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.projectID, &r.runID, &r.stepID, &r.sessionID, &r.requestID, &r.raw, &r.human); err != nil {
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
			continue
		}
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
			sessionID == item.sessionID && requestID == item.requestID {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE security_permission_audits SET id=?,project_id=?,run_id=?,step_id=?,session_id=?,request_id=?,record=?,human_decision=?,updated_at=? WHERE id=?`,
			newID, projectID, runID, stepID, sessionID, requestID, string(raw), human, stamp(now()), item.id); err != nil {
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
				}
			} else {
				var d JevDecision
				if json.Unmarshal([]byte(decisionRaw), &d) == nil {
					d = sanitizeJevDecision(d)
					if raw, err := json.Marshal(d); err == nil {
						decisionRaw = string(raw)
					}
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
			}
		}
		if strings.TrimSpace(permissionsRaw) != "" && permissionsRaw != "[]" && permissionsRaw != "null" {
			var perms []JevPermissionDecision
			if json.Unmarshal([]byte(permissionsRaw), &perms) == nil && len(perms) > 0 {
				for i := range perms {
					perms[i] = sanitizePermissionDecision(perms[i])
				}
				if raw, err := json.Marshal(perms); err == nil {
					permissionsRaw = string(raw)
				}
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
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,run_id,step_id,session_id,kind,actor,ref_id,decision FROM telemetry_events`)
	if err != nil {
		return err
	}
	type legacyRow struct {
		id, projectID, runID, stepID, sessionID, kind, actor, refID, decision string
	}
	var list []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.projectID, &r.runID, &r.stepID, &r.sessionID, &r.kind, &r.actor, &r.refID, &r.decision); err != nil {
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
			SessionID: item.sessionID, Kind: item.kind, Actor: item.actor, RefID: item.refID, Decision: item.decision,
		})
		if e.ID == item.id && e.ProjectID == item.projectID && e.RunID == item.runID && e.StepID == item.stepID &&
			e.SessionID == item.sessionID && e.Kind == item.kind && e.Actor == item.actor &&
			e.RefID == item.refID && e.Decision == item.decision {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE telemetry_events SET id=?,project_id=?,run_id=?,step_id=?,session_id=?,kind=?,actor=?,ref_id=?,decision=? WHERE id=?`,
			e.ID, e.ProjectID, e.RunID, e.StepID, e.SessionID, e.Kind, e.Actor, e.RefID, e.Decision, item.id); err != nil {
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
