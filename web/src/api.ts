import type { AssistantJob, AssistantMessage, AutomationInfo, CalibrationReport, Channel, JevState, TelemetryState, JevPlanReview, MCPConfig, MCPInfo, PermissionClassification, PlanReview, TriggerInfo, TelegramChannel, ModelInfo, OpenCodeProject, OpencodeStatus, OpencodeUpdate, PageContext, Plan, Project, ProjectBrief, ProjectTelegram, PermissionRequest, Attachment, PromptFile, Run, SecretMeta, SessionMessage, SkillInfo, Step, Task, VersionInfo } from './types'
import { ApiError } from './errors'

type ErrorBody = { error?: string; detail?: string }

async function errorFromResponse(res: Response): Promise<ApiError> {
  let body: ErrorBody = {}
  let raw = ''
  try {
    raw = await res.text()
    if (raw) {
      const parsed = JSON.parse(raw) as unknown
      if (parsed && typeof parsed === 'object') body = parsed as ErrorBody
    }
  } catch {
    // Non-JSON bodies (proxy pages, plain text) keep their text as detail.
  }
  const detail = [body.detail, body.error].filter(Boolean).join(': ') || raw.trim()
  const status = res.status
  let message: string
  if (status === 404) {
    message = 'No se encontró el recurso solicitado.'
  } else if (status === 401 || status === 403) {
    message = 'No tenés permiso para hacer esta operación.'
  } else if (status === 409) {
    message = body.error || 'La operación no se puede completar ahora mismo.'
  } else if (status === 503 && body.error?.toLowerCase().includes('opencode')) {
    message = 'opencode no está disponible. Nexus lo necesita para ejecutar: instalalo o configurá NEXUS_OPENCODE_URL y reiniciá Nexus. El planner sigue funcionando.'
  } else if (status === 503 && body.error) {
    message = body.error
  } else if (status >= 500) {
    message = `El servidor devolvió un error (${status}).`
  } else {
    message = body.error || `La solicitud falló (${status}).`
  }
  return new ApiError(status, message, detail)
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  let res: Response
  try {
    res = await fetch(path, {
      ...init,
      headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) },
    })
  } catch (err) {
    // Aborts are control flow, not a connection failure: let the caller see them.
    if (err instanceof DOMException && err.name === 'AbortError') throw err
    if (err instanceof Error && err.name === 'AbortError') throw err
    throw new ApiError(0, 'No pude conectar con Nexus. Revisá que el daemon esté activo y reintentá.')
  }
  if (!res.ok) throw await errorFromResponse(res)
  if (res.status === 204) return undefined as T
  const raw = await res.text()
  if (!raw) return undefined as T
  try {
    return JSON.parse(raw) as T
  } catch {
    throw new ApiError(res.status, 'La respuesta del servidor no es válida.')
  }
}


export const attachmentURL = (id: string) => `/api/attachments/${encodeURIComponent(id)}`

