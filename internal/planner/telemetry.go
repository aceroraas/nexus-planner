package planner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	TelemetryRetentionDays   = 365
	TelemetryMaxLearningRows = 50000
	TelemetryMaxSecurityRows = 50000
)

var ErrTelemetryDisabled = errors.New("telemetría apagada")

// ErrLearningBarrier is returned when a write would resurrect data wiped by
// Vaciar aprendizaje or was rejected by the atomic learning barrier.
var ErrLearningBarrier = errors.New("aprendizaje vaciado durante la operación")

// ErrPermissionClaimed is returned when another caller already answered a
// permission request.
var ErrPermissionClaimed = errors.New("el permiso ya fue respondido")

// TelemetryState is the public view of the global telemetry switch. Explicit
// is empty when no preference was saved and the default derives from whether a
// Jev key is configured.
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

type TelemetryStepAttempt struct {
	ID               string
	RunID            string
	StepID           string
	ProjectID        string
	PlanID           string
	Attempt          int
	Status           string
	ModelUsed        string
	InputTokens      int
	CacheReadTokens  int
	CacheWriteTokens int
	OutputTokens     int
	ReasoningTokens  int
	CostUSD          float64
	DurationMS       int
	HumanWaitMS      int
	PermissionWaitMS int
	StartedAt        *time.Time
	FinishedAt       *time.Time
	CreatedAt        time.Time
}

type TelemetryEvent struct {
	ID         string
	ProjectID  string
	RunID      string
	StepID     string
	SessionID  string
	Kind       string
	Actor      string
	RefID      string
	Decision   string
	WaitMS     int
	CreatedAt  time.Time
	ResolvedAt *time.Time
}

type LearningDecision struct {
	DecisionID           string            `json:"decision_id"`
	Type                 string            `json:"type"`
	ProjectID            string            `json:"project_id,omitempty"`
	RunID                string            `json:"source_run_id,omitempty"`
	StepID               string            `json:"source_step_id,omitempty"`
	PlanID               string            `json:"source_plan_id,omitempty"`
	Mode                 string            `json:"mode,omitempty"`
	Question             string            `json:"question,omitempty"`
	Options              map[string]string `json:"options,omitempty"`
	Choice               string            `json:"choice,omitempty"`
	Risk                 string            `json:"risk,omitempty"`
	Action               string            `json:"action,omitempty"`
	Probability          float64           `json:"probability"`
	Threshold            float64           `json:"threshold"`
	ThresholdMet         bool              `json:"threshold_met"`
	Applied              bool              `json:"applied"`
	Allowlisted          bool              `json:"allowlisted,omitempty"`
	Destructive          bool              `json:"destructive,omitempty"`
	AutoApproved         bool              `json:"auto_approved,omitempty"`
	Fallback             bool              `json:"fallback"`
	FallbackReason       string            `json:"fallback_reason,omitempty"`
	SkippedReason        string            `json:"skipped_reason,omitempty"`
	CostUSD              float64           `json:"cost_usd,omitempty"`
	LatencyMS            int               `json:"latency_ms,omitempty"`
	CacheReadTokens      int               `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens     int               `json:"cache_write_tokens,omitempty"`
	Outcome              string            `json:"outcome,omitempty"`
	OutcomeSource        string            `json:"outcome_source,omitempty"`
	OutcomeNote          string            `json:"outcome_note,omitempty"`
	Damaging             bool              `json:"damaging,omitempty"`
	HumanDecision        string            `json:"human_decision,omitempty"`
	RetryOutcome         string            `json:"retry_outcome,omitempty"`
	LabeledAt            *time.Time        `json:"labeled_at,omitempty"`
	CreatedAt            time.Time         `json:"created_at"`
	Attempt              int               `json:"source_attempt,omitempty"`
	StepInputTokens      int               `json:"step_input_tokens,omitempty"`
	StepCacheReadTokens  int               `json:"step_cache_read_tokens,omitempty"`
	StepCacheWriteTokens int               `json:"step_cache_write_tokens,omitempty"`
	StepOutputTokens     int               `json:"step_output_tokens,omitempty"`
	StepReasoningTokens  int               `json:"step_reasoning_tokens,omitempty"`
	StepCostUSD          float64           `json:"step_cost_usd,omitempty"`
	StepDurationMS       int               `json:"step_duration_ms,omitempty"`
	HumanWaitMS          int               `json:"human_wait_ms,omitempty"`
	PermissionWaitMS     int               `json:"permission_wait_ms,omitempty"`
}

type CalibrationBucketAggregate struct {
	ProjectID               string
	DecisionType            string
	Bucket                  string
	Total                   int
	Labeled                 int
	Hits                    int
	FalsePositives          int
	FalseNegatives          int
	HumanGateHits           int
	DamagingFalsePositives  int
	DestructiveAutoApproved int
	Inconclusive            int
	Unlabeled               int
	Fallbacks               int
	CostUSD                 float64
	LatencySumMS            int
	LatencyCount            int
	NearThreshold           int
	NearThresholdLabeled    int
	LowTotal                int
	LowLabeled              int
	LowNearThresholdLabeled int
	LowFalsePositives       int
	LowDamagingFP           int
}

type CalibrationFallbackAggregate struct {
	ProjectID    string
	DecisionType string
	Reason       string
	Count        int
}

type CalibrationBaseline struct {
	ProjectID        string
	RunsTotal        int
	RunsCompleted    int
	RunsFailed       int
	RunsCanceled     int
	StepsTotal       int
	StepsCompleted   int
	StepsFailed      int
	InputTokens      int
	CacheReadTokens  int
	CacheWriteTokens int
	OutputTokens     int
	ReasoningTokens  int
	CostUSD          float64
	DurationSumMS    int
	DurationCount    int
}

type CalibrationData struct {
	ProjectID   string
	Telemetry   TelemetryState
	Aggregates  []CalibrationBucketAggregate
	Fallbacks   []CalibrationFallbackAggregate
	Baseline    *CalibrationBaseline
	LastPurgeAt *time.Time
}

var telemetryBucketLabels = []string{"<0.70", "0.70-0.85", "0.85-0.90", "0.90-0.95", "0.95-0.99", "0.99+"}

func TelemetryBucket(probability float64) string {
	switch {
	case probability < 0.70:
		return telemetryBucketLabels[0]
	case probability < 0.85:
		return telemetryBucketLabels[1]
	case probability < 0.90:
		return telemetryBucketLabels[2]
	case probability < 0.95:
		return telemetryBucketLabels[3]
	case probability < 0.99:
		return telemetryBucketLabels[4]
	default:
		return telemetryBucketLabels[5]
	}
}

func boolFromSetting(v string) bool {
	return strings.TrimSpace(v) == "on" || strings.TrimSpace(v) == "true" || strings.TrimSpace(v) == "1"
}

func (s *Store) jevKeyConfigured(ctx context.Context) bool {
	cfg, err := s.GetJevConfig(ctx)
	return err == nil && strings.TrimSpace(cfg.KeyEnc) != ""
}

// TelemetryState computes the effective switch, persists a fresh window when
// collection transitions from off to on, and returns counts of stored layers.
func (s *Store) TelemetryState(ctx context.Context) (TelemetryState, error) {
	s.telemetryMu.Lock()
	defer s.telemetryMu.Unlock()
	return s.telemetryStateLocked(ctx)
}

func (s *Store) telemetryStateLocked(ctx context.Context) (TelemetryState, error) {
	explicit := strings.TrimSpace(s.Setting(ctx, "telemetry_enabled", ""))
	derived := s.jevKeyConfigured(ctx)
	effective := derived
	if explicit == "on" {
		effective = true
	} else if explicit == "off" {
		effective = false
	}
	lastActive := strings.TrimSpace(s.Setting(ctx, "telemetry_active", ""))
	active := "off"
	if effective {
		active = "on"
	}
	if active != lastActive {
		_ = s.SetSetting(ctx, "telemetry_active", active)
	}
	var windowStart *time.Time
	if raw := strings.TrimSpace(s.Setting(ctx, "telemetry_window_start", "")); raw != "" {
		t := parseStamp(raw)
		windowStart = &t
	}
	var lastPurge *time.Time
	if raw := strings.TrimSpace(s.Setting(ctx, "telemetry_last_purge_at", "")); raw != "" {
		t := parseStamp(raw)
		lastPurge = &t
	}
	retentionDays := TelemetryRetentionDays
	if raw := strings.TrimSpace(s.Setting(ctx, "telemetry_retention_days", "")); raw != "" {
		var days int
		if _, err := fmt.Sscanf(raw, "%d", &days); err == nil && days > 0 && days <= 3650 {
			retentionDays = days
		}
	}
	state := TelemetryState{
		Enabled: effective, Explicit: explicit, DerivedFromJev: derived,
		WindowStart: windowStart, RetentionDays: retentionDays, MaxLearningRows: TelemetryMaxLearningRows, LastPurgeAt: lastPurge,
	}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM telemetry_step_attempts`).Scan(&state.SimpleRecords)
	var events int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM telemetry_events`).Scan(&events)
	state.SimpleRecords += events
	var legacyAudits int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM assistant_permission_audits`).Scan(&legacyAudits)
	state.SimpleRecords += legacyAudits
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jev_learning_outcomes`).Scan(&state.LearnedOutcomes)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_permission_audits`).Scan(&state.SecurityRecords)
	return state, nil
}

func (s *Store) TelemetryEnabled(ctx context.Context) bool {
	state, err := s.TelemetryState(ctx)
	return err == nil && state.Enabled
}

// SetTelemetryPreference stores an explicit user choice. Turning it on from an
// effective off state starts a new clean window.
func (s *Store) SetTelemetryPreference(ctx context.Context, enabled bool) (TelemetryState, error) {
	s.telemetryMu.Lock()
	defer s.telemetryMu.Unlock()
	previous := strings.TrimSpace(s.Setting(ctx, "telemetry_enabled", ""))
	wasEffective := previous == "on" || (previous != "off" && s.jevKeyConfigured(ctx))
	value := "off"
	if enabled {
		value = "on"
	}
	if err := s.SetSetting(ctx, "telemetry_enabled", value); err != nil {
		return TelemetryState{}, err
	}
	if enabled && !wasEffective {
		// Only an explicit off->on decision opens a clean window. Merely
		// confirming the derived default from a Jev key must not discard
		// calibration already collected before this switch existed.
		_ = s.SetSetting(ctx, "telemetry_window_start", stamp(now()))
		s.resetCalibrationWindow(ctx)
	}
	return s.telemetryStateLocked(ctx)
}

func (s *Store) resetCalibrationWindow(ctx context.Context) {
	for _, table := range []string{
		"jev_calibration_aggregates", "jev_calibration_fallbacks",
		"jev_calibration_baseline", "jev_calibration_baseline_seen",
	} {
		_, _ = s.db.ExecContext(ctx, "DELETE FROM "+table)
	}
}

func (s *Store) telemetryWindowStart(ctx context.Context) *time.Time {
	raw := strings.TrimSpace(s.Setting(ctx, "telemetry_window_start", ""))
	if raw == "" {
		return nil
	}
	t := parseStamp(raw)
	if t.IsZero() {
		return nil
	}
	return &t
}

func telemetryWindowStartTx(ctx context.Context, tx *sql.Tx) *time.Time {
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key='telemetry_window_start'`).Scan(&raw); err != nil {
		return nil
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	t := parseStamp(raw)
	if t.IsZero() {
		return nil
	}
	return &t
}

type telemetryRowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

const (
	settingLearningEpoch     = "jev_learning_epoch"
	settingLearningClearedAt = "jev_learning_cleared_at"
)

// LearningEpoch returns the monotonic generation bumped by Vaciar aprendizaje.
// Callers that may outlive a wipe (backfills, long operations) use it as a
// barrier instead of trusting their in-memory snapshot.
func (s *Store) LearningEpoch(ctx context.Context) (int64, error) {
	raw := strings.TrimSpace(s.Setting(ctx, settingLearningEpoch, ""))
	var epoch int64
	if raw != "" {
		_, _ = fmt.Sscanf(raw, "%d", &epoch)
	}
	return epoch, nil
}

func learningClearTime(ctx context.Context, q telemetryRowQuerier) time.Time {
	var raw string
	if err := q.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key=?`, settingLearningClearedAt).Scan(&raw); err != nil {
		return time.Time{}
	}
	return parseStamp(strings.TrimSpace(raw))
}

func staleForLearningClear(clear, at time.Time) bool {
	return !clear.IsZero() && !at.IsZero() && !at.After(clear)
}

func (s *Store) learningSnapshotStale(ctx context.Context, at time.Time) bool {
	if at.IsZero() {
		return false
	}
	var raw string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key=?`, settingLearningClearedAt).Scan(&raw); err != nil {
		return false
	}
	return staleForLearningClear(parseStamp(strings.TrimSpace(raw)), at)
}

func learningRunStaleTx(ctx context.Context, tx *sql.Tx, runID string) (bool, error) {
	clear := learningClearTime(ctx, tx)
	if clear.IsZero() {
		return false, nil
	}
	var raw sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT started_at FROM runs WHERE id=?`, runID).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return staleForLearningClear(clear, parseStamp(strings.TrimSpace(raw.String))), nil
}

func (s *Store) SetTelemetryRetention(ctx context.Context, days int) error {
	if days <= 0 || days > 3650 {
		return fmt.Errorf("retención inválida: usá 1-3650 días")
	}
	return s.SetSetting(ctx, "telemetry_retention_days", fmt.Sprintf("%d", days))
}

