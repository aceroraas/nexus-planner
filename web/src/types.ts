export type Project = {
  id: string
  name: string
  path: string
  description: string
  jev_mode?: string
  created_at: string
  updated_at: string
}

export type ProjectBrief = {
  name?: string
  description: string
  stack?: string[]
  key_dirs?: string[]
  commands?: string[]
}

export type TaskStatus = 'inbox' | 'todo' | 'doing' | 'waiting' | 'done' | 'canceled'

export type Task = {
  id: string
  project_id: string
  title: string
  description: string
  status: TaskStatus
  priority: number
  due_at?: string | null
  plan_id?: string | null
  repeat_seconds: number
  next_run_at?: string | null
  last_run_at?: string | null
  mode: 'plan' | 'direct'
  direct_prompt: string
  directory: string
  model: string
  effort: string
  skills: string[]
  secrets: string[]
  attachments?: Attachment[]
  created_at: string
  updated_at: string
}

export type Step = {
  id: string
  plan_id: string
  position: number
  stage: string
  title: string
  prompt: string
  directory: string
  model: string
  effort: string
  jev_mode?: string
  skills: string[]
  secrets: string[]
  approval: boolean
}

export type JevDecision = {
  id?: string
  mode?: string
  question: string
  options?: Record<string, string>
  choice?: string
  probability?: number
  probabilities?: Record<string, number>
  threshold: number
  threshold_met: boolean
  would_action?: string
  applied: boolean
  skipped_reason?: string
  fallback: boolean
  fallback_reason?: string
  model?: string
  model_used?: string
  input_tokens?: number
  output_tokens?: number
  cost_usd?: number
  latency_ms?: number
  created_at: string
  failure_class?: string
  failure_probability?: number
  failure_threshold_met?: boolean
  failure_outcome?: string
  failure_outcome_source?: string
  failure_labeled_at?: string | null
  failure_damaging?: boolean
  attempt?: number
  cache_read_tokens?: number
  cache_write_tokens?: number
  retry_outcome?: string
  human_decision?: string
  wait_ms?: number
  outcome?: string
  outcome_source?: string
  labeled_at?: string | null
  outcome_note?: string
  damaging?: boolean
}

export type JevRouting = {
  id?: string
  mode?: string
  question: string
  options?: Record<string, string>
  choice?: string
  probability?: number
  probabilities?: Record<string, number>
  threshold: number
  threshold_met: boolean
  previous_model?: string
  routed_model?: string
  applied: boolean
  skipped_reason?: string
  fallback: boolean
  fallback_reason?: string
  model?: string
  model_used?: string
  input_tokens?: number
  output_tokens?: number
  cost_usd?: number
  latency_ms?: number
  created_at: string
  attempt?: number
  cache_read_tokens?: number
  cache_write_tokens?: number
  outcome?: string
  outcome_source?: string
  labeled_at?: string | null
  outcome_note?: string
  damaging?: boolean
}

export type JevPermissionDecision = {
  id?: string
  request_id: string
  session_id?: string
  mode?: string
  question: string
  options?: Record<string, string>
  action: string
  resources?: string[]
  risk?: string
  probability?: number
  probabilities?: Record<string, number>
  threshold: number
  threshold_met: boolean
  allowlisted?: boolean
  destructive: boolean
  auto_approved: boolean
  skipped_reason?: string
  fallback: boolean
  fallback_reason?: string
  model?: string
  model_used?: string
  input_tokens?: number
  output_tokens?: number
  cost_usd?: number
  latency_ms?: number
  created_at: string
  attempt?: number
  cache_read_tokens?: number
  cache_write_tokens?: number
  human_decision?: string
  resolved_at?: string | null
  wait_ms?: number
  outcome?: string
  outcome_source?: string
  labeled_at?: string | null
  outcome_note?: string
  damaging?: boolean
}

