import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import {
  ArrowLeft,
  ArrowsClockwise,
  Brain,
  Clock,
  PaperPlaneTilt,
  Sparkle,
  Coins,
  Cpu,
  Database,
  Hash,
  ShieldWarning,
  Stop,
  Terminal,
  Trash,
  Warning,
} from '@phosphor-icons/react'
import { api } from '../api'
import { friendlyError, isAbortError, isNotFound } from '../errors'
import type { AssistantMessage, JevAnalysis, JevDecision, JevPermissionDecision, JevRouting, PermissionRequest, Plan, Run, RunStep, SessionMessage, SessionPart } from '../types'
import { Track } from '../components/Track'
import { ErrorBox, Spinner, StatusPill } from '../components/Ui'
import { ChatMessage, messagesEqual } from '../components/Chat'
import { runLabel } from './ProjectPage'
import { stepsLabel } from '../text'
import { jevActionLabel, jevModeLabel } from '../jev'

export function RunPage() {
  const { id = '' } = useParams()
  const navigate = useNavigate()
  const [run, setRun] = useState<Run | null>(null)
  const [plan, setPlan] = useState<Plan | null>(null)
  const [selected, setSelected] = useState('')
  const [messages, setMessages] = useState<SessionMessage[]>([])
  const [runMessages, setRunMessages] = useState<AssistantMessage[]>([])
  const [chatText, setChatText] = useState('')
  const [chatSending, setChatSending] = useState(false)
  const [chatError, setChatError] = useState<string | null>(null)
  const [analyzing, setAnalyzing] = useState(false)
  const [permissions, setPermissions] = useState<PermissionRequest[]>([])
  const [permissionsError, setPermissionsError] = useState<string | null>(null)
  const [messagesError, setMessagesError] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [planError, setPlanError] = useState<string | null>(null)
  const [action, setAction] = useState<'cancel' | 'retry' | 'delete' | null>(null)
  const [notFound, setNotFound] = useState(false)
  const [connectionLost, setConnectionLost] = useState(false)
  const analyzeTimer = useRef<number | null>(null)

  const load = async (signal?: AbortSignal, silent = false) => {
    if (!silent) setLoading(true)
    try {
      const r = await api.run(id, signal)
      if (signal?.aborted) return
      setRun(r)
      setError(null)
      setPlanError(null)
      setNotFound(false)
      setConnectionLost(false)
      setChatError(null)
      void api.runChat(r.id, signal)
        .then((chat) => { if (!signal?.aborted) setRunMessages(chat.data) })
        .catch((err) => { if (!isAbortError(err)) setChatError(friendlyError(err)) })
      if (!plan || plan.id !== r.plan_id) {
        // A missing plan must not hide a run that loaded fine.
        try {
          const nextPlan = await api.plan(r.plan_id, signal)
          if (!signal?.aborted) setPlan(nextPlan)
        } catch (err) {
          if (!isAbortError(err) && !signal?.aborted) setPlanError(friendlyError(err))
        }
      }
      const running = r.steps.find((step) => step.status === 'running')
      setSelected((prev) => {
        if (prev && r.steps.some((step) => step.id === prev)) return prev
        return running?.id || r.steps[0]?.id || ''
      })
    } catch (err) {
      if (isAbortError(err)) return
      setError(isNotFound(err) ? 'Este run no existe o fue borrado.' : friendlyError(err))
      setNotFound(isNotFound(err))
      setConnectionLost(!isNotFound(err))
    } finally {
      if (!silent && !signal?.aborted) setLoading(false)
    }
  }

  useEffect(() => {
    const controller = new AbortController()
    setRun(null)
    setPlan(null)
    setPlanError(null)
    setAction(null)
    setSelected('')
    setMessages([])
    setRunMessages([])
    setPermissions([])
    setError(null)
    setPermissionsError(null)
    setChatError(null)
    setMessagesError(null)
    setNotFound(false)
    setConnectionLost(false)
    setLoading(true)
    void load(controller.signal)
    return () => controller.abort()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id])

  useEffect(() => {
    if (!run || (run.status !== 'queued' && run.status !== 'running' && run.status !== 'waiting_approval')) return
    const controller = new AbortController()
    const timer = window.setInterval(() => {
      void api.run(id, controller.signal)
        .then((next) => {
          if (controller.signal.aborted) return
          // Keep the same run object while nothing changed: the page is mostly
          // static output and only the running step needs to re-render.
          setRun((prev) => (prev && sameRun(prev, next) ? prev : next))
          setConnectionLost(false)
          const running = next.steps.find((step) => step.status === 'running')
          if (running) setSelected((prev) => {
            const current = next.steps.find((s) => s.id === prev)
            return current?.status === 'running' ? prev : running.id
          })
        })
        .catch((err) => {
          if (!isAbortError(err)) setConnectionLost(true)
        })
    }, 1200)
    return () => {
      controller.abort()
      window.clearInterval(timer)
    }
  }, [id, run?.status])

  useEffect(() => {
    if (!run || (run.status !== 'running' && run.status !== 'waiting_approval' && permissions.length === 0)) return
    const controller = new AbortController()
    const loadPermissions = () => {
      void api.runPermissions(run.id, controller.signal)
        .then((r) => {
          if (controller.signal.aborted) return
          setPermissions(r.data)
          setPermissionsError(null)
        })
        .catch((err) => {
          if (!isAbortError(err)) setPermissionsError(friendlyError(err))
        })
    }
    loadPermissions()
    const timer = window.setInterval(loadPermissions, 1500)
    return () => {
      controller.abort()
      window.clearInterval(timer)
    }
  }, [run?.id, run?.status, permissions.length])

  useEffect(() => () => {
    if (analyzeTimer.current !== null) window.clearInterval(analyzeTimer.current)
  }, [])

  const replyPermission = async (request: PermissionRequest, decision: 'once' | 'always' | 'reject') => {
    if (!run) return
    try {
      await api.replyRunPermission(run.id, request.id, decision)
      setPermissions((prev) => prev.filter((item) => item.id !== request.id))
      setPermissionsError(null)
    } catch (err) {
      setChatError(friendlyError(err))
    }
  }

  const analyze = async () => {
    if (!run || analyzing) return
    setAnalyzing(true)
    setChatError(null)
    try {
      await api.analyzeRun(run.id)
      let ticks = 0
      analyzeTimer.current = window.setInterval(() => {
        ticks++
        void api.runChat(run.id).then((chat) => {
          if (chat.data.length > 0) {
            setRunMessages((prev) => (messagesEqual(prev, chat.data) ? prev : chat.data))
            setAnalyzing(false)
            if (analyzeTimer.current !== null) window.clearInterval(analyzeTimer.current)
            analyzeTimer.current = null
          }
        }).catch((err) => {
          setAnalyzing(false)
          setChatError(friendlyError(err))
          if (analyzeTimer.current !== null) window.clearInterval(analyzeTimer.current)
          analyzeTimer.current = null
        })
        if (ticks > 20) {
          setAnalyzing(false)
          setChatError('El análisis está tardando. Probá de nuevo en unos segundos.')
          if (analyzeTimer.current !== null) window.clearInterval(analyzeTimer.current)
          analyzeTimer.current = null
        }
      }, 2500)
    } catch (err) {
      setAnalyzing(false)
      setChatError(friendlyError(err))
    }
  }


  const cite = (what: string) => {
    setChatText((prev) => (prev ? prev + '\n' : '') + what + '\n')
  }

  const sendChat = async () => {
    if (!run || !chatText.trim() || chatSending) return
    setChatSending(true)
    setChatError(null)
    try {
      const result = await api.runChatSend(run.id, chatText.trim())
      setChatText('')
      setRunMessages((prev) => [...prev, result.user, result.reply])
    } catch (err) {
      setChatError(friendlyError(err))
    } finally {
      setChatSending(false)
    }
  }

  const current = useMemo(
    () => run?.steps.find((step) => step.id === selected) ?? run?.steps[0],
    [run, selected],
  )

  const sessionID = current?.session_id ?? ''
  const sessionStatus = current?.status ?? ''
  useEffect(() => {
    if (!sessionID) {
      setMessages([])
      setMessagesError(null)
      return
    }
    let active = true
    const controller = new AbortController()
    const loadMessages = async () => {
      try {
        const result = await api.sessionMessages(sessionID, controller.signal)
        if (!active) return
        setMessages((prev) => (JSON.stringify(prev) === JSON.stringify(result.data) ? prev : result.data))
        setMessagesError(null)
      } catch (err) {
        if (active && !isAbortError(err)) setMessagesError(friendlyError(err))
      }
    }
    void loadMessages()
    if (sessionStatus !== 'running') return () => { active = false; controller.abort() }
    const timer = window.setInterval(() => void loadMessages(), 1200)
    return () => {
      active = false
      controller.abort()
      window.clearInterval(timer)
    }
  }, [sessionID, sessionStatus])

  const total = useMemo(() => {
    if (!run) return { input: 0, output: 0, cost: 0 }
    return run.steps.reduce(
      (acc, step) => ({
        input: acc.input + step.input_tokens + (step.prior_input_tokens ?? 0),
        output: acc.output + step.output_tokens + (step.prior_output_tokens ?? 0),
        cost: acc.cost + step.cost_usd + (step.prior_cost_usd ?? 0),
      }),
      { input: 0, output: 0, cost: 0 },
    )
  }, [run])

  const cancel = async () => {
    if (!run || action) return
    if (!window.confirm('¿Cancelar este run?')) return
    setAction('cancel')
    setError(null)
    try {
      await api.cancelRun(run.id)
      setRun(await api.run(run.id))
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setAction(null)
    }
  }

  const retry = async (stepId?: string) => {
    if (!run || action) return
    const step = stepId ? run.steps.find((item) => item.id === stepId) : undefined
    const label = step ? `«${step.title}»` : 'el primer paso fallido'
    if (!window.confirm(`¿Reintentar desde ${label}? Los pasos anteriores se conservan.`)) return
    setAction('retry')
    setError(null)
    try {
      const next = await api.retryRun(run.id, stepId)
      setRun(next)
      setError(null)
      setConnectionLost(false)
      setChatError(null)
      setSelected(stepId ?? '')
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setAction(null)
    }
  }

  if (loading) return <Spinner label="Cargando run…" />
  if (!run) {
    return (
      <div className="page">
        <ErrorBox error={error ?? 'Run no encontrado'} />
        <div className="head-actions">
          {notFound ? (
            <Link className="btn btn-accent" to="/">Volver al inicio</Link>
          ) : (
            <button className="btn btn-accent" onClick={() => void load()}>Reintentar conexión</button>
          )}
        </div>
      </div>
    )
  }

  const done = run.steps.filter((step) => step.status === 'completed').length

  return (
    <div className="page">
      <header className="page-head">
        <div className="plan-title-edit">
          <button className="icon-btn" onClick={() => navigate(plan ? `/projects/${plan.project_id}` : '/')} title="Volver" aria-label="Volver al proyecto">
            <ArrowLeft size={18} aria-hidden="true" />
          </button>
          <div>
            <span className="eyebrow">Run · {stepsLabel(run.steps.length)}</span>
            <div className="run-title">
              <h1>{run.title || plan?.name || 'Run'}</h1>
              <StatusPill status={run.status} label={runLabel(run.status)} />
            </div>
            <p className="muted">
              {done}/{stepsLabel(run.steps.length)} · {triggerLabel(run.trigger)} · {formatTime(run.started_at)}
            </p>
          </div>
        </div>
        <div className="head-actions">
          {(run.status === 'failed' || run.status === 'canceled') && (
            <button className="btn btn-accent" disabled={action !== null} onClick={() => void retry()}>
              <ArrowsClockwise size={15} /> {action === 'retry' ? 'Reintentando…' : 'Reintentar'}
            </button>
          )}
          {(run.status === 'running' || run.status === 'queued' || run.status === 'waiting_approval') && (
            <button className="btn btn-ghost danger" disabled={action !== null} onClick={() => void cancel()}>
              <Stop size={15} weight="fill" /> {action === 'cancel' ? 'Cancelando…' : 'Cancelar'}
            </button>
          )}
          <button className="btn btn-ghost danger" disabled={action !== null} onClick={async () => {
            if (action) return
            if (!window.confirm('¿Borrar este run y todas sus sesiones?')) return
            setAction('delete')
            setError(null)
            try {
              await api.deleteRun(run.id)
              navigate(plan ? `/projects/${plan.project_id}` : '/')
            } catch (err) {
              setError(friendlyError(err))
              setAction(null)
            }
          }}>
            <Trash size={15} /> {action === 'delete' ? 'Borrando…' : 'Borrar run'}
          </button>
        </div>
      </header>

      <ErrorBox error={error} />
      <ErrorBox error={planError} />
      <ErrorBox error={permissionsError} />
      {connectionLost && (
        <div className="error-box" role="alert">
          <Warning size={16} /> Conexión perdida con Nexus. Reintentando…
          <button className="btn btn-ghost" onClick={() => void load(undefined, true)}>Reintentar ahora</button>
        </div>
      )}

      {permissions.length > 0 && (
        <section className="panel permission-panel">
          <div className="panel-head tight">
            <div>
              <h2><ShieldWarning size={16} /> Permisos de opencode</h2>
              <p>El agente está esperando tu decisión para continuar. <strong>Permitir siempre</strong> queda guardado para este proyecto y se aplica a los próximos pasos y runs.</p>
            </div>
          </div>
          <div className="permission-list">
            {permissions.map((request) => (
              <div key={request.id} className="permission-card">
                <div>
                  <strong>{request.action}</strong>
                  {request.classification && (
                    <span className={`mini-badge ${request.classification.destructive ? 'jev-inactive' : request.classification.allowlisted ? 'jev-active' : ''}`}>
                      {request.classification.label === 'destructive' ? 'destructivo · humano' : request.classification.allowlisted ? 'allowlisted' : 'manual · humano'}
                    </span>
                  )}
                  <small>{request.resources.join(', ') || request.message || 'sin detalle'}</small>
                  {request.classification?.reason && <small>{request.classification.reason}</small>}
                </div>
                <div className="permission-actions">
                  <button className="btn btn-accent" onClick={() => void replyPermission(request, 'once')}>Permitir una vez</button>
                  <button className="btn btn-ghost" onClick={() => void replyPermission(request, 'always')}>Permitir siempre</button>
                  <button className="btn btn-ghost danger" onClick={() => void replyPermission(request, 'reject')}>Rechazar</button>
                </div>
              </div>
            ))}
          </div>
        </section>
      )}

      <section className="panel run-overview">
        <Track
          items={run.steps.map((step) => ({
            id: step.id,
            title: step.title,
            stage: step.stage,
            status: step.status,
          }))}
          selected={current?.id}
          onSelect={setSelected}
        />
        <div className="run-metrics">
          <Metric icon={<Hash size={15} />} label="Entrada" value={total.input.toLocaleString()} />
          <Metric icon={<Cpu size={15} />} label="Salida" value={total.output.toLocaleString()} />
          <Metric icon={<Coins size={15} />} label="Costo" value={`$${total.cost.toFixed(4)}`} />
          <Metric icon={<Clock size={15} />} label="Inicio" value={formatTime(run.started_at)} />
        </div>
        <p className="hint">Las métricas incluyen intentos anteriores de pasos reintentados.</p>
      </section>

      {current && <StepDetail step={current} runID={run.id} canRetry={run.status === 'failed' || run.status === 'canceled'} onRetry={() => void retry(current.id)} onCite={() => cite(`Sobre el paso «${current.title}»:`)} onChanged={async () => setRun(await api.run(run.id))} />}
      {current?.session_id && <Transcript messages={messages} error={messagesError} running={current.status === 'running'} />}

      <section className="panel">
        <div className="panel-head tight">
          <h2>Pasos</h2>
          <span className="muted">Seleccioná uno para ver su sesión.</span>
        </div>
        <div className="run-steps">
          {run.steps.map((step, index) => (
            <button
              key={step.id}
              className={`run-step-row ${step.id === current?.id ? 'active' : ''}`}
              aria-pressed={step.id === current?.id}
              aria-label={`Paso ${index + 1}: ${step.title}, ${statusLabel(step.status)}`}
              onClick={() => setSelected(step.id)}
            >
              <span className={`step-state status-${step.status}`} aria-hidden="true" />
              <span className="run-step-num" aria-hidden="true">{String(index + 1).padStart(2, '0')}</span>
              <span className="run-step-copy">
                <strong>{step.title}</strong>
                <small>{step.stage || 'General'} · {statusLabel(step.status)}</small>
              </span>
              <span className="run-step-meta mono">
                {step.input_tokens + step.output_tokens} tok
                {step.cost_usd > 0 && ` · $${step.cost_usd.toFixed(4)}`}
              </span>
            </button>
          ))}
        </div>
      </section>

      <section className="panel run-chat">
        <div className="panel-head tight">
          <div>
            <h2><Sparkle size={16} /> Análisis del asistente</h2>
            <p>Qué pasó en este run y cómo mejorar el plan.</p>
          </div>
          {(run.status === 'completed' || run.status === 'failed') && (
            <div className="head-actions">
              <button className="btn btn-ghost" onClick={() => cite(`Este run: ${run.title || run.id}`)}>Citar run</button>
              {runMessages.length === 0 && (
                <button className="btn btn-accent" disabled={analyzing} onClick={() => void analyze()}>
                  {analyzing ? 'Analizando…' : 'Analizar run'}
                </button>
              )}
            </div>
          )}
        </div>
        {run.jev_analysis && <JevAnalysisBox analysis={run.jev_analysis} />}
        {runMessages.length === 0 ? (
          <p className="muted transcript-empty">
            {(run.status === 'completed' || run.status === 'failed')
              ? 'El análisis no es automático. Pedilo cuando quieras revisar este run.'
              : 'El run tiene que terminar para analizarlo.'}
          </p>
        ) : (
          <div className="chat-messages run-chat-messages">
            {runMessages.map((msg) => <ChatMessage key={msg.id} message={msg} />)}
            {chatSending && (
              <div className="chat-msg assistant">
                <span className="chat-avatar"><Sparkle size={14} /></span>
                <div className="chat-bubble typing"><span /><span /><span /></div>
              </div>
            )}
          </div>
        )}
        {chatError && <div className="error-box" role="alert">{chatError}</div>}
        {(runMessages.length > 0 || run.status === 'completed' || run.status === 'failed') && (
          <div className="composer">
            <textarea
              value={chatText}
              onChange={(e) => setChatText(e.target.value)}
              placeholder="Pedile que mejore el plan o cree uno reusable…"
              aria-label="Mensaje para analizar el run"
              rows={2}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.shiftKey) {
                  e.preventDefault()
                  void sendChat()
                }
              }}
            />
            <button className="btn btn-accent" disabled={chatSending || !chatText.trim()} onClick={() => void sendChat()}>
              <PaperPlaneTilt size={16} weight="fill" /> Enviar
            </button>
          </div>
        )}
      </section>

      {run.error && (
        <div className="error-box" role="alert">
          <Warning size={16} /> {run.error}
        </div>
      )}
    </div>
  )
}

