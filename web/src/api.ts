import type { AssistantJob, AssistantMessage, AutomationInfo, Channel, MCPInfo, TriggerInfo, TelegramChannel, ModelInfo, OpenCodeProject, OpencodeStatus, OpencodeUpdate, PageContext, Plan, Project, ProjectTelegram, PermissionRequest, PromptFile, Run, SecretMeta, SessionMessage, SkillInfo, Step, Task } from './types'

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) },
  })
  if (!res.ok) {
    let detail = res.statusText
    try {
      const body = (await res.json()) as { error?: string; detail?: string }
      detail = [body.error, body.detail].filter(Boolean).join(': ') || detail
    } catch {
      /* empty */
    }
    throw new Error(detail)
  }
  if (res.status === 204) return undefined as T
  return (await res.json()) as T
}

export const api = {
  status: () => request<OpencodeStatus>('/api/opencode/status'),
  presence: (visible: boolean, clientId: string) => request<void>('/api/presence', { method: 'POST', body: JSON.stringify({ visible, client_id: clientId }) }),
  opencodeProjects: () => request<{ data: OpenCodeProject[] }>('/api/opencode/projects'),
  mcps: (projectId?: string) => request<{ data: MCPInfo[] }>(`/api/opencode/mcps${projectId ? `?project_id=${projectId}` : ''}`),
  projectTelegram: (projectId: string) => request<ProjectTelegram>(`/api/projects/${projectId}/telegram`),
  setProjectTelegram: (projectId: string, settings: Omit<ProjectTelegram, 'project_id'>) =>
    request<ProjectTelegram>(`/api/projects/${projectId}/telegram`, {
      method: 'PUT',
      body: JSON.stringify(settings),
    }),
  triggers: (projectId: string) => request<{ data: TriggerInfo[] }>(`/api/projects/${projectId}/triggers`),
  createTrigger: (projectId: string, input: { name: string; kind: string; plan_id?: string; task_id?: string; interval_seconds?: number }) =>
    request<{ trigger: TriggerInfo; webhook_url: string }>(`/api/projects/${projectId}/triggers`, {
      method: 'POST',
      body: JSON.stringify(input),
    }),
  updateTrigger: (id: string, enabled: boolean) =>
    request<{ ok: boolean }>(`/api/triggers/${id}`, { method: 'PATCH', body: JSON.stringify({ enabled }) }),
  deleteTrigger: (id: string) => request<void>(`/api/triggers/${id}`, { method: 'DELETE' }),
  automations: (projectId: string) => request<{ data: AutomationInfo[]; available?: boolean; detail?: string }>(`/api/projects/${projectId}/automations`),
  automationAction: (id: string, action: 'pause' | 'resume' | 'run') =>
    request<{ ok: boolean }>(`/api/automations/${id}/${action}`, { method: 'POST' }),
  opencodeUpdate: () => request<OpencodeUpdate>('/api/opencode/update'),
  opencodePair: () => request<{ url: string }>('/api/opencode/pair', { method: 'POST' }),
  upgradeOpencode: () =>
    request<{ ok: boolean; detail: string; restart?: string; error?: string }>('/api/opencode/upgrade', {
      method: 'POST',
    }),
  models: () => request<{ data: ModelInfo[] }>('/api/models'),
  skills: (projectId: string) => request<{ data: SkillInfo[] }>(`/api/skills?project_id=${projectId}`),
  globalSecrets: () => request<{ data: SecretMeta[] }>('/api/secrets'),
  setGlobalSecret: (input: { name: string; value: string }) =>
    request<SecretMeta>('/api/secrets', { method: 'PUT', body: JSON.stringify(input) }),
  secrets: (projectId: string) =>
    request<{ data: SecretMeta[]; project_loaded: boolean }>(`/api/projects/${projectId}/secrets`),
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
  channels: (projectId: string) => request<{ data: Channel[] }>(`/api/projects/${projectId}/channels`),
  createChannel: (projectId: string, input: { token: string; chat_id: string; enabled: boolean }) =>
    request<Channel>(`/api/projects/${projectId}/channels`, { method: 'POST', body: JSON.stringify(input) }),
  updateChannel: (id: string, input: Partial<{ token: string; chat_id: string; enabled: boolean }>) =>
    request<Channel>(`/api/channels/${id}`, { method: 'PATCH', body: JSON.stringify(input) }),
  deleteChannel: (id: string) => request<void>(`/api/channels/${id}`, { method: 'DELETE' }),
  globalAssistantMessages: () => request<{ data: AssistantMessage[] }>('/api/assistant/global/messages'),
  clearGlobalAssistantChat: () => request<void>('/api/assistant/global/messages', { method: 'DELETE' }),
  globalAssistantJob: () => request<{ job: AssistantJob }>('/api/assistant/global/job'),
  globalAssistantSend: (text: string, files: PromptFile[] = [], context?: PageContext) =>
    request<{ user: AssistantMessage; job: AssistantJob }>('/api/assistant/global/messages', {
      method: 'POST',
      body: JSON.stringify({ text, files, ...(context ? { context } : {}) }),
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

  projects: () => request<{ data: Project[] }>('/api/projects'),
  project: (id: string, signal?: AbortSignal) =>
    request<{ project: Project; tasks: Task[]; plans: Plan[] }>(`/api/projects/${id}`, { signal }),
  createProject: (input: { name: string; path: string; description: string }) =>
    request<Project>('/api/projects', { method: 'POST', body: JSON.stringify(input) }),
  updateProject: (id: string, input: Partial<Project>) =>
    request<Project>(`/api/projects/${id}`, { method: 'PATCH', body: JSON.stringify(input) }),
  deleteProject: (id: string) => request<void>(`/api/projects/${id}`, { method: 'DELETE' }),
  projectRuns: (id: string) => request<{ data: Run[] }>(`/api/projects/${id}/runs`),

  createTask: (input: Partial<Task> & { project_id: string; title: string }) =>
    request<Task>('/api/tasks', { method: 'POST', body: JSON.stringify(input) }),
  updateTask: (id: string, input: Partial<Task>) =>
    request<Task>(`/api/tasks/${id}`, { method: 'PATCH', body: JSON.stringify(input) }),
  deleteTask: (id: string) => request<void>(`/api/tasks/${id}`, { method: 'DELETE' }),
  runTask: (id: string) => request<Run>(`/api/tasks/${id}/run`, { method: 'POST' }),

  plan: (id: string, signal?: AbortSignal) => request<Plan>(`/api/plans/${id}`, { signal }),
  createPlan: (input: { project_id: string; name: string; description: string; steps?: Step[] }) =>
    request<Plan>('/api/plans', { method: 'POST', body: JSON.stringify(input) }),
  updatePlan: (id: string, input: Partial<Plan>) =>
    request<Plan>(`/api/plans/${id}`, { method: 'PATCH', body: JSON.stringify(input) }),
  deletePlan: (id: string) => request<void>(`/api/plans/${id}`, { method: 'DELETE' }),
  runPlan: (id: string, taskId?: string) =>
    request<Run>(`/api/plans/${id}/run`, {
      method: 'POST',
      body: JSON.stringify({ task_id: taskId ?? '', trigger: 'manual' }),
    }),

  run: (id: string, signal?: AbortSignal) => request<Run>(`/api/runs/${id}`, { signal }),
  deleteRun: (id: string) => request<void>(`/api/runs/${id}`, { method: 'DELETE' }),
  retryRun: (id: string, stepId?: string) =>
    request<Run>(`/api/runs/${id}/retry`, { method: 'POST', body: JSON.stringify({ step_id: stepId ?? '' }) }),
  runChat: (id: string) => request<{ data: AssistantMessage[] }>(`/api/runs/${id}/chat`),
  runChatSend: (id: string, text: string, files: PromptFile[] = []) =>
    request<{ user: AssistantMessage; reply: AssistantMessage }>(`/api/runs/${id}/chat`, {
      method: 'POST',
      body: JSON.stringify({ text, files }),
    }),
  analyzeRun: (id: string) => request<{ status: string }>(`/api/runs/${id}/analyze`, { method: 'POST' }),
  runPermissions: (id: string) => request<{ data: PermissionRequest[] }>(`/api/runs/${id}/permissions`),
  replyRunPermission: (runId: string, requestId: string, decision: 'once' | 'always' | 'reject') =>
    request<{ ok: boolean }>(`/api/runs/${runId}/permissions/${requestId}`, {
      method: 'POST',
      body: JSON.stringify({ decision }),
    }),
  deleteRuns: (ids: string[]) =>
    request<{ deleted: number }>('/api/runs/delete', { method: 'POST', body: JSON.stringify({ ids }) }),
  sessionMessages: (id: string) =>
    request<{ data: SessionMessage[] }>(`/api/sessions/${id}/messages`),
  cancelRun: (id: string) => request<{ id: string }>(`/api/runs/${id}/cancel`, { method: 'POST' }),
  approveStep: (runId: string, stepId: string, approved: boolean) =>
    request<{ approved: boolean }>(`/api/runs/${runId}/steps/${stepId}/approval`, {
      method: 'POST',
      body: JSON.stringify({ approved }),
    }),
}