export type JevAnalysis = {
  id?: string
  mode?: string
  cause?: string
  cause_probability?: number
  cause_probabilities?: Record<string, number>
  plan_adjustment?: string
  plan_adjustment_probability?: number
  plan_adjustment_probabilities?: Record<string, number>
  retry_recommendation?: string
  retry_probability?: number
  retry_probabilities?: Record<string, number>
  weak_step?: string
  weak_step_probability?: number
  weak_step_probabilities?: Record<string, number>
  weak_step_index?: number
  weak_step_title?: string
  threshold: number
  threshold_met: boolean
  simple_run?: boolean
  replaced_llm?: boolean
  compared_with_llm?: boolean
  skipped_reason?: string
  fallback: boolean
  fallback_reason?: string
  model?: string
  model_used?: string
  input_tokens?: number
  output_tokens?: number
  cache_read_tokens?: number
  cache_write_tokens?: number
  cost_usd?: number
  latency_ms?: number
  created_at: string
  outcome?: string
  outcome_source?: string
  labeled_at?: string | null
  outcome_note?: string
  damaging?: boolean
}

export type CalibrationBucket = {
  label: string
  min: number
  max: number
  total: number
  labeled: number
  hits: number
  false_positives: number
  false_negatives: number
  human_gate_hits: number
  damaging_false_positives: number
  destructive_auto_approved: number
  inconclusive: number
  unlabeled: number
  fallbacks: number
  low_total?: number
  low_labeled?: number
  low_near_threshold_labeled?: number
  low_false_positives?: number
  low_damaging_false_positives?: number
  cost_usd: number
  avg_latency_ms: number
  latency_samples?: number
  fp_upper_95: number
}

export type CalibrationType = {
  type: string
  total: number
  labeled: number
  hits: number
  false_positives: number
  false_negatives: number
  human_gate_hits: number
  damaging_false_positives: number
  destructive_auto_approved: number
  inconclusive: number
  unlabeled: number
  fallbacks: number
  fallbacks_by_reason: Record<string, number>
  cost_usd: number
  avg_latency_ms: number
  fp_upper_95: number
  near_threshold: number
  near_threshold_labeled: number
  low_total?: number
  low_labeled?: number
  low_near_threshold_labeled?: number
  low_false_positives?: number
  low_damaging_false_positives?: number
  buckets: CalibrationBucket[]
}

export type CalibrationFallback = { type?: string; reason: string; count: number }

export type CalibrationBaseline = {
  runs_total: number
  runs_completed: number
  runs_failed: number
  runs_canceled: number
  steps_total: number
  steps_completed: number
  steps_failed: number
  input_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  output_tokens: number
  reasoning_tokens: number
  cost_usd: number
  avg_step_duration_ms: number
  step_success_rate: number
}

export type ActivationCriterion = {
  min_permission_decisions: number
  min_other_type_decisions: number
  min_near_threshold_decisions: number
  near_threshold_low: number
  max_permission_false_positives: number
  max_damaging_false_positives: number
  max_destructive_auto_approved: number
  max_judgment_false_positive_rate: number
  requires_manual_activation: boolean
  ready: boolean
  reasons: string[]
}

export type CalibrationReport = {
  generated_at: string
  project_id?: string
  telemetry_enabled: boolean
  explicit?: 'on' | 'off' | ''
  derived_from_jev?: boolean
  window_start?: string | null
  retention_days: number
  last_purge_at?: string | null
  threshold?: number
  records: number
  types: CalibrationType[]
  fallbacks_by_reason: CalibrationFallback[]
  baseline?: CalibrationBaseline
  criterion: ActivationCriterion
  ready_for_on: boolean
  notes: string[]
}

export type JevPlanReview = {
  id?: string
  plan_id?: string
  project_id?: string
  mode?: string
  question: string
  options?: Record<string, string>
  choice?: string
  probability?: number
  threshold: number
  threshold_met: boolean
  fallback: boolean
  fallback_reason?: string
  skipped_reason?: string
  cost_usd?: number
  latency_ms?: number
  created_at?: string
  outcome?: string
  outcome_source?: string
  labeled_at?: string | null
  outcome_note?: string
  damaging?: boolean
}