function StepDetail({
  step,
  runID,
  canRetry,
  onRetry,
  onCite,
  onChanged,
}: {
  step: RunStep
  runID: string
  canRetry: boolean
  onRetry: () => void
  onCite: () => void
  onChanged: () => Promise<void>
}) {
  const [deciding, setDeciding] = useState(false)
  const [decideError, setDecideError] = useState<string | null>(null)
  const decisions = step.jev_decisions?.length ? step.jev_decisions : step.jev_decision ? [step.jev_decision] : []
  const lastDecision = decisions[decisions.length - 1]
  const humanGate = step.status === 'waiting_approval' && lastDecision?.mode === 'on' && lastDecision?.choice === 'human' && lastDecision?.applied
  const decide = async (approved: boolean) => {
    if (deciding) return
    setDeciding(true)
    setDecideError(null)
    try {
      await api.approveStep(runID, step.id, approved)
      await onChanged()
    } catch (err) {
      setDecideError(friendlyError(err))
    } finally {
      setDeciding(false)
    }
  }
  return (
    <section className="panel step-detail">
      <div className="panel-head">
        <div>
          <h2>{step.title}</h2>
          <p>
            {step.stage || 'General'}
            {' · '}
            <code>{step.model_used || step.model || 'modelo predeterminado'}</code>
            {step.effort && <span> · esfuerzo {step.effort}</span>}
            {step.session_id && <span> · sesión {step.session_id.slice(0, 12)}</span>}
          </p>
        </div>
        <StatusPill status={step.status} label={statusLabel(step.status)} />
      </div>
      {step.status === 'waiting_approval' && (
        <div className="approval-bar">
          <div>
            <strong>{humanGate ? 'Jev pidió una decisión humana' : 'Este paso espera tu aprobación'}</strong>
            <small>{humanGate ? 'Aprobá para continuar con el siguiente paso o rechazá para detener el run.' : 'Revisá la instrucción y decidí si opencode puede ejecutarlo.'}</small>
          </div>
          <button className="btn btn-accent" disabled={deciding} onClick={() => void decide(true)}>{humanGate ? 'Aprobar y continuar' : 'Aprobar y ejecutar'}</button>
          <button className="btn btn-ghost danger" disabled={deciding} onClick={() => void decide(false)}>Rechazar</button>
        </div>
      )}
      {decideError && <div className="error-box" role="alert">{decideError}</div>}
      {step.jev_routing && <JevRoutingBox routing={step.jev_routing} />}
      {decisions.map((decision, index) => (
        <JevDecisionBox
          key={`${decision.created_at}-${index}`}
          decision={decision}
          attempt={index + 1}
          total={decisions.length}
        />
      ))}
      {(step.jev_permissions?.length ?? 0) > 0 && <JevPermissionsBox permissions={step.jev_permissions ?? []} />}
      <div className="step-cite-row">
        <button className="btn btn-ghost" onClick={onCite}>Citar este paso en el chat</button>
        {canRetry && (step.status === 'failed' || step.status === 'pending') && (
          <button className="btn btn-accent" onClick={onRetry}>
            <ArrowsClockwise size={14} /> Reintentar desde este paso
          </button>
        )}
      </div>
      <div className="detail-grid">
        <div>
          <h4><Terminal size={14} /> Instrucción</h4>
          <pre className="code-block">{step.prompt || '—'}</pre>
        </div>
        {step.error && (
          <div>
            <h4><Warning size={14} /> Error</h4>
            <pre className="code-block error">{step.error}</pre>
          </div>
        )}
      </div>
      {step.output && (
        <div>
          <h4>Resultado de la sesión</h4>
          <pre className="code-block output">{step.output}</pre>
        </div>
      )}
      {(step.skills?.length ?? 0) > 0 && (
        <div className="step-skills">
          {step.skills.map((skill) => <span key={skill} className="skill-chip">{skill}</span>)}
        </div>
      )}
      <div className="step-facts">
        <span><Cpu size={14} /> {step.model_used || step.model || 'predeterminado'}{step.effort ? ` · ${step.effort}` : ''}</span>
        <span><Hash size={14} /> {step.input_tokens} in / {step.output_tokens} out</span>
        <span><Coins size={14} /> ${step.cost_usd.toFixed(4)}</span>
        {step.started_at && <span><Clock size={14} /> {duration(step.started_at, step.finished_at)}</span>}
        {(step.cache_read_tokens ?? 0) > 0 || (step.cache_write_tokens ?? 0) > 0 ? (
          <span><Database size={14} /> caché {step.cache_read_tokens ?? 0} leída / {step.cache_write_tokens ?? 0} escrita</span>
        ) : null}
        {(step.reasoning_tokens ?? 0) > 0 && <span><Brain size={14} /> razonamiento {step.reasoning_tokens}</span>}
        {(step.human_wait_ms ?? 0) > 0 && <span><Clock size={14} /> espera humana {step.human_wait_ms} ms</span>}
        {(step.permission_wait_ms ?? 0) > 0 && <span><ShieldWarning size={14} /> espera permiso {step.permission_wait_ms} ms</span>}
      </div>
    </section>
  )
}

