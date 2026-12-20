package planner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("planner: not found")

type Store struct {
	db          *sql.DB
	attachDir   string
	telemetryMu sync.Mutex
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, attachDir: filepath.Join(filepath.Dir(path), "attachments")}
	if err := s.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	// Reconcile ghost auto-approvals (crash between audit and reply) while
	// claim evidence still exists, then expire only abandoned in-flight
	// claims. Fresh claims belong to another live process/store and must
	// never be stolen by a second Open.
	if err := s.reconcileGhostPermissionAutoApprovals(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.reapExpiredPermissionClaims(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.sanitizeLegacyTelemetry(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	_ = s.backfillTelemetryLearning(context.Background())
	// Backfill/sanitize can surface legacy ghost records; reconcile again
	// (idempotent) so none is left as a plain unresolved AutoApproved.
	if err := s.reconcileGhostPermissionAutoApprovals(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS projects (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  path TEXT NOT NULL UNIQUE,
  description TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS plans (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS steps (
  id TEXT PRIMARY KEY,
  plan_id TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  stage TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  prompt TEXT NOT NULL DEFAULT '',
  directory TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS tasks (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  title TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'inbox',
  priority INTEGER NOT NULL DEFAULT 0,
  due_at TEXT,
  plan_id TEXT REFERENCES plans(id) ON DELETE SET NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS runs (
  id TEXT PRIMARY KEY,
  plan_id TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
  task_id TEXT REFERENCES tasks(id) ON DELETE SET NULL,
  status TEXT NOT NULL,
  trigger TEXT NOT NULL,
  error TEXT NOT NULL DEFAULT '',
  started_at TEXT NOT NULL,
  finished_at TEXT
);
CREATE TABLE IF NOT EXISTS run_steps (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  step_id TEXT NOT NULL,
  position INTEGER NOT NULL,
  stage TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  prompt TEXT NOT NULL DEFAULT '',
  directory TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  session_id TEXT NOT NULL DEFAULT '',
  output TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  reasoning_tokens INTEGER NOT NULL DEFAULT 0,
  cost_usd REAL NOT NULL DEFAULT 0,
  prior_input_tokens INTEGER NOT NULL DEFAULT 0,
  prior_output_tokens INTEGER NOT NULL DEFAULT 0,
  prior_cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  prior_cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  prior_reasoning_tokens INTEGER NOT NULL DEFAULT 0,
  prior_cost_usd REAL NOT NULL DEFAULT 0,
  prior_session_ids TEXT NOT NULL DEFAULT '[]',
  attempt INTEGER NOT NULL DEFAULT 0,
  human_wait_ms INTEGER NOT NULL DEFAULT 0,
  permission_wait_ms INTEGER NOT NULL DEFAULT 0,
  started_at TEXT,
  finished_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_steps_plan ON steps(plan_id, position);
CREATE INDEX IF NOT EXISTS idx_tasks_project ON tasks(project_id, status);
CREATE INDEX IF NOT EXISTS idx_runs_plan ON runs(plan_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_run_steps_run ON run_steps(run_id, position);
CREATE TABLE IF NOT EXISTS assistant_sessions (
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  session_id TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (project_id)
);
CREATE TABLE IF NOT EXISTS assistant_messages (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  role TEXT NOT NULL,
  content TEXT NOT NULL,
  actions TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_assistant_messages ON assistant_messages(project_id, created_at);
CREATE TABLE IF NOT EXISTS attachments (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  mime TEXT NOT NULL,
  size INTEGER NOT NULL,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS task_attachments (
  task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  attachment_id TEXT NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
  position INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (task_id, attachment_id)
);
CREATE TABLE IF NOT EXISTS assistant_attachments (
  message_id TEXT NOT NULL,
  attachment_id TEXT NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
  position INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (message_id, attachment_id)
);
CREATE TABLE IF NOT EXISTS channels (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  kind TEXT NOT NULL DEFAULT 'telegram',
  token TEXT NOT NULL,
  chat_id TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_channels_project ON channels(project_id);
CREATE TABLE IF NOT EXISTS run_sessions (
  run_id TEXT PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
  session_id TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS run_messages (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  role TEXT NOT NULL,
  content TEXT NOT NULL,
  actions TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_run_messages ON run_messages(run_id, created_at);
CREATE TABLE IF NOT EXISTS triggers (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT 'interval',
  plan_id TEXT REFERENCES plans(id) ON DELETE SET NULL,
  task_id TEXT REFERENCES tasks(id) ON DELETE SET NULL,
  interval_seconds INTEGER NOT NULL DEFAULT 0,
  token TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 1,
  next_run_at TEXT,
  last_run_at TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_triggers_project ON triggers(project_id, enabled);
CREATE TABLE IF NOT EXISTS tool_policies (
  project_id TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  effect TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(project_id, action)
);
CREATE TABLE IF NOT EXISTS project_telegram (
  project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
  enabled INTEGER NOT NULL DEFAULT 1,
  chat_id TEXT NOT NULL DEFAULT '',
  use_global_chat INTEGER NOT NULL DEFAULT 1,
  notify_success INTEGER NOT NULL DEFAULT 1,
  notify_failure INTEGER NOT NULL DEFAULT 1,
  notify_approval INTEGER NOT NULL DEFAULT 1,
  notify_progress INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS telegram_channels (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  token TEXT NOT NULL,
  chat_id TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS jev_config (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  provider TEXT NOT NULL DEFAULT 'openrouter',
  model TEXT NOT NULL DEFAULT 'typesafe/jev-1.14',
  api_key_enc TEXT NOT NULL,
  threshold REAL NOT NULL DEFAULT 0.9,
  activated INTEGER NOT NULL DEFAULT 1,
  status TEXT NOT NULL DEFAULT 'ok',
  error TEXT NOT NULL DEFAULT '',
  latency_ms INTEGER NOT NULL DEFAULT 0,
  last_check_at TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS assistant_permission_audits (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL DEFAULT '',
  session_id TEXT NOT NULL DEFAULT '',
  session_hash TEXT NOT NULL DEFAULT '',
  request_hash TEXT NOT NULL DEFAULT '',
  record TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_assistant_permission_audits ON assistant_permission_audits(project_id, created_at);
CREATE TABLE IF NOT EXISTS security_permission_audits (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL DEFAULT '',
  run_id TEXT NOT NULL DEFAULT '',
  step_id TEXT NOT NULL DEFAULT '',
  session_id TEXT NOT NULL DEFAULT '',
  request_id TEXT NOT NULL DEFAULT '',
  session_hash TEXT NOT NULL DEFAULT '',
  request_hash TEXT NOT NULL DEFAULT '',
  record TEXT NOT NULL,
  created_at TEXT NOT NULL,
  resolved_at TEXT,
  human_decision TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_security_permission_audits_run ON security_permission_audits(run_id, request_id);
CREATE INDEX IF NOT EXISTS idx_security_permission_audits_session ON security_permission_audits(session_id, request_id);
CREATE INDEX IF NOT EXISTS idx_security_permission_audits_created ON security_permission_audits(created_at);
CREATE TABLE IF NOT EXISTS permission_reply_claims (
  claim_key TEXT PRIMARY KEY,
  owner TEXT NOT NULL DEFAULT '',
  session_id TEXT NOT NULL DEFAULT '',
  request_id TEXT NOT NULL DEFAULT '',
  active INTEGER NOT NULL DEFAULT 1,
  claimed_at TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_permission_reply_claims_claimed ON permission_reply_claims(claimed_at);
CREATE TABLE IF NOT EXISTS permission_clear_tombstones (
  claim_key TEXT PRIMARY KEY,
  session_hash TEXT NOT NULL DEFAULT '',
  request_hash TEXT NOT NULL DEFAULT '',
  cleared_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_permission_clear_tombstones_request ON permission_clear_tombstones(request_hash);
CREATE TABLE IF NOT EXISTS telemetry_step_attempts (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL,
  step_id TEXT NOT NULL,
  project_id TEXT NOT NULL DEFAULT '',
  plan_id TEXT NOT NULL DEFAULT '',
  attempt INTEGER NOT NULL DEFAULT 1,
  status TEXT NOT NULL DEFAULT '',
  model_used TEXT NOT NULL DEFAULT '',
  input_tokens INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  reasoning_tokens INTEGER NOT NULL DEFAULT 0,
  cost_usd REAL NOT NULL DEFAULT 0,
  duration_ms INTEGER NOT NULL DEFAULT 0,
  human_wait_ms INTEGER NOT NULL DEFAULT 0,
  permission_wait_ms INTEGER NOT NULL DEFAULT 0,
  started_at TEXT,
  finished_at TEXT,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_telemetry_step_attempts_run ON telemetry_step_attempts(run_id, step_id, attempt);
CREATE INDEX IF NOT EXISTS idx_telemetry_step_attempts_created ON telemetry_step_attempts(created_at);
CREATE TABLE IF NOT EXISTS telemetry_events (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL DEFAULT '',
  run_id TEXT NOT NULL DEFAULT '',
  step_id TEXT NOT NULL DEFAULT '',
  session_id TEXT NOT NULL DEFAULT '',
  session_hash TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL DEFAULT '',
  actor TEXT NOT NULL DEFAULT '',
  ref_id TEXT NOT NULL DEFAULT '',
  ref_hash TEXT NOT NULL DEFAULT '',
  decision TEXT NOT NULL DEFAULT '',
  wait_ms INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  resolved_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_telemetry_events_run_ref ON telemetry_events(run_id, ref_id);
CREATE INDEX IF NOT EXISTS idx_telemetry_events_created ON telemetry_events(created_at);
CREATE TABLE IF NOT EXISTS telemetry_plan_reviews (
  id TEXT PRIMARY KEY,
  plan_id TEXT NOT NULL DEFAULT '',
  project_id TEXT NOT NULL DEFAULT '',
  record TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_telemetry_plan_reviews_plan ON telemetry_plan_reviews(plan_id, created_at);
CREATE TABLE IF NOT EXISTS jev_learning_compacted (
  decision_id TEXT PRIMARY KEY,
  compacted_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS jev_learning_outcomes (
  decision_id TEXT PRIMARY KEY,
  decision_type TEXT NOT NULL,
  project_id TEXT NOT NULL DEFAULT '',
  source_run_id TEXT NOT NULL DEFAULT '',
  source_step_id TEXT NOT NULL DEFAULT '',
  source_plan_id TEXT NOT NULL DEFAULT '',
  mode TEXT NOT NULL DEFAULT '',
  question TEXT NOT NULL DEFAULT '',
  options TEXT NOT NULL DEFAULT '{}',
  choice TEXT NOT NULL DEFAULT '',
  risk TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL DEFAULT '',
  probability REAL NOT NULL DEFAULT 0,
  threshold REAL NOT NULL DEFAULT 0,
  threshold_met INTEGER NOT NULL DEFAULT 0,
  applied INTEGER NOT NULL DEFAULT 0,
  allowlisted INTEGER NOT NULL DEFAULT 0,
  destructive INTEGER NOT NULL DEFAULT 0,
  auto_approved INTEGER NOT NULL DEFAULT 0,
  fallback INTEGER NOT NULL DEFAULT 0,
  fallback_reason TEXT NOT NULL DEFAULT '',
  skipped_reason TEXT NOT NULL DEFAULT '',
  cost_usd REAL NOT NULL DEFAULT 0,
  latency_ms INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  outcome TEXT NOT NULL DEFAULT '',
  outcome_source TEXT NOT NULL DEFAULT '',
  outcome_note TEXT NOT NULL DEFAULT '',
  damaging INTEGER NOT NULL DEFAULT 0,
  human_decision TEXT NOT NULL DEFAULT '',
  retry_outcome TEXT NOT NULL DEFAULT '',
  labeled_at TEXT,
  created_at TEXT NOT NULL,
  source_attempt INTEGER NOT NULL DEFAULT 0,
  step_input_tokens INTEGER NOT NULL DEFAULT 0,
  step_cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  step_cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  step_output_tokens INTEGER NOT NULL DEFAULT 0,
  step_reasoning_tokens INTEGER NOT NULL DEFAULT 0,
  step_cost_usd REAL NOT NULL DEFAULT 0,
  step_duration_ms INTEGER NOT NULL DEFAULT 0,
  human_wait_ms INTEGER NOT NULL DEFAULT 0,
  permission_wait_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_jev_learning_type ON jev_learning_outcomes(decision_type, project_id);
CREATE TABLE IF NOT EXISTS jev_calibration_aggregates (
  project_id TEXT NOT NULL,
  decision_type TEXT NOT NULL,
  bucket TEXT NOT NULL,
  total INTEGER NOT NULL DEFAULT 0,
  labeled INTEGER NOT NULL DEFAULT 0,
  hits INTEGER NOT NULL DEFAULT 0,
  false_positives INTEGER NOT NULL DEFAULT 0,
  false_negatives INTEGER NOT NULL DEFAULT 0,
  human_gate_hits INTEGER NOT NULL DEFAULT 0,
  damaging_false_positives INTEGER NOT NULL DEFAULT 0,
  destructive_auto_approved INTEGER NOT NULL DEFAULT 0,
  inconclusive INTEGER NOT NULL DEFAULT 0,
  unlabeled INTEGER NOT NULL DEFAULT 0,
  fallbacks INTEGER NOT NULL DEFAULT 0,
  cost_usd REAL NOT NULL DEFAULT 0,
  latency_ms_sum INTEGER NOT NULL DEFAULT 0,
  latency_count INTEGER NOT NULL DEFAULT 0,
  near_threshold INTEGER NOT NULL DEFAULT 0,
  near_threshold_labeled INTEGER NOT NULL DEFAULT 0,
  low_total INTEGER NOT NULL DEFAULT 0,
  low_labeled INTEGER NOT NULL DEFAULT 0,
  low_near_threshold_labeled INTEGER NOT NULL DEFAULT 0,
  low_false_positives INTEGER NOT NULL DEFAULT 0,
  low_damaging_false_positives INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (project_id, decision_type, bucket)
);
CREATE TABLE IF NOT EXISTS jev_calibration_fallbacks (
  project_id TEXT NOT NULL,
  decision_type TEXT NOT NULL,
  reason TEXT NOT NULL,
  count INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (project_id, decision_type, reason)
);
CREATE TABLE IF NOT EXISTS jev_calibration_baseline (
  project_id TEXT PRIMARY KEY,
  runs_total INTEGER NOT NULL DEFAULT 0,
  runs_completed INTEGER NOT NULL DEFAULT 0,
  runs_failed INTEGER NOT NULL DEFAULT 0,
  runs_canceled INTEGER NOT NULL DEFAULT 0,
  steps_total INTEGER NOT NULL DEFAULT 0,
  steps_completed INTEGER NOT NULL DEFAULT 0,
  steps_failed INTEGER NOT NULL DEFAULT 0,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  reasoning_tokens INTEGER NOT NULL DEFAULT 0,
  cost_usd REAL NOT NULL DEFAULT 0,
  duration_ms_sum INTEGER NOT NULL DEFAULT 0,
  duration_count INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS jev_calibration_baseline_seen (
  run_id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS global_assistant_messages (
  id TEXT PRIMARY KEY,
  role TEXT NOT NULL,
  content TEXT NOT NULL,
  actions TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL,
  opencode_message_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_global_assistant_messages ON global_assistant_messages(created_at);
CREATE TABLE IF NOT EXISTS global_assistant_receipts (
  target_id TEXT NOT NULL,
  action TEXT NOT NULL,
  result_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  PRIMARY KEY (target_id, action)
);
CREATE TABLE IF NOT EXISTS global_assistant_rewinds (
  target_id TEXT PRIMARY KEY,
  action TEXT NOT NULL,
  session_id TEXT NOT NULL,
  boundary_id TEXT NOT NULL,
  previous_id TEXT NOT NULL DEFAULT '',
  replacement_id TEXT NOT NULL DEFAULT '',
  replacement_text TEXT NOT NULL DEFAULT '',
  page_json TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS global_assistant_local_only (
  message_id TEXT PRIMARY KEY,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS app_settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS secrets (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL DEFAULT '',
  scope TEXT NOT NULL DEFAULT 'project',
  name TEXT NOT NULL,
  value_enc TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(project_id, scope, name)
);
`
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	// Migrate project-scoped Telegram channels from the first slice into the
	// global bot table. The old rows stay untouched for compatibility.
	_, _ = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO telegram_channels(id,name,token,chat_id,enabled,created_at,updated_at)
		SELECT c.id, COALESCE(p.name,'Telegram'), c.token, c.chat_id, c.enabled, c.created_at, c.updated_at
		FROM channels c LEFT JOIN projects p ON p.id=c.project_id`)
	// Additive upgrades for databases created by the first slice.
	for _, col := range []struct{ table, name, def string }{
		{"plans", "model", "TEXT NOT NULL DEFAULT ''"},
		{"plans", "effort", "TEXT NOT NULL DEFAULT ''"},
		{"steps", "effort", "TEXT NOT NULL DEFAULT ''"},
		{"steps", "skills", "TEXT NOT NULL DEFAULT '[]'"},
		{"run_steps", "effort", "TEXT NOT NULL DEFAULT ''"},
		{"run_steps", "skills", "TEXT NOT NULL DEFAULT '[]'"},
		{"run_steps", "model_used", "TEXT NOT NULL DEFAULT ''"},
		{"steps", "approval", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "approval", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "prior_input_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "prior_output_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "prior_cost_usd", "REAL NOT NULL DEFAULT 0"},
		{"run_steps", "cache_read_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "cache_write_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "reasoning_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "prior_cache_read_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "prior_cache_write_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "prior_reasoning_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "attempt", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "human_wait_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "permission_wait_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_learning_outcomes", "source_attempt", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_learning_outcomes", "step_input_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_learning_outcomes", "step_cache_read_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_learning_outcomes", "step_cache_write_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_learning_outcomes", "step_output_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_learning_outcomes", "step_reasoning_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_learning_outcomes", "step_cost_usd", "REAL NOT NULL DEFAULT 0"},
		{"jev_learning_outcomes", "step_duration_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_learning_outcomes", "human_wait_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_learning_outcomes", "permission_wait_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"run_steps", "prior_session_ids", "TEXT NOT NULL DEFAULT '[]'"},
		{"tasks", "repeat_seconds", "INTEGER NOT NULL DEFAULT 0"},
		{"tasks", "next_run_at", "TEXT"},
		{"tasks", "last_run_at", "TEXT"},
		{"tasks", "mode", "TEXT NOT NULL DEFAULT 'plan'"},
		{"tasks", "direct_prompt", "TEXT NOT NULL DEFAULT ''"},
		{"tasks", "directory", "TEXT NOT NULL DEFAULT ''"},
		{"tasks", "model", "TEXT NOT NULL DEFAULT ''"},
		{"tasks", "effort", "TEXT NOT NULL DEFAULT ''"},
		{"tasks", "skills", "TEXT NOT NULL DEFAULT '[]'"},
		{"tasks", "secrets", "TEXT NOT NULL DEFAULT '[]'"},
		{"steps", "secrets", "TEXT NOT NULL DEFAULT '[]'"},
		{"run_steps", "secrets", "TEXT NOT NULL DEFAULT '[]'"},
		{"plans", "hidden", "INTEGER NOT NULL DEFAULT 0"},
		{"runs", "title", "TEXT NOT NULL DEFAULT ''"},
		{"project_telegram", "notify_progress", "INTEGER NOT NULL DEFAULT 1"},
		{"projects", "jev_mode", "TEXT NOT NULL DEFAULT 'off'"},
		{"plans", "jev_mode", "TEXT NOT NULL DEFAULT ''"},
		{"steps", "jev_mode", "TEXT NOT NULL DEFAULT ''"},
		{"run_steps", "jev_mode", "TEXT NOT NULL DEFAULT ''"},
		{"run_steps", "jev_decision", "TEXT NOT NULL DEFAULT ''"},
		{"run_steps", "jev_routing", "TEXT NOT NULL DEFAULT ''"},
		{"run_steps", "jev_permissions", "TEXT NOT NULL DEFAULT '[]'"},
		{"runs", "jev_analysis", "TEXT NOT NULL DEFAULT ''"},
		{"global_assistant_messages", "opencode_message_id", "TEXT NOT NULL DEFAULT ''"},
		{"global_assistant_rewinds", "previous_id", "TEXT NOT NULL DEFAULT ''"},
		{"jev_calibration_aggregates", "low_total", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_calibration_aggregates", "low_labeled", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_calibration_aggregates", "low_near_threshold_labeled", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_calibration_aggregates", "low_false_positives", "INTEGER NOT NULL DEFAULT 0"},
		{"jev_calibration_aggregates", "low_damaging_false_positives", "INTEGER NOT NULL DEFAULT 0"},
		{"permission_reply_claims", "session_id", "TEXT NOT NULL DEFAULT ''"},
		{"permission_reply_claims", "request_id", "TEXT NOT NULL DEFAULT ''"},
		{"permission_reply_claims", "active", "INTEGER NOT NULL DEFAULT 1"},
		{"permission_reply_claims", "created_at", "TEXT NOT NULL DEFAULT ''"},
		{"assistant_permission_audits", "session_hash", "TEXT NOT NULL DEFAULT ''"},
		{"assistant_permission_audits", "request_hash", "TEXT NOT NULL DEFAULT ''"},
		{"security_permission_audits", "session_hash", "TEXT NOT NULL DEFAULT ''"},
		{"security_permission_audits", "request_hash", "TEXT NOT NULL DEFAULT ''"},
		{"telemetry_events", "session_hash", "TEXT NOT NULL DEFAULT ''"},
		{"telemetry_events", "ref_hash", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := s.ensureColumn(ctx, col.table, col.name, col.def); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureColumn(ctx context.Context, table, column, def string) error {
	rows, err := s.db.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN "+column+" "+def)
	return err
}

func encodeSkills(skills []string) string {
	if len(skills) == 0 {
		return "[]"
	}
	raw, _ := json.Marshal(skills)
	return string(raw)
}

func decodeSkills(raw string) []string {
	if raw == "" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func now() time.Time           { return time.Now().UTC() }
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
func parseStamp(v string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, v)
	return t
}
func parseStampPtr(v sql.NullString) *time.Time {
	if !v.Valid || v.String == "" {
		return nil
	}
	t := parseStamp(v.String)
	return &t
}
func newID() string { return uuid.NewString() }

// ---- projects ----

func (s *Store) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,path,description,jev_mode,created_at,updated_at FROM projects ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		var p Project
		var created, updated string
		if err := rows.Scan(&p.ID, &p.Name, &p.Path, &p.Description, &p.JevMode, &created, &updated); err != nil {
			return nil, err
		}
		p.CreatedAt, p.UpdatedAt = parseStamp(created), parseStamp(updated)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetProject(ctx context.Context, id string) (Project, error) {
	var p Project
	var created, updated string
	err := s.db.QueryRowContext(ctx, `SELECT id,name,path,description,jev_mode,created_at,updated_at FROM projects WHERE id=?`, id).
		Scan(&p.ID, &p.Name, &p.Path, &p.Description, &p.JevMode, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	p.CreatedAt, p.UpdatedAt = parseStamp(created), parseStamp(updated)
	return p, nil
}

func (s *Store) CreateProject(ctx context.Context, p Project) (Project, error) {
	if p.ID == "" {
		p.ID = newID()
	}
	if strings.TrimSpace(p.JevMode) == "" {
		p.JevMode = JevModeOff
	}
	p.CreatedAt, p.UpdatedAt = now(), now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO projects(id,name,path,description,jev_mode,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
		p.ID, p.Name, p.Path, p.Description, p.JevMode, stamp(p.CreatedAt), stamp(p.UpdatedAt))
	return p, err
}

func (s *Store) UpdateProject(ctx context.Context, p Project) (Project, error) {
	if strings.TrimSpace(p.JevMode) == "" {
		p.JevMode = JevModeOff
	}
	p.UpdatedAt = now()
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET name=?,path=?,description=?,jev_mode=?,updated_at=? WHERE id=?`,
		p.Name, p.Path, p.Description, p.JevMode, stamp(p.UpdatedAt), p.ID)
	if err != nil {
		return p, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return p, ErrNotFound
	}
	return s.GetProject(ctx, p.ID)
}

func (s *Store) DeleteProject(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM tool_policies WHERE project_id=?`, id)
	return nil
}

// ---- tasks ----

func (s *Store) ListTasks(ctx context.Context, projectID string) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,title,description,status,priority,due_at,plan_id,repeat_seconds,next_run_at,last_run_at,mode,direct_prompt,directory,model,effort,skills,secrets,created_at,updated_at FROM tasks WHERE project_id=? ORDER BY priority DESC, created_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := s.attachTasks(ctx, out); err != nil {
		return nil, err
	}
	return out, rows.Err()
}

func scanTask(sc interface{ Scan(...any) error }) (Task, error) {
	var t Task
	var due, next, last sql.NullString
	var plan sql.NullString
	var skills, secrets, created, updated string
	if err := sc.Scan(&t.ID, &t.ProjectID, &t.Title, &t.Description, &t.Status, &t.Priority, &due, &plan, &t.RepeatSeconds, &next, &last, &t.Mode, &t.DirectPrompt, &t.Directory, &t.Model, &t.Effort, &skills, &secrets, &created, &updated); err != nil {
		return t, err
	}
	t.DueAt = parseStampPtr(due)
	t.NextRunAt = parseStampPtr(next)
	t.LastRunAt = parseStampPtr(last)
	if plan.Valid && plan.String != "" {
		t.PlanID = &plan.String
	}
	t.Skills = decodeSkills(skills)
	t.Secrets = decodeSkills(secrets)
	t.CreatedAt, t.UpdatedAt = parseStamp(created), parseStamp(updated)
	return t, nil
}

func (s *Store) CreateTask(ctx context.Context, t Task) (Task, error) {
	if t.ID == "" {
		t.ID = newID()
	}
	if t.Status == "" {
		t.Status = TaskInbox
	}
	t.CreatedAt, t.UpdatedAt = now(), now()
	var due, plan, next, last any
	if t.DueAt != nil {
		due = stamp(*t.DueAt)
	}
	if t.PlanID != nil && *t.PlanID != "" {
		plan = *t.PlanID
	}
	if t.NextRunAt != nil {
		next = stamp(*t.NextRunAt)
	}
	if t.LastRunAt != nil {
		last = stamp(*t.LastRunAt)
	}
	if t.Mode == "" {
		t.Mode = TaskModePlan
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO tasks(id,project_id,title,description,status,priority,due_at,plan_id,repeat_seconds,next_run_at,last_run_at,mode,direct_prompt,directory,model,effort,skills,secrets,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.ProjectID, t.Title, t.Description, t.Status, t.Priority, due, plan, t.RepeatSeconds, next, last, t.Mode, t.DirectPrompt, t.Directory, t.Model, t.Effort, encodeSkills(t.Skills), encodeSkills(t.Secrets), stamp(t.CreatedAt), stamp(t.UpdatedAt))
	return t, err
}

func (s *Store) UpdateTask(ctx context.Context, t Task) (Task, error) {
	t.UpdatedAt = now()
	var due, plan, next, last any
	if t.DueAt != nil {
		due = stamp(*t.DueAt)
	}
	if t.PlanID != nil && *t.PlanID != "" {
		plan = *t.PlanID
	}
	if t.NextRunAt != nil {
		next = stamp(*t.NextRunAt)
	}
	if t.LastRunAt != nil {
		last = stamp(*t.LastRunAt)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET title=?,description=?,status=?,priority=?,due_at=?,plan_id=?,repeat_seconds=?,next_run_at=?,last_run_at=?,mode=?,direct_prompt=?,directory=?,model=?,effort=?,skills=?,secrets=?,updated_at=? WHERE id=?`,
		t.Title, t.Description, t.Status, t.Priority, due, plan, t.RepeatSeconds, next, last, t.Mode, t.DirectPrompt, t.Directory, t.Model, t.Effort, encodeSkills(t.Skills), encodeSkills(t.Secrets), stamp(t.UpdatedAt), t.ID)
	if err != nil {
		return t, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return t, ErrNotFound
	}
	return s.GetTask(ctx, t.ID)
}

func (s *Store) GetTask(ctx context.Context, id string) (Task, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,project_id,title,description,status,priority,due_at,plan_id,repeat_seconds,next_run_at,last_run_at,mode,direct_prompt,directory,model,effort,skills,secrets,created_at,updated_at FROM tasks WHERE id=?`, id)
	t, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err == nil {
		if byTask, aerr := s.TaskAttachments(ctx, []string{t.ID}); aerr == nil {
			t.Attachments = byTask[t.ID]
		}
	}
	return t, err
}

func (s *Store) DueTasks(ctx context.Context, now time.Time, limit int) ([]Task, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,title,description,status,priority,due_at,plan_id,repeat_seconds,next_run_at,last_run_at,mode,direct_prompt,directory,model,effort,skills,secrets,created_at,updated_at FROM tasks WHERE repeat_seconds>0 AND (next_run_at IS NULL OR next_run_at<=?) AND status NOT IN (?,?) ORDER BY COALESCE(next_run_at,'') LIMIT ?`,
		stamp(now), TaskDone, TaskCanceled, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := s.attachTasks(ctx, out); err != nil {
		return nil, err
	}
	return out, rows.Err()
}

func (s *Store) TouchTaskSchedule(ctx context.Context, id string, next time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET last_run_at=?,next_run_at=?,updated_at=? WHERE id=?`,
		stamp(now()), stamp(next), stamp(now()), id)
	return err
}

func (s *Store) ActiveRunForTask(ctx context.Context, taskID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM runs WHERE task_id=? AND status IN (?,?,?)`,
		taskID, RunQueued, RunRunning, RunWaiting).Scan(&n)
	return n > 0, err
}

func (s *Store) DeleteTask(ctx context.Context, id string) error {
	if err := s.DeleteTaskAttachments(ctx, id); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- plans ----

func (s *Store) ListPlans(ctx context.Context, projectID string) ([]Plan, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,name,description,enabled,hidden,model,effort,jev_mode,created_at,updated_at FROM plans WHERE project_id=? AND hidden=0 ORDER BY name`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Plan
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Steps, err = s.ListSteps(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		s.attachLatestRun(ctx, &out[i])
	}
	return out, nil
}

func scanPlan(sc interface{ Scan(...any) error }) (Plan, error) {
	var p Plan
	var enabled int
	var created, updated string
	var hidden int
	if err := sc.Scan(&p.ID, &p.ProjectID, &p.Name, &p.Description, &enabled, &hidden, &p.Model, &p.Effort, &p.JevMode, &created, &updated); err != nil {
		return p, err
	}
	p.Hidden = hidden == 1
	p.Enabled = enabled == 1
	p.CreatedAt, p.UpdatedAt = parseStamp(created), parseStamp(updated)
	return p, nil
}

func (s *Store) GetPlan(ctx context.Context, id string) (Plan, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,project_id,name,description,enabled,hidden,model,effort,jev_mode,created_at,updated_at FROM plans WHERE id=?`, id)
	p, err := scanPlan(row)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	p.Steps, err = s.ListSteps(ctx, p.ID)
	if err != nil {
		return p, err
	}
	s.attachLatestRun(ctx, &p)
	return p, nil
}

// attachLatestRun projects the newest run onto the plan for the planner UI.
func (s *Store) attachLatestRun(ctx context.Context, p *Plan) {
	var id, status, started string
	err := s.db.QueryRowContext(ctx, `SELECT id,status,started_at FROM runs WHERE plan_id=? ORDER BY started_at DESC LIMIT 1`, p.ID).
		Scan(&id, &status, &started)
	if err != nil {
		return
	}
	p.LastRunID, p.LastRunStatus = id, status
	t := parseStamp(started)
	p.LastRunAt = &t
}

func (s *Store) ListSteps(ctx context.Context, planID string) ([]Step, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,plan_id,position,stage,title,prompt,directory,model,effort,jev_mode,skills,secrets,approval FROM steps WHERE plan_id=? ORDER BY position`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Step
	for rows.Next() {
		var st Step
		var skills, secrets string
		var approval int
		if err := rows.Scan(&st.ID, &st.PlanID, &st.Position, &st.Stage, &st.Title, &st.Prompt, &st.Directory, &st.Model, &st.Effort, &st.JevMode, &skills, &secrets, &approval); err != nil {
			return nil, err
		}
		st.Approval = approval == 1
		st.Secrets = decodeSkills(secrets)
		st.Skills = decodeSkills(skills)
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Store) CreatePlan(ctx context.Context, p Plan) (Plan, error) {
	if p.ID == "" {
		p.ID = newID()
	}
	p.CreatedAt, p.UpdatedAt = now(), now()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO plans(id,project_id,name,description,enabled,hidden,model,effort,jev_mode,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.ProjectID, p.Name, p.Description, boolInt(p.Enabled), boolInt(p.Hidden), p.Model, p.Effort, p.JevMode, stamp(p.CreatedAt), stamp(p.UpdatedAt)); err != nil {
		return p, err
	}
	if err := s.replaceSteps(ctx, p.ID, p.Steps); err != nil {
		return p, err
	}
	return s.GetPlan(ctx, p.ID)
}

// SavePlan updates the plan and replaces its steps in one transaction. The
// run history keeps its own snapshot, so editing a plan never rewrites a run.
func (s *Store) SavePlan(ctx context.Context, p Plan) (Plan, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer func() { _ = tx.Rollback() }()
	p.UpdatedAt = now()
	res, err := tx.ExecContext(ctx, `UPDATE plans SET name=?,description=?,enabled=?,model=?,effort=?,jev_mode=?,updated_at=? WHERE id=?`,
		p.Name, p.Description, boolInt(p.Enabled), p.Model, p.Effort, p.JevMode, stamp(p.UpdatedAt), p.ID)
	if err != nil {
		return p, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return p, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM steps WHERE plan_id=?`, p.ID); err != nil {
		return p, err
	}
	for i, st := range p.Steps {
		id := st.ID
		if id == "" {
			id = newID()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO steps(id,plan_id,position,stage,title,prompt,directory,model,effort,jev_mode,skills,secrets,approval) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, p.ID, i, st.Stage, st.Title, st.Prompt, st.Directory, st.Model, st.Effort, st.JevMode, encodeSkills(st.Skills), encodeSkills(st.Secrets), boolInt(st.Approval)); err != nil {
			return p, err
		}
	}
	if err := tx.Commit(); err != nil {
		return p, err
	}
	return s.GetPlan(ctx, p.ID)
}

func (s *Store) replaceSteps(ctx context.Context, planID string, steps []Step) error {
	for i, st := range steps {
		id := st.ID
		if id == "" {
			id = newID()
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO steps(id,plan_id,position,stage,title,prompt,directory,model,effort,jev_mode,skills,secrets,approval) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, planID, i, st.Stage, st.Title, st.Prompt, st.Directory, st.Model, st.Effort, st.JevMode, encodeSkills(st.Skills), encodeSkills(st.Secrets), boolInt(st.Approval)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeletePlan(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM plans WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// ---- runs ----

// CreateRun snapshots the plan steps into run_steps so later edits to the plan
// never change the meaning of an old run.
func resolveJevMode(projectMode, planMode, stepMode string) string {
	mode := strings.TrimSpace(projectMode)
	if mode == "" {
		mode = JevModeOff
	}
	if v := strings.TrimSpace(planMode); v != "" {
		mode = v
	}
	if v := strings.TrimSpace(stepMode); v != "" {
		mode = v
	}
	return mode
}

func (s *Store) CreateRun(ctx context.Context, planID, taskID, trigger string) (Run, error) {
	plan, err := s.GetPlan(ctx, planID)
	if err != nil {
		return Run{}, err
	}
	if len(plan.Steps) == 0 {
		return Run{}, fmt.Errorf("plan has no steps")
	}
	project, err := s.GetProject(ctx, plan.ProjectID)
	if err != nil {
		return Run{}, err
	}
	run := Run{ID: newID(), PlanID: planID, Title: plan.Name, Status: RunQueued, Trigger: trigger, StartedAt: now()}
	if taskID != "" {
		run.TaskID = &taskID
		if task, err := s.GetTask(ctx, taskID); err == nil && strings.TrimSpace(task.Title) != "" {
			run.Title = task.Title
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var task any
	if run.TaskID != nil {
		task = *run.TaskID
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO runs(id,plan_id,title,task_id,status,trigger,started_at) VALUES(?,?,?,?,?,?,?)`,
		run.ID, run.PlanID, run.Title, task, run.Status, run.Trigger, stamp(run.StartedAt)); err != nil {
		return Run{}, err
	}
	for i, st := range plan.Steps {
		model, effort := st.Model, st.Effort
		if strings.TrimSpace(model) == "" {
			model = plan.Model
		}
		if strings.TrimSpace(effort) == "" {
			effort = plan.Effort
		}
		jevMode := resolveJevMode(project.JevMode, plan.JevMode, st.JevMode)
		if _, err := tx.ExecContext(ctx, `INSERT INTO run_steps(id,run_id,step_id,position,stage,title,prompt,directory,model,effort,jev_mode,skills,secrets,approval,status) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			newID(), run.ID, st.ID, i, st.Stage, st.Title, st.Prompt, st.Directory, model, effort, jevMode, encodeSkills(st.Skills), encodeSkills(st.Secrets), boolInt(st.Approval), StepPending); err != nil {
			return Run{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Run{}, err
	}
	return s.GetRun(ctx, run.ID)
}

// EnsureDirectPlan returns the hidden plan that anchors direct-task runs.
func (s *Store) EnsureDirectPlan(ctx context.Context, projectID string) (Plan, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM plans WHERE project_id=? AND hidden=1 LIMIT 1`, projectID).Scan(&id)
	if err == nil {
		return s.GetPlan(ctx, id)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Plan{}, err
	}
	return s.CreatePlan(ctx, Plan{ProjectID: projectID, Name: "Tarea directa", Enabled: true, Hidden: true})
}

// CreateDirectRun snapshots one ad-hoc instruction as a run without exposing a
// plan to the person. The hidden plan keeps the runtime/DB contract stable.
func (s *Store) CreateDirectRun(ctx context.Context, projectID, taskID, title, prompt, directory, model, effort string, skills, secrets []string) (Run, error) {
	plan, err := s.EnsureDirectPlan(ctx, projectID)
	if err != nil {
		return Run{}, err
	}
	project, err := s.GetProject(ctx, projectID)
	if err != nil {
		return Run{}, err
	}
	run := Run{ID: newID(), PlanID: plan.ID, Title: title, Status: RunQueued, Trigger: "direct", StartedAt: now()}
	if taskID != "" {
		run.TaskID = &taskID
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var task any
	if run.TaskID != nil {
		task = *run.TaskID
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO runs(id,plan_id,title,task_id,status,trigger,started_at) VALUES(?,?,?,?,?,?,?)`,
		run.ID, run.PlanID, run.Title, task, run.Status, run.Trigger, stamp(run.StartedAt)); err != nil {
		return Run{}, err
	}
	jevMode := resolveJevMode(project.JevMode, plan.JevMode, "")
	if _, err := tx.ExecContext(ctx, `INSERT INTO run_steps(id,run_id,step_id,position,stage,title,prompt,directory,model,effort,jev_mode,skills,secrets,approval,status) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		newID(), run.ID, "direct-"+run.ID, 0, "Directa", title, prompt, directory, model, effort, jevMode, encodeSkills(skills), encodeSkills(secrets), 0, StepPending); err != nil {
		return Run{}, err
	}
	if err := tx.Commit(); err != nil {
		return Run{}, err
	}
	return s.GetRun(ctx, run.ID)
}

func (s *Store) GetRun(ctx context.Context, id string) (Run, error) {
	var r Run
	var task sql.NullString
	var finished sql.NullString
	var started string
	var jevAnalysis string
	err := s.db.QueryRowContext(ctx, `SELECT id,plan_id,title,task_id,status,trigger,error,started_at,finished_at,jev_analysis FROM runs WHERE id=?`, id).
		Scan(&r.ID, &r.PlanID, &r.Title, &task, &r.Status, &r.Trigger, &r.Error, &started, &finished, &jevAnalysis)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.StartedAt = parseStamp(started)
	r.FinishedAt = parseStampPtr(finished)
	if task.Valid && task.String != "" {
		r.TaskID = &task.String
	}
	if raw := strings.TrimSpace(jevAnalysis); raw != "" {
		var a JevAnalysis
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return r, fmt.Errorf("decode jev_analysis: %w", err)
		}
		r.JevAnalysis = &a
	}
	r.Steps, err = s.ListRunSteps(ctx, r.ID)
	return r, err
}

func (s *Store) ListRunSteps(ctx context.Context, runID string) ([]RunStep, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,run_id,step_id,position,stage,title,prompt,directory,model,effort,jev_mode,skills,secrets,approval,model_used,status,session_id,output,error,input_tokens,output_tokens,cache_read_tokens,cache_write_tokens,reasoning_tokens,cost_usd,prior_input_tokens,prior_output_tokens,prior_cache_read_tokens,prior_cache_write_tokens,prior_reasoning_tokens,prior_cost_usd,prior_session_ids,attempt,human_wait_ms,permission_wait_ms,started_at,finished_at,jev_decision,jev_routing,jev_permissions FROM run_steps WHERE run_id=? ORDER BY position`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunStep
	for rows.Next() {
		var rs RunStep
		var started, finished sql.NullString
		var skills, secrets, priorSessions, jevDecision, jevRouting, jevPermissions string
		var approval int
		if err := rows.Scan(&rs.ID, &rs.RunID, &rs.StepID, &rs.Position, &rs.Stage, &rs.Title, &rs.Prompt, &rs.Directory, &rs.Model, &rs.Effort, &rs.JevMode, &skills, &secrets, &approval, &rs.ModelUsed, &rs.Status, &rs.SessionID, &rs.Output, &rs.Error, &rs.InputTokens, &rs.OutputTokens, &rs.CacheReadTokens, &rs.CacheWriteTokens, &rs.ReasoningTokens, &rs.CostUSD, &rs.PriorInputTokens, &rs.PriorOutputTokens, &rs.PriorCacheReadTokens, &rs.PriorCacheWriteTokens, &rs.PriorReasoningTokens, &rs.PriorCostUSD, &priorSessions, &rs.Attempt, &rs.HumanWaitMS, &rs.PermissionWaitMS, &started, &finished, &jevDecision, &jevRouting, &jevPermissions); err != nil {
			return nil, err
		}
		if raw := strings.TrimSpace(jevRouting); raw != "" {
			var r JevRouting
			if err := json.Unmarshal([]byte(raw), &r); err != nil {
				return nil, fmt.Errorf("decode jev_routing: %w", err)
			}
			rs.JevRouting = &r
		}
		if raw := strings.TrimSpace(jevPermissions); raw != "" && raw != "[]" {
			if err := json.Unmarshal([]byte(raw), &rs.JevPermissions); err != nil {
				return nil, fmt.Errorf("decode jev_permissions: %w", err)
			}
		}
		rs.PriorSessionIDs = decodeSkills(priorSessions)
		rs.Skills = decodeSkills(skills)
		rs.Secrets = decodeSkills(secrets)
		rs.Approval = approval == 1
		rs.StartedAt = parseStampPtr(started)
		rs.FinishedAt = parseStampPtr(finished)
		if raw := strings.TrimSpace(jevDecision); raw != "" {
			if strings.HasPrefix(raw, "[") {
				if err := json.Unmarshal([]byte(raw), &rs.JevDecisions); err != nil {
					return nil, fmt.Errorf("decode jev_decisions: %w", err)
				}
			} else {
				var d JevDecision
				if err := json.Unmarshal([]byte(raw), &d); err != nil {
					return nil, fmt.Errorf("decode jev_decision: %w", err)
				}
				rs.JevDecisions = []JevDecision{d}
			}
			if len(rs.JevDecisions) > 0 {
				last := rs.JevDecisions[len(rs.JevDecisions)-1]
				rs.JevDecision = &last
			}
		}
		out = append(out, rs)
	}
	return out, rows.Err()
}

func (s *Store) ListRuns(ctx context.Context, projectID string, limit int) ([]Run, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	query := `SELECT r.id FROM runs r JOIN plans p ON p.id=r.plan_id WHERE p.project_id=? ORDER BY r.started_at DESC LIMIT ?`
	rows, err := s.db.QueryContext(ctx, query, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Run, 0, len(ids))
	for _, id := range ids {
		r, err := s.GetRun(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// RetryRunFrom resets a failed/canceled run so the runner can continue from a
// chosen step. Steps before that position keep their history; the chosen step
// and the ones after it go back to pending.
func (s *Store) RetryRunFrom(ctx context.Context, runID, stepID string) (Run, int, []string, error) {
	run, err := s.GetRun(ctx, runID)
	if err != nil {
		return Run{}, 0, nil, err
	}
	if run.Status == RunRunning || run.Status == RunQueued || run.Status == RunWaiting {
		return Run{}, 0, nil, fmt.Errorf("la ejecución todavía está activa")
	}
	start := -1
	if stepID != "" {
		for i, step := range run.Steps {
			if step.ID == stepID {
				start = i
				break
			}
		}
		if start < 0 {
			return Run{}, 0, nil, fmt.Errorf("paso no encontrado")
		}
	} else {
		for i, step := range run.Steps {
			if step.Status == StepFailed || step.Status == StepPending {
				start = i
				break
			}
		}
	}
	if start < 0 {
		return Run{}, 0, nil, fmt.Errorf("no hay un paso fallido o pendiente para reintentar")
	}
	var oldSessions []string
	rows, err := s.db.QueryContext(ctx, `SELECT session_id FROM run_steps WHERE run_id=? AND position>=? AND session_id<>''`, runID, start)
	if err != nil {
		return Run{}, 0, nil, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return Run{}, 0, nil, err
		}
		oldSessions = append(oldSessions, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Run{}, 0, nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, 0, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	title := run.Title
	if run.TaskID != nil {
		if task, err := s.GetTask(ctx, *run.TaskID); err == nil && strings.TrimSpace(task.Title) != "" {
			title = task.Title
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET title=?, status=?, error='', started_at=?, finished_at=NULL, jev_analysis='' WHERE id=?`,
		title, RunQueued, stamp(now()), runID); err != nil {
		return Run{}, 0, nil, err
	}
	for i := start; i < len(run.Steps); i++ {
		step := run.Steps[i]
		priorSessions := append([]string{}, step.PriorSessionIDs...)
		if step.SessionID != "" {
			priorSessions = append(priorSessions, step.SessionID)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE run_steps SET status=?, session_id='', output='', error='', model_used='', input_tokens=0, output_tokens=0, cache_read_tokens=0, cache_write_tokens=0, reasoning_tokens=0, cost_usd=0, human_wait_ms=0, permission_wait_ms=0, jev_decision='', jev_routing='', jev_permissions='[]',
			prior_input_tokens=prior_input_tokens+?, prior_output_tokens=prior_output_tokens+?, prior_cache_read_tokens=prior_cache_read_tokens+?, prior_cache_write_tokens=prior_cache_write_tokens+?, prior_reasoning_tokens=prior_reasoning_tokens+?, prior_cost_usd=prior_cost_usd+?, prior_session_ids=?, started_at=NULL, finished_at=NULL WHERE id=?`,
			StepPending, step.InputTokens, step.OutputTokens, step.CacheReadTokens, step.CacheWriteTokens, step.ReasoningTokens, step.CostUSD, encodeSkills(priorSessions), step.ID); err != nil {
			return Run{}, 0, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Run{}, 0, nil, err
	}
	updated, err := s.GetRun(ctx, runID)
	return updated, start, oldSessions, err
}

func (s *Store) UpdateRun(ctx context.Context, r Run) error {
	var finished any
	if r.FinishedAt != nil {
		finished = stamp(*r.FinishedAt)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET status=?,error=?,finished_at=? WHERE id=?`, r.Status, r.Error, finished, r.ID)
	return err
}

func (s *Store) UpdateRunStep(ctx context.Context, rs RunStep) error {
	var started, finished any
	if rs.StartedAt != nil {
		started = stamp(*rs.StartedAt)
	}
	if rs.FinishedAt != nil {
		finished = stamp(*rs.FinishedAt)
	}
	ensureRunStepJevIDs(&rs)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	clear := learningClearTime(ctx, tx)
	afterBarrier := func(at time.Time) bool {
		if clear.IsZero() {
			return true
		}
		return !at.IsZero() && at.After(clear)
	}
	decision := ""
	if len(rs.JevDecisions) > 0 {
		kept := make([]JevDecision, 0, len(rs.JevDecisions))
		for _, d := range rs.JevDecisions {
			if afterBarrier(d.CreatedAt) {
				kept = append(kept, sanitizeJevDecision(d))
			}
		}
		if len(kept) > 0 {
			raw, err := json.Marshal(kept)
			if err != nil {
				return err
			}
			decision = string(raw)
		}
	} else if rs.JevDecision != nil && afterBarrier(rs.JevDecision.CreatedAt) {
		d := sanitizeJevDecision(*rs.JevDecision)
		raw, err := json.Marshal(&d)
		if err != nil {
			return err
		}
		decision = string(raw)
	}
	routing := ""
	if rs.JevRouting != nil && afterBarrier(rs.JevRouting.CreatedAt) {
		r := sanitizeJevRouting(*rs.JevRouting)
		raw, err := json.Marshal(&r)
		if err != nil {
			return err
		}
		routing = string(raw)
	}
	permissions := "[]"
	if len(rs.JevPermissions) > 0 {
		// The first human decision on an embedded record is final: a stale
		// runner snapshot must not overwrite (or erase) a resolve that
		// already landed on the step, and identity hashes stamped earlier
		// survive a snapshot that only carries the redacted ids.
		var existingPerms []JevPermissionDecision
		var existingRaw string
		if err := tx.QueryRowContext(ctx, `SELECT jev_permissions FROM run_steps WHERE id=?`, rs.ID).Scan(&existingRaw); err == nil {
			_ = json.Unmarshal([]byte(existingRaw), &existingPerms)
		}
		kept := make([]JevPermissionDecision, 0, len(rs.JevPermissions))
		for _, p := range rs.JevPermissions {
			if !afterBarrier(p.CreatedAt) {
				continue
			}
			stampPermissionIdentity(&p)
			for _, old := range existingPerms {
				same := (p.ID != "" && old.ID == p.ID) ||
					permissionIdentityFromRecord(p).matchRecord(old) == permissionMatchStrong
				if !same {
					continue
				}
				if isPermissionClaimHash(old.SessionHash, permissionRawHashPrefix) {
					p.SessionHash = old.SessionHash
				}
				if isPermissionClaimHash(old.RequestHash, permissionRawHashPrefix) {
					p.RequestHash = old.RequestHash
				}
				if old.HumanDecision != "" && p.HumanDecision != old.HumanDecision {
					p.HumanDecision = old.HumanDecision
					p.ResolvedAt = old.ResolvedAt
					p.WaitMS = old.WaitMS
					if old.OutcomeSource == JevOutcomeSourceHuman {
						p.Outcome, p.OutcomeSource = old.Outcome, old.OutcomeSource
						p.LabeledAt, p.OutcomeNote, p.Damaging = old.LabeledAt, old.OutcomeNote, old.Damaging
					}
					if old.ReplyState != "" {
						p.ReplyState = old.ReplyState
					}
				}
				break
			}
			kept = append(kept, sanitizePermissionDecision(p))
		}
		if len(kept) > 0 {
			raw, err := json.Marshal(kept)
			if err != nil {
				return err
			}
			permissions = string(raw)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE run_steps SET status=?,session_id=?,output=?,error=?,model_used=?,input_tokens=?,output_tokens=?,cache_read_tokens=?,cache_write_tokens=?,reasoning_tokens=?,cost_usd=?,prior_input_tokens=?,prior_output_tokens=?,prior_cache_read_tokens=?,prior_cache_write_tokens=?,prior_reasoning_tokens=?,prior_cost_usd=?,prior_session_ids=?,attempt=?,human_wait_ms=?,permission_wait_ms=?,started_at=?,finished_at=?,jev_decision=?,jev_routing=?,jev_permissions=? WHERE id=?`,
		rs.Status, rs.SessionID, rs.Output, rs.Error, rs.ModelUsed, rs.InputTokens, rs.OutputTokens, rs.CacheReadTokens, rs.CacheWriteTokens, rs.ReasoningTokens, rs.CostUSD,
		rs.PriorInputTokens, rs.PriorOutputTokens, rs.PriorCacheReadTokens, rs.PriorCacheWriteTokens, rs.PriorReasoningTokens, rs.PriorCostUSD, encodeSkills(rs.PriorSessionIDs),
		rs.Attempt, rs.HumanWaitMS, rs.PermissionWaitMS,
		started, finished, decision, routing, permissions, rs.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FinishRun(ctx context.Context, id, status, errMsg string) error {
	var finished any = stamp(now())
	if errMsg == "" {
		errMsg = ""
	}
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET status=?,error=?,finished_at=? WHERE id=?`, status, errMsg, finished, id)
	return err
}

// FailInterruptedRuns closes the runs a previous daemon left queued or running.
// The session may still exist in opencode, but Nexus no longer owns its live
// state; pretending it is still running would lie in the UI.
func (s *Store) FailInterruptedRuns(ctx context.Context) (int64, error) {
	nowStamp := stamp(now())
	res, err := s.db.ExecContext(ctx, `UPDATE runs SET status=?, error=?, finished_at=? WHERE status IN (?,?)`,
		RunFailed, "daemon reiniciado", nowStamp, RunQueued, RunRunning)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if _, err := s.db.ExecContext(ctx, `UPDATE run_steps SET status=?, error=?, finished_at=? WHERE status IN (?,?)`,
		StepFailed, "daemon reiniciado", nowStamp, StepPending, StepRunning); err != nil {
		return n, err
	}
	return n, nil
}

// ---- assistant ----

type AssistantMessage struct {
	ID                string       `json:"id"`
	ProjectID         string       `json:"project_id"`
	Role              string       `json:"role"`
	Content           string       `json:"content"`
	Actions           string       `json:"actions"`
	Attachments       []Attachment `json:"attachments,omitempty"`
	CreatedAt         time.Time    `json:"created_at"`
	OpencodeMessageID string       `json:"-"`
}

func (s *Store) AssistantSession(ctx context.Context, projectID string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT session_id FROM assistant_sessions WHERE project_id=?`, projectID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

func (s *Store) SetAssistantSession(ctx context.Context, projectID, sessionID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO assistant_sessions(project_id,session_id,created_at) VALUES(?,?,?)
		ON CONFLICT(project_id) DO UPDATE SET session_id=excluded.session_id`,
		projectID, sessionID, stamp(now()))
	return err
}

func (s *Store) AddAssistantMessage(ctx context.Context, msg AssistantMessage) (AssistantMessage, error) {
	if msg.ID == "" {
		msg.ID = newID()
	}
	msg.CreatedAt = now()
	if msg.Actions == "" {
		msg.Actions = "[]"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO assistant_messages(id,project_id,role,content,actions,created_at) VALUES(?,?,?,?,?,?)`,
		msg.ID, msg.ProjectID, msg.Role, msg.Content, msg.Actions, stamp(msg.CreatedAt))
	return msg, err
}

func (s *Store) ListAssistantMessages(ctx context.Context, projectID string, limit int) ([]AssistantMessage, error) {
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,role,content,actions,created_at FROM assistant_messages WHERE project_id=? ORDER BY created_at DESC LIMIT ?`, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AssistantMessage
	for rows.Next() {
		var m AssistantMessage
		var created string
		if err := rows.Scan(&m.ID, &m.ProjectID, &m.Role, &m.Content, &m.Actions, &created); err != nil {
			return nil, err
		}
		m.CreatedAt = parseStamp(created)
		out = append(out, m)
	}
	if err := s.attachMessages(ctx, out); err != nil {
		return nil, err
	}
	// Oldest first for the chat.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// ---- channels ----

func (s *Store) ListChannels(ctx context.Context, projectID string) ([]Channel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,kind,token,chat_id,enabled,created_at,updated_at FROM channels WHERE project_id=? ORDER BY created_at`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ListEnabledChannels(ctx context.Context) ([]Channel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,kind,token,chat_id,enabled,created_at,updated_at FROM channels WHERE enabled=1 AND kind='telegram' ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanChannel(sc interface{ Scan(...any) error }) (Channel, error) {
	var c Channel
	var enabled int
	var created, updated string
	if err := sc.Scan(&c.ID, &c.ProjectID, &c.Kind, &c.Token, &c.ChatID, &enabled, &created, &updated); err != nil {
		return c, err
	}
	c.Enabled = enabled == 1
	c.CreatedAt, c.UpdatedAt = parseStamp(created), parseStamp(updated)
	return c, nil
}

func (s *Store) CreateChannel(ctx context.Context, c Channel) (Channel, error) {
	if c.ID == "" {
		c.ID = newID()
	}
	if c.Kind == "" {
		c.Kind = "telegram"
	}
	c.CreatedAt, c.UpdatedAt = now(), now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO channels(id,project_id,kind,token,chat_id,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		c.ID, c.ProjectID, c.Kind, c.Token, c.ChatID, boolInt(c.Enabled), stamp(c.CreatedAt), stamp(c.UpdatedAt))
	return c, err
}

func (s *Store) UpdateChannel(ctx context.Context, c Channel) (Channel, error) {
	c.UpdatedAt = now()
	res, err := s.db.ExecContext(ctx, `UPDATE channels SET token=?,chat_id=?,enabled=?,updated_at=? WHERE id=?`,
		c.Token, c.ChatID, boolInt(c.Enabled), stamp(c.UpdatedAt), c.ID)
	if err != nil {
		return c, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return c, ErrNotFound
	}
	return s.GetChannel(ctx, c.ID)
}

func (s *Store) UpdateChannelChatID(ctx context.Context, id, chatID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE channels SET chat_id=?, updated_at=? WHERE id=?`, chatID, stamp(now()), id)
	return err
}

func (s *Store) GetChannel(ctx context.Context, id string) (Channel, error) {
	var c Channel
	var enabled int
	var created, updated string
	err := s.db.QueryRowContext(ctx, `SELECT id,project_id,kind,token,chat_id,enabled,created_at,updated_at FROM channels WHERE id=?`, id).
		Scan(&c.ID, &c.ProjectID, &c.Kind, &c.Token, &c.ChatID, &enabled, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.Enabled = enabled == 1
	c.CreatedAt, c.UpdatedAt = parseStamp(created), parseStamp(updated)
	return c, nil
}

func (s *Store) DeleteChannel(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM channels WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RunIDsByPlan returns every run of a plan, newest first.
func (s *Store) RunIDsByPlan(ctx context.Context, planID string) ([]string, error) {
	return s.runIDs(ctx, `SELECT id FROM runs WHERE plan_id=?`, planID)
}

// RunIDsByTask returns every run created for a task.
func (s *Store) RunIDsByTask(ctx context.Context, taskID string) ([]string, error) {
	return s.runIDs(ctx, `SELECT id FROM runs WHERE task_id=? ORDER BY started_at DESC`, taskID)
}

func (s *Store) runIDs(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SessionIDsForRuns returns the opencode sessions a set of runs opened.
func (s *Store) SessionIDsForRuns(ctx context.Context, runIDs []string) ([]string, error) {
	if len(runIDs) == 0 {
		return nil, nil
	}
	placeholders := strings.Repeat("?,", len(runIDs))
	placeholders = strings.TrimSuffix(placeholders, ",")
	args := make([]any, 0, len(runIDs))
	for _, id := range runIDs {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT session_id FROM run_steps WHERE run_id IN (`+placeholders+`) AND session_id<>'' UNION SELECT session_id FROM run_sessions WHERE run_id IN (`+placeholders+`)`, append(args, args...)...)
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		add(id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	priorRows, err := s.db.QueryContext(ctx, `SELECT prior_session_ids FROM run_steps WHERE run_id IN (`+placeholders+`) AND prior_session_ids<>'[]'`, args...)
	if err != nil {
		return nil, err
	}
	defer priorRows.Close()
	for priorRows.Next() {
		var raw string
		if err := priorRows.Scan(&raw); err != nil {
			return nil, err
		}
		for _, id := range decodeSkills(raw) {
			add(id)
		}
	}
	if err := priorRows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) DeleteRuns(ctx context.Context, runIDs []string) error {
	if len(runIDs) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range runIDs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM runs WHERE id=?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// KeepLastRuns keeps the newest N runs of a task and returns the ones removed.
func (s *Store) KeepLastRuns(ctx context.Context, taskID string, keep int) ([]string, error) {
	if keep < 0 {
		keep = 0
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM runs WHERE task_id=? ORDER BY started_at DESC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		all = append(all, id)
	}
	if len(all) <= keep {
		return nil, nil
	}
	old := all[keep:]
	return old, s.DeleteRuns(ctx, old)
}

// ---- run analysis ----

func (s *Store) RunSession(ctx context.Context, runID string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT session_id FROM run_sessions WHERE run_id=?`, runID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

func (s *Store) SetRunSession(ctx context.Context, runID, sessionID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO run_sessions(run_id,session_id,created_at) VALUES(?,?,?)
		ON CONFLICT(run_id) DO UPDATE SET session_id=excluded.session_id`, runID, sessionID, stamp(now()))
	return err
}

func (s *Store) AddRunMessage(ctx context.Context, msg AssistantMessage, runID string) (AssistantMessage, error) {
	if msg.ID == "" {
		msg.ID = newID()
	}
	msg.CreatedAt = now()
	if msg.Actions == "" {
		msg.Actions = "[]"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO run_messages(id,run_id,role,content,actions,created_at) VALUES(?,?,?,?,?,?)`,
		msg.ID, runID, msg.Role, msg.Content, msg.Actions, stamp(msg.CreatedAt))
	return msg, err
}

func (s *Store) ListRunMessages(ctx context.Context, runID string, limit int) ([]AssistantMessage, error) {
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,role,content,actions,created_at FROM run_messages WHERE run_id=? ORDER BY created_at DESC LIMIT ?`, runID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AssistantMessage
	for rows.Next() {
		var m AssistantMessage
		var created string
		if err := rows.Scan(&m.ID, &m.Role, &m.Content, &m.Actions, &created); err != nil {
			return nil, err
		}
		m.CreatedAt = parseStamp(created)
		out = append(out, m)
	}
	if err := s.attachMessages(ctx, out); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// ---- secrets ----

func (s *Store) ListSecrets(ctx context.Context, projectID string) ([]SecretMeta, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,name,scope,created_at,updated_at FROM secrets WHERE project_id=? OR scope='global' ORDER BY scope, name`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SecretMeta
	for rows.Next() {
		var m SecretMeta
		var created, updated string
		if err := rows.Scan(&m.ID, &m.ProjectID, &m.Name, &m.Scope, &created, &updated); err != nil {
			return nil, err
		}
		m.CreatedAt, m.UpdatedAt = parseStamp(created), parseStamp(updated)
		out = append(out, m)
	}
	return out, rows.Err()
}

// SecretValue answers the encrypted value with the global/project convention:
// NEXUS_FOO prefers the project secret, then falls back to NEXUS_GLOBAL_FOO.
// A name already prefixed NEXUS_GLOBAL_ resolves the global secret directly.
func (s *Store) SecretValue(ctx context.Context, projectID, name string) (string, error) {
	name = strings.TrimSpace(name)
	var enc string
	err := s.db.QueryRowContext(ctx, `SELECT value_enc FROM secrets WHERE name=? AND project_id=? AND scope='project' LIMIT 1`, name, projectID).Scan(&enc)
	if err == nil {
		return enc, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	globalName := name
	if strings.HasPrefix(name, "NEXUS_") && !strings.HasPrefix(name, "NEXUS_GLOBAL_") {
		globalName = "NEXUS_GLOBAL_" + strings.TrimPrefix(name, "NEXUS_")
	}
	err = s.db.QueryRowContext(ctx, `SELECT value_enc FROM secrets WHERE name=? AND scope='global' LIMIT 1`, globalName).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return enc, err
}

func (s *Store) SetSecret(ctx context.Context, projectID, name, scope, valueEnc string) (SecretMeta, error) {
	if scope == "" {
		scope = "project"
	}
	if scope == "global" {
		projectID = ""
	}
	nowStamp := stamp(now())
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM secrets WHERE project_id=? AND scope=? AND name=?`, projectID, scope, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		id = newID()
		_, err = s.db.ExecContext(ctx, `INSERT INTO secrets(id,project_id,scope,name,value_enc,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
			id, projectID, scope, name, valueEnc, nowStamp, nowStamp)
	} else if err == nil {
		_, err = s.db.ExecContext(ctx, `UPDATE secrets SET value_enc=?,updated_at=? WHERE id=?`, valueEnc, nowStamp, id)
	}
	if err != nil {
		return SecretMeta{}, err
	}
	var m SecretMeta
	var created, updated string
	if err := s.db.QueryRowContext(ctx, `SELECT id,project_id,name,scope,created_at,updated_at FROM secrets WHERE id=?`, id).
		Scan(&m.ID, &m.ProjectID, &m.Name, &m.Scope, &created, &updated); err != nil {
		return m, err
	}
	m.CreatedAt, m.UpdatedAt = parseStamp(created), parseStamp(updated)
	return m, nil
}

func (s *Store) DeleteSecretsForProject(ctx context.Context, projectID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM secrets WHERE project_id=?`, projectID)
	return err
}

func (s *Store) DeleteSecret(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM secrets WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetSecret(ctx context.Context, id string) (SecretMeta, error) {
	var m SecretMeta
	var created, updated string
	err := s.db.QueryRowContext(ctx, `SELECT id,project_id,name,scope,created_at,updated_at FROM secrets WHERE id=?`, id).
		Scan(&m.ID, &m.ProjectID, &m.Name, &m.Scope, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	if err != nil {
		return m, err
	}
	m.CreatedAt, m.UpdatedAt = parseStamp(created), parseStamp(updated)
	return m, nil
}

// ---- app settings ----

func (s *Store) Setting(ctx context.Context, key, fallback string) string {
	var value string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key=?`, key).Scan(&value); err != nil {
		return fallback
	}
	return value
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

func (s *Store) ClearAssistantSessions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM assistant_sessions`)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM run_sessions`); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM app_settings WHERE key='assistant_global_session'`)
	return err
}

// ---- triggers ----

func (s *Store) ListTriggers(ctx context.Context, projectID string) ([]Trigger, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,name,kind,plan_id,task_id,interval_seconds,token,enabled,next_run_at,last_run_at,created_at,updated_at FROM triggers WHERE project_id=? ORDER BY created_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Trigger
	for rows.Next() {
		t, err := scanTrigger(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func scanTrigger(sc interface{ Scan(...any) error }) (Trigger, error) {
	var t Trigger
	var plan, task, next, last sql.NullString
	var enabled int
	var created, updated string
	if err := sc.Scan(&t.ID, &t.ProjectID, &t.Name, &t.Kind, &plan, &task, &t.IntervalSeconds, &t.Token, &enabled, &next, &last, &created, &updated); err != nil {
		return t, err
	}
	if plan.Valid && plan.String != "" {
		t.PlanID = &plan.String
	}
	if task.Valid && task.String != "" {
		t.TaskID = &task.String
	}
	t.Enabled = enabled == 1
	t.NextRunAt = parseStampPtr(next)
	t.LastRunAt = parseStampPtr(last)
	t.CreatedAt, t.UpdatedAt = parseStamp(created), parseStamp(updated)
	return t, nil
}

func (s *Store) GetTrigger(ctx context.Context, id string) (Trigger, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,project_id,name,kind,plan_id,task_id,interval_seconds,token,enabled,next_run_at,last_run_at,created_at,updated_at FROM triggers WHERE id=?`, id)
	t, err := scanTrigger(row)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

func (s *Store) CreateTrigger(ctx context.Context, t Trigger) (Trigger, error) {
	if t.ID == "" {
		t.ID = newID()
	}
	if t.Kind == "" {
		t.Kind = "interval"
	}
	if t.Token == "" {
		t.Token = strings.ReplaceAll(newID(), "-", "")
	}
	t.CreatedAt, t.UpdatedAt = now(), now()
	var plan, task any
	if t.PlanID != nil && *t.PlanID != "" {
		plan = *t.PlanID
	}
	if t.TaskID != nil && *t.TaskID != "" {
		task = *t.TaskID
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO triggers(id,project_id,name,kind,plan_id,task_id,interval_seconds,token,enabled,next_run_at,last_run_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.ProjectID, t.Name, t.Kind, plan, task, t.IntervalSeconds, t.Token, boolInt(t.Enabled), nil, nil, stamp(t.CreatedAt), stamp(t.UpdatedAt))
	return t, err
}

func (s *Store) SetTriggerEnabled(ctx context.Context, id string, enabled bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE triggers SET enabled=?,updated_at=? WHERE id=?`, boolInt(enabled), stamp(now()), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteTrigger(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM triggers WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DueTriggers(ctx context.Context, now time.Time) ([]Trigger, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_id,name,kind,plan_id,task_id,interval_seconds,token,enabled,next_run_at,last_run_at,created_at,updated_at FROM triggers WHERE enabled=1 AND kind='interval' AND interval_seconds>0 AND (next_run_at IS NULL OR next_run_at<=?) ORDER BY next_run_at LIMIT 50`, stamp(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Trigger
	for rows.Next() {
		t, err := scanTrigger(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) TouchTrigger(ctx context.Context, id string, next time.Time) error {
	nowStamp := stamp(now())
	_, err := s.db.ExecContext(ctx, `UPDATE triggers SET last_run_at=?,next_run_at=?,updated_at=? WHERE id=?`, nowStamp, stamp(next), nowStamp, id)
	return err
}

func (s *Store) TriggerByToken(ctx context.Context, token string) (Trigger, error) {
	var t Trigger
	var plan, task, next, last sql.NullString
	var enabled int
	var created, updated string
	err := s.db.QueryRowContext(ctx, `SELECT id,project_id,name,kind,plan_id,task_id,interval_seconds,token,enabled,next_run_at,last_run_at,created_at,updated_at FROM triggers WHERE token=?`, token).
		Scan(&t.ID, &t.ProjectID, &t.Name, &t.Kind, &plan, &task, &t.IntervalSeconds, &t.Token, &enabled, &next, &last, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	if plan.Valid {
		t.PlanID = &plan.String
	}
	if task.Valid {
		t.TaskID = &task.String
	}
	t.Enabled = enabled == 1
	t.NextRunAt = parseStampPtr(next)
	t.LastRunAt = parseStampPtr(last)
	t.CreatedAt, t.UpdatedAt = parseStamp(created), parseStamp(updated)
	return t, nil
}

// ---- global assistant ----

func (s *Store) GlobalAssistantSession(ctx context.Context) (string, error) {
	return s.Setting(ctx, "assistant_global_session", ""), nil
}

func (s *Store) SetGlobalAssistantSession(ctx context.Context, sessionID string) error {
	return s.SetSetting(ctx, "assistant_global_session", sessionID)
}

// ClearGlobalAssistantSessionIfCurrent resets the global session pointer only
// if it still holds expected, so a turn that started after a clear never
// loses its fresh session pointer.
func (s *Store) ClearGlobalAssistantSessionIfCurrent(ctx context.Context, expected string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE app_settings SET value='' WHERE key='assistant_global_session' AND value=?`, expected)
	return err
}

func (s *Store) AddGlobalAssistantMessage(ctx context.Context, msg AssistantMessage) (AssistantMessage, error) {
	if msg.ID == "" {
		msg.ID = newID()
	}
	msg.CreatedAt = now()
	if msg.Actions == "" {
		msg.Actions = "[]"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO global_assistant_messages(id,role,content,actions,created_at) VALUES(?,?,?,?,?)`,
		msg.ID, msg.Role, msg.Content, msg.Actions, stamp(msg.CreatedAt))
	return msg, err
}

// SetGlobalAssistantOpencodeMessageID links a Nexus chat turn to the
// opencode message created by Prompt, so resend/undo can revert the exact
// opencode boundary instead of guessing by position.
func (s *Store) SetGlobalAssistantOpencodeMessageID(ctx context.Context, messageID, opencodeMessageID string) error {
	id := strings.TrimSpace(opencodeMessageID)
	res, err := s.db.ExecContext(ctx, `UPDATE global_assistant_messages SET opencode_message_id=? WHERE id=?`,
		id, messageID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if id != "" {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM global_assistant_local_only WHERE message_id=?`, messageID)
	}
	return nil
}

// DeleteGlobalAssistantMessagesFrom removes the target message and every
// later message in insertion order, including their attachments.
func (s *Store) DeleteGlobalAssistantMessagesFrom(ctx context.Context, messageID string) ([]AssistantMessage, error) {
	var startRowID int64
	err := s.db.QueryRowContext(ctx, `SELECT rowid FROM global_assistant_messages WHERE id=?`, messageID).Scan(&startRowID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,role,content,actions,created_at,opencode_message_id
		FROM global_assistant_messages WHERE rowid >= ? ORDER BY rowid`, startRowID)
	if err != nil {
		return nil, err
	}
	var deleted []AssistantMessage
	var ids []string
	for rows.Next() {
		var m AssistantMessage
		var created string
		if err := rows.Scan(&m.ID, &m.Role, &m.Content, &m.Actions, &created, &m.OpencodeMessageID); err != nil {
			rows.Close()
			return nil, err
		}
		m.CreatedAt = parseStamp(created)
		deleted = append(deleted, m)
		ids = append(ids, m.ID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM global_assistant_messages WHERE rowid >= ?`, startRowID); err != nil {
		return nil, err
	}
	if err := s.DeleteMessageAttachments(ctx, ids); err != nil {
		return deleted, err
	}
	return deleted, nil
}

// ReplaceGlobalAssistantFrom atomically removes target and every later global
// message. When replacement is non-nil it is inserted as the new user message
// and the target's attachments are relinked to it instead of being deleted.
// Attachments belonging only to discarded messages have their metadata removed
// inside the transaction and their ids returned so the caller can delete the
// files after success. beforeCommit runs while the transaction is still open;
// an error rolls the whole DB change back (used to commit opencode's revert
// only after the local turn is safe to switch).
func (s *Store) ReplaceGlobalAssistantFrom(ctx context.Context, targetID string, replacement *AssistantMessage, beforeCommit func() error) (AssistantMessage, []string, error) {
	var out AssistantMessage
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var startRowID int64
	err = tx.QueryRowContext(ctx, `SELECT rowid FROM global_assistant_messages WHERE id=?`, targetID).Scan(&startRowID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil, ErrNotFound
	}
	if err != nil {
		return out, nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM global_assistant_messages WHERE rowid >= ? ORDER BY rowid`, startRowID)
	if err != nil {
		return out, nil, err
	}
	var deletedIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return out, nil, err
		}
		deletedIDs = append(deletedIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, nil, err
	}
	rows.Close()

	// Load target attachments before deleting links; they are reused by a resend.
	var targetAttachments []Attachment
	attRows, err := tx.QueryContext(ctx, `SELECT a.id,a.name,a.mime,a.size,a.created_at
		FROM assistant_attachments ma JOIN attachments a ON a.id=ma.attachment_id
		WHERE ma.message_id=? ORDER BY ma.position`, targetID)
	if err != nil {
		return out, nil, err
	}
	for attRows.Next() {
		var a Attachment
		var created string
		if err := attRows.Scan(&a.ID, &a.Name, &a.MIME, &a.Size, &created); err != nil {
			attRows.Close()
			return out, nil, err
		}
		a.CreatedAt = parseStamp(created)
		targetAttachments = append(targetAttachments, a)
	}
	if err := attRows.Err(); err != nil {
		attRows.Close()
		return out, nil, err
	}
	attRows.Close()

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(deletedIDs)), ",")
	args := make([]any, len(deletedIDs))
	for i, id := range deletedIDs {
		args[i] = id
	}
	allAttIDs := map[string]bool{}
	attRows, err = tx.QueryContext(ctx, `SELECT DISTINCT attachment_id FROM assistant_attachments WHERE message_id IN (`+placeholders+`)`, args...)
	if err != nil {
		return out, nil, err
	}
	for attRows.Next() {
		var id string
		if err := attRows.Scan(&id); err != nil {
			attRows.Close()
			return out, nil, err
		}
		allAttIDs[id] = true
	}
	if err := attRows.Err(); err != nil {
		attRows.Close()
		return out, nil, err
	}
	attRows.Close()
	if _, err := tx.ExecContext(ctx, `DELETE FROM assistant_attachments WHERE message_id IN (`+placeholders+`)`, args...); err != nil {
		return out, nil, err
	}
	keep := map[string]bool{}
	if replacement != nil {
		for _, a := range targetAttachments {
			keep[a.ID] = true
		}
	}
	var removed []string
	for id := range allAttIDs {
		if keep[id] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM attachments WHERE id=?`, id); err != nil {
			return out, nil, err
		}
		removed = append(removed, id)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM global_assistant_messages WHERE rowid >= ?`, startRowID); err != nil {
		return out, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM global_assistant_local_only WHERE message_id IN (`+placeholders+`)`, args...); err != nil {
		return out, nil, err
	}
	if replacement != nil {
		if replacement.ID == "" {
			replacement.ID = newID()
		}
		if replacement.Role == "" {
			replacement.Role = "user"
		}
		if replacement.Actions == "" {
			replacement.Actions = "[]"
		}
		if replacement.CreatedAt.IsZero() {
			replacement.CreatedAt = now()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO global_assistant_messages(id,role,content,actions,created_at) VALUES(?,?,?,?,?)`,
			replacement.ID, replacement.Role, replacement.Content, replacement.Actions, stamp(replacement.CreatedAt)); err != nil {
			return out, nil, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO global_assistant_local_only(message_id,created_at) VALUES(?,?)`,
			replacement.ID, stamp(now())); err != nil {
			return out, nil, err
		}
		for i, a := range targetAttachments {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO assistant_attachments(message_id,attachment_id,position) VALUES(?,?,?)`,
				replacement.ID, a.ID, i); err != nil {
				return out, nil, err
			}
		}
		replacement.Attachments = targetAttachments
		out = *replacement
	}
	action, resultID := "undo", ""
	if replacement != nil {
		action, resultID = "resend", replacement.ID
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO global_assistant_receipts(target_id,action,result_id,created_at) VALUES(?,?,?,?)
		ON CONFLICT(target_id,action) DO UPDATE SET result_id=excluded.result_id, created_at=excluded.created_at`,
		targetID, action, resultID, stamp(now())); err != nil {
		return out, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM global_assistant_rewinds WHERE target_id=?`, targetID); err != nil {
		return out, nil, err
	}
	if beforeCommit != nil {
		if err := beforeCommit(); err != nil {
			return AssistantMessage{}, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return AssistantMessage{}, nil, err
	}
	return out, removed, nil
}

type GlobalAssistantRewind struct {
	TargetID   string
	Action     string
	SessionID  string
	BoundaryID string
	// PreviousID is the opencode user turn right before BoundaryID, captured
	// before the revert commit. After the commit the newest remaining turn
	// must be exactly this one; identity, not timestamps, proves no external
	// turn appeared (a legitimate prior turn can be <1s older).
	PreviousID      string
	ReplacementID   string
	ReplacementText string
	PageJSON        string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (s *Store) SaveGlobalAssistantRewind(ctx context.Context, rw GlobalAssistantRewind) error {
	rw.TargetID = strings.TrimSpace(rw.TargetID)
	if rw.TargetID == "" {
		return fmt.Errorf("rewind target requerido")
	}
	if rw.CreatedAt.IsZero() {
		rw.CreatedAt = now()
	}
	rw.UpdatedAt = now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO global_assistant_rewinds(target_id,action,session_id,boundary_id,previous_id,replacement_id,replacement_text,page_json,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(target_id) DO UPDATE SET action=excluded.action, session_id=excluded.session_id,
		boundary_id=excluded.boundary_id, previous_id=excluded.previous_id, replacement_id=excluded.replacement_id,
		replacement_text=excluded.replacement_text, page_json=excluded.page_json, updated_at=excluded.updated_at`,
		rw.TargetID, rw.Action, rw.SessionID, rw.BoundaryID, rw.PreviousID, rw.ReplacementID, rw.ReplacementText, rw.PageJSON,
		stamp(rw.CreatedAt), stamp(rw.UpdatedAt))
	return err
}

func (s *Store) GetGlobalAssistantRewind(ctx context.Context, targetID string) (GlobalAssistantRewind, bool, error) {
	var rw GlobalAssistantRewind
	var created, updated string
	err := s.db.QueryRowContext(ctx, `SELECT target_id,action,session_id,boundary_id,previous_id,replacement_id,replacement_text,page_json,created_at,updated_at
		FROM global_assistant_rewinds WHERE target_id=?`, strings.TrimSpace(targetID)).
		Scan(&rw.TargetID, &rw.Action, &rw.SessionID, &rw.BoundaryID, &rw.PreviousID, &rw.ReplacementID, &rw.ReplacementText, &rw.PageJSON, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return rw, false, nil
	}
	if err != nil {
		return rw, false, err
	}
	rw.CreatedAt, rw.UpdatedAt = parseStamp(created), parseStamp(updated)
	return rw, true, nil
}

func (s *Store) DeleteGlobalAssistantRewind(ctx context.Context, targetID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM global_assistant_rewinds WHERE target_id=?`, strings.TrimSpace(targetID))
	return err
}

func (s *Store) MarkGlobalAssistantLocalOnly(ctx context.Context, messageID string) error {
	if strings.TrimSpace(messageID) == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO global_assistant_local_only(message_id,created_at) VALUES(?,?)`,
		messageID, stamp(now()))
	return err
}

func (s *Store) IsGlobalAssistantLocalOnly(ctx context.Context, messageID string) (bool, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT message_id FROM global_assistant_local_only WHERE message_id=?`, messageID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) GlobalAssistantReceipt(ctx context.Context, targetID, action string) (string, bool, error) {
	var resultID string
	err := s.db.QueryRowContext(ctx, `SELECT result_id FROM global_assistant_receipts WHERE target_id=? AND action=?`, targetID, action).Scan(&resultID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return resultID, true, nil
}

func (s *Store) GetGlobalAssistantMessage(ctx context.Context, id string) (AssistantMessage, error) {
	var m AssistantMessage
	var created string
	err := s.db.QueryRowContext(ctx, `SELECT id,role,content,actions,created_at,opencode_message_id FROM global_assistant_messages WHERE id=?`, id).
		Scan(&m.ID, &m.Role, &m.Content, &m.Actions, &created, &m.OpencodeMessageID)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	if err != nil {
		return m, err
	}
	m.CreatedAt = parseStamp(created)
	msgs := []AssistantMessage{m}
	if err := s.attachMessages(ctx, msgs); err != nil {
		return m, err
	}
	return msgs[0], nil
}

func (s *Store) ClearGlobalAssistantMessages(ctx context.Context) error {
	_, err := s.clearGlobalAssistantMessages(ctx, "", false)
	return err
}

// ClearGlobalAssistantMessagesIfLast clears the history only if the newest
// message is still expectedLastID ("" means the history must be empty). The
// check and the delete are one transaction, so a turn that arrives while the
// person confirms the clear is never silently deleted: it reports false and
// deletes nothing.
func (s *Store) ClearGlobalAssistantMessagesIfLast(ctx context.Context, expectedLastID string) (bool, error) {
	return s.clearGlobalAssistantMessages(ctx, strings.TrimSpace(expectedLastID), true)
}

func (s *Store) clearGlobalAssistantMessages(ctx context.Context, expectedLastID string, conditional bool) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if conditional {
		var lastID string
		err := tx.QueryRowContext(ctx, `SELECT id FROM global_assistant_messages ORDER BY rowid DESC LIMIT 1`).Scan(&lastID)
		if errors.Is(err, sql.ErrNoRows) {
			lastID = ""
		} else if err != nil {
			return false, err
		}
		if lastID != expectedLastID {
			return false, nil
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT attachment_id FROM assistant_attachments
		WHERE message_id IN (SELECT id FROM global_assistant_messages)`)
	if err != nil {
		return false, err
	}
	var attachmentIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return false, err
		}
		attachmentIDs = append(attachmentIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, err
	}
	rows.Close()
	for _, stmt := range []string{
		`DELETE FROM assistant_attachments WHERE message_id IN (SELECT id FROM global_assistant_messages)`,
		`DELETE FROM global_assistant_receipts`,
		`DELETE FROM global_assistant_rewinds`,
		`DELETE FROM global_assistant_local_only`,
		`DELETE FROM global_assistant_messages`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return false, err
		}
	}
	for _, id := range attachmentIDs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM attachments WHERE id=?`, id); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	for _, id := range attachmentIDs {
		_ = os.Remove(s.AttachmentPath(id))
	}
	return true, nil
}

func (s *Store) ListGlobalAssistantMessages(ctx context.Context, limit int) ([]AssistantMessage, error) {
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,role,content,actions,created_at,opencode_message_id FROM global_assistant_messages ORDER BY rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AssistantMessage
	for rows.Next() {
		var m AssistantMessage
		var created string
		if err := rows.Scan(&m.ID, &m.Role, &m.Content, &m.Actions, &created, &m.OpencodeMessageID); err != nil {
			return nil, err
		}
		m.CreatedAt = parseStamp(created)
		out = append(out, m)
	}
	if err := s.attachMessages(ctx, out); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// ---- global Telegram channels ----

func (s *Store) ListTelegramChannels(ctx context.Context) ([]TelegramChannel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,token,chat_id,enabled,created_at,updated_at FROM telegram_channels ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TelegramChannel
	for rows.Next() {
		c, err := scanTelegramChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ListEnabledTelegramChannels(ctx context.Context) ([]TelegramChannel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,token,chat_id,enabled,created_at,updated_at FROM telegram_channels WHERE enabled=1 ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TelegramChannel
	for rows.Next() {
		c, err := scanTelegramChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanTelegramChannel(sc interface{ Scan(...any) error }) (TelegramChannel, error) {
	var c TelegramChannel
	var enabled int
	var created, updated string
	if err := sc.Scan(&c.ID, &c.Name, &c.Token, &c.ChatID, &enabled, &created, &updated); err != nil {
		return c, err
	}
	c.Enabled = enabled == 1
	c.CreatedAt, c.UpdatedAt = parseStamp(created), parseStamp(updated)
	return c, nil
}

func (s *Store) CreateTelegramChannel(ctx context.Context, c TelegramChannel) (TelegramChannel, error) {
	if c.ID == "" {
		c.ID = newID()
	}
	if c.Name == "" {
		c.Name = "Telegram"
	}
	c.CreatedAt, c.UpdatedAt = now(), now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO telegram_channels(id,name,token,chat_id,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
		c.ID, c.Name, c.Token, c.ChatID, boolInt(c.Enabled), stamp(c.CreatedAt), stamp(c.UpdatedAt))
	return c, err
}

func (s *Store) GetTelegramChannel(ctx context.Context, id string) (TelegramChannel, error) {
	var c TelegramChannel
	var enabled int
	var created, updated string
	err := s.db.QueryRowContext(ctx, `SELECT id,name,token,chat_id,enabled,created_at,updated_at FROM telegram_channels WHERE id=?`, id).
		Scan(&c.ID, &c.Name, &c.Token, &c.ChatID, &enabled, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.Enabled = enabled == 1
	c.CreatedAt, c.UpdatedAt = parseStamp(created), parseStamp(updated)
	return c, nil
}

func (s *Store) UpdateTelegramChannel(ctx context.Context, c TelegramChannel) (TelegramChannel, error) {
	c.UpdatedAt = now()
	res, err := s.db.ExecContext(ctx, `UPDATE telegram_channels SET name=?,token=?,chat_id=?,enabled=?,updated_at=? WHERE id=?`,
		c.Name, c.Token, c.ChatID, boolInt(c.Enabled), stamp(c.UpdatedAt), c.ID)
	if err != nil {
		return c, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return c, ErrNotFound
	}
	return s.GetTelegramChannel(ctx, c.ID)
}

func (s *Store) UpdateTelegramChatID(ctx context.Context, id, chatID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE telegram_channels SET chat_id=?,updated_at=? WHERE id=?`, chatID, stamp(now()), id)
	return err
}

func (s *Store) DeleteTelegramChannel(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM telegram_channels WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- project Telegram alerts ----

func (s *Store) SetToolPolicy(ctx context.Context, projectID, action, effect string) error {
	action = strings.TrimSpace(action)
	effect = strings.TrimSpace(effect)
	if action == "" || (effect != "allow" && effect != "deny") {
		return fmt.Errorf("política de tool inválida")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO tool_policies(project_id,action,effect,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(project_id,action) DO UPDATE SET effect=excluded.effect, updated_at=excluded.updated_at`,
		projectID, action, effect, stamp(now()))
	return err
}

func (s *Store) ToolPolicies(ctx context.Context, projectID string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT action,effect FROM tool_policies WHERE project_id=?`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var action, effect string
		if err := rows.Scan(&action, &effect); err != nil {
			return nil, err
		}
		out[action] = effect
	}
	return out, rows.Err()
}

func (s *Store) DeleteToolPolicy(ctx context.Context, projectID, action string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tool_policies WHERE project_id=? AND action=?`, projectID, strings.TrimSpace(action))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ProjectTelegram(ctx context.Context, projectID string) (ProjectTelegram, error) {
	settings := ProjectTelegram{
		ProjectID: projectID, Enabled: true, UseGlobalChat: true,
		NotifySuccess: true, NotifyFailure: true, NotifyApproval: true, NotifyProgress: true,
	}
	var enabled, useGlobal, success, failure, approval, progress int
	var chatID string
	err := s.db.QueryRowContext(ctx, `SELECT enabled,chat_id,use_global_chat,notify_success,notify_failure,notify_approval,notify_progress FROM project_telegram WHERE project_id=?`, projectID).
		Scan(&enabled, &chatID, &useGlobal, &success, &failure, &approval, &progress)
	if errors.Is(err, sql.ErrNoRows) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	settings.Enabled = enabled == 1
	settings.ChatID = chatID
	settings.UseGlobalChat = useGlobal == 1
	settings.NotifySuccess = success == 1
	settings.NotifyFailure = failure == 1
	settings.NotifyApproval = approval == 1
	settings.NotifyProgress = progress == 1
	return settings, nil
}

func (s *Store) SetProjectTelegram(ctx context.Context, settings ProjectTelegram) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO project_telegram(project_id,enabled,chat_id,use_global_chat,notify_success,notify_failure,notify_approval,notify_progress,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(project_id) DO UPDATE SET enabled=excluded.enabled,chat_id=excluded.chat_id,use_global_chat=excluded.use_global_chat,
		notify_success=excluded.notify_success,notify_failure=excluded.notify_failure,notify_approval=excluded.notify_approval,notify_progress=excluded.notify_progress,updated_at=excluded.updated_at`,
		settings.ProjectID, boolInt(settings.Enabled), settings.ChatID, boolInt(settings.UseGlobalChat),
		boolInt(settings.NotifySuccess), boolInt(settings.NotifyFailure), boolInt(settings.NotifyApproval), boolInt(settings.NotifyProgress), stamp(now()))
	return err
}