export type TelemetryState = {
  enabled: boolean
  explicit?: 'on' | 'off' | ''
  derived_from_jev: boolean
  window_start?: string | null
  retention_days: number
  max_learning_rows?: number
  last_purge_at?: string | null
  simple_records: number
  learned_outcomes: number
  security_records: number
}

export type PlanStepHistory = {
  step_id: string
  title: string
  model?: string
  runs: number
  completed: number
  failed: number
  avg_cost_usd: number
  avg_input_tokens: number
  avg_output_tokens: number
  decisions: Record<string, number>
  fallbacks: number
  retries: number
  escalations: number
  routing: Record<string, number>
  last_choice?: string
  last_probability?: number
}

export type PlanHistory = {
  plan_id: string
  plan_name: string
  plan_description?: string
  total_runs: number
  completed_runs: number
  failed_runs: number
  canceled_runs: number
  total_cost_usd: number
  avg_cost_completed_usd: number
  total_jev_cost_usd: number
  total_input_tokens: number
  total_output_tokens: number
  steps: PlanStepHistory[]
  signals: string[]
}

export type PlanReviewSuggestion = {
  available: boolean
  fallback?: boolean
  reason?: string
  question?: string
  options?: Record<string, string>
  choice?: string
  probability?: number
  probabilities?: Record<string, number>
  threshold?: number
  threshold_met?: boolean
  model?: string
  model_used?: string
  input_tokens?: number
  output_tokens?: number
  cost_usd?: number
  latency_ms?: number
}

export type PlanReview = {
  history: PlanHistory
  issues: string[]
  suggestion?: PlanReviewSuggestion
}

export type Plan = {
  id: string
  project_id: string
  name: string
  description: string
  enabled: boolean
  model: string
  effort: string
  jev_mode?: string
  steps: Step[]
  created_at: string
  updated_at: string
  last_run_id?: string
  last_run_status?: RunStatus
  last_run_at?: string
}

export type RunStatus = 'queued' | 'running' | 'waiting_approval' | 'completed' | 'failed' | 'canceled'
export type StepRunStatus = 'pending' | 'running' | 'waiting_approval' | 'completed' | 'failed' | 'skipped'

export type RunStep = {
  id: string
  run_id: string
  step_id: string
  position: number
  stage: string
  title: string
  prompt: string
  directory: string
  model: string
  effort: string
  jev_mode?: string
  skills: string[]
  secrets: string[]
  approval: boolean
  model_used?: string
  status: StepRunStatus
  session_id?: string
  output?: string
  error?: string
  input_tokens: number
  output_tokens: number
  cache_read_tokens?: number
  cache_write_tokens?: number
  reasoning_tokens?: number
  cost_usd: number
  prior_input_tokens?: number
  prior_output_tokens?: number
  prior_cache_read_tokens?: number
  prior_cache_write_tokens?: number
  prior_reasoning_tokens?: number
  prior_cost_usd?: number
  prior_session_ids?: string[]
  attempt?: number
  human_wait_ms?: number
  permission_wait_ms?: number
  started_at?: string | null
  finished_at?: string | null
  jev_decision?: JevDecision
  jev_decisions?: JevDecision[]
  jev_routing?: JevRouting
  jev_permissions?: JevPermissionDecision[]
}

export type Run = {
  id: string
  plan_id: string
  title: string
  task_id?: string | null
  status: RunStatus
  trigger: string
  error?: string
  started_at: string
  finished_at?: string | null
  steps: RunStep[]
  jev_analysis?: JevAnalysis | null
}

export type OpencodeStatus = {
  running: boolean
  url: string
  version?: string
  error?: string
}

export type SessionPart = {
  type: 'text' | 'tool' | string
  text?: string
  id?: string
  name?: string
  executed?: boolean
  state?: unknown
}

export type SessionMessage = {
  id: string
  type: string
  text?: string
  content?: SessionPart[]
  tokens?: { input: number; output: number; reasoning: number }
  cost?: number
  finish?: string
  error?: { type?: string; message?: string }
}

export type ModelInfo = {
  id: string
  model_id: string
  provider_id: string
  name: string
  variants: { id: string }[]
  context: number
  input: string[]
  enabled: boolean
}