function JevRoutingBox({ routing }: { routing: JevRouting }) {
  const percent = Math.round((routing.probability ?? 0) * 100)
  const thresholdPercent = Math.round((routing.threshold ?? 0) * 100)
  const choiceLabel = routing.choice === 'economic' ? 'Modelo económico' : routing.choice === 'strong' ? 'Modelo fuerte' : routing.choice || '—'
  const appliedLabel = routing.applied ? 'aplicado' : 'no aplicado'
  return (
    <div className={`jev-decision jev-routing ${routing.fallback ? 'fallback' : ''}`}>
      <div className="jev-decision-head">
        <Brain size={14} aria-hidden="true" />
        <strong>Ruteo de modelo con Jev</strong>
        <span className="mini-badge">modo {jevModeLabel(routing.mode)} · {appliedLabel}</span>
        {routing.fallback ? (
          <span className="mini-badge jev-inactive">fallback</span>
        ) : (
          <span className={`mini-badge ${routing.threshold_met ? 'jev-active' : 'jev-inactive'}`}>
            probabilidad {percent}% · {routing.threshold_met ? 'supera' : 'debajo del'} umbral {thresholdPercent}%
          </span>
        )}
      </div>
      {routing.fallback ? (
        <p>{routing.fallback_reason || 'No se pudo obtener la sugerencia de modelo.'} El paso mantuvo su modelo actual.</p>
      ) : (
        <p>
          {routing.question || '¿Este paso necesita el modelo fuerte o alcanza con el económico?'}{' '}
          — sugirió <strong>{choiceLabel}</strong>
          {routing.previous_model && routing.routed_model ? ` (${routing.previous_model} → ${routing.routed_model})` : ''}.
        </p>
      )}
      {routing.skipped_reason && <p className="jev-decision-meta">Motivo: {routing.skipped_reason}.</p>}
      <div className="jev-decision-meta">
        {routing.outcome && <span>resultado real: {outcomeLabel(routing.outcome)}</span>}
        {routing.model_used && <span>modelo {routing.model_used}</span>}
        {routing.latency_ms !== undefined && <span>latencia {routing.latency_ms} ms</span>}
        {routing.cost_usd !== undefined && <span>costo US$ {routing.cost_usd.toFixed(6)}</span>}
        {routing.created_at && <span>{formatTime(routing.created_at)}</span>}
      </div>
    </div>
  )
}

