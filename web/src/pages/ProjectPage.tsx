import { useCallback, useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import {
  ArrowRight,
  ChatCircleDots,
  Key,
  FolderOpen,
  ListChecks,
  Broadcast,
  PencilSimple,
  Play,
  Plus,
  Robot,
  ShieldCheck,
  Stack,
  Trash,
} from '@phosphor-icons/react'
import { api, attachmentURL } from '../api'
import { friendlyError, isAbortError, isNotFound } from '../errors'
import type { Attachment, AutomationInfo, ProjectTelegram, TriggerInfo, ModelInfo, Plan, Project, Run, SecretMeta, SkillInfo, Task, TaskStatus } from '../types'
import { EmptyState, ErrorBox, Modal, Spinner, StatusPill } from '../components/Ui'
import { SkillPicker } from '../components/SkillPicker'
import { SecretPicker } from '../components/SecretPicker'
import { SecretNameField } from '../components/SecretNameField'
import { PROJECT_SECRET_PREFIX, secretSuffixForSubmit } from '../secrets'
import { ModelPicker } from '../components/ModelPicker'
import { runsLabel, stepsLabel } from '../text'
import { JEV_MODE_OPTIONS, jevModeLabel } from '../jev'

const TASK_STATUS: { value: TaskStatus; label: string }[] = [
  { value: 'inbox', label: 'Bandeja' },
  { value: 'todo', label: 'Por hacer' },
  { value: 'doing', label: 'En curso' },
  { value: 'waiting', label: 'Esperando' },
  { value: 'done', label: 'Hecho' },
  { value: 'canceled', label: 'Cancelado' },
]

const TAB_ORDER = ['planner', 'plans', 'runs', 'secretos', 'automations', 'triggers', 'permisos', 'telegram'] as const
type ProjectTab = (typeof TAB_ORDER)[number]

export function ProjectPage({ onProjectsChanged }: { onProjectsChanged: () => Promise<void> }) {
  const { id = '' } = useParams()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const focusTask = searchParams.get('task') ?? ''
  const focusPlan = searchParams.get('plan') ?? ''
  const focusTrigger = searchParams.get('trigger') ?? ''
  const idRef = useRef(id)
  idRef.current = id
  const [project, setProject] = useState<Project | null>(null)
  const [tasks, setTasks] = useState<Task[]>([])
  const [plans, setPlans] = useState<Plan[]>([])
  const [runs, setRuns] = useState<Run[]>([])
  const [tab, setTab] = useState<ProjectTab>('planner')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [notFound, setNotFound] = useState(false)
  const [catalogError, setCatalogError] = useState<string | null>(null)
  const [editingTask, setEditingTask] = useState<Task | null>(null)
  const [showTask, setShowTask] = useState(false)
  const [showPlan, setShowPlan] = useState(false)
  const [showProjectEdit, setShowProjectEdit] = useState(false)
  const [envSecrets, setEnvSecrets] = useState<SecretMeta[]>([])
  const [secretsLoaded, setSecretsLoaded] = useState(false)
  const [secretsLoading, setSecretsLoading] = useState(false)
  const [secretsError, setSecretsError] = useState<string | null>(null)
  const [automations, setAutomations] = useState<AutomationInfo[]>([])
  const [automationNotice, setAutomationNotice] = useState<string | null>(null)
  const [automationsLoading, setAutomationsLoading] = useState(false)
  const [automationsError, setAutomationsError] = useState<string | null>(null)
  const [triggers, setTriggers] = useState<TriggerInfo[]>([])
  const [triggersLoading, setTriggersLoading] = useState(false)
  const [triggersError, setTriggersError] = useState<string | null>(null)
  const [telegramSettings, setTelegramSettings] = useState<ProjectTelegram | null>(null)
  const [telegramLoading, setTelegramLoading] = useState(false)
  const [telegramError, setTelegramError] = useState<string | null>(null)
  const [toolPolicies, setToolPolicies] = useState<Record<string, string>>({})
  const [policiesLoading, setPoliciesLoading] = useState(false)
  const [policiesError, setPoliciesError] = useState<string | null>(null)
  const [revokingPolicy, setRevokingPolicy] = useState<string | null>(null)
  const [models, setModels] = useState<ModelInfo[]>([])
  const [skills, setSkills] = useState<SkillInfo[]>([])
  const [selectedRuns, setSelectedRuns] = useState<string[]>([])
  const [runsLoading, setRunsLoading] = useState(false)
  const [runsError, setRunsError] = useState<string | null>(null)
  const [pollError, setPollError] = useState<string | null>(null)
  const pendingRef = useRef<Set<string>>(new Set())
  const [pending, setPending] = useState<string[]>([])

  const runAction = useCallback(async (key: string, action: () => Promise<void>): Promise<boolean> => {
    if (pendingRef.current.has(key)) return false
    setError(null)
    pendingRef.current.add(key)
    setPending([...pendingRef.current])
    try {
      await action()
      return true
    } catch (err) {
      setError(friendlyError(err))
      return false
    } finally {
      pendingRef.current.delete(key)
      setPending([...pendingRef.current])
    }
  }, [])

  const loadProject = useCallback(async (signal?: AbortSignal, silent = false) => {
    const requestedId = id
    if (!silent) setLoading(true)
    try {
      const data = await api.project(id, signal)
      if (signal?.aborted || requestedId !== idRef.current) return
      // Polling often returns the same payload. Keeping the previous arrays
      // avoids re-rendering (and re-animating) the whole page every 2 seconds.
      setProject((prev) => (prev && sameProject(prev, data.project) ? prev : data.project))
      setTasks((prev) => (sameTasks(prev, data.tasks) ? prev : data.tasks))
      setPlans((prev) => (samePlans(prev, data.plans) ? prev : data.plans))
      setError(null)
      setNotFound(false)
      setPollError(null)
    } catch (err) {
      if (isAbortError(err)) return
      if (isNotFound(err)) {
        setNotFound(true)
        setError('Este proyecto no existe o fue borrado.')
      } else if (silent) {
        setPollError(friendlyError(err))
      } else {
        setError(friendlyError(err))
      }
    } finally {
      if (!silent && !signal?.aborted) setLoading(false)
    }
  }, [id])

  const loadCatalog = useCallback(async (signal?: AbortSignal) => {
    const requestedId = id
    const [modelsResult, skillsResult, secretsResult] = await Promise.allSettled([
      api.models(signal),
      api.skills(id, signal),
      api.secrets(id, signal),
    ])
    if (signal?.aborted || requestedId !== idRef.current) return
    const failures: string[] = []
    if (modelsResult.status === 'fulfilled') setModels(modelsResult.value.data)
    else if (!isAbortError(modelsResult.reason)) failures.push(friendlyError(modelsResult.reason))
    if (skillsResult.status === 'fulfilled') setSkills(skillsResult.value.data)
    else if (!isAbortError(skillsResult.reason)) failures.push(friendlyError(skillsResult.reason))
    if (secretsResult.status === 'fulfilled') {
      setEnvSecrets(secretsResult.value.data ?? [])
      setSecretsLoaded(secretsResult.value.project_loaded)
    } else if (!isAbortError(secretsResult.reason)) failures.push(friendlyError(secretsResult.reason))
    setCatalogError(failures[0] ?? null)
  }, [id])

  const loadRuns = useCallback(async (signal?: AbortSignal, silent = false) => {
    const requestedId = id
    if (!silent) setRunsLoading(true)
    try {
      const data = await api.projectRuns(id, signal)
      if (signal?.aborted || requestedId !== idRef.current) return
      setRuns((prev) => (sameRuns(prev, data.data) ? prev : data.data))
      setSelectedRuns((prev) => prev.filter((runID) => data.data.some((run) => run.id === runID)))
      setRunsError(null)
    } catch (err) {
      if (!isAbortError(err)) setRunsError(friendlyError(err))
    } finally {
      if (!silent && !signal?.aborted) setRunsLoading(false)
    }
  }, [id])

  const loadSecrets = useCallback(async (signal?: AbortSignal) => {
    const requestedId = id
    setSecretsLoading(true)
    setSecretsError(null)
    try {
      const result = await api.secrets(id, signal)
      if (signal?.aborted || requestedId !== idRef.current) return
      setEnvSecrets(result.data ?? [])
      setSecretsLoaded(result.project_loaded)
      setSecretsError(null)
    } catch (err) {
      if (!isAbortError(err)) setSecretsError(friendlyError(err))
    } finally {
      if (!signal?.aborted && requestedId === idRef.current) setSecretsLoading(false)
    }
  }, [id])

  const loadAutomations = useCallback(async (signal?: AbortSignal) => {
    const requestedId = id
    setAutomationsLoading(true)
    setAutomationsError(null)
    try {
      const result = await api.automations(id, signal)
      if (signal?.aborted || requestedId !== idRef.current) return
      setAutomations(result.data)
      setAutomationNotice(result.available === false ? result.detail ?? 'No disponible en esta versión de opencode.' : null)
      setAutomationsError(null)
    } catch (err) {
      if (!isAbortError(err)) setAutomationsError(friendlyError(err))
    } finally {
      if (!signal?.aborted && requestedId === idRef.current) setAutomationsLoading(false)
    }
  }, [id])

  const loadTriggers = useCallback(async (signal?: AbortSignal) => {
    const requestedId = id
    setTriggersLoading(true)
    setTriggersError(null)
    try {
      const result = await api.triggers(id, signal)
      if (signal?.aborted || requestedId !== idRef.current) return
      setTriggers(result.data)
      setTriggersError(null)
    } catch (err) {
      if (!isAbortError(err)) setTriggersError(friendlyError(err))
    } finally {
      if (!signal?.aborted && requestedId === idRef.current) setTriggersLoading(false)
    }
  }, [id])

  const loadTelegram = useCallback(async (signal?: AbortSignal) => {
    const requestedId = id
    setTelegramLoading(true)
    setTelegramError(null)
    try {
      const settings = await api.projectTelegram(id, signal)
      if (signal?.aborted || requestedId !== idRef.current) return
      setTelegramSettings(settings)
      setTelegramError(null)
    } catch (err) {
      if (!isAbortError(err)) setTelegramError(friendlyError(err))
    } finally {
      if (!signal?.aborted && requestedId === idRef.current) setTelegramLoading(false)
    }
  }, [id])

  const loadPolicies = useCallback(async (signal?: AbortSignal) => {
    const requestedId = id
    setPoliciesLoading(true)
    setPoliciesError(null)
    try {
      const policies = await api.toolPolicies(id, signal)
      if (signal?.aborted || requestedId !== idRef.current) return
      setToolPolicies(policies)
      setPoliciesError(null)
    } catch (err) {
      if (!isAbortError(err)) setPoliciesError(friendlyError(err))
    } finally {
      if (!signal?.aborted && requestedId === idRef.current) setPoliciesLoading(false)
    }
  }, [id])

  useEffect(() => {
    const controller = new AbortController()
    // Reset everything from the previous project before the new response arrives.
    setProject(null)
    setTasks([])
    setPlans([])
    setRuns([])
    setSelectedRuns([])
    setEnvSecrets([])
    setSecretsLoaded(false)
    setAutomations([])
    setAutomationNotice(null)
    setTriggers([])
    setTelegramSettings(null)
    setToolPolicies({})
    setPoliciesError(null)
    setLoading(true)
    setError(null)
    setNotFound(false)
    setCatalogError(null)
    setRunsError(null)
    setSecretsError(null)
    setAutomationsError(null)
    setTriggersError(null)
    setTelegramError(null)
    setPollError(null)
    void loadProject(controller.signal)
    void loadCatalog(controller.signal)
    return () => controller.abort()
  }, [id, loadProject, loadCatalog])

  useEffect(() => {
    const controller = new AbortController()
    if (tab === 'runs') void loadRuns(controller.signal)
    if (tab === 'secretos') void loadSecrets(controller.signal)
    if (tab === 'automations') void loadAutomations(controller.signal)
    if (tab === 'triggers') void loadTriggers(controller.signal)
    if (tab === 'telegram') void loadTelegram(controller.signal)
    if (tab === 'permisos') void loadPolicies(controller.signal)
    return () => controller.abort()
  }, [tab, id, loadRuns, loadSecrets, loadAutomations, loadTriggers, loadTelegram, loadPolicies])

  useEffect(() => {
    const requested = searchParams.get('tab')
    if (requested && (TAB_ORDER as readonly string[]).includes(requested)) {
      setTab(requested as ProjectTab)
    }
  }, [searchParams])

  useEffect(() => {
    if (!focusTask && !focusPlan && !focusTrigger) return
    const timer = window.setTimeout(() => {
      document.querySelector('.row-focus')?.scrollIntoView({ block: 'center', behavior: 'smooth' })
    }, 250)
    return () => window.clearTimeout(timer)
  }, [focusTask, focusPlan, focusTrigger, tab])

  const revokePolicy = async (action: string) => {
    setRevokingPolicy(action)
    setPoliciesError(null)
    try {
      await api.revokeToolPolicy(id, action)
      await loadPolicies()
    } catch (err) {
      setPoliciesError(friendlyError(err))
    } finally {
      setRevokingPolicy(null)
    }
  }

  const activePlans = plans.some((plan) =>
    plan.last_run_status === 'running' ||
    plan.last_run_status === 'queued' ||
    plan.last_run_status === 'waiting_approval',
  )

  useEffect(() => {
    if (!activePlans) return
    const controller = new AbortController()
    // Only the project (tasks/plans) is polled; models/skills/secrets are static.
    const timer = window.setInterval(() => void loadProject(controller.signal, true), 2000)
    return () => {
      controller.abort()
      window.clearInterval(timer)
    }
  }, [activePlans, loadProject])

  const activeRuns = runs.some((run) =>
    run.status === 'running' || run.status === 'queued' || run.status === 'waiting_approval',
  )

  useEffect(() => {
    if (!activeRuns) return
    const controller = new AbortController()
    const timer = window.setInterval(() => void loadRuns(controller.signal, true), 1500)
    return () => {
      controller.abort()
      window.clearInterval(timer)
    }
  }, [activeRuns, loadRuns])

  const setTaskStatus = (task: Task, status: TaskStatus) =>
    runAction(`task-${task.id}`, async () => {
      const updated = await api.updateTask(task.id, { status })
      setTasks((prev) => prev.map((item) => (item.id === updated.id ? updated : item)))
    })

  const removeTask = async (task: Task) => {
    if (!window.confirm(`¿Borrar la tarea «${task.title}»?`)) return
    await runAction(`delete-task-${task.id}`, async () => {
      await api.deleteTask(task.id)
      setTasks((prev) => prev.filter((item) => item.id !== task.id))
    })
  }

  const runTask = async (task: Task) => {
    await runAction(`run-task-${task.id}`, async () => {
      const run = await api.runTask(task.id)
      navigate(`/runs/${run.id}`)
    })
  }

  const runPlan = async (plan: Plan) => {
    await runAction(`run-plan-${plan.id}`, async () => {
      const run = await api.runPlan(plan.id)
      navigate(`/runs/${run.id}`)
    })
  }

  const removePlan = async (plan: Plan) => {
    if (!window.confirm(`¿Borrar el plan «${plan.name}»?`)) return
    await runAction(`delete-plan-${plan.id}`, async () => {
      await api.deletePlan(plan.id)
      setPlans((prev) => prev.filter((item) => item.id !== plan.id))
    })
  }

  const refresh = () => runAction('refresh', async () => {
    await onProjectsChanged()
    await Promise.all([loadProject(undefined, true), loadCatalog()])
    if (tab === 'runs') await loadRuns(undefined, true)
  })

  const onTabKeyDown = (event: React.KeyboardEvent<HTMLButtonElement>, current: ProjectTab) => {
    const index = TAB_ORDER.indexOf(current)
    let next = index
    if (event.key === 'ArrowRight' || event.key === 'ArrowDown') next = (index + 1) % TAB_ORDER.length
    else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') next = (index - 1 + TAB_ORDER.length) % TAB_ORDER.length
    else if (event.key === 'Home') next = 0
    else if (event.key === 'End') next = TAB_ORDER.length - 1
    else return
    event.preventDefault()
    const target = TAB_ORDER[next]
    setTab(target)
    document.getElementById(`tab-${target}`)?.focus()
  }

  const tabProps = (key: ProjectTab) => ({
    role: 'tab',
    id: `tab-${key}`,
    'aria-selected': tab === key,
    'aria-controls': `panel-${key}`,
    tabIndex: tab === key ? 0 : -1,
    onKeyDown: (event: React.KeyboardEvent<HTMLButtonElement>) => onTabKeyDown(event, key),
  })

  if (loading) return <Spinner label="Cargando proyecto…" />
  if (!project) {
    return (
      <div className="page">
        <ErrorBox error={error ?? 'Proyecto no encontrado'} />
        <div className="head-actions">
          {notFound ? (
            <Link className="btn btn-accent" to="/">Volver al inicio</Link>
          ) : (
            <button className="btn btn-accent" onClick={() => void loadProject()}>Reintentar</button>
          )}
        </div>
      </div>
    )
  }

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <span className="eyebrow path">
            <FolderOpen size={14} /> {project.path}
          </span>
          <h1>{project.name}</h1>
          <ProjectDescription text={project.description} />
          {project.jev_mode && project.jev_mode !== 'off' && (
            <span className="mini-badge">Decisiones con Jev: {jevModeLabel(project.jev_mode)}</span>
          )}
        </div>
        <div className="head-actions">
          <button className="btn btn-ghost" onClick={() => setShowProjectEdit(true)}>
            <PencilSimple size={15} /> Editar
          </button>
          <button className="btn btn-ghost" disabled={pending.includes('refresh')} onClick={() => void refresh()}>
            {pending.includes('refresh') ? 'Refrescando…' : 'Refrescar'}
          </button>
          <button className="btn btn-ghost danger" disabled={pending.includes('delete-project')} onClick={() => void runAction('delete-project', async () => {
            if (!window.confirm(`¿Borrar el proyecto «${project.name}» y sus planes/tareas?`)) return
            await api.deleteProject(project.id)
            await onProjectsChanged()
            navigate('/')
          })}>
            <Trash size={15} /> Borrar
          </button>
        </div>
      </header>

      <ErrorBox error={error} />
      <ErrorBox error={catalogError} />
      {pollError && <div className="error-box" role="alert">Sin conexión mientras se actualizaba el proyecto: {pollError}</div>}

      <div className="tabs" role="tablist" aria-label="Secciones del proyecto">
        <button {...tabProps('planner')} className={tab === 'planner' ? 'active' : ''} onClick={() => setTab('planner')}>
          <ListChecks size={16} /> Tareas <span>{tasks.length}</span>
        </button>
        <button {...tabProps('plans')} className={tab === 'plans' ? 'active' : ''} onClick={() => setTab('plans')}>
          <Stack size={16} /> Planes <span>{plans.length}</span>
        </button>
        <button {...tabProps('runs')} className={tab === 'runs' ? 'active' : ''} onClick={() => setTab('runs')}>
          <Play size={16} /> Runs
        </button>
        <button {...tabProps('secretos')} className={tab === 'secretos' ? 'active' : ''} onClick={() => setTab('secretos')}>
          <Key size={16} /> Secretos
        </button>
        <button {...tabProps('automations')} className={tab === 'automations' ? 'active' : ''} onClick={() => setTab('automations')}>
          <Robot size={16} /> Automatizaciones
        </button>
        <button {...tabProps('triggers')} className={tab === 'triggers' ? 'active' : ''} onClick={() => setTab('triggers')}>
          <Broadcast size={16} /> Disparadores
        </button>
        <button {...tabProps('permisos')} className={tab === 'permisos' ? 'active' : ''} onClick={() => setTab('permisos')}>
          <ShieldCheck size={16} /> Permisos
        </button>
        <button {...tabProps('telegram')} className={tab === 'telegram' ? 'active' : ''} onClick={() => setTab('telegram')}>
          <ChatCircleDots size={16} /> Alertas
        </button>
      </div>

      {tab === 'planner' && (
        <div className="tab-panel" role="tabpanel" id="panel-planner" aria-labelledby="tab-planner">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2>Tareas</h2>
              <p>Lo que hay que hacer en este proyecto, sin depender de ClickUp.</p>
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
                    <th scope="col">Estado</th>
                    <th scope="col">Tarea</th>
                    <th scope="col">Prioridad</th>
                    <th scope="col">Vence</th>
                    <th scope="col">Plan</th>
                    <th scope="col"><span className="sr-only">Acciones</span></th>
                  </tr>
                </thead>
                <tbody>
                  {tasks.map((task) => {
                    const plan = plans.find((p) => p.id === task.plan_id)
                    return (
                      <tr key={task.id} className={focusTask === task.id ? 'row-focus' : undefined}>
                        <td>
                          <select
                            className={`status-select status-${task.status}`}
                            value={task.status}
                            aria-label={`Estado de ${task.title}`}
                            disabled={pending.includes(`task-${task.id}`)}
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
                          <small className="task-plan-inline">
                            {task.mode === 'direct' ? 'Directa, sin plan' : plan ? `Plan · ${plan.name}` : 'Sin plan'}
                          </small>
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
                            <button className="icon-btn" title="Ejecutar plan" aria-label={`Ejecutar el plan de ${task.title}`} disabled={pending.includes(`run-task-${task.id}`)} onClick={() => void runTask(task)}>
                              <Play size={16} weight="fill" aria-hidden="true" />
                            </button>
                          )}
                          <button className="icon-btn" title="Editar" aria-label={`Editar ${task.title}`} onClick={() => { setEditingTask(task); setShowTask(true) }}>
                            <PencilSimple size={16} aria-hidden="true" />
                          </button>
                          <button className="icon-btn danger" title="Borrar" aria-label={`Borrar ${task.title}`} disabled={pending.includes(`delete-task-${task.id}`)} onClick={() => void removeTask(task)}>
                            <Trash size={16} aria-hidden="true" />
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
        </div>
      )}

      {tab === 'plans' && (
        <div className="tab-panel" role="tabpanel" id="panel-plans" aria-labelledby="tab-plans">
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
                <article key={plan.id} className={`plan-card${focusPlan === plan.id ? ' row-focus' : ''}`}>
                  <div className="plan-card-head">
                    <span className={`dot ${plan.enabled ? 'dot-on' : 'dot-off'}`} />
                    <span className="muted">{stepsLabel(plan.steps.length)}</span>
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
                    <span>{plan.model ? shortModel(plan.model) : 'modelo predeterminado'}</span>
                    {plan.effort && <span>· {plan.effort}</span>}
                  </div>
                  <div className="plan-actions">
                    <Link className="btn btn-ghost" to={`/plans/${plan.id}`}>
                      <PencilSimple size={15} /> Abrir plan
                    </Link>
                    {plan.last_run_id && (
                      <Link className="btn btn-ghost" to={`/runs/${plan.last_run_id}`}>
                        <Play size={15} /> Último run
                      </Link>
                    )}
                    <button className="btn btn-accent" disabled={pending.includes(`run-plan-${plan.id}`) || plan.steps.length === 0} onClick={() => void runPlan(plan)}>
                      <Play size={15} weight="fill" /> Ejecutar
                    </button>
                    <button className="icon-btn danger" title="Borrar plan" aria-label={`Borrar el plan ${plan.name}`} disabled={pending.includes(`delete-plan-${plan.id}`)} onClick={() => void removePlan(plan)}>
                      <Trash size={15} aria-hidden="true" />
                    </button>
                  </div>
                </article>
              ))}
            </div>
          )}
        </section>
        </div>
      )}

      {tab === 'runs' && (
        <div className="tab-panel" role="tabpanel" id="panel-runs" aria-labelledby="tab-runs">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2>Runs</h2>
              <p>Qué se ejecutó, cuándo y con qué resultado.</p>
            </div>
            <div className="head-actions">
              {selectedRuns.length > 0 && (
                <button className="btn btn-ghost danger" disabled={pending.includes('delete-selected-runs')} onClick={() => void runAction('delete-selected-runs', async () => {
                  if (!window.confirm(`¿Borrar ${runsLabel(selectedRuns.length)} y sus sesiones?`)) return
                  await api.deleteRuns(selectedRuns)
                  setSelectedRuns([])
                  await loadRuns()
                })}>
                  <Trash size={15} /> Borrar seleccionados
                </button>
              )}
              <button className="btn btn-ghost danger" disabled={runs.length === 0 || pending.includes('delete-all-runs')} onClick={() => void runAction('delete-all-runs', async () => {
                if (!window.confirm('¿Borrar TODOS los runs de este proyecto y sus sesiones?')) return
                await api.deleteRuns(runs.map((run) => run.id))
                setSelectedRuns([])
                await loadRuns()
              })}>
                <Trash size={15} /> Borrar todos
              </button>
              <button className="btn btn-ghost" disabled={runsLoading} onClick={() => void loadRuns()}>Refrescar</button>
            </div>
          </div>
          <ErrorBox error={runsError} />
          {runsLoading && runs.length === 0 ? (
            <Spinner label="Cargando runs…" />
          ) : runs.length === 0 ? (
            runsError ? (
              <EmptyState title="No pude cargar los runs" hint={runsError} action={<button className="btn btn-accent" onClick={() => void loadRuns()}>Reintentar</button>} />
            ) : (
              <EmptyState title="Sin runs" hint="Cuando ejecutes un plan, el run aparece acá con sus pasos y sesiones." />
            )
          ) : (
            <div className="run-list">
              {runs.map((run) => (
                <div key={run.id} className="run-row">
                  <input
                    type="checkbox"
                    className="run-check"
                    checked={selectedRuns.includes(run.id)}
                    aria-label={`Seleccionar ${run.title || plans.find((plan) => plan.id === run.plan_id)?.name || 'run'}`}
                    onChange={(e) => {
                      setSelectedRuns((prev) =>
                        e.target.checked ? [...prev, run.id] : prev.filter((id) => id !== run.id),
                      )
                    }}
                  />
                  <Link to={`/runs/${run.id}`} className="run-row-link">
                    <StatusPill status={run.status} label={runLabel(run.status)} />
                    <div className="run-row-main">
                      <strong>{run.title || plans.find((plan) => plan.id === run.plan_id)?.name || 'Run'}</strong>
                      <small>{stepsLabel(run.steps.length)} · {formatDateTime(run.started_at)}</small>
                    </div>
                    <div className="run-row-meta">
                      <span>{run.steps.filter((s) => s.status === 'completed').length}/{run.steps.length}</span>
                      <ArrowRight size={16} />
                    </div>
                  </Link>
                </div>
              ))}
            </div>
          )}
        </section>
        </div>
      )}

      {tab === 'permisos' && (
        <div className="tab-panel" role="tabpanel" id="panel-permisos" aria-labelledby="tab-permisos">
          <section className="panel">
            <div className="panel-head">
              <div>
                <h2>Autonomía</h2>
                <p>Cuando respondés <strong>Permitir siempre</strong>, Nexus guarda esa tool para este proyecto. Se aplica a los próximos pasos, runs y sesiones del asistente sin volver a preguntar.</p>
              </div>
              <span className="muted">{Object.keys(toolPolicies).length} permitidas</span>
            </div>
            <ErrorBox error={policiesError} />
            {policiesLoading ? (
              <Spinner label="Cargando permisos…" />
            ) : Object.keys(toolPolicies).length === 0 ? (
              <div className="empty compact">
                <div className="empty-orb"><ShieldCheck size={24} /></div>
                <h3>Sin permisos guardados</h3>
                <p>La próxima vez que un run pida permiso, elegí <strong>Permitir siempre</strong> para no volver a responder lo mismo.</p>
              </div>
            ) : (
              <div className="channel-list">
                {Object.entries(toolPolicies).map(([action, effect]) => (
                  <div key={action} className="channel-row">
                    <span className="skill-icon"><ShieldCheck size={15} /></span>
                    <div className="channel-main">
                      <div className="channel-title">
                        <strong>{action}</strong>
                        <span className="mcp-kind">{effect === 'allow' ? 'permitido siempre' : effect}</span>
                      </div>
                      <small className="skill-desc">Se aplica a los runs y al asistente de este proyecto.</small>
                    </div>
                    <div className="channel-actions">
                      <button
                        className="btn btn-ghost btn-sm"
                        disabled={revokingPolicy === action}
                        onClick={() => void revokePolicy(action)}
                      >
                        {revokingPolicy === action ? 'Revocando…' : 'Revocar'}
                      </button>
                    </div>
                  </div>
                ))}
              </div>
            )}
            <p className="hint">
              <strong>Permitir una vez</strong> no se guarda. Al revocar, la próxima vez se vuelve a preguntar.
              Las sesiones nuevas de opencode reciben estas políticas al crearse.
            </p>
          </section>
        </div>
      )}

      {tab === 'telegram' && (
        <div className="tab-panel" role="tabpanel" id="panel-telegram" aria-labelledby="tab-telegram">
        {telegramLoading && !telegramSettings ? (
          <Spinner label="Cargando alertas…" />
        ) : telegramError ? (
          <section className="panel">
            <div className="error-box" role="alert">
              {telegramError}
              <button className="btn btn-ghost" onClick={() => void loadTelegram()}>Reintentar</button>
            </div>
          </section>
        ) : telegramSettings ? (
          <TelegramAlertsPanel
            key={project.id}
            projectID={project.id}
            settings={telegramSettings}
            onSaved={setTelegramSettings}
          />
        ) : null}
        </div>
      )}

      {tab === 'triggers' && (
        <div className="tab-panel" role="tabpanel" id="panel-triggers" aria-labelledby="tab-triggers">
        {triggersLoading && triggers.length === 0 ? (
          <Spinner label="Cargando disparadores…" />
        ) : triggersError && triggers.length === 0 ? (
          <div className="panel">
            <div className="error-box" role="alert">
              {triggersError}
              <button className="btn btn-ghost" onClick={() => void loadTriggers()}>Reintentar</button>
            </div>
          </div>
        ) : (
          <>
            {triggersError && (
              <div className="error-box" role="alert">
                {triggersError}
                <button className="btn btn-ghost" onClick={() => void loadTriggers()}>Reintentar</button>
              </div>
            )}
            <TriggersPanel
              projectID={project.id}
              plans={plans}
              tasks={tasks}
              triggers={triggers}
              focusTrigger={focusTrigger}
              onChanged={async () => { await loadTriggers(undefined) }}
            />
          </>
        )}
        </div>
      )}

      {tab === 'automations' && (
        <div className="tab-panel" role="tabpanel" id="panel-automations" aria-labelledby="tab-automations">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2>Automatizaciones de opencode</h2>
              <p>Rutinas que opencode ya ejecuta para este proyecto. Nexus solo las muestra y controla.</p>
            </div>
            <button className="btn btn-ghost" disabled={automationsLoading} onClick={() => void loadAutomations()}>Refrescar</button>
          </div>
          {automationNotice && <div className="error-box" role="alert">{automationNotice}</div>}
          <ErrorBox error={automationsError} />
          {automationsLoading && automations.length === 0 ? (
            <Spinner label="Cargando automatizaciones…" />
          ) : (
            <div className="channel-list">
              {automations.length === 0 && !automationNotice && !automationsError && <p className="muted">No hay automatizaciones en este proyecto.</p>}
              {automations.map((a) => (
                <div key={a.id} className="channel-row">
                  <span className={`dot ${a.status === 'active' ? 'dot-on' : 'dot-off'}`} />
                  <div>
                    <strong>{a.name}</strong>
                    <small>
                      {a.trigger?.every ? `cada ${a.trigger.every}` : a.trigger?.cron ? `cron ${a.trigger.cron}` : a.trigger?.type ?? 'disparador'}
                      {a.status === 'active' ? ' · activo' : a.status === 'paused' ? ' · pausado' : ''}
                      {' · '}{runsLabel(a.runCount ?? 0)}
                      {a.nextDueAt ? ` · próximo ${new Date(a.nextDueAt).toLocaleString('es')}` : ''}
                    </small>
                  </div>
                  <div className="head-actions">
                    <button className="btn btn-ghost" disabled={pending.includes(`automation-${a.id}`)} aria-label={`${a.status === 'active' ? 'Pausar' : 'Activar'} la automatización ${a.name}`} onClick={() => void runAction(`automation-${a.id}`, async () => {
                      await api.automationAction(a.id, a.status === 'active' ? 'pause' : 'resume')
                      await loadAutomations()
                    })}>
                      {a.status === 'active' ? 'Pausar' : 'Activar'}
                    </button>
                    <button className="btn btn-ghost" disabled={pending.includes(`automation-${a.id}`)} aria-label={`Ejecutar la automatización ${a.name}`} onClick={() => void runAction(`automation-${a.id}`, async () => {
                      await api.automationAction(a.id, 'run')
                      await loadAutomations()
                    })}>Ejecutar</button>
                  </div>
                </div>
              ))}
            </div>
          )}
          <p className="hint">Para crear o editar automatizaciones, usá opencode. Nexus no duplica esa configuración.</p>
        </section>
        </div>
      )}

      {tab === 'secretos' && (
        <div className="tab-panel" role="tabpanel" id="panel-secretos" aria-labelledby="tab-secretos">
        {secretsLoading && envSecrets.length === 0 ? (
          <Spinner label="Cargando secretos…" />
        ) : secretsError && envSecrets.length === 0 ? (
          <div className="panel">
            <div className="error-box" role="alert">
              {secretsError}
              <button className="btn btn-ghost" onClick={() => void loadSecrets()}>Reintentar</button>
            </div>
          </div>
        ) : (
          <>
            {secretsError && (
              <div className="error-box" role="alert">
                {secretsError}
                <button className="btn btn-ghost" onClick={() => void loadSecrets()}>Reintentar</button>
              </div>
            )}
            <SecretsPanel
              projectID={project.id}
              secrets={envSecrets}
              projectLoaded={secretsLoaded}
              onChanged={async () => { await loadSecrets(undefined) }}
            />
          </>
        )}
        </div>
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
          onSaved={async (saved) => {
            setShowTask(false)
            // The modal can outlive a sidebar navigation; never inject a task
            // from project A into project B.
            if (saved.project_id === idRef.current) {
              setTasks((prev) =>
                prev.some((item) => item.id === saved.id)
                  ? prev.map((item) => (item.id === saved.id ? saved : item))
                  : [...prev, saved],
              )
            }
            await loadProject(undefined, true)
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

      {showProjectEdit && (
        <ProjectEditModal
          project={project}
          onClose={() => setShowProjectEdit(false)}
          onSaved={async (updated) => {
            setProject(updated)
            setShowProjectEdit(false)
            await onProjectsChanged()
          }}
        />
      )}
    </div>
  )
}

function ProjectDescription({ text }: { text: string }) {
  const [expanded, setExpanded] = useState(false)
  if (!text.trim()) return <p className="muted">Sin objetivo escrito.</p>
  const long = text.length > 420
  const preview = long ? text.slice(0, 420).trimEnd() + '…' : text
  return (
    <div className="project-description">
      <p className="muted">{expanded ? text : preview}</p>
      {long && (
        <button className="btn btn-ghost" onClick={() => setExpanded((value) => !value)}>
          {expanded ? 'Ver menos' : 'Ver más'}
        </button>
      )}
    </div>
  )
}

function ProjectEditModal({
  project,
  onClose,
  onSaved,
}: {
  project: Project
  onClose: () => void
  onSaved: (project: Project) => Promise<void>
}) {
  const [name, setName] = useState(project.name)
  const [path, setPath] = useState(project.path)
  const [description, setDescription] = useState(project.description)
  const [jevMode, setJevMode] = useState(project.jev_mode || 'off')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const maxDescription = 2000
  const descriptionLength = [...description].length
  const tooLong = descriptionLength > maxDescription

  const applyTemplate = () => {
    if (description.trim() && !window.confirm('¿Reemplazar el detalle actual por la plantilla?')) return
    setDescription('Qué es:\n\nStack:\n\nRepos/rutas clave:\n\nCómo correr/tests:\n\nReglas no obvias:')
  }

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    if (tooLong) {
      setError(`El detalle supera ${maxDescription} caracteres. Resumilo antes de guardar.`)
      return
    }
    setBusy(true)
    setError(null)
    try {
      const updated = await api.updateProject(project.id, { name: name.trim(), path: path.trim(), description, jev_mode: jevMode })
      await onSaved(updated)
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title="Editar proyecto" onClose={onClose}>
      <form className="form" onSubmit={submit}>
        <label>
          Nombre
          <input value={name} onChange={(e) => setName(e.target.value)} autoFocus />
        </label>
        <label>
          Carpeta
          <input value={path} onChange={(e) => setPath(e.target.value)} />
        </label>
        <label>
          Decisiones con Jev
          <select value={jevMode} onChange={(e) => setJevMode(e.target.value)}>
            {JEV_MODE_OPTIONS.map((option) => (
              <option key={option.value} value={option.value}>{option.label}</option>
            ))}
          </select>
        </label>
        <p className="hint">
          Requiere la API key configurada en <strong>Decisiones con Jev</strong>. El plan y los pasos heredan este modo
          salvo que lo sobrescriban. En sombra Jev registra su juicio sin actuar; activo decide con umbral 0.90 y topes de reintentos.
        </p>
        <label>
          Detalle / objetivo
          <textarea
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            rows={10}
            maxLength={maxDescription}
            placeholder="Qué es, stack, repos/rutas clave, cómo correr/tests y reglas no obvias…"
          />
        </label>
        <div className="field-note">
          <span className={tooLong ? 'danger' : 'hint'}>
            {descriptionLength}/{maxDescription} caracteres
          </span>
          <button type="button" className="btn btn-ghost" onClick={applyTemplate}>
            Usar plantilla
          </button>
        </div>
        <p className="hint">
          Es un <strong>brief</strong>, no un inventario. Incluí qué es, stack, repos/rutas clave,
          cómo correr/tests y reglas no obvias. No incluyas historial, tareas/planes, secretos
          ni cosas que el agente pueda descubrir leyendo el repo. Se envía en cada paso del run.
        </p>
        {error && <div className="error-box">{error}</div>}
        <div className="form-actions">
          <button type="button" className="btn" onClick={onClose}>Cancelar</button>
          <button type="submit" className="btn btn-accent" disabled={busy || tooLong || !name.trim() || !path.trim()}>
            {busy ? 'Guardando…' : 'Guardar cambios'}
          </button>
        </div>
      </form>
    </Modal>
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
  const [error, setError] = useState<string | null>(null)
  useEffect(() => {
    // Re-sync when the project changes or the server returns new settings.
    setDraft(settings)
    setError(null)
  }, [settings])
  const dirty = JSON.stringify(draft) !== JSON.stringify(settings)
  const save = async () => {
    if (busy || !dirty) return
    setBusy(true)
    setError(null)
    try {
      const { project_id, ...input } = draft
      const result = await api.setProjectTelegram(projectID, input)
      onSaved(result)
      setDraft(result)
      setSaved(true)
      window.setTimeout(() => setSaved(false), 1600)
    } catch (err) {
      setError(friendlyError(err))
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
        {dirty && <span className="dirty-dot">sin guardar</span>}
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
        {error && <div className="error-box" role="alert">{error}</div>}
        <div className="form-actions">
          <button className="btn btn-accent" onClick={() => void save()} disabled={busy || !dirty}>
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
  focusTrigger,
  onChanged,
}: {
  projectID: string
  plans: Plan[]
  tasks: Task[]
  triggers: TriggerInfo[]
  focusTrigger: string
  onChanged: () => Promise<void>
}) {
  const [name, setName] = useState('')
  const [kind, setKind] = useState<'interval' | 'webhook'>('interval')
  const [target, setTarget] = useState('')
  const [interval, setInterval] = useState(3600)
  const [busy, setBusy] = useState(false)
  const [pending, setPending] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    if (busy) return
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
      setError(friendlyError(err))
    } finally {
      setBusy(false)
    }
  }

  const toggle = async (trigger: TriggerInfo) => {
    if (pending) return
    setPending(trigger.id)
    setError(null)
    try {
      await api.updateTrigger(trigger.id, !trigger.enabled)
      await onChanged()
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setPending(null)
    }
  }

  const remove = async (trigger: TriggerInfo) => {
    if (pending) return
    if (!window.confirm(`¿Borrar el disparador ${trigger.name}?`)) return
    setPending(trigger.id)
    setError(null)
    try {
      await api.deleteTrigger(trigger.id)
      await onChanged()
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setPending(null)
    }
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
            <div key={trigger.id} className={`trigger-row${focusTrigger === trigger.id ? ' row-focus' : ''}`}>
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
                <button className="btn btn-ghost" disabled={pending === trigger.id} onClick={() => void toggle(trigger)}>{trigger.enabled ? 'Pausar' : 'Activar'}</button>
                <button className="icon-btn danger" aria-label={`Borrar el disparador ${trigger.name}`} disabled={pending === trigger.id} onClick={() => void remove(trigger)}><Trash size={15} aria-hidden="true" /></button>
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
        {error && <div className="error-box" role="alert">{error}</div>}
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
  const [removing, setRemoving] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)

  const suffix = secretSuffixForSubmit(name)

  const save = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!suffix || busy) return
    setBusy(true)
    setError(null)
    try {
      await api.setSecret(projectID, { name: `${PROJECT_SECRET_PREFIX}${suffix}`, value, scope: 'project' })
      setName('')
      setValue('')
      await onChanged()
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setBusy(false)
    }
  }

  const remove = async (secret: SecretMeta) => {
    if (removing || secret.scope === 'global') return
    if (!window.confirm(`¿Borrar el secreto ${secret.name}?`)) return
    setRemoving(secret.id)
    setError(null)
    try {
      await api.deleteSecret(secret.id)
      await onChanged()
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setRemoving(null)
    }
  }

  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2>Secretos del proyecto</h2>
          <p>Cifrados con AES-256-GCM. Los globales se definen fuera del proyecto y se exponen acá como <code>NEXUS_*</code>.</p>
        </div>
      </div>
      {!projectLoaded && (
        <div className="error-box" role="alert">Todavía no hay secretos cargados.</div>
      )}
      <div className="channel-list">
        {secrets.length === 0 && <p className="muted">No hay secretos configurados.</p>}
        {secrets.map((secret) => (
          <div key={secret.id} className="channel-row">
            <span className="secret-icon"><Key size={15} /></span>
            <div>
              <strong>{secret.name}</strong>
              <small>{secret.scope === 'global' ? 'global · se edita en Secretos globales' : 'proyecto · valor oculto'}</small>
            </div>
            {secret.scope !== 'global' && (
              <button className="icon-btn danger" aria-label={`Borrar el secreto ${secret.name}`} disabled={removing === secret.id} onClick={() => void remove(secret)}>
                <Trash size={15} aria-hidden="true" />
              </button>
            )}
          </div>
        ))}
      </div>
      <form className="form channel-form" onSubmit={save} autoComplete="off" data-form-type="other">
        <div className="form-row two">
          <SecretNameField
            label="Nombre"
            prefix={PROJECT_SECRET_PREFIX}
            value={name}
            onChange={setName}
          />
          <label>
            Valor
            <input
              type="password"
              name="nexus-project-secret-value"
              value={value}
              onChange={(e) => setValue(e.target.value)}
              placeholder="Nunca se muestra de vuelta"
              autoComplete="new-password"
              data-form-type="other"
              data-lpignore="true"
              data-1p-ignore="true"
              spellCheck={false}
            />
          </label>
        </div>
        {error && <div className="error-box" role="alert">{error}</div>}
        <div className="form-actions">
          <button className="btn btn-accent" disabled={busy || !suffix || !value.trim()}>
            {busy ? 'Guardando…' : 'Guardar secreto'}
          </button>
        </div>
        <p className="hint">
          El prefijo <code>NEXUS_</code> se agrega solo. Solo A-Z, 0-9 y <code>_</code>; espacios, guiones y puntos pasan a <code>_</code>. Convención: global <code>NEXUS_GLOBAL_X</code> se expone al proyecto como <code>NEXUS_X</code>; un secreto de proyecto <code>NEXUS_X</code> gana sobre el global. El paso recibe un archivo temporal 0600.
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
  onSaved: (task: Task) => Promise<void>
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
  const [attachments, setAttachments] = useState<Attachment[]>(task?.attachments ?? [])
  const imageRef = useRef<HTMLInputElement>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const variants = models.find((m) => `${m.provider_id}/${m.id}` === model)?.variants.map((v) => v.id) ?? []

  const addTaskImages = async (list: FileList | null) => {
    if (!list) return
    setError(null)
    const next: Attachment[] = []
    for (const file of Array.from(list)) {
      if (!file.type.startsWith('image/')) {
        setError('Solo se pueden adjuntar imágenes.')
        continue
      }
      if (file.size > 8 * 1024 * 1024) {
        setError('Cada imagen puede pesar hasta 8 MB.')
        continue
      }
      try {
        const uri = await readImageDataURL(file)
        next.push({ name: file.name, mime: file.type, size: file.size, data: uri })
      } catch (err) {
        setError(friendlyError(err))
      }
    }
    setAttachments((prev) => {
      const merged = [...prev, ...next]
      if (merged.length > 6) {
        setError('Hasta 6 imágenes por tarea.')
        return merged.slice(0, 6)
      }
      return merged
    })
    if (imageRef.current) imageRef.current.value = ''
  }

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    if (busy) return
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
        attachments,
      }
      const saved = task
        ? await api.updateTask(task.id, input)
        : await api.createTask({ ...input, project_id: projectId, title })
      await onSaved(saved)
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title={task ? 'Editar tarea' : 'Nueva tarea'} onClose={onClose} wide>
      <form className="form" onSubmit={submit}>
        <label>
          Objetivo
          <input value={title} onChange={(e) => setTitle(e.target.value)} autoFocus placeholder="Qué hay que lograr" />
        </label>
        <label>
          Detalle / criterios de aceptación
          <textarea value={description} onChange={(e) => setDescription(e.target.value)} rows={2} placeholder="Qué significa que esté cumplido" />
        </label>
        <p className="hint">La tarea es el <strong>qué</strong>; el plan es el <strong>cómo</strong>.</p>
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
          <>
            <label>
              Plan
              <select value={planId} onChange={(e) => setPlanId(e.target.value)}>
                <option value="">Sin plan</option>
                {plans.map((plan) => <option key={plan.id} value={plan.id}>{plan.name}</option>)}
              </select>
            </label>
            {planId && (
              <p className="hint">
                La tarea es el objetivo; el plan es el carril. Ambos se envían como contexto a cada paso.
                El plan puede incluir criterios de aceptación y verificación; si algo no encaja, revisá o actualizá el plan.
              </p>
            )}
          </>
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
                Directorio
                <input value={directory} onChange={(e) => setDirectory(e.target.value)} placeholder="Opcional: apps/api" />
              </label>
              <div className="field-block">
                <span className="field-label">Modelo</span>
                <ModelPicker
                  models={models}
                  value={model}
                  ariaLabel="Modelo de la tarea"
                  onChange={(next) => { setModel(next); setEffort('') }}
                />
              </div>
              <label>
                Esfuerzo
                <select value={effort} onChange={(e) => setEffort(e.target.value)} disabled={variants.length === 0}>
                  <option value="">Predeterminado</option>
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

        <div className="field-block">
          <span className="field-label">Imágenes adjuntas (opcional)</span>
          <input ref={imageRef} type="file" hidden multiple accept="image/*" onChange={(e) => void addTaskImages(e.target.files)} />
          <button type="button" className="btn btn-ghost" onClick={() => imageRef.current?.click()}>
            <Plus size={14} /> Adjuntar imagen
          </button>
          {attachments.length > 0 && (
            <div className="chat-attachments task-attachments">
              {attachments.map((a, index) => (
                <span key={a.id ?? `new-${index}`} className="task-attachment">
                  <img src={a.data || (a.id ? attachmentURL(a.id) : '')} alt={a.name} />
                  <button type="button" className="icon-btn" aria-label={`Quitar ${a.name}`} onClick={() => setAttachments((prev) => prev.filter((_, i) => i !== index))}>
                    ×
                  </button>
                </span>
              ))}
            </div>
          )}
          <p className="hint">Las imágenes se envían como contexto a cada paso. Hasta 6, 8 MB cada una. El modelo del paso debe aceptar imágenes.</p>
        </div>
        {repeat > 0 && (
          <p className="hint">Se ejecuta cada {formatInterval(repeat)} y conserva los últimos 3 runs. El plan/tarea no se borra.</p>
        )}
        {error && <div className="error-box" role="alert">{error}</div>}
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