export type OpenCodeProject = {
  id: string
  path: string
  vcs: string
  active_at: number
  readable: boolean
}

export type SkillInfo = {
  id: string
  name: string
  description: string
  path: string
}

export type AssistantActionResult = {
  type: string
  ok: boolean
  handoff?: boolean
  detail: string
  link?: string
  project_id?: string
  plan_id?: string
  run_id?: string
  task_id?: string
}

export type AssistantMessage = {
  id: string
  project_id: string
  role: 'user' | 'assistant'
  content: string
  actions: string
  attachments?: Attachment[]
  created_at: string
}

export type AssistantJob = {
  id?: string
  status: 'idle' | 'running' | 'completed' | 'failed'
  started_at?: string
  finished_at?: string | null
  error?: string
}

// PageContext is the allowlisted snapshot of the page a web turn was sent
// from. It mirrors assistant.PageContext on the Go side: five fields, never a
// full project, plan or run.
export type PageContext = {
  route?: string
  project_id?: string
  plan_id?: string
  run_id?: string
  title?: string
}

export type Channel = {
  id: string
  project_id: string
  kind: string
  token_set: boolean
  chat_id: string
  enabled: boolean
  created_at: string
  updated_at: string
}

export type SecretMeta = {
  id: string
  project_id: string
  name: string
  scope: 'project' | 'global'
  created_at: string
  updated_at: string
}

export type PromptFile = { uri: string; name?: string }

export type OpencodeUpdate = {
  current?: string
  latest?: string
  name?: string
  url?: string
  published_at?: string
  notes?: string
  update_available?: boolean
  error?: string
}

export type PermissionClassification = {
  label: 'destructive' | 'manual' | 'allowlisted' | string
  order: number
  allowlisted: boolean
  destructive: boolean
  reason: string
}

export type PermissionRequest = {
  id: string
  sessionID: string
  action: string
  resources: string[]
  message?: string
  metadata?: unknown
  classification?: PermissionClassification
}

export type MCPInfo = {
  name: string
  integrationID?: string
  status: { status: string; detail?: string }
}

export type MCPConfig = {
  name: string
  type: 'local' | 'remote' | string
  command?: string[]
  environment?: Record<string, string>
  url?: string
  headers?: Record<string, string>
  enabled: boolean
}

export type AutomationInfo = {
  id: string
  name: string
  directory: string
  status: string
  nextDueAt?: number
  runCount?: number
  lastRunAt?: number
  lastOutcome?: string
  lastOutput?: string
  running?: boolean
  trigger?: { type?: string; every?: string; cron?: string; at?: string }
  action?: { type?: string; prompt?: string }
}

export type TriggerInfo = {
  id: string
  project_id: string
  name: string
  kind: 'interval' | 'webhook'
  plan_id?: string | null
  task_id?: string | null
  interval_seconds: number
  enabled: boolean
  next_run_at?: string | null
  last_run_at?: string | null
  created_at: string
  updated_at: string
  webhook_url?: string
}

export type TelegramChannel = {
  id: string
  name: string
  token_set: boolean
  chat_id: string
  enabled: boolean
  created_at: string
  updated_at: string
}

export type ProjectTelegram = {
  project_id: string
  enabled: boolean
  chat_id: string
  use_global_chat: boolean
  notify_success: boolean
  notify_failure: boolean
  notify_approval: boolean
  notify_progress: boolean
}

export type JevStatus = 'unconfigured' | 'ok' | 'invalid_key' | 'no_access' | 'no_balance' | 'rate_limited' | 'unreachable' | 'bad_response'

export type JevState = {
  provider: string
  provider_label: string
  model: string
  key_set: boolean
  activated: boolean
  status: JevStatus
  status_message: string
  detail?: string
  threshold: number
  latency_ms: number
  last_check_at?: string | null
  updated_at?: string | null
  breaker_open?: boolean
  breaker_until?: string | null
}

export type VersionInfo = { service: string; version: string }

export type Attachment = { id?: string; name: string; mime: string; size: number; data?: string; created_at?: string }