function JevPermissionsBox({ permissions }: { permissions: JevPermissionDecision[] }) {
  return (
    <div className="jev-decision jev-permissions">
      <div className="jev-decision-head">
        <Brain size={14} aria-hidden="true" />
        <strong>Permisos pre-clasificados por Jev</strong>
      </div>
      {permissions.map((p, index) => {
        const percent = Math.round((p.probability ?? 0) * 100)
        return (
          <div key={`${p.request_id}-${index}`} className="jev-permission-row">
            <span className={`mini-badge ${p.auto_approved ? 'jev-active' : 'jev-inactive'}`}>
              {p.auto_approved ? 'auto-aprobado una vez' : p.destructive ? 'destructivo · humano' : p.allowlisted === false ? 'fuera de allowlist · humano' : 'humano'}
            </span>
            <span>
              <code>{p.action}</code>{(p.resources?.length ?? 0) > 0 ? ` · ${p.resources?.join(' ')}` : ''}
            </span>
            {p.risk && <span className="jev-decision-meta">riesgo {p.risk} {p.probability !== undefined ? `(${percent}%)` : ''}</span>}
            {p.human_decision && <span className="jev-decision-meta">· humano: {p.human_decision}{p.wait_ms ? ` (${p.wait_ms} ms)` : ''}</span>}
            {p.outcome && <span className="jev-decision-meta">· resultado real: {outcomeLabel(p.outcome)}{p.damaging ? ' (dañino)' : ''}</span>}
            {p.skipped_reason && <span className="jev-decision-meta">· {p.skipped_reason}</span>}
          </div>
        )
      })}
    </div>
  )
}

