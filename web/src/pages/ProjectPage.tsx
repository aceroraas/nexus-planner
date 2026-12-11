import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import {
  ArrowRight,
  CalendarBlank,
  CheckCircle,
  ChatCircleDots,
  Key,
  Circle,
  Clock,
  FolderOpen,
  ListChecks,
  Broadcast,
  PencilSimple,
  Play,
  Plus,
  Robot,
  Stack,
  Trash,
} from '@phosphor-icons/react'
import { api } from '../api'
import type { AutomationInfo, Channel, ProjectTelegram, TriggerInfo, ModelInfo, Plan, Project, Run, SecretMeta, SkillInfo, Task, TaskStatus } from '../types'
import { EmptyState, ErrorBox, Modal, Spinner, StatusPill } from '../components/Ui'
import { SkillPicker } from '../components/SkillPicker'
import { SecretPicker } from '../components/SecretPicker'
import { SecretNameField } from '../components/SecretNameField'
import { PROJECT_SECRET_PREFIX, secretSuffixForSubmit } from '../secrets'
import { ModelPicker } from '../components/ModelPicker'

const TASK_STATUS: { value: TaskStatus; label: string }[] = [
  { value: 'inbox', label: 'Bandeja' },
  { value: 'todo', label: 'Por hacer' },
  { value: 'doing', label: 'En curso' },
  { value: 'waiting', label: 'Esperando' },
  { value: 'done', label: 'Hecho' },
  { value: 'canceled', label: 'Cancelado' },
]

const statusLabel = (status: string) => TASK_STATUS.find((s) => s.value === status)?.label ?? status