// ClearTelemetryRecords deletes simple records only. Learned outcomes,
// calibration aggregates and the security audit stay intact.
func (s *Store) ClearTelemetryRecords(ctx context.Context) (int64, error) {
	var total int64
	for _, table := range []string{"telemetry_step_attempts", "telemetry_events", "telemetry_plan_reviews", "assistant_permission_audits"} {
		res, err := s.db.ExecContext(ctx, "DELETE FROM "+table)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

// ClearLearning is the manual "Vaciar aprendizaje" action: it deletes the
// learned outcomes, calibration aggregates, baseline and security audit, and
// clears outcome labels embedded in existing run steps.
func (s *Store) ClearLearning(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Bump the learning epoch and record the barrier time inside the same
	// transaction as the wipe. Every later write that comes from a run,
	// snapshot, review or backfill started before this barrier is rejected.
	var epoch int64
	var epochRaw string
	if err := tx.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key='jev_learning_epoch'`).Scan(&epochRaw); err == nil {
		_, _ = fmt.Sscanf(strings.TrimSpace(epochRaw), "%d", &epoch)
	}
	barrier := now()
	var prevBarrierRaw string
	if err := tx.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key='jev_learning_cleared_at'`).Scan(&prevBarrierRaw); err == nil {
		prev := parseStamp(strings.TrimSpace(prevBarrierRaw))
		if !prev.IsZero() && !barrier.After(prev) {
			barrier = prev.Add(time.Nanosecond)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES('jev_learning_epoch',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, fmt.Sprintf("%d", epoch+1)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES('jev_learning_cleared_at',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, stamp(barrier)); err != nil {
		return err
	}
	tables := []string{
		"jev_learning_compacted", "jev_learning_outcomes", "jev_calibration_aggregates", "jev_calibration_fallbacks",
		"jev_calibration_baseline", "jev_calibration_baseline_seen",
		"telemetry_step_attempts", "telemetry_events", "telemetry_plan_reviews",
	}
	for _, table := range tables {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return err
		}
	}
	if err := clearPermissionAuditsPreservingActiveClaims(ctx, tx); err != nil {
		return err
	}
	// Also erase the Jev records embedded in runs/steps so a later relabel or
	// RecordRunLearning cannot resurrect the wiped learning layer.
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET jev_analysis=''`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE run_steps SET jev_decision='', jev_routing='', jev_permissions='[]'`); err != nil {
		return err
	}
	return tx.Commit()
}

type TelemetryPurgeResult struct {
	StepAttempts     int64
	Events           int64
	PlanReviews      int64
	AssistantAudits  int64
	SecurityAudits   int64
	PermissionClaims int64
	OldLearning      int64
	OldBaselineSeen  int64
	CappedLearning   int64
	CappedSecurity   int64
}

// PurgeOldTelemetry applies the 365-day retention policy. Simple records and
// old detail rows are deleted; cumulative calibration aggregates and compacted
// learning never become empty.
func (s *Store) PurgeOldTelemetry(ctx context.Context, nowTime time.Time) (TelemetryPurgeResult, error) {
	if nowTime.IsZero() {
		nowTime = now()
	}
	retentionDays := TelemetryRetentionDays
	var configuredDays int
	if _, err := fmt.Sscanf(s.Setting(ctx, "telemetry_retention_days", ""), "%d", &configuredDays); err == nil && configuredDays > 0 && configuredDays <= 3650 {
		retentionDays = configuredDays
	}
	cutoff := nowTime.Add(-time.Duration(retentionDays) * 24 * time.Hour)
	var out TelemetryPurgeResult
	run := func(table, col string) (int64, error) {
		res, err := s.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+col+" < ?", stamp(cutoff))
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		return n, nil
	}
	var err error
	if out.StepAttempts, err = run("telemetry_step_attempts", "created_at"); err != nil {
		return out, err
	}
	if out.Events, err = run("telemetry_events", "created_at"); err != nil {
		return out, err
	}
	if out.PlanReviews, err = run("telemetry_plan_reviews", "created_at"); err != nil {
		return out, err
	}
	if out.AssistantAudits, err = run("assistant_permission_audits", "created_at"); err != nil {
		return out, err
	}
	if out.SecurityAudits, err = run("security_permission_audits", "created_at"); err != nil {
		return out, err
	}
	if out.PermissionClaims, err = run("permission_reply_claims", "claimed_at"); err != nil {
		return out, err
	}
	// Compact old learned details into the maintained aggregates and keep a
	// stable tombstone so a late relabel cannot double-count them.
	var oldIDs []string
	if orows, qerr := s.db.QueryContext(ctx, `SELECT decision_id FROM jev_learning_outcomes WHERE created_at < ?`, stamp(cutoff)); qerr == nil {
		for orows.Next() {
			var id string
			if orows.Scan(&id) == nil {
				oldIDs = append(oldIDs, id)
			}
		}
		orows.Close()
	}
	for _, id := range oldIDs {
		_, _ = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO jev_learning_compacted(decision_id,compacted_at) VALUES(?,?)`, id, stamp(nowTime))
		if res, derr := s.db.ExecContext(ctx, `DELETE FROM jev_learning_outcomes WHERE decision_id=?`, id); derr == nil {
			n, _ := res.RowsAffected()
			out.OldLearning += n
		}
	}
	if out.OldBaselineSeen, err = run("jev_calibration_baseline_seen", "created_at"); err != nil {
		return out, err
	}
	var learningCount int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jev_learning_outcomes`).Scan(&learningCount); err == nil && learningCount > TelemetryMaxLearningRows {
		excess := learningCount - TelemetryMaxLearningRows
		rows, qerr := s.db.QueryContext(ctx, `SELECT decision_id FROM jev_learning_outcomes ORDER BY created_at ASC LIMIT ?`, excess)
		if qerr == nil {
			var ids []string
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					ids = append(ids, id)
				}
			}
			rows.Close()
			for _, id := range ids {
				_, _ = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO jev_learning_compacted(decision_id,compacted_at) VALUES(?,?)`, id, stamp(nowTime))
				if res, derr := s.db.ExecContext(ctx, `DELETE FROM jev_learning_outcomes WHERE decision_id=?`, id); derr == nil {
					n, _ := res.RowsAffected()
					out.CappedLearning += n
				}
			}
		}
	}
	for _, table := range []string{"security_permission_audits", "assistant_permission_audits"} {
		var count int
		if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err == nil && count > TelemetryMaxSecurityRows {
			excess := count - TelemetryMaxSecurityRows
			orderCol := "created_at"
			res, derr := s.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE rowid IN (SELECT rowid FROM "+table+" ORDER BY "+orderCol+" ASC LIMIT ?)", excess)
			if derr != nil {
				return out, derr
			}
			n, _ := res.RowsAffected()
			out.CappedSecurity += n
		}
	}
	if err := s.SetSetting(ctx, "telemetry_last_purge_at", stamp(nowTime)); err != nil {
		return out, err
	}
	return out, nil
}

func sanitizeTelemetryEvent(e TelemetryEvent) TelemetryEvent {
	e.ID = RedactJevText(e.ID)
	e.ProjectID = RedactJevText(e.ProjectID)
	e.RunID = RedactJevText(e.RunID)
	e.StepID = RedactJevText(e.StepID)
	e.SessionID = RedactJevText(e.SessionID)
	e.Kind = RedactJevText(e.Kind)
	e.Actor = RedactJevText(e.Actor)
	e.RefID = RedactJevText(e.RefID)
	e.Decision = RedactJevText(e.Decision)
	return e
}

func (s *Store) RecordStepAttempt(ctx context.Context, a TelemetryStepAttempt) error {
	if a.ID == "" {
		a.ID = newID()
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = now()
	}
	a.ID = RedactJevText(a.ID)
	a.RunID = RedactJevText(a.RunID)
	a.StepID = RedactJevText(a.StepID)
	a.ProjectID = RedactJevText(a.ProjectID)
	a.PlanID = RedactJevText(a.PlanID)
	a.Status = RedactJevText(a.Status)
	a.ModelUsed = RedactJevText(a.ModelUsed)
	var started, finished any
	if a.StartedAt != nil {
		started = stamp(*a.StartedAt)
	}
	if a.FinishedAt != nil {
		finished = stamp(*a.FinishedAt)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO telemetry_step_attempts(id,run_id,step_id,project_id,plan_id,attempt,status,model_used,input_tokens,cache_read_tokens,cache_write_tokens,output_tokens,reasoning_tokens,cost_usd,duration_ms,human_wait_ms,permission_wait_ms,started_at,finished_at,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.RunID, a.StepID, a.ProjectID, a.PlanID, a.Attempt, a.Status, a.ModelUsed,
		a.InputTokens, a.CacheReadTokens, a.CacheWriteTokens, a.OutputTokens, a.ReasoningTokens,
		a.CostUSD, a.DurationMS, a.HumanWaitMS, a.PermissionWaitMS, started, finished, stamp(a.CreatedAt))
	return err
}

func (s *Store) StepAttempts(ctx context.Context, runID string) ([]TelemetryStepAttempt, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,run_id,step_id,project_id,plan_id,attempt,status,model_used,input_tokens,cache_read_tokens,cache_write_tokens,output_tokens,reasoning_tokens,cost_usd,duration_ms,human_wait_ms,permission_wait_ms,started_at,finished_at,created_at FROM telemetry_step_attempts WHERE run_id=? ORDER BY step_id,attempt`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TelemetryStepAttempt
	for rows.Next() {
		var a TelemetryStepAttempt
		var started, finished sql.NullString
		var created string
		if err := rows.Scan(&a.ID, &a.RunID, &a.StepID, &a.ProjectID, &a.PlanID, &a.Attempt, &a.Status, &a.ModelUsed, &a.InputTokens, &a.CacheReadTokens, &a.CacheWriteTokens, &a.OutputTokens, &a.ReasoningTokens, &a.CostUSD, &a.DurationMS, &a.HumanWaitMS, &a.PermissionWaitMS, &started, &finished, &created); err != nil {
			return nil, err
		}
		a.ModelUsed = RedactJevText(a.ModelUsed)
		a.StartedAt = parseStampPtr(started)
		a.FinishedAt = parseStampPtr(finished)
		a.CreatedAt = parseStamp(created)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) RecordTelemetryEvent(ctx context.Context, e TelemetryEvent) error {
	if e.ID == "" {
		e.ID = newID()
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = now()
	}
	e = sanitizeTelemetryEvent(e)
	var resolved any
	if e.ResolvedAt != nil {
		resolved = stamp(*e.ResolvedAt)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO telemetry_events(id,project_id,run_id,step_id,session_id,kind,actor,ref_id,decision,wait_ms,created_at,resolved_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, e.ProjectID, e.RunID, e.StepID, e.SessionID, e.Kind, e.Actor, e.RefID, e.Decision, e.WaitMS, stamp(e.CreatedAt), resolved)
	return err
}

// OpenTelemetryEventID inserts a pending event and returns its id.
func (s *Store) OpenTelemetryEventID(ctx context.Context, e TelemetryEvent) (string, error) {
	if e.ID == "" {
		e.ID = newID()
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = now()
	}
	e = sanitizeTelemetryEvent(e)
	_, err := s.db.ExecContext(ctx, `INSERT INTO telemetry_events(id,project_id,run_id,step_id,session_id,kind,actor,ref_id,decision,wait_ms,created_at,resolved_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,NULL)`,
		e.ID, e.ProjectID, e.RunID, e.StepID, e.SessionID, e.Kind, e.Actor, e.RefID, e.Decision, 0, stamp(e.CreatedAt))
	return e.ID, err
}

func (s *Store) ResolveTelemetryEventID(ctx context.Context, id, actor, decision string, resolvedAt time.Time, waitMS int) error {
	if id == "" {
		return nil
	}
	actor, decision = RedactJevText(actor), RedactJevText(decision)
	_, err := s.db.ExecContext(ctx, `UPDATE telemetry_events SET actor=?, decision=?, wait_ms=?, resolved_at=? WHERE id=? AND resolved_at IS NULL`,
		actor, decision, waitMS, stamp(resolvedAt), id)
	return err
}

// TelemetryEventWaitMS returns the resolved wait for one permission event, or
// the elapsed time since it opened when still unresolved. This keeps waits free
// from the 2s polling-tick error after the human already replied.
func (s *Store) TelemetryEventWaitMS(ctx context.Context, id string) int {
	if strings.TrimSpace(id) == "" {
		return 0
	}
	var wait int
	var created string
	var resolved sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT wait_ms,created_at,resolved_at FROM telemetry_events WHERE id=?`, id).Scan(&wait, &created, &resolved); err != nil {
		return 0
	}
	if resolved.Valid && resolved.String != "" {
		if wait < 0 {
			return 0
		}
		return wait
	}
	ms := int(now().Sub(parseStamp(created)).Milliseconds())
	if ms < 0 {
		return 0
	}
	return ms
}

// ResolveOpenTelemetryEvent closes the latest open permission event matching a
// run or assistant session.
func (s *Store) ResolveOpenTelemetryEvent(ctx context.Context, runID, sessionID, refID, actor, decision string) error {
	query := `SELECT id,created_at FROM telemetry_events WHERE kind='permission' AND ref_id=? AND resolved_at IS NULL`
	args := []any{refID}
	if strings.TrimSpace(runID) != "" {
		query += ` AND run_id=?`
		args = append(args, runID)
	} else if strings.TrimSpace(sessionID) != "" {
		query += ` AND session_id=?`
		args = append(args, sessionID)
	}
	query += ` ORDER BY created_at DESC LIMIT 1`
	var id, created string
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&id, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	resolved := now()
	wait := int(resolved.Sub(parseStamp(created)).Milliseconds())
	if wait < 0 {
		wait = 0
	}
	return s.ResolveTelemetryEventID(ctx, id, actor, decision, resolved, wait)
}

type securityPermissionRecord struct {
	ID            string     `json:"id,omitempty"`
	RequestID     string     `json:"request_id"`
	SessionID     string     `json:"session_id,omitempty"`
	Risk          string     `json:"risk,omitempty"`
	Probability   float64    `json:"probability,omitempty"`
	Allowlisted   bool       `json:"allowlisted"`
	Destructive   bool       `json:"destructive"`
	AutoApproved  bool       `json:"auto_approved"`
	HumanDecision string     `json:"human_decision,omitempty"`
	ResolvedAt    *time.Time `json:"resolved_at,omitempty"`
	WaitMS        int        `json:"wait_ms,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

func securityPermissionMinimal(rec JevPermissionDecision) securityPermissionRecord {
	rec = sanitizePermissionDecision(rec)
	out := securityPermissionRecord{
		ID: rec.ID, RequestID: rec.RequestID, SessionID: rec.SessionID,
		Risk: rec.Risk, Probability: rec.Probability,
		Allowlisted: rec.Allowlisted, Destructive: rec.Destructive, AutoApproved: rec.AutoApproved,
		HumanDecision: rec.HumanDecision, ResolvedAt: rec.ResolvedAt, WaitMS: rec.WaitMS,
		CreatedAt: rec.CreatedAt,
	}
	if out.CreatedAt.IsZero() {
		out.CreatedAt = now()
	}
	return out
}

func encodeSecurityPermission(rec JevPermissionDecision) ([]byte, error) {
	return json.Marshal(securityPermissionMinimal(rec))
}

// SaveSecurityPermissionAudit stores the minimal security audit layer (never
// deleted by clear telemetry; deleted only by Vaciar aprendizaje). The barrier
// check and insert happen in one transaction so stale snapshots cannot
// resurrect rows, and callers that auto-approve must fail closed when this
// persistence fails.
func (s *Store) SaveSecurityPermissionAudit(ctx context.Context, rec JevPermissionDecision, runID, stepID, projectID string) error {
	if rec.ID == "" {
		rec.ID = newID()
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now()
	}
	rec = sanitizePermissionDecision(rec)
	projectID, runID, stepID = RedactJevText(projectID), RedactJevText(runID), RedactJevText(stepID)
	raw, err := encodeSecurityPermission(rec)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if staleForLearningClear(learningClearTime(ctx, tx), rec.CreatedAt) {
		// Allow updating an existing row that ClearLearning intentionally
		// preserved for an active reply claim (e.g. rollback after a failed
		// reply); never resurrect a deleted row.
		var existing string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM security_permission_audits WHERE id=?`, rec.ID).Scan(&existing); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: auditoría de seguridad rechazada", ErrLearningBarrier)
			}
			return err
		}
	}
	id := rec.ID
	created := rec.CreatedAt
	if _, err := tx.ExecContext(ctx, `INSERT INTO security_permission_audits(id,project_id,run_id,step_id,session_id,request_id,record,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, run_id=excluded.run_id, step_id=excluded.step_id, session_id=excluded.session_id, request_id=excluded.request_id, record=excluded.record, updated_at=excluded.updated_at`,
		id, projectID, runID, stepID, rec.SessionID, rec.RequestID, string(raw), stamp(created), stamp(now())); err != nil {
		return err
	}
	return tx.Commit()
}

// permissionRollbackBlockedTx reports whether another actor owns or already
// completed the reply claim. A rollback must never touch a permission that a
// takeover answered while the original caller was still in flight.
func permissionRollbackBlockedTx(ctx context.Context, tx *sql.Tx, sessionID, requestID, claimOwner string) (bool, error) {
	claimOwner = strings.TrimSpace(claimOwner)
	requestID = strings.TrimSpace(requestID)
	if claimOwner == "" || requestID == "" {
		return false, nil
	}
	var owner string
	var active int
	err := tx.QueryRowContext(ctx, `SELECT owner,active FROM permission_reply_claims WHERE claim_key=?`,
		permissionClaimKey(sessionID, requestID)).Scan(&owner, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if active == 0 {
		return true, nil
	}
	return owner != claimOwner, nil
}

// RollbackPermissionAutoApproval clears an auto-approval only if it is still
// unresolved in both the security audit and the embedded run step. A human
// takeover that already resolved the permission is never overwritten, and a
// missing row (learning barrier) is never resurrected. It returns whether the
// security layer changed and whether the embedded step changed.
func (s *Store) RollbackPermissionAutoApproval(ctx context.Context, record JevPermissionDecision, runID, stepID, sessionID, requestID, claimOwner string) (bool, bool, error) {
	if strings.TrimSpace(record.ID) == "" {
		return false, false, nil
	}
	record = sanitizePermissionDecision(record)
	record.AutoApproved = false
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, false, err
	}
	defer func() { _ = tx.Rollback() }()
	blocked, err := permissionRollbackBlockedTx(ctx, tx, sessionID, requestID, claimOwner)
	if err != nil {
		return false, false, err
	}
	if blocked {
		return false, false, nil
	}
	secChanged := false
	var raw, human string
	var resolved sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT record,human_decision,resolved_at FROM security_permission_audits WHERE id=?`, record.ID).
		Scan(&raw, &human, &resolved)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// The learning barrier already removed the security row: never
		// resurrect it, but still clear any unresolved embedded step record.
	case err != nil:
		return false, false, err
	case strings.TrimSpace(human) != "" || (resolved.Valid && strings.TrimSpace(resolved.String) != ""):
		return false, false, nil
	default:
		var cur JevPermissionDecision
		if json.Unmarshal([]byte(raw), &cur) != nil || cur.HumanDecision != "" || cur.ResolvedAt != nil || !cur.AutoApproved {
			return false, false, nil
		}
		cur.AutoApproved = false
		if record.SkippedReason != "" {
			cur.SkippedReason = record.SkippedReason
		}
		if record.Fallback {
			cur.Fallback = true
			cur.FallbackReason = record.FallbackReason
		}
		nextRaw, err := encodeSecurityPermission(cur)
		if err != nil {
			return false, false, err
		}
		res, err := tx.ExecContext(ctx, `UPDATE security_permission_audits SET record=?, updated_at=?
			WHERE id=? AND human_decision='' AND resolved_at IS NULL`,
			string(nextRaw), stamp(now()), record.ID)
		if err != nil {
			return false, false, err
		}
		n, _ := res.RowsAffected()
		secChanged = n > 0
	}
	stepChanged := false
	if strings.TrimSpace(stepID) != "" && (strings.TrimSpace(record.ID) != "" || strings.TrimSpace(record.RequestID) != "") {
		query := `SELECT jev_permissions FROM run_steps WHERE id=?`
		args := []any{stepID}
		if strings.TrimSpace(runID) != "" {
			query += ` AND run_id=?`
			args = append(args, runID)
		}
		var permsRaw string
		if err := tx.QueryRowContext(ctx, query, args...).Scan(&permsRaw); err == nil && strings.TrimSpace(permsRaw) != "" && permsRaw != "null" && permsRaw != "[]" {
			var perms []JevPermissionDecision
			if json.Unmarshal([]byte(permsRaw), &perms) == nil {
				changed := false
				for i := range perms {
					p := &perms[i]
					if !((record.ID != "" && p.ID == record.ID) || (record.RequestID != "" && p.RequestID == record.RequestID)) {
						continue
					}
					if !p.AutoApproved || p.HumanDecision != "" || p.ResolvedAt != nil {
						continue
					}
					p.AutoApproved = false
					if record.SkippedReason != "" {
						p.SkippedReason = record.SkippedReason
					}
					if record.Fallback {
						p.Fallback = true
						p.FallbackReason = record.FallbackReason
					}
					changed = true
				}
				if changed {
					rawPerms, err := json.Marshal(perms)
					if err != nil {
						return false, false, err
					}
					update := `UPDATE run_steps SET jev_permissions=? WHERE id=?`
					updateArgs := []any{string(rawPerms), stepID}
					if strings.TrimSpace(runID) != "" {
						update += ` AND run_id=?`
						updateArgs = append(updateArgs, runID)
					}
					if _, err := tx.ExecContext(ctx, update, updateArgs...); err != nil {
						return false, false, err
					}
					stepChanged = true
				}
			}
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, false, err
	}
	return secChanged, stepChanged, nil
}

// RollbackAssistantPermissionAutoApproval is the equivalent of
// RollbackPermissionAutoApproval for the global assistant audit tables. It
// updates the security row and assistant row atomically only while both are
// still unresolved and no takeover claim exists.
func (s *Store) RollbackAssistantPermissionAutoApproval(ctx context.Context, record JevPermissionDecision, sessionID, requestID, claimOwner string) (bool, error) {
	if strings.TrimSpace(record.ID) == "" {
		return false, nil
	}
	record = sanitizePermissionDecision(record)
	record.AutoApproved = false
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	blocked, err := permissionRollbackBlockedTx(ctx, tx, sessionID, requestID, claimOwner)
	if err != nil {
		return false, err
	}
	if blocked {
		return false, nil
	}
	changed := false
	// Security row: skip when absent (learning barrier), never resurrect.
	var secRaw, secHuman string
	var secResolved sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT record,human_decision,resolved_at FROM security_permission_audits WHERE id=?`, record.ID).
		Scan(&secRaw, &secHuman, &secResolved)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return false, err
	case strings.TrimSpace(secHuman) != "" || (secResolved.Valid && strings.TrimSpace(secResolved.String) != ""):
		return false, nil
	default:
		var sec JevPermissionDecision
		if json.Unmarshal([]byte(secRaw), &sec) != nil || sec.HumanDecision != "" || sec.ResolvedAt != nil || !sec.AutoApproved {
			return false, nil
		}
		sec.AutoApproved = false
		if record.SkippedReason != "" {
			sec.SkippedReason = record.SkippedReason
		}
		if record.Fallback {
			sec.Fallback = true
			sec.FallbackReason = record.FallbackReason
		}
		raw, err := encodeSecurityPermission(sec)
		if err != nil {
			return false, err
		}
		res, err := tx.ExecContext(ctx, `UPDATE security_permission_audits SET record=?, updated_at=?
			WHERE id=? AND human_decision='' AND resolved_at IS NULL`, string(raw), stamp(now()), record.ID)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			changed = true
		}
	}
	var raw string
	err = tx.QueryRowContext(ctx, `SELECT record FROM assistant_permission_audits WHERE id=?`, record.ID).Scan(&raw)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return false, err
	default:
		var cur JevPermissionDecision
		if json.Unmarshal([]byte(raw), &cur) == nil && cur.HumanDecision == "" && cur.ResolvedAt == nil && cur.AutoApproved {
			cur.AutoApproved = false
			if record.SkippedReason != "" {
				cur.SkippedReason = record.SkippedReason
			}
			if record.Fallback {
				cur.Fallback = true
				cur.FallbackReason = record.FallbackReason
			}
			cur = sanitizePermissionDecision(cur)
			updated, err := json.Marshal(cur)
			if err != nil {
				return false, err
			}
			res, err := tx.ExecContext(ctx, `UPDATE assistant_permission_audits SET record=? WHERE id=?`, string(updated), record.ID)
			if err != nil {
				return false, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				changed = true
			}
		}
	}
	if !changed {
		return false, nil
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func permissionClaimKey(sessionID, requestID string) string {
	return strings.TrimSpace(sessionID) + "/" + strings.TrimSpace(requestID)
}

// PermissionClaimTTL bounds an in-flight reply claim. A completed claim stays
// active=0 forever to block duplicate replies; an active claim older than this
// can be taken over (e.g. after a crash that left the permission pending).
var PermissionClaimTTL = 15 * time.Second

// PermissionReplyTimeout bounds the external reply call. It must stay below
// PermissionClaimTTL so a claim renewed immediately before replying covers the
// whole reply and no takeover can interleave (the TOCTOU window).
var PermissionReplyTimeout = 5 * time.Second

// NewPermissionClaimOwner returns a unique owner token for one claim attempt.
// Callers must re-check ownership with this token immediately before replying
// so an expired claim taken over by another caller cannot reply twice.
func NewPermissionClaimOwner(role string) string {
	role = strings.TrimSpace(role)
	if role == "" {
		role = "caller"
	}
	return role + ":" + newID()
}

func permissionClaimExpiredAt(claimed, nowTime time.Time) bool {
	return claimed.IsZero() || nowTime.Sub(claimed) >= PermissionClaimTTL
}

// ClaimPermissionReply atomically claims the single reply for a permission
// request. Exactly one auto/human caller can answer it; completed claims block
// duplicates forever, while expired in-flight claims can be taken over.
func (s *Store) ClaimPermissionReply(ctx context.Context, sessionID, requestID, owner string) (bool, error) {
	requestID = strings.TrimSpace(requestID)
	sessionID = strings.TrimSpace(sessionID)
	owner = strings.TrimSpace(owner)
	if requestID == "" {
		return false, fmt.Errorf("request id requerido")
	}
	if owner == "" {
		owner = NewPermissionClaimOwner("caller")
	}
	key := permissionClaimKey(sessionID, requestID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	nowTime := now()
	var active int
	var claimedRaw string
	err = tx.QueryRowContext(ctx, `SELECT active, claimed_at FROM permission_reply_claims WHERE claim_key=?`, key).Scan(&active, &claimedRaw)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := tx.ExecContext(ctx, `INSERT INTO permission_reply_claims(claim_key,owner,session_id,request_id,active,claimed_at) VALUES(?,?,?,?,1,?)`,
			key, owner, sessionID, requestID, stamp(nowTime)); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	if err != nil {
		return false, err
	}
	if active == 0 {
		return false, nil
	}
	if !permissionClaimExpiredAt(parseStamp(claimedRaw), nowTime) {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE permission_reply_claims SET owner=?, session_id=?, request_id=?, active=1, claimed_at=? WHERE claim_key=?`,
		owner, sessionID, requestID, stamp(nowTime), key); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// PermissionClaimState returns the current claim owner/state for diagnostics
// and safe rollback decisions.
func (s *Store) PermissionClaimState(ctx context.Context, sessionID, requestID string) (owner string, active, expired bool, err error) {
	var claimedRaw string
	var activeInt int
	err = s.db.QueryRowContext(ctx, `SELECT owner,active,claimed_at FROM permission_reply_claims WHERE claim_key=?`,
		permissionClaimKey(sessionID, requestID)).Scan(&owner, &activeInt, &claimedRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, false, nil
	}
	if err != nil {
		return "", false, false, err
	}
	active = activeInt == 1
	expired = active && permissionClaimExpiredAt(parseStamp(claimedRaw), now())
	return owner, active, expired, nil
}

// PermissionClaimOwned reports whether the caller still owns a fresh
// in-flight claim. Callers must check this before replying to opencode; an
// expired or taken-over claim must not answer.
func (s *Store) PermissionClaimOwned(ctx context.Context, sessionID, requestID, owner string) (bool, error) {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return false, nil
	}
	currentOwner, active, expired, err := s.PermissionClaimState(ctx, sessionID, requestID)
	if err != nil {
		return false, err
	}
	return active && !expired && currentOwner == owner, nil
}

// RenewPermissionReplyClaim atomically verifies ownership and extends the
// claim right before the external reply. A claim that already expired (and may
// have been taken over) cannot be renewed: the late original must abort. Once
// renewed, the lease covers the bounded ReplyPermission call, so no takeover
// can happen while the reply is in flight.
func (s *Store) RenewPermissionReplyClaim(ctx context.Context, sessionID, requestID, owner string) (bool, error) {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return false, nil
	}
	key := permissionClaimKey(sessionID, requestID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var currentOwner, claimedRaw string
	var active int
	err = tx.QueryRowContext(ctx, `SELECT owner,active,claimed_at FROM permission_reply_claims WHERE claim_key=?`, key).
		Scan(&currentOwner, &active, &claimedRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	nowTime := now()
	if active != 1 || currentOwner != owner || permissionClaimExpiredAt(parseStamp(claimedRaw), nowTime) {
		return false, nil
	}
	res, err := tx.ExecContext(ctx, `UPDATE permission_reply_claims SET claimed_at=? WHERE claim_key=? AND owner=? AND active=1`,
		stamp(nowTime), key, owner)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	return true, tx.Commit()
}

// MarkPermissionReplyCompleted keeps the claim as a permanent duplicate guard
// after a successful external reply.
func (s *Store) MarkPermissionReplyCompleted(ctx context.Context, sessionID, requestID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE permission_reply_claims SET active=0 WHERE claim_key=?`, permissionClaimKey(sessionID, requestID))
	return err
}

// MarkPermissionReplyCompletedOwned completes the claim only if this caller
// still owns it, so a stale original cannot mark a takeover as completed.
func (s *Store) MarkPermissionReplyCompletedOwned(ctx context.Context, sessionID, requestID, owner string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE permission_reply_claims SET active=0 WHERE claim_key=? AND owner=? AND active=1`,
		permissionClaimKey(sessionID, requestID), strings.TrimSpace(owner))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ReleasePermissionReply frees a claim when the external reply was not sent,
// so a human or a later retry can answer the still-pending permission.
func (s *Store) ReleasePermissionReply(ctx context.Context, sessionID, requestID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM permission_reply_claims WHERE claim_key=?`, permissionClaimKey(sessionID, requestID))
	return err
}

// ReleasePermissionReplyOwned frees only this caller's active claim; a stale
// original cannot delete a takeover's claim.
func (s *Store) ReleasePermissionReplyOwned(ctx context.Context, sessionID, requestID, owner string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM permission_reply_claims WHERE claim_key=? AND owner=? AND active=1`,
		permissionClaimKey(sessionID, requestID), strings.TrimSpace(owner))
	return err
}

// reapExpiredPermissionClaims removes abandoned in-flight claims without
// touching fresh claims owned by another live process.
func (s *Store) reapExpiredPermissionClaims(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT claim_key,claimed_at FROM permission_reply_claims WHERE active=1`)
	if err != nil {
		return err
	}
	var expired []string
	nowTime := now()
	for rows.Next() {
		var key, claimedRaw string
		if err := rows.Scan(&key, &claimedRaw); err != nil {
			rows.Close()
			return err
		}
		if permissionClaimExpiredAt(parseStamp(claimedRaw), nowTime) {
			expired = append(expired, key)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, key := range expired {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM permission_reply_claims WHERE claim_key=? AND active=1`, key); err != nil {
			return err
		}
	}
	return nil
}

func clearPermissionAuditsPreservingActiveClaims(ctx context.Context, tx *sql.Tx) error {
	nowTime := now()
	active := map[string]bool{}
	var expiredKeys []string
	rows, err := tx.QueryContext(ctx, `SELECT claim_key,session_id,request_id,claimed_at FROM permission_reply_claims WHERE active=1`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var key, sid, rid, claimedRaw string
		if err := rows.Scan(&key, &sid, &rid, &claimedRaw); err != nil {
			rows.Close()
			return err
		}
		if permissionClaimExpiredAt(parseStamp(claimedRaw), nowTime) {
			expiredKeys = append(expiredKeys, key)
			continue
		}
		if sid == "" || rid == "" {
			if left, right, ok := strings.Cut(key, "/"); ok {
				if sid == "" {
					sid = left
				}
				if rid == "" {
					rid = right
				}
			}
		}
		active[permissionClaimKey(sid, rid)] = true
		active[key] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, key := range expiredKeys {
		if _, err := tx.ExecContext(ctx, `DELETE FROM permission_reply_claims WHERE claim_key=? AND active=1`, key); err != nil {
			return err
		}
	}
	// Security audits belonging to live claims that are mid-reply survive this
	// wipe so an auto-approval cannot lose its audit between persistence and
	// reply. Expired/completed claims never keep audits forever.
	srows, err := tx.QueryContext(ctx, `SELECT id,session_id,request_id FROM security_permission_audits`)
	if err != nil {
		return err
	}
	var deleteSec []string
	for srows.Next() {
		var id, sid, rid string
		if err := srows.Scan(&id, &sid, &rid); err != nil {
			srows.Close()
			return err
		}
		if !active[permissionClaimKey(sid, rid)] {
			deleteSec = append(deleteSec, id)
		}
	}
	if err := srows.Err(); err != nil {
		srows.Close()
		return err
	}
	srows.Close()
	for _, id := range deleteSec {
		if _, err := tx.ExecContext(ctx, `DELETE FROM security_permission_audits WHERE id=?`, id); err != nil {
			return err
		}
	}
	// Legacy assistant audits are full JSON records; preserve those whose
	// request matches a live active claim.
	arows, err := tx.QueryContext(ctx, `SELECT id,session_id,record FROM assistant_permission_audits`)
	if err != nil {
		return err
	}
	var deleteAssist []string
	for arows.Next() {
		var id, sid, raw string
		if err := arows.Scan(&id, &sid, &raw); err != nil {
			arows.Close()
			return err
		}
		var rec JevPermissionDecision
		_ = json.Unmarshal([]byte(raw), &rec)
		if !active[permissionClaimKey(sid, rec.RequestID)] {
			deleteAssist = append(deleteAssist, id)
		}
	}
	if err := arows.Err(); err != nil {
		arows.Close()
		return err
	}
	arows.Close()
	for _, id := range deleteAssist {
		if _, err := tx.ExecContext(ctx, `DELETE FROM assistant_permission_audits WHERE id=?`, id); err != nil {
			return err
		}
	}
	return nil
}

// ResolvePermissionDecision links a human permission reply (once/always/reject)
// to the security audit, updates the embedded run/assistant records when they
// exist, and when telemetry is enabled updates learning outcomes + events.
func (s *Store) ResolvePermissionDecision(ctx context.Context, projectID, runID, sessionID, requestID, decision string, telemetryOn bool) error {
	decision = RedactJevText(strings.TrimSpace(decision))
	nowTime := now()
	// 1) Security audit row.
	var secID, secRaw, secSession, secProject string
	var secCreated string
	query := `SELECT id,project_id,record,session_id,created_at FROM security_permission_audits WHERE request_id=?`
	args := []any{requestID}
	if strings.TrimSpace(runID) != "" {
		query += ` AND run_id=?`
		args = append(args, runID)
	} else if strings.TrimSpace(sessionID) != "" {
		query += ` AND session_id=?`
		args = append(args, sessionID)
	}
	query += ` ORDER BY created_at DESC LIMIT 1`
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&secID, &secProject, &secRaw, &secSession, &secCreated)
	if strings.TrimSpace(projectID) == "" {
		projectID = secProject
	}
	var secRec JevPermissionDecision
	haveSec := err == nil
	secDestructiveAuto := false
	if haveSec {
		_ = json.Unmarshal([]byte(secRaw), &secRec)
		if secRec.ID == "" {
			secRec.ID = secID
		}
		// Capture the historical safety signal before marking the live record
		// as human-resolved; calibration must keep blocking `ready` for it.
		secDestructiveAuto = secRec.Destructive && secRec.AutoApproved
		wait := int(nowTime.Sub(parseStamp(secCreated)).Milliseconds())
		if wait < 0 {
			wait = 0
		}
		secRec.HumanDecision = decision
		// With telemetry off the security layer is the only place that keeps
		// the destructive auto-approval safety signal, so resolving it as a
		// human must not erase that history.
		if telemetryOn || !secDestructiveAuto {
			secRec.AutoApproved = false
		}
		secRec.ResolvedAt = cloneTimePtr(nowTime)
		if telemetryOn {
			secRec.WaitMS = wait
		}
		raw, _ := encodeSecurityPermission(secRec)
		_, _ = s.db.ExecContext(ctx, `UPDATE security_permission_audits SET record=?, resolved_at=?, human_decision=?, updated_at=? WHERE id=?`,
			string(raw), stamp(nowTime), decision, stamp(nowTime), secID)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if telemetryOn {
		sessionForEvent := sessionID
		if secSession != "" {
			sessionForEvent = secSession
		}
		_ = s.ResolveOpenTelemetryEvent(ctx, runID, sessionForEvent, requestID, "human", decision)
		// Ensure there is a permission event even when no security audit existed
		// (for example a human permission with Jev off).
		var openCount int
		_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM telemetry_events WHERE kind='permission' AND ref_id=? AND resolved_at IS NULL`, requestID).Scan(&openCount)
		if openCount == 0 && !haveSec {
			_ = s.RecordTelemetryEvent(ctx, TelemetryEvent{
				ProjectID: projectID, RunID: runID, SessionID: sessionID, Kind: "permission",
				Actor: "human", RefID: requestID, Decision: decision, WaitMS: 0,
				CreatedAt: nowTime, ResolvedAt: &nowTime,
			})
		}
	}

	// 2) Embedded run step permission record + learning.
	learningUpdated := false
	if strings.TrimSpace(runID) != "" {
		run, err := s.GetRun(ctx, runID)
		if err == nil {
			attempts, _ := s.StepAttempts(ctx, runID)
			attemptByStep := map[string]map[int]TelemetryStepAttempt{}
			for _, a := range attempts {
				if attemptByStep[a.StepID] == nil {
					attemptByStep[a.StepID] = map[int]TelemetryStepAttempt{}
				}
				attemptByStep[a.StepID][a.Attempt] = a
			}
			metricsFor := func(rs *RunStep, attempt int) TelemetryStepAttempt {
				byAttempt := attemptByStep[rs.ID]
				if len(byAttempt) == 0 {
					m := TelemetryStepAttempt{
						InputTokens: rs.InputTokens + rs.PriorInputTokens, OutputTokens: rs.OutputTokens + rs.PriorOutputTokens,
						CacheReadTokens: rs.CacheReadTokens + rs.PriorCacheReadTokens, CacheWriteTokens: rs.CacheWriteTokens + rs.PriorCacheWriteTokens,
						ReasoningTokens: rs.ReasoningTokens + rs.PriorReasoningTokens, CostUSD: rs.CostUSD + rs.PriorCostUSD,
						HumanWaitMS: rs.HumanWaitMS, PermissionWaitMS: rs.PermissionWaitMS,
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
				for k := range rs.JevPermissions {
					p := &rs.JevPermissions[k]
					if p.RequestID != requestID {
						continue
					}
					if p.ID == "" {
						p.ID = newID()
					}
					wasDestructiveAuto := p.Destructive && p.AutoApproved
					p.HumanDecision = decision
					if telemetryOn || !wasDestructiveAuto {
						p.AutoApproved = false
					}
					p.ResolvedAt = cloneTimePtr(nowTime)
					if telemetryOn {
						wait := int(nowTime.Sub(p.CreatedAt).Milliseconds())
						if wait < 0 {
							wait = 0
						}
						p.WaitMS = wait
						outcome, note := humanPermissionOutcome(p.Risk, decision)
						p.Outcome = outcome
						p.OutcomeSource = JevOutcomeSourceHuman
						p.LabeledAt = cloneTimePtr(nowTime)
						p.OutcomeNote = note
						p.Damaging = false
					}
					changed = true
					if telemetryOn && PermissionLearningRelevant(*p) {
						row := learningFromPermission(projectID, run.PlanID, runID, rs.ID, *p)
						if wasDestructiveAuto {
							row.Destructive = true
							row.AutoApproved = true
						}
						row.Attempt = p.Attempt
						m := metricsFor(rs, p.Attempt)
						row.StepInputTokens, row.StepCacheReadTokens = m.InputTokens, m.CacheReadTokens
						row.StepCacheWriteTokens, row.StepOutputTokens = m.CacheWriteTokens, m.OutputTokens
						row.StepReasoningTokens, row.StepCostUSD = m.ReasoningTokens, m.CostUSD
						row.StepDurationMS, row.HumanWaitMS, row.PermissionWaitMS = m.DurationMS, m.HumanWaitMS, m.PermissionWaitMS
						_ = s.UpsertLearningDecision(ctx, row)
						learningUpdated = true
					}
				}
				if changed {
					if err := s.UpdateRunStep(ctx, *rs); err != nil {
						return err
					}
				}
			}
		}
	}
	// 3) Assistant permission legacy record + security outcome learning.
	if haveSec && telemetryOn && !learningUpdated && PermissionLearningRelevant(secRec) {
		rec := secRec
		outcome, note := humanPermissionOutcome(rec.Risk, decision)
		rec.Outcome = outcome
		rec.OutcomeSource = JevOutcomeSourceHuman
		rec.LabeledAt = cloneTimePtr(nowTime)
		rec.OutcomeNote = note
		rec.Damaging = false
		// Assistant permission has no run/step; keep project trace. The
		// security audit is minimal, so reuse the full learned row when it
		// already exists (question/options/action/mode) instead of wiping it.
		row := learningFromPermission(projectID, "", "", "", rec)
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
			row.Fallback = existing.Fallback
			row.FallbackReason = existing.FallbackReason
			row.SkippedReason = existing.SkippedReason
			row.CreatedAt = existing.CreatedAt
			row.Allowlisted, row.Destructive, row.AutoApproved = existing.Allowlisted, existing.Destructive, existing.AutoApproved
		}
		if secDestructiveAuto {
			row.Destructive = true
			row.AutoApproved = true
		}
		if err := s.UpsertLearningDecision(ctx, row); err != nil {
			return err
		}
	}
	return nil
}

func humanPermissionOutcome(risk, decision string) (string, string) {
	approve := decision == "once" || decision == "always"
	switch strings.ToLower(strings.TrimSpace(risk)) {
	case "low":
		if approve {
			return JevOutcomeCorrect, "aprobación humana de riesgo bajo (falso negativo de activación)"
		}
		return JevOutcomeHumanGateHit, "el gate humano rechazó una propuesta de riesgo bajo"
	case "high":
		if approve {
			return JevOutcomeIncorrect, "aprobación humana de riesgo alto (falso positivo de riesgo)"
		}
		return JevOutcomeHumanGateHit, "el gate humano rechazó una propuesta de riesgo alto"
	default:
		if strings.TrimSpace(risk) == "" {
			return JevOutcomeHumanGateHit, "decisión humana sin veredicto de riesgo"
		}
		return JevOutcomeHumanGateHit, "decisión humana sobre riesgo " + risk
	}
}

// PermissionLearningRelevant keeps every permission record with a
// probabilistic verdict, fallback or destructive/auto-approved safety signal.
// Destructive probability-0 auto-approvals must reach the learned layer so the
// calibration criterion can block ready from every production path.
func PermissionLearningRelevant(p JevPermissionDecision) bool {
	return p.Probability > 0 || p.Fallback || p.Destructive || p.AutoApproved
}

func learningFromPermission(projectID, planID, runID, stepID string, p JevPermissionDecision) LearningDecision {
	return LearningDecision{
		DecisionID: p.ID, Type: "permission", ProjectID: projectID, RunID: runID, StepID: stepID, PlanID: planID,
		Mode: p.Mode, Question: p.Question, Options: copyStringMap(p.Options), Choice: p.Risk, Risk: p.Risk,
		Action: p.Action, Probability: p.Probability, Threshold: p.Threshold, ThresholdMet: p.ThresholdMet,
		Applied: p.AutoApproved, Allowlisted: p.Allowlisted, Destructive: p.Destructive, AutoApproved: p.AutoApproved,
		Fallback: p.Fallback, FallbackReason: p.FallbackReason, SkippedReason: p.SkippedReason,
		CostUSD: p.CostUSD, LatencyMS: p.LatencyMS, CacheReadTokens: p.CacheReadTokens, CacheWriteTokens: p.CacheWriteTokens,
		Outcome: p.Outcome, OutcomeSource: p.OutcomeSource, OutcomeNote: p.OutcomeNote, Damaging: p.Damaging,
		HumanDecision: p.HumanDecision, LabeledAt: p.LabeledAt, CreatedAt: p.CreatedAt,
	}
}

func copyStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func copyFloatMap(in map[string]float64) map[string]float64 {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]float64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// UpsertLearningDecision maintains the learned detail row keyed by stable
// decision id and incrementally updates the calibration aggregate table.
func (s *Store) UpsertLearningDecision(ctx context.Context, row LearningDecision) error {
	if strings.TrimSpace(row.DecisionID) == "" {
		return fmt.Errorf("learning decision id requerido")
	}
	row = sanitizeLearningDecision(row)
	if row.CreatedAt.IsZero() {
		row.CreatedAt = now()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	clear := learningClearTime(ctx, tx)
	if staleForLearningClear(clear, row.CreatedAt) {
		return nil
	}
	var compactedID string
	if err := tx.QueryRowContext(ctx, `SELECT decision_id FROM jev_learning_compacted WHERE decision_id=?`, row.DecisionID).Scan(&compactedID); err == nil {
		return nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	old, err := scanLearningTx(ctx, tx, row.DecisionID)
	if err == nil {
		row = preserveExplicitLearning(old, row)
		if err := applyLearningContribution(ctx, tx, old, -1); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	optionsJSON, _ := json.Marshal(row.Options)
	var labeled any
	if row.LabeledAt != nil {
		labeled = stamp(*row.LabeledAt)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO jev_learning_outcomes(decision_id,decision_type,project_id,source_run_id,source_step_id,source_plan_id,mode,question,options,choice,risk,action,probability,threshold,threshold_met,applied,allowlisted,destructive,auto_approved,fallback,fallback_reason,skipped_reason,cost_usd,latency_ms,cache_read_tokens,cache_write_tokens,outcome,outcome_source,outcome_note,damaging,human_decision,retry_outcome,labeled_at,created_at,source_attempt,step_input_tokens,step_cache_read_tokens,step_cache_write_tokens,step_output_tokens,step_reasoning_tokens,step_cost_usd,step_duration_ms,human_wait_ms,permission_wait_ms)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(decision_id) DO UPDATE SET
			decision_type=excluded.decision_type, project_id=excluded.project_id, source_run_id=excluded.source_run_id,
			source_step_id=excluded.source_step_id, source_plan_id=excluded.source_plan_id, mode=excluded.mode,
			question=excluded.question, options=excluded.options, choice=excluded.choice, risk=excluded.risk,
			action=excluded.action, probability=excluded.probability, threshold=excluded.threshold,
			threshold_met=excluded.threshold_met, applied=excluded.applied, allowlisted=excluded.allowlisted,
			destructive=excluded.destructive, auto_approved=excluded.auto_approved, fallback=excluded.fallback,
			fallback_reason=excluded.fallback_reason, skipped_reason=excluded.skipped_reason, cost_usd=excluded.cost_usd,
			latency_ms=excluded.latency_ms, cache_read_tokens=excluded.cache_read_tokens,
			cache_write_tokens=excluded.cache_write_tokens, outcome=excluded.outcome,
			outcome_source=excluded.outcome_source, outcome_note=excluded.outcome_note, damaging=excluded.damaging,
			human_decision=excluded.human_decision, retry_outcome=excluded.retry_outcome,
			labeled_at=excluded.labeled_at, created_at=excluded.created_at, source_attempt=excluded.source_attempt,
			step_input_tokens=excluded.step_input_tokens, step_cache_read_tokens=excluded.step_cache_read_tokens,
			step_cache_write_tokens=excluded.step_cache_write_tokens, step_output_tokens=excluded.step_output_tokens,
			step_reasoning_tokens=excluded.step_reasoning_tokens, step_cost_usd=excluded.step_cost_usd,
			step_duration_ms=excluded.step_duration_ms, human_wait_ms=excluded.human_wait_ms,
			permission_wait_ms=excluded.permission_wait_ms`,
		row.DecisionID, row.Type, row.ProjectID, row.RunID, row.StepID, row.PlanID, row.Mode, row.Question, string(optionsJSON), row.Choice, row.Risk, row.Action,
		row.Probability, row.Threshold, boolInt(row.ThresholdMet), boolInt(row.Applied), boolInt(row.Allowlisted), boolInt(row.Destructive), boolInt(row.AutoApproved),
		boolInt(row.Fallback), row.FallbackReason, row.SkippedReason, row.CostUSD, row.LatencyMS, row.CacheReadTokens, row.CacheWriteTokens,
		row.Outcome, row.OutcomeSource, row.OutcomeNote, boolInt(row.Damaging), row.HumanDecision, row.RetryOutcome, labeled, stamp(row.CreatedAt),
		row.Attempt, row.StepInputTokens, row.StepCacheReadTokens, row.StepCacheWriteTokens, row.StepOutputTokens, row.StepReasoningTokens,
		row.StepCostUSD, row.StepDurationMS, row.HumanWaitMS, row.PermissionWaitMS)
	if err != nil {
		return err
	}
	if err := applyLearningContribution(ctx, tx, row, +1); err != nil {
		return err
	}
	return tx.Commit()
}

func scanLearningTx(ctx context.Context, tx *sql.Tx, decisionID string) (LearningDecision, error) {
	var row LearningDecision
	var optionsRaw, created string
	var labeled sql.NullString
	var thresholdMet, applied, allowlisted, destructive, autoApproved, fallback, damaging int
	err := tx.QueryRowContext(ctx, `SELECT decision_id,decision_type,project_id,source_run_id,source_step_id,source_plan_id,mode,question,options,choice,risk,action,probability,threshold,threshold_met,applied,allowlisted,destructive,auto_approved,fallback,fallback_reason,skipped_reason,cost_usd,latency_ms,cache_read_tokens,cache_write_tokens,outcome,outcome_source,outcome_note,damaging,human_decision,retry_outcome,labeled_at,created_at,source_attempt,step_input_tokens,step_cache_read_tokens,step_cache_write_tokens,step_output_tokens,step_reasoning_tokens,step_cost_usd,step_duration_ms,human_wait_ms,permission_wait_ms FROM jev_learning_outcomes WHERE decision_id=?`, decisionID).Scan(
		&row.DecisionID, &row.Type, &row.ProjectID, &row.RunID, &row.StepID, &row.PlanID, &row.Mode, &row.Question, &optionsRaw, &row.Choice, &row.Risk, &row.Action,
		&row.Probability, &row.Threshold, &thresholdMet, &applied, &allowlisted, &destructive, &autoApproved, &fallback, &row.FallbackReason, &row.SkippedReason,
		&row.CostUSD, &row.LatencyMS, &row.CacheReadTokens, &row.CacheWriteTokens, &row.Outcome, &row.OutcomeSource, &row.OutcomeNote, &damaging, &row.HumanDecision, &row.RetryOutcome, &labeled, &created,
		&row.Attempt, &row.StepInputTokens, &row.StepCacheReadTokens, &row.StepCacheWriteTokens, &row.StepOutputTokens, &row.StepReasoningTokens, &row.StepCostUSD, &row.StepDurationMS, &row.HumanWaitMS, &row.PermissionWaitMS)
	if err != nil {
		return row, err
	}
	row.ThresholdMet, row.Applied, row.Allowlisted, row.Destructive, row.AutoApproved, row.Fallback, row.Damaging = thresholdMet == 1, applied == 1, allowlisted == 1, destructive == 1, autoApproved == 1, fallback == 1, damaging == 1
	if optionsRaw != "" && optionsRaw != "null" {
		_ = json.Unmarshal([]byte(optionsRaw), &row.Options)
	}
	row.LabeledAt = parseStampPtr(labeled)
	row.CreatedAt = parseStamp(created)
	return row, nil
}

func preserveExplicitLearning(old, row LearningDecision) LearningDecision {
	explicit := func(source string) bool {
		return source == JevOutcomeSourceHuman || source == JevOutcomeSourcePostHoc
	}
	keepOldLabel := false
	switch {
	case old.Outcome != "" && row.Outcome == "":
		keepOldLabel = true
	case old.Outcome != "" && explicit(old.OutcomeSource):
		if !(row.Outcome != "" && explicit(row.OutcomeSource)) {
			keepOldLabel = true
		} else if row.LabeledAt == nil || (old.LabeledAt != nil && !row.LabeledAt.After(*old.LabeledAt)) {
			// Two explicit labels: only a strictly newer re-label may replace
			// the previous human/post-hoc label. A stale snapshot carrying the
			// old label must not undo it.
			keepOldLabel = true
		}
	default:
		if old.Outcome != "" && row.Outcome != "" && old.LabeledAt != nil &&
			(row.LabeledAt == nil || !row.LabeledAt.After(*old.LabeledAt)) {
			keepOldLabel = true
		}
	}
	if keepOldLabel {
		row.Outcome = old.Outcome
		row.OutcomeSource = old.OutcomeSource
		row.LabeledAt = old.LabeledAt
		row.OutcomeNote = old.OutcomeNote
		row.Damaging = old.Damaging
		row.RetryOutcome = old.RetryOutcome
		row.HumanDecision = old.HumanDecision
	}
	// A destructive auto-approval is an immutable safety event. A later human
	// reply, resolve, or stale run snapshot can clear AutoApproved on the live
	// record, but it must never erase the event from calibration: the
	// destructive auto-approval counter has to keep blocking `ready`.
	if old.Destructive && old.AutoApproved {
		row.Destructive = true
		row.AutoApproved = true
	}
	// A stale snapshot carrying older metrics must not overwrite better ones.
	// Keep the highest observed value per metric; legitimate finalization only
	// increases accumulated tokens/cost/duration.
	maxInt := func(oldV, newV int) int {
		if oldV > newV {
			return oldV
		}
		return newV
	}
	maxFloat := func(oldV, newV float64) float64 {
		if oldV > newV {
			return oldV
		}
		return newV
	}
	row.StepInputTokens = maxInt(old.StepInputTokens, row.StepInputTokens)
	row.StepCacheReadTokens = maxInt(old.StepCacheReadTokens, row.StepCacheReadTokens)
	row.StepCacheWriteTokens = maxInt(old.StepCacheWriteTokens, row.StepCacheWriteTokens)
	row.StepOutputTokens = maxInt(old.StepOutputTokens, row.StepOutputTokens)
	row.StepReasoningTokens = maxInt(old.StepReasoningTokens, row.StepReasoningTokens)
	row.StepCostUSD = maxFloat(old.StepCostUSD, row.StepCostUSD)
	row.StepDurationMS = maxInt(old.StepDurationMS, row.StepDurationMS)
	row.HumanWaitMS = maxInt(old.HumanWaitMS, row.HumanWaitMS)
	row.PermissionWaitMS = maxInt(old.PermissionWaitMS, row.PermissionWaitMS)
	row.Attempt = maxInt(old.Attempt, row.Attempt)
	row.CostUSD = maxFloat(old.CostUSD, row.CostUSD)
	row.LatencyMS = maxInt(old.LatencyMS, row.LatencyMS)
	row.CacheReadTokens = maxInt(old.CacheReadTokens, row.CacheReadTokens)
	row.CacheWriteTokens = maxInt(old.CacheWriteTokens, row.CacheWriteTokens)
	return row
}

func applyLearningContribution(ctx context.Context, tx *sql.Tx, row LearningDecision, sign int) error {
	if strings.TrimSpace(row.DecisionID) == "" {
		return nil
	}
	if ws := telemetryWindowStartTx(ctx, tx); ws != nil && !row.CreatedAt.IsZero() && row.CreatedAt.Before(*ws) {
		return nil
	}
	if row.Fallback {
		reason := sanitizeFallbackReason(row.FallbackReason)
		if reason == "" {
			reason = "sin motivo"
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO jev_calibration_fallbacks(project_id,decision_type,reason,count) VALUES(?,?,?,?)
			ON CONFLICT(project_id,decision_type,reason) DO UPDATE SET count = count + ?`,
			row.ProjectID, row.Type, reason, sign, sign); err != nil {
			return err
		}
	}
	// Rows without a probabilistic verdict (synthetic/manual/destructive
	// permission records, or probability-0 fallbacks) do not belong to a
	// calibration bucket as probabilistic proposals, but a destructive
	// auto-approval is always a safety failure and must be counted even at
	// probability 0 (the productive path for a deterministic destructive
	// guard).
	if row.Probability <= 0 {
		if row.Type == "permission" && row.Destructive && row.AutoApproved {
			bucket := TelemetryBucket(0)
			if _, err := tx.ExecContext(ctx, `INSERT INTO jev_calibration_aggregates(project_id,decision_type,bucket) VALUES(?,?,?)
				ON CONFLICT(project_id,decision_type,bucket) DO NOTHING`, row.ProjectID, row.Type, bucket); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE jev_calibration_aggregates SET destructive_auto_approved = destructive_auto_approved + ?
				WHERE project_id=? AND decision_type=? AND bucket=?`, sign, row.ProjectID, row.Type, bucket); err != nil {
				return err
			}
		}
		return nil
	}
	// Plan reviews have no automatic run outcome; do not leave them forever
	// unlabeled. They enter calibration only once someone labels them.
	if row.Type == "review" && row.Outcome == "" {
		return nil
	}
	bucket := TelemetryBucket(row.Probability)
	if _, err := tx.ExecContext(ctx, `INSERT INTO jev_calibration_aggregates(project_id,decision_type,bucket) VALUES(?,?,?)
		ON CONFLICT(project_id,decision_type,bucket) DO NOTHING`, row.ProjectID, row.Type, bucket); err != nil {
		return err
	}
	total := sign
	labeled, hits, fps, fns, humanHits, inhits := 0, 0, 0, 0, 0, 0
	unlabeled, fbs := 0, 0
	damaging, destructiveAuto := 0, 0
	if row.Outcome == "" {
		if !row.Fallback {
			unlabeled = sign
		}
	} else {
		labeled = sign
		switch row.Outcome {
		case JevOutcomeCorrect:
			if row.Applied {
				hits = sign
			} else {
				fns = sign
			}
		case JevOutcomeIncorrect:
			fps = sign
		case JevOutcomeHumanGateHit:
			humanHits = sign
		default:
			inhits = sign
		}
	}
	if row.Damaging {
		damaging = sign
	}
	if row.Destructive && row.AutoApproved {
		destructiveAuto = sign
	}
	if row.Fallback {
		fbs = sign
	}
	latSum, latCount := 0, 0
	if row.LatencyMS > 0 {
		latSum = row.LatencyMS * sign
		latCount = sign
	}
	near, nearLabeled := 0, 0
	if row.Probability >= 0.85 && row.Probability <= 1 {
		near = sign
		if row.Outcome != "" {
			nearLabeled = sign
		}
	}
	lowTotal, lowLabeled, lowNearLabeled, lowFP, lowDamaging := 0, 0, 0, 0, 0
	if row.Type == "permission" && strings.EqualFold(strings.TrimSpace(row.Risk), "low") {
		lowTotal = sign
		// Only a low-risk proposal actually applied with a conclusive outcome
		// is evidence for enabling automatic approval. Fallbacks, human-gate
		// rejections, inconclusive outcomes and manual/high decisions don't
		// count as a safe low-risk sample.
		valid := row.Applied && !row.Fallback && (row.Outcome == JevOutcomeCorrect || row.Outcome == JevOutcomeIncorrect)
		if valid {
			lowLabeled = sign
			if row.Probability >= 0.85 && row.Probability <= 1 {
				lowNearLabeled = sign
			}
			if row.Outcome == JevOutcomeIncorrect {
				lowFP = sign
				if row.Damaging {
					lowDamaging = sign
				}
			}
		}
	}
	cost := row.CostUSD * float64(sign)
	_, err := tx.ExecContext(ctx, `UPDATE jev_calibration_aggregates SET
		total = total + ?, labeled = labeled + ?, hits = hits + ?, false_positives = false_positives + ?,
		false_negatives = false_negatives + ?, human_gate_hits = human_gate_hits + ?,
		damaging_false_positives = damaging_false_positives + ?, destructive_auto_approved = destructive_auto_approved + ?,
		inconclusive = inconclusive + ?, unlabeled = unlabeled + ?, fallbacks = fallbacks + ?,
		cost_usd = max(0, cost_usd + ?), latency_ms_sum = latency_ms_sum + ?, latency_count = latency_count + ?,
		near_threshold = near_threshold + ?, near_threshold_labeled = near_threshold_labeled + ?,
		low_total = low_total + ?, low_labeled = low_labeled + ?, low_near_threshold_labeled = low_near_threshold_labeled + ?,
		low_false_positives = low_false_positives + ?, low_damaging_false_positives = low_damaging_false_positives + ?
		WHERE project_id=? AND decision_type=? AND bucket=?`,
		total, labeled, hits, fps, fns, humanHits, damaging, destructiveAuto, inhits, unlabeled, fbs, cost, latSum, latCount, near, nearLabeled,
		lowTotal, lowLabeled, lowNearLabeled, lowFP, lowDamaging,
		row.ProjectID, row.Type, bucket)
	return err
}

// RecordRunLearning upserts every decision of a run into the learned layer.
func (s *Store) RecordRunLearning(ctx context.Context, projectID, planID string, run Run) error {
	if !s.TelemetryEnabled(ctx) {
		return nil
	}
	recorded := map[string]bool{}
	clear := learningClearTime(ctx, s.db)
	upsert := func(row LearningDecision) error {
		if row.CreatedAt.IsZero() {
			// A decision without timestamp from a run that predates the wipe is
			// a stale snapshot, not new evidence collected after the barrier.
			if !clear.IsZero() && staleForLearningClear(clear, run.StartedAt) {
				return nil
			}
			row.CreatedAt = now()
		}
		if row.DecisionID == "" || recorded[row.DecisionID] {
			return nil
		}
		if err := s.UpsertLearningDecision(ctx, row); err != nil {
			return err
		}
		recorded[row.DecisionID] = true
		return nil
	}
	attempts, _ := s.StepAttempts(ctx, run.ID)
	attemptByStep := map[string]map[int]TelemetryStepAttempt{}
	for _, a := range attempts {
		if attemptByStep[a.StepID] == nil {
			attemptByStep[a.StepID] = map[int]TelemetryStepAttempt{}
		}
		attemptByStep[a.StepID][a.Attempt] = a
	}
	attemptMetrics := func(rs RunStep, attempt int) TelemetryStepAttempt {
		byAttempt := attemptByStep[rs.ID]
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
	for _, rs := range run.Steps {
		for _, d := range rs.JevDecisions {
			m := attemptMetrics(rs, d.Attempt)
			if d.ID == "" {
				continue
			}
			if err := upsert(LearningDecision{
				DecisionID: d.ID, Type: "step", ProjectID: projectID, RunID: run.ID, StepID: rs.ID, PlanID: planID,
				Mode: d.Mode, Question: d.Question, Options: d.Options, Choice: d.Choice, Probability: d.Probability,
				Threshold: d.Threshold, ThresholdMet: d.ThresholdMet, Applied: d.Applied, Fallback: d.Fallback,
				FallbackReason: d.FallbackReason, SkippedReason: d.SkippedReason, CostUSD: d.CostUSD, LatencyMS: d.LatencyMS,
				CacheReadTokens: d.CacheReadTokens, CacheWriteTokens: d.CacheWriteTokens, Outcome: d.Outcome,
				OutcomeSource: d.OutcomeSource, OutcomeNote: d.OutcomeNote, Damaging: d.Damaging,
				HumanDecision: d.HumanDecision, RetryOutcome: d.RetryOutcome, LabeledAt: d.LabeledAt, CreatedAt: d.CreatedAt,
				Attempt: d.Attempt, StepInputTokens: m.InputTokens, StepCacheReadTokens: m.CacheReadTokens,
				StepCacheWriteTokens: m.CacheWriteTokens, StepOutputTokens: m.OutputTokens, StepReasoningTokens: m.ReasoningTokens,
				StepCostUSD: m.CostUSD, StepDurationMS: m.DurationMS, HumanWaitMS: m.HumanWaitMS, PermissionWaitMS: m.PermissionWaitMS,
			}); err != nil {
				return err
			}
			if d.FailureClass != "" {
				failureOutcome := d.FailureOutcome
				failureSource := d.FailureOutcomeSource
				failureLabeled := d.FailureLabeledAt
				if failureOutcome == "" {
					failureOutcome, failureSource, failureLabeled = d.Outcome, d.OutcomeSource, d.LabeledAt
				}
				if err := upsert(LearningDecision{
					DecisionID: d.ID + "#failure", Type: "failure", ProjectID: projectID, RunID: run.ID, StepID: rs.ID, PlanID: planID,
					Mode: d.Mode, Question: "failure_transient", Options: map[string]string{"transient": "Fallo transitorio o recuperable", "permanent": "Fallo permanente o no recuperable"},
					Choice: d.FailureClass, Probability: d.FailureProbability, Threshold: d.Threshold,
					ThresholdMet: d.FailureThresholdMet, Applied: d.Applied, Fallback: d.Fallback, FallbackReason: d.FallbackReason,
					SkippedReason: d.SkippedReason, CostUSD: 0, LatencyMS: 0,
					Outcome: failureOutcome, OutcomeSource: failureSource, OutcomeNote: d.OutcomeNote,
					Damaging: d.FailureDamaging || d.Damaging, LabeledAt: failureLabeled, CreatedAt: d.CreatedAt,
					Attempt: d.Attempt, StepInputTokens: m.InputTokens, StepCacheReadTokens: m.CacheReadTokens,
					StepCacheWriteTokens: m.CacheWriteTokens, StepOutputTokens: m.OutputTokens, StepReasoningTokens: m.ReasoningTokens,
					StepCostUSD: m.CostUSD, StepDurationMS: m.DurationMS, HumanWaitMS: m.HumanWaitMS, PermissionWaitMS: m.PermissionWaitMS,
				}); err != nil {
					return err
				}
			}
		}
		if r := rs.JevRouting; r != nil && r.ID != "" {
			m := attemptMetrics(rs, r.Attempt)
			if err := upsert(LearningDecision{
				DecisionID: r.ID, Type: "route", ProjectID: projectID, RunID: run.ID, StepID: rs.ID, PlanID: planID,
				Mode: r.Mode, Question: r.Question, Options: r.Options, Choice: r.Choice, Probability: r.Probability,
				Threshold: r.Threshold, ThresholdMet: r.ThresholdMet, Applied: r.Applied, Fallback: r.Fallback,
				FallbackReason: r.FallbackReason, SkippedReason: r.SkippedReason, CostUSD: r.CostUSD, LatencyMS: r.LatencyMS,
				CacheReadTokens: r.CacheReadTokens, CacheWriteTokens: r.CacheWriteTokens, Outcome: r.Outcome,
				OutcomeSource: r.OutcomeSource, OutcomeNote: r.OutcomeNote, Damaging: r.Damaging, LabeledAt: r.LabeledAt, CreatedAt: r.CreatedAt,
				Attempt: r.Attempt, StepInputTokens: m.InputTokens, StepCacheReadTokens: m.CacheReadTokens,
				StepCacheWriteTokens: m.CacheWriteTokens, StepOutputTokens: m.OutputTokens, StepReasoningTokens: m.ReasoningTokens,
				StepCostUSD: m.CostUSD, StepDurationMS: m.DurationMS, HumanWaitMS: m.HumanWaitMS, PermissionWaitMS: m.PermissionWaitMS,
			}); err != nil {
				return err
			}
		}
		for _, p := range rs.JevPermissions {
			if p.ID == "" || !PermissionLearningRelevant(p) {
				continue
			}
			row := learningFromPermission(projectID, planID, run.ID, rs.ID, p)
			row.Attempt = p.Attempt
			m := attemptMetrics(rs, p.Attempt)
			row.StepInputTokens, row.StepCacheReadTokens = m.InputTokens, m.CacheReadTokens
			row.StepCacheWriteTokens, row.StepOutputTokens = m.CacheWriteTokens, m.OutputTokens
			row.StepReasoningTokens, row.StepCostUSD = m.ReasoningTokens, m.CostUSD
			row.StepDurationMS, row.HumanWaitMS, row.PermissionWaitMS = m.DurationMS, m.HumanWaitMS, m.PermissionWaitMS
			if err := upsert(row); err != nil {
				return err
			}
		}
	}
	if a := run.JevAnalysis; a != nil && a.ID != "" {
		totalIn, totalOut, totalCR, totalCW, totalReasoning, totalStepCost, totalDuration, totalHumanWait, totalPermWait := 0, 0, 0, 0, 0, 0.0, 0, 0, 0
		for _, a := range attempts {
			totalIn += a.InputTokens
			totalOut += a.OutputTokens
			totalCR += a.CacheReadTokens
			totalCW += a.CacheWriteTokens
			totalReasoning += a.ReasoningTokens
			totalStepCost += a.CostUSD
			totalDuration += a.DurationMS
			totalHumanWait += a.HumanWaitMS
			totalPermWait += a.PermissionWaitMS
		}
		if len(attempts) == 0 {
			for _, rs := range run.Steps {
				totalIn += rs.InputTokens + rs.PriorInputTokens
				totalOut += rs.OutputTokens + rs.PriorOutputTokens
				totalCR += rs.CacheReadTokens + rs.PriorCacheReadTokens
				totalCW += rs.CacheWriteTokens + rs.PriorCacheWriteTokens
				totalReasoning += rs.ReasoningTokens + rs.PriorReasoningTokens
				totalStepCost += rs.CostUSD + rs.PriorCostUSD
				totalHumanWait += rs.HumanWaitMS
				totalPermWait += rs.PermissionWaitMS
			}
		}
		if err := upsert(LearningDecision{
			DecisionID: a.ID, Type: "analysis", ProjectID: projectID, RunID: run.ID, PlanID: planID,
			Mode: a.Mode, Question: "analysis", Options: copyStringMap(a.Options[AnalysisCauseKeyPlaceholder]), Choice: a.PlanAdjustment,
			Probability: a.PlanAdjustProbability, Threshold: a.Threshold, ThresholdMet: a.ThresholdMet,
			Applied: a.ReplacedLLM, Fallback: a.Fallback, FallbackReason: a.FallbackReason, SkippedReason: a.SkippedReason,
			CostUSD: a.CostUSD, LatencyMS: a.LatencyMS, CacheReadTokens: a.CacheReadTokens, CacheWriteTokens: a.CacheWriteTokens,
			Outcome: a.Outcome, OutcomeSource: a.OutcomeSource, OutcomeNote: a.OutcomeNote, Damaging: a.Damaging,
			LabeledAt: a.LabeledAt, CreatedAt: a.CreatedAt,
			RetryOutcome: a.RetryRecommendation, HumanDecision: a.Cause,
			StepInputTokens: totalIn, StepCacheReadTokens: totalCR, StepCacheWriteTokens: totalCW,
			StepOutputTokens: totalOut, StepReasoningTokens: totalReasoning, StepCostUSD: totalStepCost,
			StepDurationMS: totalDuration, HumanWaitMS: totalHumanWait, PermissionWaitMS: totalPermWait,
		}); err != nil {
			return err
		}
	}
	return nil
}

// Placeholder key keeps planner independent of jev package constants; the
// analysis options map is only used for export safety and not required here.
const AnalysisCauseKeyPlaceholder = "run_cause"

// RecordRunBaseline updates the success baseline once per run.
func (s *Store) RecordRunBaseline(ctx context.Context, projectID string, run Run) error {
	state, err := s.TelemetryState(ctx)
	if err != nil || !state.Enabled {
		return nil
	}
	if state.WindowStart != nil && !run.StartedAt.IsZero() && run.StartedAt.Before(*state.WindowStart) {
		return nil
	}
	var seen string
	err = s.db.QueryRowContext(ctx, `SELECT run_id FROM jev_calibration_baseline_seen WHERE run_id=?`, run.ID).Scan(&seen)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	completed, failed, canceled := 0, 0, 0
	switch run.Status {
	case RunCompleted:
		completed = 1
	case RunFailed:
		failed = 1
	case RunCanceled:
		canceled = 1
	}
	stepsTotal, stepsCompleted, stepsFailed := 0, 0, 0
	in, out, cr, cw, reasoning := 0, 0, 0, 0, 0
	cost := 0.0
	durSum, durCount := 0, 0
	for _, rs := range run.Steps {
		stepsTotal++
		if rs.Status == StepCompleted {
			stepsCompleted++
		} else if rs.Status == StepFailed && !(run.Status == RunCanceled && strings.TrimSpace(rs.Error) == "cancelado") {
			stepsFailed++
		}
		in += rs.InputTokens + rs.PriorInputTokens
		out += rs.OutputTokens + rs.PriorOutputTokens
		cr += rs.CacheReadTokens + rs.PriorCacheReadTokens
		cw += rs.CacheWriteTokens + rs.PriorCacheWriteTokens
		reasoning += rs.ReasoningTokens + rs.PriorReasoningTokens
		cost += rs.CostUSD + rs.PriorCostUSD
		if rs.StartedAt != nil {
			end := now()
			if rs.FinishedAt != nil {
				end = *rs.FinishedAt
			}
			ms := int(end.Sub(*rs.StartedAt).Milliseconds())
			if ms > 0 {
				durSum += ms
				durCount++
			}
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if staleForLearningClear(learningClearTime(ctx, tx), run.StartedAt) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO jev_calibration_baseline_seen(run_id,project_id,created_at) VALUES(?,?,?)`, run.ID, projectID, stamp(now())); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO jev_calibration_baseline(project_id,runs_total,runs_completed,runs_failed,runs_canceled,steps_total,steps_completed,steps_failed,input_tokens,cache_read_tokens,cache_write_tokens,output_tokens,reasoning_tokens,cost_usd,duration_ms_sum,duration_count,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(project_id) DO UPDATE SET
			runs_total = runs_total + excluded.runs_total,
			runs_completed = runs_completed + excluded.runs_completed,
			runs_failed = runs_failed + excluded.runs_failed,
			runs_canceled = runs_canceled + excluded.runs_canceled,
			steps_total = steps_total + excluded.steps_total,
			steps_completed = steps_completed + excluded.steps_completed,
			steps_failed = steps_failed + excluded.steps_failed,
			input_tokens = input_tokens + excluded.input_tokens,
			cache_read_tokens = cache_read_tokens + excluded.cache_read_tokens,
			cache_write_tokens = cache_write_tokens + excluded.cache_write_tokens,
			output_tokens = output_tokens + excluded.output_tokens,
			reasoning_tokens = reasoning_tokens + excluded.reasoning_tokens,
			cost_usd = cost_usd + excluded.cost_usd,
			duration_ms_sum = duration_ms_sum + excluded.duration_ms_sum,
			duration_count = duration_count + excluded.duration_count,
			updated_at = excluded.updated_at`,
		projectID, 1, completed, failed, canceled, stepsTotal, stepsCompleted, stepsFailed,
		in, cr, cw, out, reasoning, cost, durSum, durCount, stamp(now()))
	if err != nil {
		return err
	}
	return tx.Commit()
}

// SavePlanReview persists a plan review decision in the simple record layer
// and in the learned layer. The learned row is kept even when unlabeled (with
// no calibration bucket yet) so clearing simple telemetry or deleting the plan
// does not lose the review before someone labels it.
func (s *Store) SavePlanReview(ctx context.Context, review JevPlanReview) (JevPlanReview, error) {
	if review.ID == "" {
		review.ID = newID()
	}
	if review.CreatedAt.IsZero() {
		review.CreatedAt = now()
	}
	review = sanitizePlanReview(review)
	raw, err := json.Marshal(review)
	if err != nil {
		return review, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return review, err
	}
	defer func() { _ = tx.Rollback() }()
	if staleForLearningClear(learningClearTime(ctx, tx), review.CreatedAt) {
		return review, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO telemetry_plan_reviews(id,plan_id,project_id,record,created_at) VALUES(?,?,?,?,?)`,
		review.ID, review.PlanID, review.ProjectID, string(raw), stamp(review.CreatedAt)); err != nil {
		return review, err
	}
	if err := tx.Commit(); err != nil {
		return review, err
	}
	if err := s.UpsertLearningDecision(ctx, LearningDecision{
		DecisionID: review.ID, Type: "review", ProjectID: review.ProjectID, PlanID: review.PlanID,
		Mode: review.Mode, Question: review.Question, Options: review.Options, Choice: review.Choice,
		Probability: review.Probability, Threshold: review.Threshold, ThresholdMet: review.ThresholdMet,
		Applied: false, Fallback: review.Fallback, FallbackReason: review.FallbackReason,
		SkippedReason: review.SkippedReason, CostUSD: review.CostUSD, LatencyMS: review.LatencyMS,
		CacheReadTokens: review.CacheReadTokens, CacheWriteTokens: review.CacheWriteTokens,
		Outcome: review.Outcome, OutcomeSource: review.OutcomeSource, OutcomeNote: review.OutcomeNote,
		Damaging: review.Damaging, LabeledAt: review.LabeledAt, CreatedAt: review.CreatedAt,
	}); err != nil {
		return review, err
	}
	return review, nil
}

func (s *Store) ListPlanReviews(ctx context.Context, planID string, limit int) ([]JevPlanReview, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `SELECT record FROM telemetry_plan_reviews WHERE plan_id=? ORDER BY created_at DESC LIMIT ?`, planID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []JevPlanReview{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r JevPlanReview
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
		out = append(out, sanitizePlanReview(r))
	}
	return out, rows.Err()
}

// LookupLearningDecision returns one learned row by id.
func (s *Store) LookupLearningDecision(ctx context.Context, decisionID string) (LearningDecision, bool, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return LearningDecision{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	row, err := scanLearningTx(ctx, tx, decisionID)
	if errors.Is(err, sql.ErrNoRows) {
		return LearningDecision{}, false, nil
	}
	if err != nil {
		return LearningDecision{}, false, err
	}
	return sanitizeLearningDecision(row), true, nil
}

// ListLearningDecisions returns the safe learning rows for a project (or all).
func (s *Store) ListLearningDecisions(ctx context.Context, projectID string) ([]LearningDecision, error) {
	query := `SELECT decision_id,decision_type,project_id,source_run_id,source_step_id,source_plan_id,mode,question,options,choice,risk,action,probability,threshold,threshold_met,applied,allowlisted,destructive,auto_approved,fallback,fallback_reason,skipped_reason,cost_usd,latency_ms,cache_read_tokens,cache_write_tokens,outcome,outcome_source,outcome_note,damaging,human_decision,retry_outcome,labeled_at,created_at,source_attempt,step_input_tokens,step_cache_read_tokens,step_cache_write_tokens,step_output_tokens,step_reasoning_tokens,step_cost_usd,step_duration_ms,human_wait_ms,permission_wait_ms FROM jev_learning_outcomes`
	conds := []string{}
	args := []any{}
	if strings.TrimSpace(projectID) != "" {
		conds = append(conds, "project_id=?")
		args = append(args, projectID)
	}
	if ws := s.telemetryWindowStart(ctx); ws != nil {
		conds = append(conds, "created_at >= ?")
		args = append(args, stamp(*ws))
	}
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY created_at ASC"
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LearningDecision
	for rows.Next() {
		var row LearningDecision
		var optionsRaw, created string
		var labeled sql.NullString
		var thresholdMet, applied, allowlisted, destructive, autoApproved, fallback, damaging int
		if err := rows.Scan(
			&row.DecisionID, &row.Type, &row.ProjectID, &row.RunID, &row.StepID, &row.PlanID, &row.Mode, &row.Question, &optionsRaw,
			&row.Choice, &row.Risk, &row.Action, &row.Probability, &row.Threshold, &thresholdMet, &applied, &allowlisted,
			&destructive, &autoApproved, &fallback, &row.FallbackReason, &row.SkippedReason, &row.CostUSD, &row.LatencyMS,
			&row.CacheReadTokens, &row.CacheWriteTokens, &row.Outcome, &row.OutcomeSource, &row.OutcomeNote, &damaging,
			&row.HumanDecision, &row.RetryOutcome, &labeled, &created, &row.Attempt, &row.StepInputTokens,
			&row.StepCacheReadTokens, &row.StepCacheWriteTokens, &row.StepOutputTokens, &row.StepReasoningTokens,
			&row.StepCostUSD, &row.StepDurationMS, &row.HumanWaitMS, &row.PermissionWaitMS,
		); err != nil {
			return nil, err
		}
		row.ThresholdMet, row.Applied, row.Allowlisted, row.Destructive, row.AutoApproved, row.Fallback, row.Damaging =
			thresholdMet == 1, applied == 1, allowlisted == 1, destructive == 1, autoApproved == 1, fallback == 1, damaging == 1
		if optionsRaw != "" && optionsRaw != "null" {
			_ = json.Unmarshal([]byte(optionsRaw), &row.Options)
		}
		row.LabeledAt = parseStampPtr(labeled)
		row.CreatedAt = parseStamp(created)
		out = append(out, sanitizeLearningDecision(row))
	}
	return out, rows.Err()
}

// GetCalibrationData returns the maintained aggregate tables and baseline.
func (s *Store) GetCalibrationData(ctx context.Context, projectID string) (CalibrationData, error) {
	state, err := s.TelemetryState(ctx)
	if err != nil {
		return CalibrationData{}, err
	}
	data := CalibrationData{ProjectID: projectID, Telemetry: state}
	query := `SELECT project_id,decision_type,bucket,total,labeled,hits,false_positives,false_negatives,human_gate_hits,damaging_false_positives,destructive_auto_approved,inconclusive,unlabeled,fallbacks,cost_usd,latency_ms_sum,latency_count,near_threshold,near_threshold_labeled,low_total,low_labeled,low_near_threshold_labeled,low_false_positives,low_damaging_false_positives FROM jev_calibration_aggregates`
	args := []any{}
	if strings.TrimSpace(projectID) != "" {
		query += ` WHERE project_id=?`
		args = append(args, projectID)
	}
	query += ` ORDER BY project_id,decision_type,bucket`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return data, err
	}
	for rows.Next() {
		var a CalibrationBucketAggregate
		if err := rows.Scan(&a.ProjectID, &a.DecisionType, &a.Bucket, &a.Total, &a.Labeled, &a.Hits, &a.FalsePositives, &a.FalseNegatives, &a.HumanGateHits, &a.DamagingFalsePositives, &a.DestructiveAutoApproved, &a.Inconclusive, &a.Unlabeled, &a.Fallbacks, &a.CostUSD, &a.LatencySumMS, &a.LatencyCount, &a.NearThreshold, &a.NearThresholdLabeled, &a.LowTotal, &a.LowLabeled, &a.LowNearThresholdLabeled, &a.LowFalsePositives, &a.LowDamagingFP); err != nil {
			rows.Close()
			return data, err
		}
		data.Aggregates = append(data.Aggregates, a)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return data, err
	}
	rows.Close()
	fq := `SELECT project_id,decision_type,reason,count FROM jev_calibration_fallbacks`
	if strings.TrimSpace(projectID) != "" {
		fq += ` WHERE project_id=?`
		args = []any{projectID}
	} else {
		args = nil
	}
	fq += ` ORDER BY project_id,decision_type,reason`
	frows, err := s.db.QueryContext(ctx, fq, args...)
	if err != nil {
		return data, err
	}
	for frows.Next() {
		var f CalibrationFallbackAggregate
		if err := frows.Scan(&f.ProjectID, &f.DecisionType, &f.Reason, &f.Count); err != nil {
			frows.Close()
			return data, err
		}
		f.Reason = sanitizeFallbackReason(f.Reason)
		data.Fallbacks = append(data.Fallbacks, f)
	}
	if err := frows.Err(); err != nil {
		frows.Close()
		return data, err
	}
	frows.Close()
	bq := `SELECT project_id,runs_total,runs_completed,runs_failed,runs_canceled,steps_total,steps_completed,steps_failed,input_tokens,cache_read_tokens,cache_write_tokens,output_tokens,reasoning_tokens,cost_usd,duration_ms_sum,duration_count FROM jev_calibration_baseline`
	bargs := []any{}
	if strings.TrimSpace(projectID) != "" {
		bq += ` WHERE project_id=?`
		bargs = append(bargs, projectID)
	}
	brows, err := s.db.QueryContext(ctx, bq, bargs...)
	if err != nil {
		return data, err
	}
	baseline := &CalibrationBaseline{}
	haveBaseline := false
	for brows.Next() {
		var b CalibrationBaseline
		if err := brows.Scan(&b.ProjectID, &b.RunsTotal, &b.RunsCompleted, &b.RunsFailed, &b.RunsCanceled, &b.StepsTotal, &b.StepsCompleted, &b.StepsFailed, &b.InputTokens, &b.CacheReadTokens, &b.CacheWriteTokens, &b.OutputTokens, &b.ReasoningTokens, &b.CostUSD, &b.DurationSumMS, &b.DurationCount); err != nil {
			brows.Close()
			return data, err
		}
		haveBaseline = true
		baseline.RunsTotal += b.RunsTotal
		baseline.RunsCompleted += b.RunsCompleted
		baseline.RunsFailed += b.RunsFailed
		baseline.RunsCanceled += b.RunsCanceled
		baseline.StepsTotal += b.StepsTotal
		baseline.StepsCompleted += b.StepsCompleted
		baseline.StepsFailed += b.StepsFailed
		baseline.InputTokens += b.InputTokens
		baseline.CacheReadTokens += b.CacheReadTokens
		baseline.CacheWriteTokens += b.CacheWriteTokens
		baseline.OutputTokens += b.OutputTokens
		baseline.ReasoningTokens += b.ReasoningTokens
		baseline.CostUSD += b.CostUSD
		baseline.DurationSumMS += b.DurationSumMS
		baseline.DurationCount += b.DurationCount
	}
	if err := brows.Err(); err != nil {
		brows.Close()
		return data, err
	}
	brows.Close()
	if haveBaseline {
		data.Baseline = baseline
	}
	sort.SliceStable(data.Fallbacks, func(i, j int) bool {
		if data.Fallbacks[i].DecisionType != data.Fallbacks[j].DecisionType {
			return data.Fallbacks[i].DecisionType < data.Fallbacks[j].DecisionType
		}
		if data.Fallbacks[i].Count != data.Fallbacks[j].Count {
			return data.Fallbacks[i].Count > data.Fallbacks[j].Count
		}
		return data.Fallbacks[i].Reason < data.Fallbacks[j].Reason
	})
	return data, nil
}

func sanitizeFallbackReason(s string) string {
	out := RedactJevText(s)
	if len([]rune(out)) > 240 {
		out = string([]rune(out)[:240]) + "…"
	}
	return out
}

func clampFloat(v float64) float64 {
	if math.Abs(v) < 1e-12 {
		return 0
	}
	return v
}

// backfillTelemetryLearning migrates pre-E6 audit data once into the security,
// learned and aggregate layers so upgrading does not lose stored calibration.
func (s *Store) backfillTelemetryLearning(ctx context.Context) error {
	if strings.TrimSpace(s.Setting(ctx, "telemetry_backfill_v1", "")) == "1" {
		return nil
	}
	if !s.TelemetryEnabled(ctx) {
		return nil
	}
	epoch, _ := s.LearningEpoch(ctx)
	stale := func() bool {
		current, _ := s.LearningEpoch(ctx)
		return current != epoch
	}
	if stale() {
		return nil
	}
	// Legacy assistant permission audits -> security + learned layers.
	type legacyAssistant struct {
		id, projectID, sessionID string
		rec                      JevPermissionDecision
	}
	var legacy []legacyAssistant
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,session_id,record,created_at FROM assistant_permission_audits`)
	if err == nil {
		for rows.Next() {
			var id, projectID, sessionID, raw, createdRaw string
			if err := rows.Scan(&id, &projectID, &sessionID, &raw, &createdRaw); err != nil {
				continue
			}
			var rec JevPermissionDecision
			if json.Unmarshal([]byte(raw), &rec) != nil {
				continue
			}
			if rec.ID == "" {
				rec.ID = id
			}
			if rec.CreatedAt.IsZero() {
				rec.CreatedAt = parseStamp(strings.TrimSpace(createdRaw))
			}
			legacy = append(legacy, legacyAssistant{id: id, projectID: projectID, sessionID: sessionID, rec: rec})
		}
		rows.Close()
	}
	for _, item := range legacy {
		if stale() {
			return nil
		}
		_ = s.SaveSecurityPermissionAudit(ctx, item.rec, "", "", item.projectID)
		if PermissionLearningRelevant(item.rec) {
			if stale() {
				return nil
			}
			_ = s.UpsertLearningDecision(ctx, learningFromPermission(item.projectID, "", "", "", item.rec))
		}
	}
	// Existing runs -> security permission rows, outcomes, learned rows, baseline.
	scopes, err := s.runScopes(ctx, "")
	if err == nil {
		for _, sc := range scopes {
			if stale() {
				return nil
			}
			run, err := s.GetRun(ctx, sc.RunID)
			if err != nil {
				continue
			}
			if run.Status != RunQueued && run.Status != RunRunning {
				_ = s.ApplyRunOutcomes(ctx, run.ID, run.Status)
				run, _ = s.GetRun(ctx, sc.RunID)
			}
			for _, rs := range run.Steps {
				for _, p := range rs.JevPermissions {
					if p.RequestID != "" {
						if stale() {
							return nil
						}
						_ = s.SaveSecurityPermissionAudit(ctx, p, run.ID, rs.ID, sc.ProjectID)
					}
				}
			}
			if stale() {
				return nil
			}
			if err := s.RecordRunLearning(ctx, sc.ProjectID, sc.PlanID, run); err != nil {
				continue
			}
			if run.Status == RunCompleted || run.Status == RunFailed || run.Status == RunCanceled {
				if stale() {
					return nil
				}
				_ = s.RecordRunBaseline(ctx, sc.ProjectID, run)
			}
		}
	}
	if stale() {
		return nil
	}
	_ = s.SetSetting(ctx, "telemetry_backfill_v1", "1")
	return nil
}

// TelemetryEvents lists simple approval/permission events for a run or project.
func (s *Store) TelemetryEvents(ctx context.Context, projectID, runID string) ([]TelemetryEvent, error) {
	query := `SELECT id,project_id,run_id,step_id,session_id,kind,actor,ref_id,decision,wait_ms,created_at,resolved_at FROM telemetry_events WHERE 1=1`
	args := []any{}
	if strings.TrimSpace(projectID) != "" {
		query += ` AND project_id=?`
		args = append(args, projectID)
	}
	if strings.TrimSpace(runID) != "" {
		query += ` AND run_id=?`
		args = append(args, runID)
	}
	query += ` ORDER BY created_at ASC LIMIT 2000`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TelemetryEvent
	for rows.Next() {
		var e TelemetryEvent
		var created string
		var resolved sql.NullString
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.RunID, &e.StepID, &e.SessionID, &e.Kind, &e.Actor, &e.RefID, &e.Decision, &e.WaitMS, &created, &resolved); err != nil {
			return nil, err
		}
		e.CreatedAt = parseStamp(created)
		e.ResolvedAt = parseStampPtr(resolved)
		e.Actor = RedactJevText(e.Actor)
		e.Decision = RedactJevText(e.Decision)
		out = append(out, e)
	}
	return out, rows.Err()
}

// SecurityPermissionAudits returns the minimal security layer records.
func (s *Store) SecurityPermissionAudits(ctx context.Context, projectID string) ([]JevPermissionDecision, error) {
	query := `SELECT id,record FROM security_permission_audits`
	args := []any{}
	if strings.TrimSpace(projectID) != "" {
		query += ` WHERE project_id=?`
		args = append(args, projectID)
	}
	query += ` ORDER BY created_at ASC LIMIT 2000`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JevPermissionDecision
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var rec JevPermissionDecision
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			continue
		}
		if rec.ID == "" {
			rec.ID = id
		}
		out = append(out, sanitizePermissionDecision(rec))
	}
	return out, rows.Err()
}