function JevDecisionBox({ decision, attempt, total }: { decision: JevDecision; attempt: number; total: number }) {
  const percent = Math.round((decision.probability ?? 0) * 100)
  const thresholdPercent = Math.round((decision.threshold ?? 0) * 100)
  const attemptBadge = total > 1 ? <span className="mini-badge">intento {attempt} de {total}</span> : null
  if (decision.fallback) {
    return (
      <div className="jev-decision fallback">
        <div className="jev-decision-head">
          <Brain size={14} aria-hidden="true" />
          <strong>Jev no disponible (fallback)</strong>
          {attemptBadge}
          <span className="mini-badge">modo {jevModeLabel(decision.mode)}</span>
        </div>
        <p>
          {decision.fallback_reason || 'No se pudo obtener el juicio de Jev.'} El run siguió el comportamiento actual.
        </p>
        <div className="jev-decision-meta">
          <span>umbral {decision.threshold?.toFixed(2)}</span>
          {decision.created_at && <span>{formatTime(decision.created_at)}</span>}
        </div>
      </div>
    )
  }
  const appliedLabel = decision.mode === 'shadow' ? 'no aplicada (sombra)' : decision.applied ? 'aplicada' : 'no aplicada'
  const verb = decision.applied ? 'eligió y se aplicó' : 'habría elegido'
  return (
    <div className="jev-decision">
      <div className="jev-decision-head">
        <Brain size={14} aria-hidden="true" />
        <strong>Decisión de Jev</strong>
        {attemptBadge}
        <span className={`mini-badge ${decision.threshold_met ? 'jev-active' : 'jev-inactive'}`}>
          probabilidad {percent}% · {decision.threshold_met ? 'supera' : 'debajo del'} umbral {thresholdPercent}%
        </span>
        <span className="mini-badge">modo {jevModeLabel(decision.mode)} · {appliedLabel}</span>
        {decision.failure_class && (
          <span className={`mini-badge ${decision.failure_class === 'transient' ? 'jev-active' : 'jev-inactive'}`}>
            fallo {decision.failure_class === 'transient' ? 'transitorio' : 'permanente'}
            {decision.failure_probability !== undefined ? ` (${Math.round(decision.failure_probability * 100)}%)` : ''}
          </span>
        )}
      </div>
      <p>
        <strong>{decision.question || '¿Cumplió el objetivo del paso?'}</strong>{' '}
        — {verb} <strong>{jevActionLabel(decision.would_action || decision.choice)}</strong>.
      </p>
      {decision.skipped_reason && (
        <p className="jev-decision-meta">No aplicada: {decision.skipped_reason}.</p>
      )}
      {decision.probabilities && Object.keys(decision.probabilities).length > 0 && (
        <div className="jev-decision-probs">
          {Object.entries(decision.probabilities).map(([key, value]) => (
            <span key={key} className={key === decision.choice ? 'chosen' : ''}>
              {jevActionLabel(key)} {Math.round(value * 100)}%
            </span>
          ))}
        </div>
      )}
      <div className="jev-decision-meta">
        {decision.attempt && decision.attempt > 1 ? <span>intento {decision.attempt}</span> : null}
        {decision.retry_outcome && <span>reintento: {decision.retry_outcome === 'worked' ? 'funcionó' : 'falló'}</span>}
        {decision.human_decision && <span>humano: {decision.human_decision}{decision.wait_ms ? ` (${decision.wait_ms} ms)` : ''}</span>}
        {decision.outcome && <span>resultado real: {outcomeLabel(decision.outcome)}</span>}
        {decision.cache_read_tokens || decision.cache_write_tokens ? <span>caché Jev {decision.cache_read_tokens ?? 0}/{decision.cache_write_tokens ?? 0}</span> : null}
        {decision.model_used && <span>modelo {decision.model_used}</span>}
        {decision.latency_ms !== undefined && <span>latencia {decision.latency_ms} ms</span>}
        {decision.cost_usd !== undefined && <span>costo US$ {decision.cost_usd.toFixed(6)}</span>}
        {decision.input_tokens !== undefined && <span>{decision.input_tokens} tokens</span>}
        {decision.created_at && <span>{formatTime(decision.created_at)}</span>}
      </div>
    </div>
  )
}