export function ProjectPage({ onProjectsChanged }: { onProjectsChanged: () => Promise<void> }) {
  const { id = '' } = useParams()
  const navigate = useNavigate()
  const [project, setProject] = useState<Project | null>(null)
  const [tasks, setTasks] = useState<Task[]>([])
  const [plans, setPlans] = useState<Plan[]>([])
  const [runs, setRuns] = useState<Run[]>([])
  const [tab, setTab] = useState<'planner' | 'plans' | 'runs' | 'secretos' | 'automations' | 'triggers' | 'telegram'>('planner')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [editingTask, setEditingTask] = useState<Task | null>(null)
  const [showTask, setShowTask] = useState(false)
  const [showPlan, setShowPlan] = useState(false)
  const [channels, setChannels] = useState<Channel[]>([])
  const [envSecrets, setEnvSecrets] = useState<SecretMeta[]>([])
  const [secretsLoaded, setSecretsLoaded] = useState(false)
  const [automations, setAutomations] = useState<AutomationInfo[]>([])
  const [automationNotice, setAutomationNotice] = useState<string | null>(null)
  const [triggers, setTriggers] = useState<TriggerInfo[]>([])
  const [telegramSettings, setTelegramSettings] = useState<ProjectTelegram | null>(null)
  const [models, setModels] = useState<ModelInfo[]>([])
  const [skills, setSkills] = useState<SkillInfo[]>([])
  const [selectedRuns, setSelectedRuns] = useState<string[]>([])

  const load = async () => {
    try {
      const data = await api.project(id)
      setProject(data.project)
      setTasks(data.tasks)
      setPlans(data.plans)
      setError(null)
      void api.models().then((r) => setModels(r.data)).catch(() => undefined)
      void api.skills(id).then((r) => setSkills(r.data)).catch(() => undefined)
      void api.secrets(id).then((r) => setEnvSecrets(r.data ?? [])).catch(() => undefined)
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setLoading(false)
    }
  }

  const loadRuns = async () => {
    try {
      const data = await api.projectRuns(id)
      setRuns(data.data)
      setSelectedRuns((prev) => prev.filter((id) => data.data.some((run) => run.id === id)))
    } catch {
      /* the run list is secondary */
    }
  }

  useEffect(() => {
    setLoading(true)
    void load()
  }, [id])

  useEffect(() => {
    if (tab === 'runs') void loadRuns()
    if (tab === 'secretos') {
      void api.secrets(id).then((result) => {
        setEnvSecrets(result.data ?? [])
        setSecretsLoaded(result.project_loaded)
      }).catch(() => undefined)
    }
    if (tab === 'automations') {
      void api.automations(id).then((result) => {
        setAutomations(result.data)
        setAutomationNotice(result.available === false ? result.detail ?? 'No disponible en esta versión de opencode.' : null)
      }).catch(() => undefined)
    }
    if (tab === 'triggers') {
      void api.triggers(id).then((result) => setTriggers(result.data)).catch(() => undefined)
    }
    if (tab === 'telegram') {
      void api.projectTelegram(id).then(setTelegramSettings).catch(() => undefined)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab, id])

  useEffect(() => {
    const active = plans.some((plan) =>
      plan.last_run_status === 'running' ||
      plan.last_run_status === 'queued' ||
      plan.last_run_status === 'waiting_approval',
    )
    if (!active) return
    const timer = window.setInterval(() => void load(), 2000)
    return () => window.clearInterval(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [plans])

  useEffect(() => {
    if (!runs.some((run) => run.status === 'running' || run.status === 'queued' || run.status === 'waiting_approval')) return
    const timer = window.setInterval(() => void loadRuns(), 1500)
    return () => window.clearInterval(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [runs])

  const setTaskStatus = async (task: Task, status: TaskStatus) => {
    const updated = await api.updateTask(task.id, { status })
    setTasks((prev) => prev.map((t) => (t.id === updated.id ? updated : t)))
  }

  const removeTask = async (task: Task) => {
    if (!window.confirm(`¿Borrar la tarea «${task.title}»?`)) return
    await api.deleteTask(task.id)
    setTasks((prev) => prev.filter((t) => t.id !== task.id))
  }

  const runTask = async (task: Task) => {
    try {
      const run = await api.runTask(task.id)
      navigate(`/runs/${run.id}`)
    } catch (err) {
      setError((err as Error).message)
    }
  }

  const runPlan = async (plan: Plan) => {
    try {
      const run = await api.runPlan(plan.id)
      navigate(`/runs/${run.id}`)
    } catch (err) {
      setError((err as Error).message)
    }
  }

  const removePlan = async (plan: Plan) => {
    if (!window.confirm(`¿Borrar el plan «${plan.name}»?`)) return
    await api.deletePlan(plan.id)
    setPlans((prev) => prev.filter((p) => p.id !== plan.id))
  }

  if (loading) return <Spinner label="Cargando carpeta…" />
  if (!project) return <ErrorBox error={error ?? 'Proyecto no encontrado'} />

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <span className="eyebrow">
            <FolderOpen size={14} /> {project.path}
          </span>
          <h1>{project.name}</h1>
          <p className="muted">{project.description || 'Sin objetivo escrito.'}</p>
        </div>
        <div className="head-actions">
          <button className="btn btn-ghost" onClick={async () => {
            await onProjectsChanged()
            void load()
          }}>
            Refrescar
          </button>
          <button className="btn btn-ghost danger" onClick={async () => {
            if (!window.confirm(`¿Borrar el proyecto «${project.name}» y sus planes/tareas?`)) return
            await api.deleteProject(project.id)
            await onProjectsChanged()
            navigate('/')
          }}>
            <Trash size={15} /> Borrar
          </button>
        </div>
      </header>

      <ErrorBox error={error} />

      <div className="tabs">
        <button className={tab === 'planner' ? 'active' : ''} onClick={() => setTab('planner')}>
          <ListChecks size={16} /> Tareas <span>{tasks.length}</span>
        </button>
        <button className={tab === 'plans' ? 'active' : ''} onClick={() => setTab('plans')}>
          <Stack size={16} /> Planes <span>{plans.length}</span>
        </button>
        <button className={tab === 'runs' ? 'active' : ''} onClick={() => setTab('runs')}>
          <Play size={16} /> Ejecuciones
        </button>
        <button className={tab === 'secretos' ? 'active' : ''} onClick={() => setTab('secretos')}>
          <Key size={16} /> Secretos
        </button>
        <button className={tab === 'automations' ? 'active' : ''} onClick={() => setTab('automations')}>
          <Robot size={16} /> Autom.
        </button>
        <button className={tab === 'triggers' ? 'active' : ''} onClick={() => setTab('triggers')}>
          <Broadcast size={16} /> Triggers
        </button>
        <button className={tab === 'telegram' ? 'active' : ''} onClick={() => setTab('telegram')}>
          <ChatCircleDots size={16} /> Alertas
        </button>
      </div>

      {tab === 'planner' && (
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2>Tareas</h2>
              <p>Lo que hay que hacer en esta carpeta, sin depender de ClickUp.</p>
            </div>
            <button className="btn btn-accent" onClick={() => { setEditingTask(null); setShowTask(true) }}>
              <Plus size={16} weight="bold" /> Tarea
            </button>
          </div>
          {tasks.length === 0 ? (
            <EmptyState
              title="La tabla está vacía"
              hint="Creá la primera tarea y, si querés, asociale un plan."
              action={<button className="btn btn-accent" onClick={() => { setEditingTask(null); setShowTask(true) }}>Crear tarea</button>}
            />
          ) : (
            <div className="table-wrap">
              <table className="table planner-table">
                <thead>
                  <tr>
                    <th>Estado</th>
                    <th>Tarea</th>
                    <th>Prioridad</th>
                    <th>Vence</th>
                    <th>Plan</th>
                    <th />
                  </tr>
                </thead>
                <tbody>
                  {tasks.map((task) => {
                    const plan = plans.find((p) => p.id === task.plan_id)
                    return (
                      <tr key={task.id}>
                        <td>
                          <select
                            className={`status-select status-${task.status}`}
                            value={task.status}
                            onChange={(event) => void setTaskStatus(task, event.target.value as TaskStatus)}
                          >
                            {TASK_STATUS.map((s) => (
                              <option key={s.value} value={s.value}>{s.label}</option>
                            ))}
                          </select>
                        </td>
                        <td>
                          <button className="task-title" onClick={() => { setEditingTask(task); setShowTask(true) }}>
                            {task.title}
                          </button>
                          {task.description && <small className="task-desc">{task.description}</small>}
                          <span className="task-badges">
                            {task.repeat_seconds > 0 && <span className="mini-badge repeat">cada {formatInterval(task.repeat_seconds)}</span>}
                            {task.next_run_at && <span className="mini-badge next">próximo {formatDateTime(task.next_run_at)}</span>}
                          </span>
                        </td>
                        <td><span className={`prio prio-${task.priority}`}>P{task.priority}</span></td>
                        <td className="mono muted">{task.due_at ? formatDate(task.due_at) : '—'}</td>
                        <td>
                          {task.mode === 'direct'
                            ? <span className="mini-badge direct">directa</span>
                            : plan
                              ? <Link to={`/plans/${plan.id}`}>{plan.name}</Link>
                              : <span className="muted">—</span>}
                        </td>
                        <td className="row-actions">
                          {plan && (
                            <button className="icon-btn" title="Ejecutar plan" onClick={() => void runTask(task)}>
                              <Play size={16} weight="fill" />
                            </button>
                          )}
                          <button className="icon-btn" title="Editar" onClick={() => { setEditingTask(task); setShowTask(true) }}>
                            <PencilSimple size={16} />
                          </button>
                          <button className="icon-btn danger" title="Borrar" onClick={() => void removeTask(task)}>
                            <Trash size={16} />
                          </button>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          )}
        </section>
      )}

      {tab === 'plans' && (
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2>Planes</h2>
              <p>Pasos que opencode ejecuta uno detrás del otro.</p>
            </div>
            <button className="btn btn-accent" onClick={() => setShowPlan(true)}>
              <Plus size={16} weight="bold" /> Plan
            </button>
          </div>
          {plans.length === 0 ? (
            <EmptyState
              title="Sin planes todavía"
              hint="Un plan es una secuencia de instrucciones; cada una abre una sesión de opencode."
              action={<button className="btn btn-accent" onClick={() => setShowPlan(true)}>Crear plan</button>}
            />
          ) : (
            <div className="plan-grid">
              {plans.map((plan) => (
                <article key={plan.id} className="plan-card">
                  <div className="plan-card-head">
                    <span className={`dot ${plan.enabled ? 'dot-on' : 'dot-off'}`} />
                    <span className="muted">{plan.steps.length} pasos</span>
                    {plan.last_run_status ? (
                      <StatusPill status={plan.last_run_status} label={planRunLabel(plan.last_run_status)} />
                    ) : (
                      <span className="plan-never">Sin ejecutar</span>
                    )}
                  </div>
                  <h3><Link to={`/plans/${plan.id}`}>{plan.name}</Link></h3>
                  <p>{plan.description || 'Sin descripción.'}</p>
                  <div className="plan-stages">
                    {stagesOf(plan).map((stage) => <span key={stage}>{stage}</span>)}
                  </div>
                  <div className="plan-model">
                    <span>{plan.model ? shortModel(plan.model) : 'modelo default'}</span>
                    {plan.effort && <span>· {plan.effort}</span>}
                  </div>
                  <div className="plan-actions">
                    <Link className="btn btn-ghost" to={`/plans/${plan.id}`}>
                      <PencilSimple size={15} /> Abrir plan
                    </Link>
                    {plan.last_run_id && (
                      <Link className="btn btn-ghost" to={`/runs/${plan.last_run_id}`}>
                        <Play size={15} /> Última ejecución
                      </Link>
                    )}
                    <button className="btn btn-accent" disabled={plan.steps.length === 0} onClick={() => void runPlan(plan)}>
                      <Play size={15} weight="fill" /> Ejecutar
                    </button>
                    <button className="icon-btn danger" onClick={() => void removePlan(plan)}>
                      <Trash size={15} />
                    </button>
                  </div>
                </article>
              ))}
            </div>
          )}
        </section>
      )}

      {tab === 'runs' && (
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2>Ejecuciones</h2>
              <p>Qué se ejecutó, cuándo y con qué resultado.</p>
            </div>
            <div className="head-actions">
              {selectedRuns.length > 0 && (
                <button className="btn btn-ghost danger" onClick={async () => {
                  if (!window.confirm(`¿Borrar ${selectedRuns.length} ejecución(es) y sus sesiones?`)) return
                  await api.deleteRuns(selectedRuns)
                  setSelectedRuns([])
                  await loadRuns()
                }}>
                  <Trash size={15} /> Borrar seleccionados
                </button>
              )}
              <button className="btn btn-ghost danger" disabled={runs.length === 0} onClick={async () => {
                if (!window.confirm('¿Borrar TODAS las ejecuciones de este proyecto y sus sesiones?')) return
                await api.deleteRuns(runs.map((run) => run.id))
                setSelectedRuns([])
                await loadRuns()
              }}>
                <Trash size={15} /> Borrar todos
              </button>
              <button className="btn btn-ghost" onClick={() => void loadRuns()}>Refrescar</button>
            </div>
          </div>
          {runs.length === 0 ? (
            <EmptyState title="Sin ejecuciones" hint="Cuando ejecutes un plan, el run aparece acá con sus pasos y sesiones." />
          ) : (
            <div className="run-list">
              {runs.map((run) => (
                <Link key={run.id} to={`/runs/${run.id}`} className="run-row">
                  <input
                    type="checkbox"
                    className="run-check"
                    checked={selectedRuns.includes(run.id)}
                    onClick={(e) => e.stopPropagation()}
                    onChange={(e) => {
                      e.stopPropagation()
                      setSelectedRuns((prev) =>
                        e.target.checked ? [...prev, run.id] : prev.filter((id) => id !== run.id),
                      )
                    }}
                  />
                  <StatusPill status={run.status} label={runLabel(run.status)} />
                  <div className="run-row-main">
                    <strong>{run.steps[0]?.stage || 'Ejecución'}</strong>
                    <small>{run.steps.length} pasos · {formatDateTime(run.started_at)}</small>
                  </div>
                  <div className="run-row-meta">
                    <span>{run.steps.filter((s) => s.status === 'completed').length}/{run.steps.length}</span>
                    <ArrowRight size={16} />
                  </div>
                </Link>
              ))}
            </div>
          )}
        </section>
      )}

      {tab === 'telegram' && telegramSettings && (
        <TelegramAlertsPanel
          projectID={project.id}
          settings={telegramSettings}
          onSaved={setTelegramSettings}
        />
      )}

      {tab === 'triggers' && (
        <TriggersPanel
          projectID={project.id}
          plans={plans}
          tasks={tasks}
          triggers={triggers}
          onChanged={async () => setTriggers((await api.triggers(project.id)).data)}
        />
      )}

      {tab === 'automations' && (
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2>Automatizaciones de opencode</h2>
              <p>Rutinas que opencode ya ejecuta para este proyecto. Nexus solo las muestra y controla.</p>
            </div>
            <button className="btn btn-ghost" onClick={() => void api.automations(project.id).then((r) => setAutomations(r.data))}>Refrescar</button>
          </div>
          {automationNotice && <div className="error-box">{automationNotice}</div>}
          <div className="channel-list">
            {automations.length === 0 && !automationNotice && <p className="muted">No hay automatizaciones en este proyecto.</p>}
            {automations.map((a) => (
              <div key={a.id} className="channel-row">
                <span className={`dot ${a.status === 'active' ? 'dot-on' : 'dot-off'}`} />
                <div>
                  <strong>{a.name}</strong>
                  <small>
                    {a.trigger?.every ? `cada ${a.trigger.every}` : a.trigger?.cron ? `cron ${a.trigger.cron}` : a.trigger?.type ?? 'disparador'}
                    {a.status === 'active' ? ' · activo' : a.status === 'paused' ? ' · pausado' : ''}
                    {' · '}runs {a.runCount ?? 0}
                    {a.nextDueAt ? ` · próximo ${new Date(a.nextDueAt).toLocaleString('es')}` : ''}
                  </small>
                </div>
                <div className="head-actions">
                  <button className="btn btn-ghost" onClick={async () => { await api.automationAction(a.id, a.status === 'active' ? 'pause' : 'resume'); setAutomations((await api.automations(project.id)).data) }}>
                    {a.status === 'active' ? 'Pausar' : 'Activar'}
                  </button>
                  <button className="btn btn-ghost" onClick={async () => { await api.automationAction(a.id, 'run'); setAutomations((await api.automations(project.id)).data) }}>Ejecutar</button>
                </div>
              </div>
            ))}
          </div>
          <p className="hint">Para crear o editar automatizaciones, usá opencode. Nexus no duplica esa configuración.</p>
        </section>
      )}

      {tab === 'secretos' && (
        <SecretsPanel
          projectID={project.id}
          secrets={envSecrets}
          projectLoaded={secretsLoaded}
          onChanged={async () => {
            const result = await api.secrets(project.id)
            setEnvSecrets(result.data ?? [])
            setSecretsLoaded(result.project_loaded)
          }}
        />
      )}

      {showTask && (
        <TaskModal
          projectId={project.id}
          task={editingTask}
          plans={plans}
          models={models}
          skills={skills}
          secrets={envSecrets}
          onClose={() => setShowTask(false)}
          onSaved={async () => {
            setShowTask(false)
            await load()
          }}
        />
      )}

      {showPlan && (
        <NewPlanModal
          projectId={project.id}
          onClose={() => setShowPlan(false)}
          onCreated={(plan) => {
            setShowPlan(false)
            navigate(`/plans/${plan.id}`)
          }}
        />
      )}
    </div>
  )
}

function TelegramAlertsPanel({
  projectID,
  settings,
  onSaved,
}: {
  projectID: string
  settings: ProjectTelegram
  onSaved: (settings: ProjectTelegram) => void
}) {
  const [draft, setDraft] = useState(settings)
  const [busy, setBusy] = useState(false)
  const [saved, setSaved] = useState(false)
  const save = async () => {
    setBusy(true)
    try {
      const { project_id, ...input } = draft
      const result = await api.setProjectTelegram(projectID, input)
      onSaved(result)
      setSaved(true)
      window.setTimeout(() => setSaved(false), 1600)
    } finally {
      setBusy(false)
    }
  }
  const check = (key: keyof ProjectTelegram, label: string) => (
    <label className="check-row">
      <input
        type="checkbox"
        checked={Boolean(draft[key])}
        onChange={(e) => setDraft({ ...draft, [key]: e.target.checked })}
      />
      {label}
    </label>
  )
  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2>Alertas de Telegram</h2>
          <p>El bot es global (página Telegram). Acá elegís si este proyecto avisa y a qué chat.</p>
        </div>
        {saved && <span className="dirty-dot">guardado</span>}
      </div>
      <div className="form">
        {check('enabled', 'Activar alertas de este proyecto')}
        {check('use_global_chat', 'Usar el chat global del asistente')}
        <label>
          Chat o grupo de alertas
          <input
            value={draft.chat_id}
            onChange={(e) => setDraft({ ...draft, chat_id: e.target.value })}
            placeholder="Opcional: -100… para un grupo"
          />
        </label>
        <div className="assistant-filters">
          {check('notify_success', 'Avisar runs completados')}
          {check('notify_failure', 'Avisar runs fallidos')}
          {check('notify_approval', 'Avisar aprobaciones pendientes')}
          {check('notify_progress', 'Avisar el avance de cada paso')}
        </div>
        <div className="form-actions">
          <button className="btn btn-accent" onClick={() => void save()} disabled={busy}>
            {busy ? 'Guardando…' : 'Guardar alertas'}
          </button>
        </div>
        <p className="hint">Si el chat está vacío y “usar global” está activo, se usa el chat del bot global. El mensaje incluye el proyecto y el estado del run.</p>
      </div>
    </section>
  )
}

function TriggersPanel({
  projectID,
  plans,
  tasks,
  triggers,
  onChanged,
}: {
  projectID: string
  plans: Plan[]
  tasks: Task[]
  triggers: TriggerInfo[]
  onChanged: () => Promise<void>
}) {
  const [name, setName] = useState('')
  const [kind, setKind] = useState<'interval' | 'webhook'>('interval')
  const [target, setTarget] = useState('')
  const [interval, setInterval] = useState(3600)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      const [type, id] = target.split(':')
      await api.createTrigger(projectID, {
        name,
        kind,
        plan_id: type === 'plan' ? id : undefined,
        task_id: type === 'task' ? id : undefined,
        interval_seconds: kind === 'interval' ? interval : 0,
      })
      setName('')
      await onChanged()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const toggle = async (trigger: TriggerInfo) => {
    await api.updateTrigger(trigger.id, !trigger.enabled)
    await onChanged()
  }

  const remove = async (trigger: TriggerInfo) => {
    if (!window.confirm(`¿Borrar el disparador ${trigger.name}?`)) return
    await api.deleteTrigger(trigger.id)
    await onChanged()
  }

  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2>Disparadores de Nexus</h2>
          <p>Intervalos o webhooks propios de Nexus. No son automatizaciones de opencode.</p>
        </div>
      </div>
      <div className="channel-list">
        {triggers.length === 0 && <p className="muted">No hay disparadores configurados.</p>}
        {triggers.map((trigger) => {
          const plan = plans.find((p) => p.id === trigger.plan_id)
          const task = tasks.find((t) => t.id === trigger.task_id)
          const targetName = plan?.name ?? task?.title ?? 'sin destino'
          return (
            <div key={trigger.id} className="trigger-row">
              <span className={`dot ${trigger.enabled ? 'dot-on' : 'dot-off'}`} />
              <div className="trigger-copy">
                <strong>{trigger.name}</strong>
                <small>
                  {trigger.kind === 'webhook' ? 'webhook' : `cada ${formatInterval(trigger.interval_seconds)}`}
                  {' · '}{targetName}
                  {trigger.next_run_at ? ` · próximo ${formatDateTime(trigger.next_run_at)}` : ''}
                </small>
                {trigger.webhook_url && (
                  <button className="trigger-url" onClick={() => void navigator.clipboard.writeText(window.location.origin + trigger.webhook_url!)}>
                    {window.location.origin + trigger.webhook_url} ⧉
                  </button>
                )}
              </div>
              <div className="head-actions">
                <button className="btn btn-ghost" onClick={() => void toggle(trigger)}>{trigger.enabled ? 'Pausar' : 'Activar'}</button>
                <button className="icon-btn danger" onClick={() => void remove(trigger)}><Trash size={15} /></button>
              </div>
            </div>
          )
        })}
      </div>
      <form className="form channel-form" onSubmit={submit}>
        <div className="form-row">
          <label>
            Nombre
            <input value={name} onChange={(e) => setName(e.target.value)} placeholder="Cada mañana" />
          </label>
          <label>
            Tipo
            <select value={kind} onChange={(e) => setKind(e.target.value as 'interval' | 'webhook')}>
              <option value="interval">Intervalo</option>
              <option value="webhook">Webhook</option>
            </select>
          </label>
          <label>
            Destino
            <select value={target} onChange={(e) => setTarget(e.target.value)}>
              <option value="">Elegir plan o tarea…</option>
              {plans.map((p) => <option key={p.id} value={`plan:${p.id}`}>Plan · {p.name}</option>)}
              {tasks.filter((t) => t.mode === 'direct').map((t) => <option key={t.id} value={`task:${t.id}`}>Tarea · {t.title}</option>)}
            </select>
          </label>
        </div>
        {kind === 'interval' && (
          <label>
            Cada
            <select value={interval} onChange={(e) => setInterval(Number(e.target.value))}>
              <option value={300}>5 minutos</option>
              <option value={900}>15 minutos</option>
              <option value={3600}>1 hora</option>
              <option value={21600}>6 horas</option>
              <option value={86400}>1 día</option>
            </select>
          </label>
        )}
        {error && <div className="error-box">{error}</div>}
        <div className="form-actions">
          <button className="btn btn-accent" disabled={busy || !name || !target}>
            {busy ? 'Creando…' : 'Crear disparador'}
          </button>
        </div>
        {kind === 'webhook' && <p className="hint">El webhook se crea al guardar; la URL aparece en la lista.</p>}
      </form>
    </section>
  )
}

function SecretsPanel({
  projectID,
  secrets,
  projectLoaded,
  onChanged,
}: {
  projectID: string
  secrets: SecretMeta[]
  projectLoaded: boolean
  onChanged: () => Promise<void>
}) {
  const [name, setName] = useState('')
  const [value, setValue] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const suffix = secretSuffixForSubmit(name)

  const save = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!suffix) return
    setBusy(true)
    setError(null)
    try {
      await api.setSecret(projectID, { name: `${PROJECT_SECRET_PREFIX}${suffix}`, value, scope: 'project' })
      setName('')
      setValue('')
      await onChanged()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const remove = async (secret: SecretMeta) => {
    if (!window.confirm(`¿Borrar el secreto ${secret.name}?`)) return
    await api.deleteSecret(secret.id)
    await onChanged()
  }

  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2>Secretos del proyecto</h2>
          <p>Cifrados con AES-256-GCM. Los globales se definen fuera del proyecto y se exponen acá como `NEXUS_*`.</p>
        </div>
      </div>
      {!projectLoaded && (
        <div className="error-box">Todavía no hay secretos cargados.</div>
      )}
      <div className="channel-list">
        {secrets.length === 0 && <p className="muted">No hay secretos configurados.</p>}
        {secrets.map((secret) => (
          <div key={secret.id} className="channel-row">
            <span className="secret-icon"><Key size={15} /></span>
            <div>
              <strong>{secret.name}</strong>
              <small>{secret.scope === 'global' ? 'global' : 'proyecto'} · valor oculto</small>
            </div>
            <button className="icon-btn danger" onClick={() => void remove(secret)}>
              <Trash size={15} />
            </button>
          </div>
        ))}
      </div>
      <form className="form channel-form" onSubmit={save}>
        <div className="form-row two">
          <SecretNameField
            label="Nombre"
            prefix={PROJECT_SECRET_PREFIX}
            value={name}
            onChange={setName}
          />
          <label>
            Valor
            <input type="password" value={value} onChange={(e) => setValue(e.target.value)} placeholder="Nunca se muestra de vuelta" />
          </label>
        </div>
        {error && <div className="error-box">{error}</div>}
        <div className="form-actions">
          <button className="btn btn-accent" disabled={busy || !suffix || !value.trim()}>
            {busy ? 'Guardando…' : 'Guardar secreto'}
          </button>
        </div>
        <p className="hint">
          El prefijo `NEXUS_` se agrega solo. Solo A-Z, 0-9 y `_`; espacios, guiones y puntos pasan a `_`. Convención: global `NEXUS_GLOBAL_X` se expone al proyecto como `NEXUS_X`; un secreto de proyecto `NEXUS_X` gana sobre el global. El paso recibe un archivo temporal 0600.
        </p>
      </form>
    </section>
  )
}

function ChannelPanel({
  projectID,
  channels,
  onChanged,
}: {
  projectID: string
  channels: Channel[]
  onChanged: () => Promise<void>
}) {
  const [token, setToken] = useState('')
  const [chatID, setChatID] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const add = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!token.trim()) return
    setBusy(true)
    setError(null)
    try {
      await api.createChannel(projectID, { token: token.trim(), chat_id: chatID.trim(), enabled: true })
      setToken('')
      setChatID('')
      await onChanged()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const toggle = async (channel: Channel) => {
    await api.updateChannel(channel.id, { enabled: !channel.enabled })
    await onChanged()
  }

  const remove = async (channel: Channel) => {
    if (!window.confirm('¿Eliminar este canal de Telegram?')) return
    await api.deleteChannel(channel.id)
    await onChanged()
  }

  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2>Telegram</h2>
          <p>El bot de este proyecto conversa con el mismo asistente y puede crear planes.</p>
        </div>
      </div>
      <div className="channel-list">
        {channels.length === 0 && <p className="muted">Todavía no hay bots conectados.</p>}
        {channels.map((channel) => (
          <div key={channel.id} className="channel-row">
            <span className={`dot ${channel.enabled ? 'dot-on' : 'dot-off'}`} />
            <div>
              <strong>Telegram</strong>
              <small>{channel.chat_id ? `chat ${channel.chat_id}` : 'esperando /start'} · token {channel.token_set ? 'configurado' : 'falta'}</small>
            </div>
            <button className="btn btn-ghost" onClick={() => void toggle(channel)}>
              {channel.enabled ? 'Pausar' : 'Activar'}
            </button>
            <button className="icon-btn danger" onClick={() => void remove(channel)}>
              <Trash size={15} />
            </button>
          </div>
        ))}
      </div>
      <form className="form channel-form" onSubmit={add}>
        <div className="form-row two">
          <label>
            Bot token
            <input type="password" value={token} onChange={(e) => setToken(e.target.value)} placeholder="123456:ABC…" />
          </label>
          <label>
            Chat ID (opcional)
            <input value={chatID} onChange={(e) => setChatID(e.target.value)} placeholder="Se completa con /start" />
          </label>
        </div>
        {error && <div className="error-box">{error}</div>}
        <div className="form-actions">
          <button className="btn btn-accent" disabled={busy || !token.trim()}>
            {busy ? 'Conectando…' : 'Conectar bot'}
          </button>
        </div>
        <p className="hint">
          Creá un bot con @BotFather, pegá el token y mandale <code>/start</code>. El chat queda vinculado a este proyecto.
        </p>
      </form>
    </section>
  )
}

function TaskModal({
  projectId,
  task,
  plans,
  models,
  skills,
  secrets,
  onClose,
  onSaved,
}: {
  projectId: string
  task: Task | null
  plans: Plan[]
  models: ModelInfo[]
  skills: SkillInfo[]
  secrets: SecretMeta[]
  onClose: () => void
  onSaved: () => Promise<void>
}) {
  const [title, setTitle] = useState(task?.title ?? '')
  const [description, setDescription] = useState(task?.description ?? '')
  const [status, setStatus] = useState<TaskStatus>((task?.status as TaskStatus) ?? 'inbox')
  const [priority, setPriority] = useState(task?.priority ?? 1)
  const [due, setDue] = useState(task?.due_at?.slice(0, 10) ?? '')
  const [planId, setPlanId] = useState(task?.plan_id ?? '')
  const [mode, setMode] = useState<'plan' | 'direct'>((task?.mode as 'plan' | 'direct') ?? 'plan')
  const [repeat, setRepeat] = useState(task?.repeat_seconds ?? 0)
  const [directPrompt, setDirectPrompt] = useState(task?.direct_prompt ?? '')
  const [directory, setDirectory] = useState(task?.directory ?? '')
  const [model, setModel] = useState(task?.model ?? '')
  const [effort, setEffort] = useState(task?.effort ?? '')
  const [selectedSkills, setSelectedSkills] = useState<string[]>(task?.skills ?? [])
  const [selectedSecrets, setSelectedSecrets] = useState<string[]>(task?.secrets ?? [])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const variants = models.find((m) => `${m.provider_id}/${m.id}` === model)?.variants.map((v) => v.id) ?? []

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      const input = {
        title,
        description,
        status,
        priority,
        due_at: due ? `${due}T00:00:00Z` : null,
        plan_id: mode === 'plan' ? planId : '',
        repeat_seconds: repeat,
        mode,
        direct_prompt: directPrompt,
        directory,
        model,
        effort,
        skills: selectedSkills,
        secrets: selectedSecrets,
      }
      if (task) {
        await api.updateTask(task.id, input)
      } else {
        await api.createTask({ ...input, project_id: projectId, title })
      }
      await onSaved()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title={task ? 'Editar tarea' : 'Nueva tarea'} onClose={onClose} wide>
      <form className="form" onSubmit={submit}>
        <label>
          Título
          <input value={title} onChange={(e) => setTitle(e.target.value)} autoFocus />
        </label>
        <label>
          Detalle
          <textarea value={description} onChange={(e) => setDescription(e.target.value)} rows={2} />
        </label>
        <div className="form-row">
          <label>
            Estado
            <select value={status} onChange={(e) => setStatus(e.target.value as TaskStatus)}>
              {TASK_STATUS.map((s) => <option key={s.value} value={s.value}>{s.label}</option>)}
            </select>
          </label>
          <label>
            Prioridad
            <select value={priority} onChange={(e) => setPriority(Number(e.target.value))}>
              <option value={0}>P0</option>
              <option value={1}>P1</option>
              <option value={2}>P2</option>
              <option value={3}>P3</option>
            </select>
          </label>
          <label>
            Vence
            <input type="date" value={due} onChange={(e) => setDue(e.target.value)} />
          </label>
        </div>

        <div className="form-row two">
          <label>
            Tipo
            <select value={mode} onChange={(e) => setMode(e.target.value as 'plan' | 'direct')}>
              <option value="plan">Con plan</option>
              <option value="direct">Directa (sin plan)</option>
            </select>
          </label>
          <label>
            Repetir
            <select value={repeat} onChange={(e) => setRepeat(Number(e.target.value))}>
              <option value={0}>No repetir</option>
              <option value={300}>Cada 5 minutos</option>
              <option value={900}>Cada 15 minutos</option>
              <option value={3600}>Cada hora</option>
              <option value={21600}>Cada 6 horas</option>
              <option value={86400}>Cada día</option>
            </select>
          </label>
        </div>

        {mode === 'plan' ? (
          <label>
            Plan
            <select value={planId} onChange={(e) => setPlanId(e.target.value)}>
              <option value="">Sin plan</option>
              {plans.map((plan) => <option key={plan.id} value={plan.id}>{plan.name}</option>)}
            </select>
          </label>
        ) : (
          <>
            <label>
              Instrucción directa
              <textarea
                rows={5}
                value={directPrompt}
                onChange={(e) => setDirectPrompt(e.target.value)}
                placeholder="Qué debe hacer opencode cuando se ejecute esta tarea, sin plan intermedio."
              />
            </label>
            <div className="form-row">
              <label>
                Subcarpeta
                <input value={directory} onChange={(e) => setDirectory(e.target.value)} placeholder="Opcional: apps/api" />
              </label>
              <div className="field-block">
                <span className="field-label">Modelo</span>
                <ModelPicker
                  models={models}
                  value={model}
                  onChange={(next) => { setModel(next); setEffort('') }}
                />
              </div>
              <label>
                Esfuerzo
                <select value={effort} onChange={(e) => setEffort(e.target.value)} disabled={variants.length === 0}>
                  <option value="">Default</option>
                  {variants.map((v) => <option key={v} value={v}>{v}</option>)}
                </select>
              </label>
            </div>
            <div className="field-block">
              <span className="field-label">Secretos que necesita este paso</span>
              <SecretPicker catalog={secrets} selected={selectedSecrets} onChange={setSelectedSecrets} />
            </div>
            <div className="field-block">
              <span className="field-label">Skills de refuerzo (opcional)</span>
              <SkillPicker catalog={skills} selected={selectedSkills} onChange={setSelectedSkills} />
            </div>
          </>
        )}

        {repeat > 0 && (
          <p className="hint">Se ejecuta cada {formatInterval(repeat)} y conserva los últimos 3 runs. El plan/tarea no se borra.</p>
        )}
        {error && <div className="error-box">{error}</div>}
        <div className="form-actions">
          <button type="button" className="btn" onClick={onClose}>Cancelar</button>
          <button type="submit" className="btn btn-accent" disabled={busy || !title || (mode === 'direct' && !directPrompt.trim())}>
            {busy ? 'Guardando…' : 'Guardar'}
          </button>
        </div>
      </form>
    </Modal>
  )
}

function formatInterval(seconds: number): string {
  if (seconds % 86400 === 0) return `${seconds / 86400} día(s)`
  if (seconds % 3600 === 0) return `${seconds / 3600} hora(s)`
  return `${Math.round(seconds / 60)} minuto(s)`
}

function NewPlanModal({
  projectId,
  onClose,
  onCreated,
}: {
  projectId: string
  onClose: () => void
  onCreated: (plan: Plan) => void
}) {
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      const plan = await api.createPlan({ project_id: projectId, name, description, steps: [] })
      onCreated(plan)
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title="Nuevo plan" onClose={onClose}>
      <form className="form" onSubmit={submit}>
        <label>
          Nombre
          <input value={name} onChange={(e) => setName(e.target.value)} autoFocus placeholder="Code review semanal" />
        </label>
        <label>
          Objetivo
          <textarea value={description} onChange={(e) => setDescription(e.target.value)} rows={3} />
        </label>
        {error && <div className="error-box">{error}</div>}
        <div className="form-actions">
          <button type="button" className="btn" onClick={onClose}>Cancelar</button>
          <button type="submit" className="btn btn-accent" disabled={busy || !name}>
            {busy ? 'Creando…' : 'Crear plan'}
          </button>
        </div>
      </form>
    </Modal>
  )
}

function stagesOf(plan: Plan): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const step of plan.steps) {
    const stage = step.stage || 'General'
    if (!seen.has(stage)) {
      seen.add(stage)
      out.push(stage)
    }
  }
  return out
}

export function formatDate(value: string): string {
  return new Date(value).toLocaleDateString('es', { day: '2-digit', month: 'short' })
}

export function formatDateTime(value: string): string {
  return new Date(value).toLocaleString('es', {
    day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit',
  })
}

function shortModel(value: string): string {
  const [, ...rest] = value.split('/')
  return rest.join('/') || value
}

function planRunLabel(status: string): string {
  if (status === 'completed') return 'Hecho'
  return runLabel(status)
}

export function runLabel(status: string): string {
  switch (status) {
    case 'queued': return 'En cola'
    case 'running': return 'Ejecutando'
    case 'waiting_approval': return 'Esperando aprobación'
    case 'completed': return 'Completado'
    case 'failed': return 'Falló'
    case 'canceled': return 'Cancelado'
    default: return status
  }
}
