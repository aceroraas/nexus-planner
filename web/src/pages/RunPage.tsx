import { useEffect, useMemo, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import {
  ArrowLeft,
  ArrowsClockwise,
  Clock,
  PaperPlaneTilt,
  Sparkle,
  Coins,
  Cpu,
  Hash,
  ShieldWarning,
  Stop,
  Terminal,
  Trash,
  Warning,
} from '@phosphor-icons/react'
import { api } from '../api'
import type { AssistantMessage, PermissionRequest, Plan, Run, RunStep, SessionMessage, SessionPart } from '../types'
import { Track } from '../components/Track'
import { ErrorBox, Spinner, StatusPill } from '../components/Ui'
import { ChatMessage } from '../components/Chat'
import { runLabel } from './ProjectPage'
import { friendlyError } from '../errors'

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
  const [messagesError, setMessagesError] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [connectionLost, setConnectionLost] = useState(false)

  const load = async (silent = false) => {
    if (!silent) setLoading(true)
    try {
      const r = await api.run(id)
      setRun(r)
      setError(null)
      setConnectionLost(false)
      void api.runChat(r.id).then((chat) => setRunMessages(chat.data)).catch(() => undefined)
      if (!plan) setPlan(await api.plan(r.plan_id))
      const running = r.steps.find((step) => step.status === 'running')
      setSelected((prev) => prev || running?.id || r.steps[0]?.id || '')
    } catch (err) {
      setError(friendlyError(err))
      setConnectionLost(true)
    } finally {
      if (!silent) setLoading(false)
    }
  }

  useEffect(() => {
    void load()
  }, [id])

  useEffect(() => {
    if (!run || (run.status !== 'queued' && run.status !== 'running' && run.status !== 'waiting_approval')) return
    const timer = window.setInterval(() => {
      void api.run(id).then((next) => {
        setRun(next)
        setConnectionLost(false)
        const running = next.steps.find((step) => step.status === 'running')
        if (running) setSelected((prev) => {
          const current = next.steps.find((s) => s.id === prev)
          return current?.status === 'running' ? prev : running.id
        })
      }).catch(() => setConnectionLost(true))
    }, 1200)
    return () => window.clearInterval(timer)
  }, [id, run])

  useEffect(() => {
    if (!run || (run.status !== 'running' && run.status !== 'waiting_approval' && permissions.length === 0)) return
    const load = () => {
      void api.runPermissions(run.id).then((r) => setPermissions(r.data)).catch(() => undefined)
    }
    load()
    const timer = window.setInterval(load, 1500)
    return () => window.clearInterval(timer)
  }, [run?.id, run?.status, permissions.length])

  const replyPermission = async (request: PermissionRequest, decision: 'once' | 'always' | 'reject') => {
    if (!run) return
    await api.replyRunPermission(run.id, request.id, decision).catch((err) => setChatError(friendlyError(err)))
    setPermissions((prev) => prev.filter((item) => item.id !== request.id))
  }

  const analyze = async () => {
    if (!run || analyzing) return
    setAnalyzing(true)
    setChatError(null)
    try {
      await api.analyzeRun(run.id)
      let ticks = 0
      const timer = window.setInterval(() => {
        ticks++
        void api.runChat(run.id).then((chat) => {
          if (chat.data.length > 0) {
            setRunMessages(chat.data)
            setAnalyzing(false)
            window.clearInterval(timer)
          }
        }).catch(() => undefined)
        if (ticks > 20) {
          setAnalyzing(false)
          setChatError('El análisis está tardando. Probá de nuevo en unos segundos.')
          window.clearInterval(timer)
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
    const load = async () => {
      try {
        const result = await api.sessionMessages(sessionID)
        if (!active) return
        setMessages(result.data)
        setMessagesError(null)
      } catch (err) {
        if (active) setMessagesError(friendlyError(err))
      }
    }
    void load()
    if (sessionStatus !== 'running') return () => { active = false }
    const timer = window.setInterval(() => void load(), 1200)
    return () => {
      active = false
      window.clearInterval(timer)
    }
  }, [sessionID, sessionStatus])

  const total = useMemo(() => {
    if (!run) return { input: 0, output: 0, cost: 0 }
    return run.steps.reduce(
      (acc, step) => ({
        input: acc.input + step.input_tokens,
        output: acc.output + step.output_tokens,
        cost: acc.cost + step.cost_usd,
      }),
      { input: 0, output: 0, cost: 0 },
    )
  }, [run])

  const cancel = async () => {
    if (!run || !window.confirm('¿Cancelar este run?')) return
    try {
      await api.cancelRun(run.id)
      setRun(await api.run(run.id))
    } catch (err) {
      setError(friendlyError(err))
    }
  }

  const retry = async (stepId?: string) => {
    if (!run) return
    const step = stepId ? run.steps.find((item) => item.id === stepId) : undefined
    const label = step ? `«${step.title}»` : 'el primer paso fallido'
    if (!window.confirm(`¿Reintentar desde ${label}? Los pasos anteriores se conservan.`)) return
    try {
      const next = await api.retryRun(run.id, stepId)
      setRun(next)
      setError(null)
      setConnectionLost(false)
      setChatError(null)
      setSelected(stepId ?? '')
    } catch (err) {
      setError(friendlyError(err))
    }
  }

  if (loading) return <Spinner label="Cargando run…" />
  if (!run) {
    return (
      <div className="page">
        <ErrorBox error={error ?? 'Run no encontrado'} />
        <div className="head-actions">
          <button className="btn btn-accent" onClick={() => void load()}>Reintentar conexión</button>
        </div>
      </div>
    )
  }

  const done = run.steps.filter((step) => step.status === 'completed').length

  return (
    <div className="page">
      <header className="page-head">
        <div className="plan-title-edit">
          <button className="icon-btn" onClick={() => navigate(plan ? `/projects/${plan.project_id}` : '/')} title="Volver">
            <ArrowLeft size={18} />
          </button>
          <div>
            <span className="eyebrow">
              Ejecución · {run.title || plan?.name || run.plan_id.slice(0, 8)}
            </span>
            <h1 className="run-title">{runLabel(run.status)}</h1>
            <p className="muted">
              {done}/{run.steps.length} pasos · {run.trigger} · {formatTime(run.started_at)}
            </p>
          </div>
        </div>
        <div className="head-actions">
          {(run.status === 'failed' || run.status === 'canceled') && (
            <button className="btn btn-accent" onClick={() => void retry()}>
              <ArrowsClockwise size={15} /> Reintentar
            </button>
          )}
          {(run.status === 'running' || run.status === 'queued' || run.status === 'waiting_approval') && (
            <button className="btn btn-ghost danger" onClick={() => void cancel()}>
              <Stop size={15} weight="fill" /> Cancelar
            </button>
          )}
          <button className="btn btn-ghost danger" onClick={async () => {
            if (!window.confirm('¿Borrar esta ejecución y todas sus sesiones?')) return
            await api.deleteRun(run.id)
            navigate(plan ? `/projects/${plan.project_id}` : '/')
          }}>
            <Trash size={15} /> Borrar ejecución
          </button>
        </div>
      </header>

      <ErrorBox error={error} />
      {connectionLost && (
        <div className="error-box">
          <Warning size={16} /> Conexión perdida con Nexus. Reintentando…
          <button className="btn btn-ghost" onClick={() => void load(true)}>Reintentar ahora</button>
        </div>
      )}

      {permissions.length > 0 && (
        <section className="panel permission-panel">
          <div className="panel-head tight">
            <div>
              <h2><ShieldWarning size={16} /> Permisos de opencode</h2>
              <p>El agente está esperando tu decisión para continuar.</p>
            </div>
          </div>
          <div className="permission-list">
            {permissions.map((request) => (
              <div key={request.id} className="permission-card">
                <div>
                  <strong>{request.action}</strong>
                  <small>{request.resources.join(', ') || request.message || 'sin detalle'}</small>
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
              onClick={() => setSelected(step.id)}
            >
              <span className={`step-state status-${step.status}`} />
              <span className="run-step-num">{String(index + 1).padStart(2, '0')}</span>
              <span className="run-step-copy">
                <strong>{step.title}</strong>
                <small>{step.stage || 'General'} · {step.status}</small>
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
              <button className="btn btn-ghost" onClick={() => cite(`Esta ejecución: ${run.title || run.id}`)}>Citar ejecución</button>
              {runMessages.length === 0 && (
                <button className="btn btn-accent" disabled={analyzing} onClick={() => void analyze()}>
                  {analyzing ? 'Analizando…' : 'Analizar ejecución'}
                </button>
              )}
            </div>
          )}
        </div>
        {runMessages.length === 0 ? (
          <p className="muted transcript-empty">
            {(run.status === 'completed' || run.status === 'failed')
              ? 'El análisis no es automático. Pedilo cuando quieras revisar esta ejecución.'
              : 'La ejecución tiene que terminar para analizarla.'}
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
        {chatError && <div className="error-box">{chatError}</div>}
        {(runMessages.length > 0 || run.status === 'completed' || run.status === 'failed') && (
          <div className="composer">
            <textarea
              value={chatText}
              onChange={(e) => setChatText(e.target.value)}
              placeholder="Pedile que mejore el plan o cree uno reusable…"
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
        <div className="error-box">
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
  const decide = async (approved: boolean) => {
    await api.approveStep(runID, step.id, approved).catch(() => undefined)
    await onChanged()
  }
  return (
    <section className="panel step-detail">
      <div className="panel-head">
        <div>
          <h2>{step.title}</h2>
          <p>
            {step.stage || 'General'}
            {' · '}
            <code>{step.model_used || step.model || 'modelo default'}</code>
            {step.effort && <span> · esfuerzo {step.effort}</span>}
            {step.session_id && <span> · sesión {step.session_id.slice(0, 12)}</span>}
          </p>
        </div>
        <StatusPill status={step.status} label={statusLabel(step.status)} />
      </div>
      {step.status === 'waiting_approval' && (
        <div className="approval-bar">
          <div>
            <strong>Este paso espera tu aprobación</strong>
            <small>Revisá la instrucción y decidí si opencode puede ejecutarlo.</small>
          </div>
          <button className="btn btn-accent" onClick={() => void decide(true)}>Aprobar y ejecutar</button>
          <button className="btn btn-ghost danger" onClick={() => void decide(false)}>Rechazar</button>
        </div>
      )}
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
        <span><Cpu size={14} /> {step.model_used || step.model || 'default'}{step.effort ? ` · ${step.effort}` : ''}</span>
        <span><Hash size={14} /> {step.input_tokens} in / {step.output_tokens} out</span>
        <span><Coins size={14} /> ${step.cost_usd.toFixed(4)}</span>
        {step.started_at && <span><Clock size={14} /> {duration(step.started_at, step.finished_at)}</span>}
      </div>
    </section>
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
      {error && <div className="error-box">{error}</div>}
      {visible.length === 0 ? (
        <p className="muted transcript-empty">{running ? 'La sesión está arrancando…' : 'Sin mensajes visibles.'}</p>
      ) : (
        <div className="transcript">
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
