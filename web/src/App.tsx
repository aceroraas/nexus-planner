import { useEffect, useRef, useState } from 'react'
import { NavLink, Route, Routes, useNavigate } from 'react-router-dom'
import { ChatCircleDots, FolderPlus, Hexagon, Key, Plugs, Plus, Sparkle } from '@phosphor-icons/react'
import { api } from './api'
import type { OpenCodeProject, OpencodeStatus, Project } from './types'
import { Modal } from './components/Ui'
import { HomePage } from './pages/HomePage'
import { ProjectPage } from './pages/ProjectPage'
import { PlanPage } from './pages/PlanPage'
import { RunPage } from './pages/RunPage'
import { ChannelsPage } from './pages/ChannelsPage'
import { SecretsPage } from './pages/SecretsPage'
import { MCPPage } from './pages/MCPPage'
import { AssistantPage } from './pages/AssistantPage'

export function App() {
  const [projects, setProjects] = useState<Project[]>([])
  const [status, setStatus] = useState<OpencodeStatus | null>(null)
  const [loaded, setLoaded] = useState(false)
  const bootstrapped = useRef(false)
  const [showNew, setShowNew] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const navigate = useNavigate()

  const load = async () => {
    try {
      const [list, oc] = await Promise.all([api.projects(), api.status()])
      setProjects(list.data)
      setStatus(oc)
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setLoaded(true)
    }
  }

  useEffect(() => {
    void load()
    const timer = window.setInterval(() => {
      void api.status().then(setStatus).catch(() => undefined)
    }, 5000)
    return () => window.clearInterval(timer)
  }, [])

  // The first visit lands on the assistant so the tour explains the product.
  useEffect(() => {
    if (!loaded || bootstrapped.current) return
    bootstrapped.current = true
    if (projects.length === 0 && window.location.pathname === '/') {
      navigate('/assistant', { replace: true })
    }
  }, [loaded, projects.length, navigate])

  return (
    <div className="shell">
      <aside className="sidebar">
        <div className="brand" onClick={() => navigate('/')}>
          <span className="brand-mark">
            <Hexagon size={22} weight="fill" />
          </span>
          <span>
            <strong>Nexus</strong>
            <small>planner</small>
          </span>
        </div>

        <button className="btn btn-accent btn-block" onClick={() => setShowNew(true)}>
          <Plus size={16} weight="bold" /> Proyecto
        </button>
        <NavLink to="/assistant" className={({ isActive }) => `side-link ${isActive ? 'active' : ''}`}>
          <Sparkle size={16} /> Asistente
        </NavLink>
        <NavLink to="/channels" className={({ isActive }) => `side-link ${isActive ? 'active' : ''}`}>
          <ChatCircleDots size={16} /> Telegram
        </NavLink>
        <NavLink to="/secrets" className={({ isActive }) => `side-link ${isActive ? 'active' : ''}`}>
          <Key size={16} /> Secretos
        </NavLink>
        <NavLink to="/mcp" className={({ isActive }) => `side-link ${isActive ? 'active' : ''}`}>
          <Plugs size={16} /> MCP
        </NavLink>

        <div className="side-label">Carpetas</div>
        <nav className="project-nav">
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
          {projects.length === 0 && <p className="side-hint">Todavía no hay proyectos.</p>}
        </nav>

        <div className="side-foot">
          <span className={`dot ${status?.running ? 'dot-on' : 'dot-off'}`} />
          <div>
            <strong>{status?.running ? `opencode ${status.version}` : 'opencode offline'}</strong>
            <small>{status?.running ? status.url : status?.error ?? 'iniciando…'}</small>
          </div>
        </div>
      </aside>

      <main className="main">
        {error && <div className="error-box">{error}</div>}
        <Routes>
          <Route path="/" element={<HomePage projects={projects} status={status} onNew={() => setShowNew(true)} />} />
          <Route
            path="/projects/:id"
            element={<ProjectPage onProjectsChanged={load} />}
          />
          <Route path="/plans/:id" element={<PlanPage />} />
          <Route path="/runs/:id" element={<RunPage />} />
          <Route path="/assistant" element={<AssistantPage projects={projects} onNewProject={() => setShowNew(true)} />} />
          <Route path="/channels" element={<ChannelsPage />} />
          <Route path="/secrets" element={<SecretsPage />} />
          <Route path="/mcp" element={<MCPPage />} />
        </Routes>
      </main>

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
  const [error, setError] = useState<string | null>(null)
  const [known, setKnown] = useState<OpenCodeProject[]>([])

  useEffect(() => {
    void api.opencodeProjects()
      .then((result) => setKnown(result.data.filter((p) => p.readable)))
      .catch(() => undefined)
  }, [])

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      const project = await api.createProject({ name, path, description })
      onCreated(project)
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title="Nueva carpeta de trabajo" onClose={onClose}>
      <form className="form" onSubmit={submit}>
        <label>
          Nombre
          <input value={name} onChange={(e) => setName(e.target.value)} autoFocus placeholder="ERP Strix" />
        </label>
        {known.length > 0 && (
          <label>
            Carpetas abiertas en opencode
            <select value="" onChange={(e) => { if (e.target.value) setPath(e.target.value) }}>
              <option value="">Elegir una carpeta existente…</option>
              {known.map((p) => (
                <option key={p.path} value={p.path}>{p.path}</option>
              ))}
            </select>
          </label>
        )}
        <label>
          Carpeta
          <input value={path} onChange={(e) => setPath(e.target.value)} placeholder="~/dev/strix" />
        </label>
        <label>
          Objetivo
          <textarea
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            rows={3}
            placeholder="Qué se trabaja en esta carpeta"
          />
        </label>
        {error && <div className="error-box">{error}</div>}
        <div className="form-actions">
          <button type="button" className="btn" onClick={onClose}>
            Cancelar
          </button>
          <button type="submit" className="btn btn-accent" disabled={busy || !name || !path}>
            {busy ? 'Creando…' : 'Crear proyecto'}
          </button>
        </div>
      </form>
    </Modal>
  )
}