function outcomeLabel(outcome: string): string {
  if (outcome === 'correct') return 'correcto'
  if (outcome === 'incorrect') return 'incorrecto'
  if (outcome === 'inconclusive') return 'inconcluso'
  return outcome
}

function JevAnalysisBox({ analysis }: { analysis: JevAnalysis }) {
  const causeLabels: Record<string, string> = {
    success: 'terminó bien',
    fixable_failure: 'fallo corregible',
    permanent_failure: 'fallo permanente',
    costly_success: 'éxito costoso',
    unclear: 'poco claro',
  }
  const adjustLabels: Record<string, string> = {
    keep: 'mantener plan',
    adjust: 'ajustar plan',
    human: 'revisión humana',
  }
  return (
    <div className={`jev-decision jev-routing ${analysis.fallback ? 'fallback' : ''}`}>
      <div className="jev-decision-head">
        <Brain size={14} aria-hidden="true" />
        <strong>Análisis tipado de Jev</strong>
        <span className="mini-badge">modo {jevModeLabel(analysis.mode)}</span>
        {analysis.replaced_llm && <span className="mini-badge jev-active">reemplazó al análisis LLM</span>}
        {!analysis.replaced_llm && !analysis.fallback && <span className="mini-badge">comparación con LLM</span>}
        {analysis.fallback && <span className="mini-badge jev-inactive">fallback</span>}
      </div>
      {analysis.fallback ? (
        <p>{analysis.fallback_reason || 'No se pudo obtener el análisis tipado.'} Se mantiene el análisis LLM.</p>
      ) : (
        <p>
          Causa: <strong>{causeLabels[analysis.cause ?? ''] ?? analysis.cause ?? '—'}</strong>
          {' · '}ajuste: <strong>{adjustLabels[analysis.plan_adjustment ?? ''] ?? analysis.plan_adjustment ?? '—'}</strong>
          {' · '}reintento: <strong>{analysis.retry_recommendation === 'retry' ? 'sí' : 'no'}</strong>
          {' · '}paso débil: <strong>{analysis.weak_step_title || analysis.weak_step || '—'}</strong>.
        </p>
      )}
      {analysis.skipped_reason && <p className="jev-decision-meta">Motivo: {analysis.skipped_reason}.</p>}
      <div className="jev-decision-meta">
        {analysis.threshold_met && <span>supera umbral {analysis.threshold?.toFixed(2)}</span>}
        {analysis.outcome && <span>resultado real: {outcomeLabel(analysis.outcome)}</span>}
        {analysis.model_used && <span>modelo {analysis.model_used}</span>}
        {analysis.cost_usd !== undefined && <span>costo US$ {analysis.cost_usd.toFixed(6)}</span>}
        {analysis.created_at && <span>{formatTime(analysis.created_at)}</span>}
      </div>
    </div>
  )
}