export const api = {
  status: (signal?: AbortSignal) => request<OpencodeStatus>('/api/opencode/status', { signal }),
  version: () => request<VersionInfo>('/api/version'),
  presence: (visible: boolean, clientId: string) => request<void>('/api/presence', { method: 'POST', body: JSON.stringify({ visible, client_id: clientId }) }),
  opencodeProjects: () => request<{ data: OpenCodeProject[] }>('/api/opencode/projects'),
  mcps: (projectId?: string) => request<{ data: MCPInfo[] }>(`/api/opencode/mcps${projectId ? `?project_id=${projectId}` : ''}`),
  mcpConfigs: () => request<{ data: MCPConfig[] }>('/api/opencode/mcp-config'),
  saveMCPConfig: (name: string, input: Omit<MCPConfig, 'name'>) =>
    request<MCPConfig>(`/api/opencode/mcp-config/${encodeURIComponent(name)}`, {
      method: 'PUT',
      body: JSON.stringify(input),
    }),
  deleteMCPConfig: (name: string) =>
    request<void>(`/api/opencode/mcp-config/${encodeURIComponent(name)}`, { method: 'DELETE' }),
  projectTelegram: (projectId: string, signal?: AbortSignal) => request<ProjectTelegram>(`/api/projects/${projectId}/telegram`, { signal }),
  toolPolicies: (projectId: string, signal?: AbortSignal) => request<Record<string, string>>(`/api/projects/${projectId}/tool-policies`, { signal }),
  revokeToolPolicy: (projectId: string, action: string) =>
    request<void>(`/api/projects/${projectId}/tool-policies/${encodeURIComponent(action)}`, { method: 'DELETE' }),
  setProjectTelegram: (projectId: string, settings: Omit<ProjectTelegram, 'project_id'>) =>
    request<ProjectTelegram>(`/api/projects/${projectId}/telegram`, {
      method: 'PUT',
      body: JSON.stringify(settings),
    }),
  triggers: (projectId: string, signal?: AbortSignal) => request<{ data: TriggerInfo[] }>(`/api/projects/${projectId}/triggers`, { signal }),
  createTrigger: (projectId: string, input: { name: string; kind: string; plan_id?: string; task_id?: string; interval_seconds?: number }) =>
    request<{ trigger: TriggerInfo; webhook_url: string }>(`/api/projects/${projectId}/triggers`, {
      method: 'POST',
      body: JSON.stringify(input),
    }),
  updateTrigger: (id: string, enabled: boolean) =>
    request<{ ok: boolean }>(`/api/triggers/${id}`, { method: 'PATCH', body: JSON.stringify({ enabled }) }),
  deleteTrigger: (id: string) => request<void>(`/api/triggers/${id}`, { method: 'DELETE' }),
  automations: (projectId: string, signal?: AbortSignal) => request<{ data: AutomationInfo[]; available?: boolean; detail?: string }>(`/api/projects/${projectId}/automations`, { signal }),
  automationAction: (id: string, action: 'pause' | 'resume' | 'run') =>
    request<{ ok: boolean }>(`/api/automations/${id}/${action}`, { method: 'POST' }),
  opencodeUpdate: (signal?: AbortSignal) => request<OpencodeUpdate>('/api/opencode/update', { signal }),
  opencodePair: () => request<{ url: string }>('/api/opencode/pair', { method: 'POST' }),
  upgradeOpencode: () =>
    request<{ ok: boolean; detail: string; restart?: string; error?: string }>('/api/opencode/upgrade', {
      method: 'POST',
    }),
  models: (signal?: AbortSignal) => request<{ data: ModelInfo[] }>('/api/models', { signal }),
  skills: (projectId: string, signal?: AbortSignal) => request<{ data: SkillInfo[] }>(`/api/skills?project_id=${projectId}`, { signal }),
  globalSkills: (signal?: AbortSignal) => request<{ data: SkillInfo[] }>('/api/skills', { signal }),
  globalSecrets: (signal?: AbortSignal) => request<{ data: SecretMeta[] }>('/api/secrets', { signal }),
  setGlobalSecret: (input: { name: string; value: string }) =>
    request<SecretMeta>('/api/secrets', { method: 'PUT', body: JSON.stringify(input) }),
  secrets: (projectId: string, signal?: AbortSignal) =>
    request<{ data: SecretMeta[]; project_loaded: boolean }>(`/api/projects/${projectId}/secrets`, { signal }),
  setSecret: (projectId: string, input: { name: string; value: string; scope: 'project' | 'global' }) =>
    request<SecretMeta>(`/api/projects/${projectId}/secrets`, {
      method: 'PUT',
      body: JSON.stringify(input),
    }),
  deleteSecret: (id: string) => request<void>(`/api/secrets/${id}`, { method: 'DELETE' }),
  telegramChannels: () => request<{ data: TelegramChannel[] }>('/api/telegram/channels'),
  createTelegramChannel: (input: { name: string; token: string; chat_id: string }) =>
    request<TelegramChannel>('/api/telegram/channels', { method: 'POST', body: JSON.stringify(input) }),
  updateTelegramChannel: (id: string, input: Partial<{ name: string; token: string; chat_id: string; enabled: boolean }>) =>
    request<TelegramChannel>(`/api/telegram/channels/${id}`, { method: 'PATCH', body: JSON.stringify(input) }),
  deleteTelegramChannel: (id: string) => request<void>(`/api/telegram/channels/${id}`, { method: 'DELETE' }),
  jevStatus: () => request<JevState>('/api/jev/status'),
  activateJev: (input: { provider: string; api_key: string }) =>
    request<JevState>('/api/jev/activate', { method: 'POST', body: JSON.stringify(input) }),
  testJev: () => request<JevState>('/api/jev/test', { method: 'POST' }),
  removeJev: () => request<void>('/api/jev/config', { method: 'DELETE' }),
  jevCalibration: (projectId?: string, signal?: AbortSignal) =>
    request<CalibrationReport>(`/api/jev/calibration${projectId ? `?project_id=${encodeURIComponent(projectId)}` : ''}`, { signal }),
  jevCalibrationExportURL: (projectId?: string) =>
    `/api/jev/calibration/export${projectId ? `?project_id=${encodeURIComponent(projectId)}` : ''}`,
  labelJevDecision: (decisionId: string, input: { outcome: 'correct' | 'incorrect' | 'inconclusive'; source?: 'human' | 'post_hoc'; note?: string; damaging?: boolean }) =>
    request<{ ok: boolean; type: string }>(`/api/jev/decisions/${encodeURIComponent(decisionId)}/outcome`, {
      method: 'POST',
      body: JSON.stringify(input),
    }),
  classifyPermission: (input: { project_id?: string; action: string; resources?: string[]; message?: string; metadata?: unknown }) =>
    request<{ classification: PermissionClassification; root_available: boolean; note: string }>('/api/permissions/classify', {
      method: 'POST',
      body: JSON.stringify(input),
    }),
  telemetry: () => request<TelemetryState>('/api/telemetry'),
  updateTelemetry: (enabled: boolean) => request<TelemetryState>('/api/telemetry', { method: 'PUT', body: JSON.stringify({ enabled }) }),
  clearTelemetry: () => request<{ cleared: number; state: TelemetryState }>('/api/telemetry', { method: 'DELETE' }),
  clearLearning: () => request<{ ok: boolean; state: TelemetryState }>('/api/telemetry/learning', { method: 'DELETE', body: JSON.stringify({ confirm: true }) }),
  planReviews: (planId: string) => request<{ data: JevPlanReview[] }>(`/api/plans/${planId}/reviews`),
  channels: (projectId: string) => request<{ data: Channel[] }>(`/api/projects/${projectId}/channels`),
  createChannel: (projectId: string, input: { token: string; chat_id: string; enabled: boolean }) =>
    request<Channel>(`/api/projects/${projectId}/channels`, { method: 'POST', body: JSON.stringify(input) }),
  updateChannel: (id: string, input: Partial<{ token: string; chat_id: string; enabled: boolean }>) =>
    request<Channel>(`/api/channels/${id}`, { method: 'PATCH', body: JSON.stringify(input) }),
  deleteChannel: (id: string) => request<void>(`/api/channels/${id}`, { method: 'DELETE' }),
  globalAssistantMessages: (signal?: AbortSignal) => request<{ data: AssistantMessage[] }>('/api/assistant/global/messages', { signal }),
  // Conditional clear: expectedLastId is the newest message the person saw
  // when confirming ('' for an empty chat); the server 409s and deletes
  // nothing if the history changed since.
  clearGlobalAssistantChat: (expectedLastId: string) =>
    request<void>(`/api/assistant/global/messages?expected_last_id=${encodeURIComponent(expectedLastId)}`, { method: 'DELETE' }),
  globalAssistantJob: (signal?: AbortSignal) => request<{ job: AssistantJob }>('/api/assistant/global/job', { signal }),
  globalAssistantPermissions: (signal?: AbortSignal) => request<{ data: PermissionRequest[] }>('/api/assistant/global/permissions', { signal }),
  replyGlobalAssistantPermission: (requestID: string, decision: 'once' | 'always' | 'reject') =>
    request<{ ok: boolean }>(`/api/assistant/global/permissions/${encodeURIComponent(requestID)}`, {
      method: 'POST',
      body: JSON.stringify({ decision }),
    }),
  globalAssistantSend: (text: string, files: PromptFile[] = [], context?: PageContext) =>
    request<{ user: AssistantMessage; job: AssistantJob }>('/api/assistant/global/messages', {
      method: 'POST',
      body: JSON.stringify({ text, files, ...(context ? { context } : {}) }),
    }),
  globalAssistantResend: (messageID: string, context?: PageContext) =>
    request<{ user: AssistantMessage; job: AssistantJob }>(`/api/assistant/global/messages/${encodeURIComponent(messageID)}/resend`, {
      method: 'POST',
      body: JSON.stringify({ ...(context ? { context } : {}) }),
    }),
  globalAssistantUndo: (messageID: string) =>
    request<{ ok: boolean }>(`/api/assistant/global/messages/${encodeURIComponent(messageID)}/undo`, {
      method: 'POST',
    }),
  assistantMessages: (projectId: string) =>
    request<{ data: AssistantMessage[] }>(`/api/assistant/${projectId}/messages`),
  assistantSend: (projectId: string, text: string, files: PromptFile[] = []) =>
    request<{ user: AssistantMessage; reply: AssistantMessage }>(`/api/assistant/${projectId}/messages`, {
      method: 'POST',
      body: JSON.stringify({ text, files }),
    }),
  assistantSettings: () => request<{ model: string; effort: string }>('/api/assistant/settings'),
  updateAssistantSettings: (model: string, effort: string) =>
    request<{ model: string; effort: string }>('/api/assistant/settings', {
      method: 'PUT',
      body: JSON.stringify({ model, effort }),
    }),

  projects: (signal?: AbortSignal) => request<{ data: Project[] }>('/api/projects', { signal }),
  project: (id: string, signal?: AbortSignal) =>
    request<{ project: Project; tasks: Task[]; plans: Plan[] }>(`/api/projects/${id}`, { signal }),
  createProject: (input: { name: string; path: string; description: string }) =>
    request<Project>('/api/projects', { method: 'POST', body: JSON.stringify(input) }),
  analyzeProjectPath: (path: string) =>
    request<ProjectBrief>('/api/projects/analyze', { method: 'POST', body: JSON.stringify({ path }) }),
  updateProject: (id: string, input: Partial<Project>) =>
    request<Project>(`/api/projects/${id}`, { method: 'PATCH', body: JSON.stringify(input) }),
  deleteProject: (id: string) => request<void>(`/api/projects/${id}`, { method: 'DELETE' }),
  projectRuns: (id: string, signal?: AbortSignal) => request<{ data: Run[] }>(`/api/projects/${id}/runs`, { signal }),

  createTask: (input: Partial<Task> & { project_id: string; title: string }) =>
    request<Task>('/api/tasks', { method: 'POST', body: JSON.stringify(input) }),
  updateTask: (id: string, input: Partial<Task>) =>
    request<Task>(`/api/tasks/${id}`, { method: 'PATCH', body: JSON.stringify(input) }),
  deleteTask: (id: string) => request<void>(`/api/tasks/${id}`, { method: 'DELETE' }),
  runTask: (id: string) => request<Run>(`/api/tasks/${id}/run`, { method: 'POST' }),

  plan: (id: string, signal?: AbortSignal) => request<Plan>(`/api/plans/${id}`, { signal }),
  createPlan: (input: { project_id: string; name: string; description: string; jev_mode?: string; steps?: Step[] }) =>
    request<Plan>('/api/plans', { method: 'POST', body: JSON.stringify(input) }),
  updatePlan: (id: string, input: Partial<Plan>) =>
    request<Plan>(`/api/plans/${id}`, { method: 'PATCH', body: JSON.stringify(input) }),
  deletePlan: (id: string) => request<void>(`/api/plans/${id}`, { method: 'DELETE' }),
  runPlan: (id: string, taskId?: string) =>
    request<Run>(`/api/plans/${id}/run`, {
      method: 'POST',
      body: JSON.stringify({ task_id: taskId ?? '', trigger: 'manual' }),
    }),
  reviewPlan: (id: string) => request<PlanReview>(`/api/plans/${id}/review`, { method: 'POST' }),

  run: (id: string, signal?: AbortSignal) => request<Run>(`/api/runs/${id}`, { signal }),
  deleteRun: (id: string) => request<void>(`/api/runs/${id}`, { method: 'DELETE' }),
  retryRun: (id: string, stepId?: string) =>
    request<Run>(`/api/runs/${id}/retry`, { method: 'POST', body: JSON.stringify({ step_id: stepId ?? '' }) }),
  runChat: (id: string, signal?: AbortSignal) => request<{ data: AssistantMessage[] }>(`/api/runs/${id}/chat`, { signal }),
  runChatSend: (id: string, text: string, files: PromptFile[] = []) =>
    request<{ user: AssistantMessage; reply: AssistantMessage }>(`/api/runs/${id}/chat`, {
      method: 'POST',
      body: JSON.stringify({ text, files }),
    }),
  analyzeRun: (id: string) => request<{ status: string }>(`/api/runs/${id}/analyze`, { method: 'POST' }),
  runPermissions: (id: string, signal?: AbortSignal) => request<{ data: PermissionRequest[] }>(`/api/runs/${id}/permissions`, { signal }),
  replyRunPermission: (runId: string, requestId: string, decision: 'once' | 'always' | 'reject') =>
    request<{ ok: boolean }>(`/api/runs/${runId}/permissions/${requestId}`, {
      method: 'POST',
      body: JSON.stringify({ decision }),
    }),
  deleteRuns: (ids: string[]) =>
    request<{ deleted: number }>('/api/runs/delete', { method: 'POST', body: JSON.stringify({ ids }) }),
  sessionMessages: (id: string, signal?: AbortSignal) =>
    request<{ data: SessionMessage[] }>(`/api/sessions/${id}/messages`, { signal }),
  cancelRun: (id: string) => request<{ id: string }>(`/api/runs/${id}/cancel`, { method: 'POST' }),
  approveStep: (runId: string, stepId: string, approved: boolean) =>
    request<{ approved: boolean }>(`/api/runs/${runId}/steps/${stepId}/approval`, {
      method: 'POST',
      body: JSON.stringify({ approved }),
    }),
}
