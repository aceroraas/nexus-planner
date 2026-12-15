import { Suspense, lazy, useCallback, useEffect, useRef, useState } from 'react'
import { NavLink, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { Brain, ChatCircleDots, FolderPlus, Hexagon, Key, Plugs, Plus, Sparkle, Stack, X } from '@phosphor-icons/react'
import { api } from './api'
import { friendlyError, isAbortError } from './errors'
import { newClientId } from './client'
import type { AssistantMessage, OpenCodeProject, OpencodeStatus, Project, ProjectBrief } from './types'
import { Modal, Spinner } from './components/Ui'
import { FloatingAssistant } from './components/FloatingAssistant'
import { resolvePageContext } from './pageContext'
import { HomePage } from './pages/HomePage'

// Pages other than Home load on demand so the first paint does not carry the
// whole planner (ProjectPage alone is most of the app code).
const ProjectPage = lazy(() => import('./pages/ProjectPage').then((m) => ({ default: m.ProjectPage })))
const PlanPage = lazy(() => import('./pages/PlanPage').then((m) => ({ default: m.PlanPage })))
const RunPage = lazy(() => import('./pages/RunPage').then((m) => ({ default: m.RunPage })))
const ChannelsPage = lazy(() => import('./pages/ChannelsPage').then((m) => ({ default: m.ChannelsPage })))
const JevPage = lazy(() => import('./pages/JevPage').then((m) => ({ default: m.JevPage })))
const SecretsPage = lazy(() => import('./pages/SecretsPage').then((m) => ({ default: m.SecretsPage })))
const MCPPage = lazy(() => import('./pages/MCPPage').then((m) => ({ default: m.MCPPage })))
const AssistantPage = lazy(() => import('./pages/AssistantPage').then((m) => ({ default: m.AssistantPage })))
const SkillsPage = lazy(() => import('./pages/SkillsPage').then((m) => ({ default: m.SkillsPage })))

export function App() {
  const [projects, setProjects] = useState<Project[]>([])
  const [projectsLoaded, setProjectsLoaded] = useState(false)
  const [projectsError, setProjectsError] = useState<string | null>(null)
  const [status, setStatus] = useState<OpencodeStatus | null>(null)
  const [statusLoaded, setStatusLoaded] = useState(false)
  const [nexusVersion, setNexusVersion] = useState('')
  const [statusError, setStatusError] = useState(false)
  const bootstrapped = useRef(false)
  const loadSeq = useRef(0)
  const [showNew, setShowNew] = useState(false)
  const [assistantOpen, setAssistantOpen] = useState(false)
  const [assistantDraft, setAssistantDraft] = useState<{ text: string; nonce: number } | null>(null)
  const [assistantNotice, setAssistantNotice] = useState<AssistantMessage | null>(null)
  const assistantRunningId = useRef<string | null>(null)
  const assistantDraftNonce = useRef(0)
  const assistantOpenRef = useRef(false)
  const assistantFabRef = useRef<HTMLButtonElement>(null)
  const presenceId = useRef(newClientId())
  const navigate = useNavigate()
  const location = useLocation()

  const load = useCallback(async () => {
    const seq = ++loadSeq.current
    const [list, oc, ver] = await Promise.allSettled([api.projects(), api.status(), api.version()])
    if (seq !== loadSeq.current) return
    if (list.status === 'fulfilled') {
      setProjects(list.value.data)
      setProjectsError(null)
    } else if (!isAbortError(list.reason)) {
      // Keep the last good list on screen instead of pretending there are 0 projects.
      setProjectsError(friendlyError(list.reason))
    }
    if (ver.status === 'fulfilled') setNexusVersion(ver.value.version)
    setProjectsLoaded(true)
    if (oc.status === 'fulfilled') {
      setStatus(oc.value)
      setStatusError(false)
    } else if (!isAbortError(oc.reason)) {
      setStatusError(true)
    }
    setStatusLoaded(true)
  }, [])

  useEffect(() => {
    void load()
    const timer = window.setInterval(() => {
      void api.status()
        .then((next) => {
          setStatus(next)
          setStatusError(false)
          setStatusLoaded(true)
        })
        .catch(() => {
          setStatusError(true)
          setStatusLoaded(true)
        })
    }, 5000)
    return () => window.clearInterval(timer)
  }, [load])

  // Tell the daemon whether this browser window is visible and focused. The
  // assistant uses it to avoid sending a Telegram duplicate when you are here.
  useEffect(() => {
    let alive = true
    const ping = (visible: boolean) => {
      if (!alive) return
      void api.presence(visible, presenceId.current).catch(() => undefined)
    }
    const current = () => ping(document.visibilityState === 'visible' && document.hasFocus())
    current()
    const timer = window.setInterval(current, 10000)
    const onVisibility = () => current()
    const onFocus = () => ping(true)
    const onBlur = () => ping(false)
    const onUnload = () => {
      void fetch('/api/presence', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ visible: false, client_id: presenceId.current }),
        keepalive: true,
      }).catch(() => undefined)
    }
    document.addEventListener('visibilitychange', onVisibility)
    window.addEventListener('focus', onFocus)
    window.addEventListener('blur', onBlur)
    window.addEventListener('beforeunload', onUnload)
    return () => {
      alive = false
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisibility)
      window.removeEventListener('focus', onFocus)
      window.removeEventListener('blur', onBlur)
      window.removeEventListener('beforeunload', onUnload)
    }
  }, [])

  // If a background assistant turn finishes while you are on another screen,
  // show an in-app notification. Telegram is handled by the daemon.
  useEffect(() => {
    let cancelled = false
    const tick = async () => {
      try {
        const { job } = await api.globalAssistantJob()
        if (job.status === 'running') {
          assistantRunningId.current = job.id ?? null
          return
        }
        if (assistantRunningId.current) {
          const finishedId = assistantRunningId.current
          assistantRunningId.current = null
          if (job.id !== finishedId) return
          const result = await api.globalAssistantMessages()
          if (cancelled) return
          const last = [...result.data].reverse().find((msg) => msg.role === 'assistant')
          if (last && window.location.pathname !== '/assistant' && !assistantOpenRef.current) {
            setAssistantNotice(last)
          }
        }
      } catch {
        /* presence is best-effort */
      }
    }
    void tick()
    const timer = window.setInterval(() => void tick(), 2000)
    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [])

  useEffect(() => {
    assistantOpenRef.current = assistantOpen
  }, [assistantOpen])

  useEffect(() => {
    const onDraft = (event: Event) => {
      const text = (event as CustomEvent<string>).detail
      if (!text || !text.trim()) return
      setAssistantNotice(null)
      setAssistantOpen(true)
      assistantDraftNonce.current += 1
      setAssistantDraft({ text, nonce: assistantDraftNonce.current })
    }
    window.addEventListener('nexus:assistant-draft', onDraft)
    return () => window.removeEventListener('nexus:assistant-draft', onDraft)
  }, [])

  // Esc closes the in-app panel, but never on top of an open modal. Focus goes
  // back to the floating button, which is mounted outside <Routes> too.
  useEffect(() => {
    if (!assistantOpen) return
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented) return
      if (showNew || document.querySelector('.modal-backdrop')) return
      setAssistantOpen(false)
      window.requestAnimationFrame(() => assistantFabRef.current?.focus())
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [assistantOpen, showNew])

  // The first visit lands on the assistant so the tour explains the product.
  // Never redirect while the list failed: that would look like "no projects".
  useEffect(() => {
    if (!projectsLoaded || projectsError || bootstrapped.current) return
    bootstrapped.current = true
    if (projects.length === 0 && location.pathname === '/') {
      navigate('/assistant', { replace: true })
    }
  }, [projectsLoaded, projectsError, projects.length, location.pathname, navigate])


  const closeAssistant = () => {
    setAssistantOpen(false)
    window.requestAnimationFrame(() => assistantFabRef.current?.focus())
  }

  const toggleAssistant = () => {
    if (assistantOpen) {
      closeAssistant()
      return
    }
    setAssistantNotice(null)
    setAssistantOpen(true)
  }

  return (
    <div className="shell">
      <aside className="sidebar">
        <button type="button" className="brand" onClick={() => navigate('/')} aria-label="Ir al inicio">
          <span className="brand-mark">
            <Hexagon size={22} weight="fill" />
          </span>
          <span>
            <strong>Nexus</strong>
            <small>planner</small>
          </span>
        </button>

        <button className="btn btn-accent btn-block" onClick={() => setShowNew(true)}>
          <Plus size={16} weight="bold" /> Nuevo proyecto
        </button>
        <NavLink to="/assistant" className={({ isActive }) => `side-link ${isActive ? 'active' : ''}`}>
          <Sparkle size={16} /> Asistente
        </NavLink>
        <NavLink to="/channels" className={({ isActive }) => `side-link ${isActive ? 'active' : ''}`}>
          <ChatCircleDots size={16} /> Telegram
        </NavLink>
        <NavLink to="/jev" className={({ isActive }) => `side-link ${isActive ? 'active' : ''}`}>
          <Brain size={16} /> Decisiones con Jev
        </NavLink>
        <NavLink to="/secrets" className={({ isActive }) => `side-link ${isActive ? 'active' : ''}`}>
          <Key size={16} /> Secretos
        </NavLink>
        <NavLink to="/skills" className={({ isActive }) => `side-link ${isActive ? 'active' : ''}`}>
          <Stack size={16} /> Skills
        </NavLink>
        <NavLink to="/mcp" className={({ isActive }) => `side-link ${isActive ? 'active' : ''}`}>
          <Plugs size={16} /> MCP
        </NavLink>

        <div className="side-label">Proyectos</div>
        <nav className="project-nav" aria-label="Proyectos">
          {!projectsLoaded && <p className="side-hint">Cargando proyectos…</p>}
          {projectsLoaded && projectsError && (
            <div className="side-error">
              <p className="side-hint">No pude cargar los proyectos.</p>
              <button className="side-retry" onClick={() => void load()}>Reintentar</button>
            </div>
          )}
          {projectsLoaded && !projectsError && projects.length === 0 && (
            <p className="side-hint">Todavía no hay proyectos.</p>
          )}
          {projects.map((project) => (
            <NavLink
              key={project.id}
              to={`/projects/${project.id}`}
              className={({ isActive }) => `project-link ${isActive ? 'active' : ''}`}
            >
              <FolderPlus size={16} />
              <span>
                <strong>{project.name}</strong>
                <small>{project.path}</small>
              </span>
            </NavLink>
          ))}
        </nav>

        <div className="side-foot">
          <span className={`dot ${statusLoaded && !statusError && status?.running ? 'dot-on' : 'dot-off'}`} />
          <div>
            <strong>
              {!statusLoaded
                ? 'opencode…'
                : statusError
                  ? 'opencode sin conexión'
                  : status?.running
                    ? `opencode ${status.version}`
                    : 'opencode offline'}
            </strong>
            <small>Nexus {nexusVersion || '…'}</small>
            <small>
              {!statusLoaded
                ? 'consultando estado…'
                : statusError
                  ? 'sin respuesta del daemon; reintentando…'
                  : status?.running
                    ? status.url
                    : status?.error ?? 'iniciando…'}
            </small>
          </div>
        </div>
      </aside>

      <main className="main">
        <Suspense fallback={<div className="panel"><Spinner label="Cargando…" /></div>}>
        <Routes>
          <Route
            path="/"
            element={
              <HomePage
                projects={projects}
                status={status}
                statusLoaded={statusLoaded}
                statusError={statusError}
                loading={!projectsLoaded}
                error={projectsError}
                onRetry={() => void load()}
                onNew={() => setShowNew(true)}
              />
            }
          />
          <Route
            path="/projects/:id"
            element={<ProjectPage onProjectsChanged={load} />}
          />
          <Route path="/plans/:id" element={<PlanPage />} />
          <Route path="/runs/:id" element={<RunPage />} />
          <Route path="/assistant" element={<AssistantPage projects={projects} onNewProject={() => setShowNew(true)} />} />
          <Route path="/skills" element={<SkillsPage projects={projects} />} />
          <Route path="/channels" element={<ChannelsPage />} />
          <Route path="/jev" element={<JevPage />} />
          <Route path="/secrets" element={<SecretsPage />} />
          <Route path="/mcp" element={<MCPPage />} />
        </Routes>
        </Suspense>
      </main>

      {location.pathname !== '/assistant' && (
        <button
          ref={assistantFabRef}
          type="button"
          className={`assistant-fab ${assistantOpen ? 'is-open' : ''}`}
          aria-label="Abrir asistente"
          aria-expanded={assistantOpen}
          aria-controls="floating-assistant-panel"
          aria-haspopup="dialog"
          title={assistantOpen ? 'Cerrar asistente' : 'Abrir asistente'}
          onClick={toggleAssistant}
        >
          {assistantOpen ? <X size={20} /> : <Sparkle size={22} weight="fill" />}
        </button>
      )}

      {assistantOpen && (
        <FloatingAssistant
          embedded
          onClose={closeAssistant}
          getPageContext={() => resolvePageContext(location.pathname)}
          draft={assistantDraft}
          onDraftConsumed={() => setAssistantDraft(null)}
        />
      )}

      {assistantNotice && !assistantOpen && (
        <div className="app-toast" role="status" aria-live="polite">
          <button className="app-toast-main" onClick={() => { setAssistantNotice(null); navigate('/assistant') }}>
            <span className="app-toast-icon"><Sparkle size={16} /></span>
            <span>
              <strong>Respuesta lista</strong>
              <small>{assistantNotice.content.replace(/[#*`>_]/g, '').slice(0, 180)}</small>
            </span>
          </button>
          <button className="app-toast-close" onClick={() => setAssistantNotice(null)} aria-label="Cerrar aviso">
            <X size={14} />
          </button>
        </div>
      )}

      {showNew && (
        <NewProjectModal
          onClose={() => setShowNew(false)}
          onCreated={async (project) => {
            setShowNew(false)
            await load()
            navigate(`/projects/${project.id}`)
          }}
        />
      )}
    </div>
  )
}

function NewProjectModal({
  onClose,
  onCreated,
}: {
  onClose: () => void
  onCreated: (project: Project) => void
}) {
  const [name, setName] = useState('')
  const [path, setPath] = useState('')
  const [description, setDescription] = useState('')
  const [busy, setBusy] = useState(false)
  const [analyzing, setAnalyzing] = useState(false)
  const [analysisDetail, setAnalysisDetail] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [known, setKnown] = useState<OpenCodeProject[]>([])
  const descriptionLength = [...description].length
  const tooLong = descriptionLength > 2000

  const briefDetail = (brief: ProjectBrief) => {
    const parts = [...(brief.stack ?? []), ...(brief.key_dirs ?? []).slice(0, 4)]
    return parts.length > 0 ? `Detectado: ${parts.join(' · ')}` : null
  }

  const analyzePath = async (value = path) => {
    const folder = value.trim()
    if (!folder || analyzing) return
    setAnalyzing(true)
    setError(null)
    setAnalysisDetail(null)
    try {
      const brief = await api.analyzeProjectPath(folder)
      if (!name.trim() && brief.name) setName(brief.name)
      if (description.trim() && !window.confirm('¿Reemplazar el objetivo actual con el análisis de la carpeta?')) {
        setAnalysisDetail(briefDetail(brief))
        return
      }
      setDescription(brief.description)
      setAnalysisDetail(briefDetail(brief))
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setAnalyzing(false)
    }
  }

  useEffect(() => {
    void api.opencodeProjects()
      .then((result) => setKnown(result.data.filter((p) => p.readable)))
      .catch(() => undefined)
  }, [])

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    setError(null)
    if (tooLong) {
      setError('El objetivo supera 2.000 caracteres. Resumilo antes de crear el proyecto.')
      return
    }
    setBusy(true)
    try {
      const project = await api.createProject({ name, path, description })
      onCreated(project)
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title="Nuevo proyecto" onClose={onClose}>
      <form className="form" onSubmit={submit}>
        <label>
          Nombre
          <input value={name} onChange={(e) => setName(e.target.value)} autoFocus placeholder="ERP Strix" />
        </label>
        {known.length > 0 && (
          <label>
            Proyectos abiertos en opencode
            <select value="" onChange={(e) => {
              const value = e.target.value
              if (!value) return
              setPath(value)
              void analyzePath(value)
            }}>
              <option value="">Elegir una ruta existente…</option>
              {known.map((p) => (
                <option key={p.path} value={p.path}>{p.path}</option>
              ))}
            </select>
          </label>
        )}
        <label>
          Ruta del proyecto
          <input value={path} onChange={(e) => setPath(e.target.value)} placeholder="~/dev/strix" />
        </label>
        <div className="head-actions">
          <button type="button" className="btn btn-ghost" disabled={!path.trim() || analyzing} onClick={() => void analyzePath()}>
            {analyzing ? 'Analizando…' : 'Analizar carpeta'}
          </button>
          {analysisDetail && <span className="hint">{analysisDetail}</span>}
        </div>
        <label>
          Objetivo / brief
          <textarea
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            rows={6}
            maxLength={2000}
            placeholder="Qué es, stack, repos/rutas clave, cómo correr/tests y reglas no obvias"
          />
        </label>
        <div className="field-note">
          <span className={tooLong ? 'danger' : 'hint'}>{descriptionLength}/2000 caracteres</span>
        </div>
        <p className="hint">
          <strong>Analizar carpeta</strong> lee README/AGENTS y manifiestos (sin .env ni secretos)
          y arma un brief corto. Después podés editarlo.
        </p>
        {error && <div className="error-box" role="alert">{error}</div>}
        <div className="form-actions">
          <button type="button" className="btn" onClick={onClose}>
            Cancelar
          </button>
          <button type="submit" className="btn btn-accent" disabled={busy || tooLong || !name || !path}>
            {busy ? 'Creando…' : 'Crear proyecto'}
          </button>
        </div>
      </form>
    </Modal>
  )
}