function readImageDataURL(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result))
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(file)
  })
}

function formatInterval(seconds: number): string {
  if (seconds % 86400 === 0) {
    const days = seconds / 86400
    return days === 1 ? '1 día' : `${days} días`
  }
  if (seconds % 3600 === 0) {
    const hours = seconds / 3600
    return hours === 1 ? '1 hora' : `${hours} horas`
  }
  const minutes = Math.round(seconds / 60)
  return minutes === 1 ? '1 minuto' : `${minutes} minutos`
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
    if (busy) return
    setBusy(true)
    setError(null)
    try {
      const plan = await api.createPlan({ project_id: projectId, name, description, steps: [] })
      onCreated(plan)
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title="Nuevo plan" onClose={onClose}>
      <form className="form" onSubmit={submit}>
        <label>
          Nombre del plan
          <input value={name} onChange={(e) => setName(e.target.value)} autoFocus placeholder="Code review semanal" />
        </label>
        <label>
          Estrategia y criterios de aceptación
          <textarea value={description} onChange={(e) => setDescription(e.target.value)} rows={3} placeholder="Carril para cumplir el objetivo: pasos, controles y cómo se verifica. No repitas el objetivo acá." />
        </label>
        <p className="hint">La tarea es el <strong>objetivo</strong>; el plan es el <strong>carril</strong> con pasos y criterios. Ambos tienen el mismo peso.</p>
        {error && <div className="error-box" role="alert">{error}</div>}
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

function sameProject(a: Project, b: Project): boolean {
  return a.id === b.id && a.name === b.name && a.path === b.path &&
    a.description === b.description && a.jev_mode === b.jev_mode && a.updated_at === b.updated_at
}

function sameTasks(a: Task[], b: Task[]): boolean {
  if (a.length !== b.length) return false
  return a.every((task, index) => {
    const other = b[index]
    return task.id === other.id && task.title === other.title && task.status === other.status &&
      task.priority === other.priority && task.due_at === other.due_at && task.plan_id === other.plan_id &&
      task.next_run_at === other.next_run_at && task.updated_at === other.updated_at
  })
}

function samePlans(a: Plan[], b: Plan[]): boolean {
  if (a.length !== b.length) return false
  return a.every((plan, index) => {
    const other = b[index]
    return plan.id === other.id && plan.name === other.name && plan.description === other.description &&
      plan.model === other.model && plan.effort === other.effort && plan.jev_mode === other.jev_mode &&
      plan.updated_at === other.updated_at && plan.last_run_id === other.last_run_id &&
      plan.last_run_status === other.last_run_status && plan.last_run_at === other.last_run_at &&
      plan.steps.length === other.steps.length
  })
}

function sameRuns(a: Run[], b: Run[]): boolean {
  if (a.length !== b.length) return false
  return a.every((run, index) => {
    const other = b[index]
    return run.id === other.id && run.status === other.status && run.title === other.title &&
      run.error === other.error && run.finished_at === other.finished_at &&
      run.steps.length === other.steps.length &&
      run.steps.every((step, i) => step.status === other.steps[i].status)
  })
}

export function formatDate(value: string): string {
  // due_at is a calendar date (stored at UTC midnight). Formatting it in local
  // time moved it one day back in negative offsets, so parse the date part.
  const dateOnly = /^(\d{4})-(\d{2})-(\d{2})/.exec(value)
  if (dateOnly) {
    const [, year, month, day] = dateOnly
    return new Date(Number(year), Number(month) - 1, Number(day))
      .toLocaleDateString('es', { day: '2-digit', month: 'short' })
  }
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