function Transcript({
  messages,
  error,
  running,
}: {
  messages: SessionMessage[]
  error: string | null
  running: boolean
}) {
  const visible = messages.filter((msg) => msg.type === 'user' || msg.type === 'assistant')
  return (
    <section className="panel transcript-panel">
      <div className="panel-head tight">
        <div>
          <h2>Sesión de opencode</h2>
          <p>Lo que el agente está haciendo, en vivo.</p>
        </div>
        {running && <span className="live-dot"><span className="dot dot-on" /> en vivo</span>}
      </div>
      {error && <div className="error-box" role="alert">{error}</div>}
      {visible.length === 0 ? (
        <p className="muted transcript-empty">{running ? 'La sesión está arrancando…' : 'Sin mensajes visibles.'}</p>
      ) : (
        <div
          className="transcript"
          role="log"
          aria-live="polite"
          aria-relevant="additions text"
          aria-label="Sesión de opencode"
        >
          {visible.map((msg) => (
            <div key={msg.id} className={`msg msg-${msg.type}`}>
              <span className="msg-role">{msg.type === 'user' ? 'vos' : 'opencode'}</span>
              <div className="msg-body">
                {msg.type === 'user' && msg.text && <p>{msg.text}</p>}
                {(msg.content ?? []).map((part, index) => {
                  if (part.type === 'text' && part.text) {
                    return <p key={index}>{part.text}</p>
                  }
                  if (part.type === 'tool') {
                    return <ToolCard key={part.id ?? index} part={part} />
                  }
                  return null
                })}
                {msg.error?.message && <p className="msg-error">{msg.error.message}</p>}
              </div>
            </div>
          ))}
        </div>
      )}
    </section>
  )
}

function ToolCard({ part }: { part: SessionPart }) {
  const state = (part.state ?? {}) as {
    status?: string
    input?: Record<string, unknown>
    content?: { type?: string; text?: string }[]
  }
  const input = state.input ?? {}
  const hint =
    (typeof input.path === 'string' && input.path) ||
    (typeof input.command === 'string' && input.command) ||
    (typeof input.description === 'string' && input.description) ||
    ''
  const output = (state.content ?? [])
    .map((item) => item.text ?? '')
    .filter(Boolean)
    .join('\n')
  return (
    <details className="tool-card" open={state.status === 'running'}>
      <summary>
        <Terminal size={12} />
        <span className="tool-name">{part.name ?? 'tool'}</span>
        <span className={`tool-status tool-${state.status ?? 'done'}`}>{state.status ?? 'done'}</span>
        {hint && <code className="tool-hint">{hint}</code>}
      </summary>
      {output && <pre className="tool-output">{output}</pre>}
    </details>
  )
}

function Metric({ icon, label, value }: { icon: React.ReactNode; label: string; value: string }) {
  return (
    <div className="metric">
      <span className="metric-icon">{icon}</span>
      <span>
        <small>{label}</small>
        <strong>{value}</strong>
      </span>
    </div>
  )
}

function statusLabel(status: string): string {
  switch (status) {
    case 'pending': return 'Pendiente'
    case 'running': return 'Ejecutando'
    case 'waiting_approval': return 'Esperando aprobación'
    case 'completed': return 'Completado'
    case 'failed': return 'Falló'
    case 'skipped': return 'Salteado'
    default: return status
  }
}

function triggerLabel(trigger: string): string {
  switch (trigger) {
    case 'task': return 'tarea'
    case 'plan': return 'plan'
    case 'manual': return 'manual'
    case 'trigger': return 'disparador'
    case 'webhook': return 'webhook'
    default: return trigger
  }
}

function sameRun(a: Run, b: Run): boolean {
  if (a.status !== b.status || a.error !== b.error || a.finished_at !== b.finished_at || a.steps.length !== b.steps.length) return false
  return a.steps.every((step, index) => {
    const other = b.steps[index]
    return (
      step.status === other.status &&
      step.output === other.output &&
      step.error === other.error &&
      step.input_tokens === other.input_tokens &&
      step.output_tokens === other.output_tokens &&
      step.cache_read_tokens === other.cache_read_tokens &&
      step.cache_write_tokens === other.cache_write_tokens &&
      step.reasoning_tokens === other.reasoning_tokens &&
      step.cost_usd === other.cost_usd &&
      step.human_wait_ms === other.human_wait_ms &&
      step.permission_wait_ms === other.permission_wait_ms &&
      step.attempt === other.attempt &&
      step.finished_at === other.finished_at &&
      step.session_id === other.session_id &&
      JSON.stringify(step.jev_decisions ?? step.jev_decision ?? null) === JSON.stringify(other.jev_decisions ?? other.jev_decision ?? null) &&
      JSON.stringify(step.jev_routing ?? null) === JSON.stringify(other.jev_routing ?? null) &&
      JSON.stringify(step.jev_permissions ?? null) === JSON.stringify(other.jev_permissions ?? null)
    )
  })
}

function formatTime(value: string): string {
  return new Date(value).toLocaleString('es', {
    day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit',
  })
}

function duration(start?: string | null, end?: string | null): string {
  if (!start) return '—'
  const from = new Date(start).getTime()
  const to = end ? new Date(end).getTime() : Date.now()
  const seconds = Math.max(0, Math.round((to - from) / 1000))
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  return `${minutes}m ${seconds % 60}s`
}
