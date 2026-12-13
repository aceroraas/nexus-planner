import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import {
  ArrowRight,
  ArrowSquareOut,
  ArrowsClockwise,
  Check,
  Copy,
  FolderOpen,
  Plus,
  Sparkle,
  Terminal,
} from '@phosphor-icons/react'
import { api } from '../api'
import { friendlyError } from '../errors'
import { Spinner } from '../components/Ui'
import type { OpencodeStatus, OpencodeUpdate, Project } from '../types'

export function HomePage({
  projects,
  status,
  statusLoaded,
  statusError,
  loading,
  error,
  onRetry,
  onNew,
}: {
  projects: Project[]
  status: OpencodeStatus | null
  statusLoaded: boolean
  statusError: boolean
  loading: boolean
  error: string | null
  onRetry: () => void
  onNew: () => void
}) {
  const [update, setUpdate] = useState<OpencodeUpdate | null>(null)
  const [updateError, setUpdateError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [copied, setCopied] = useState(false)
  const [upgradeDetail, setUpgradeDetail] = useState<string | null>(null)

  const check = () => {
    void api.opencodeUpdate()
      .then((next) => { setUpdate(next); setUpdateError(null) })
      .catch((err) => setUpdateError(friendlyError(err)))
  }

  useEffect(() => {
    check()
  }, [])

  const upgrade = async () => {
    if (busy) return
    if (!window.confirm('¿Actualizar opencode ahora? Después hay que reiniciar Nexus.')) return
    setBusy(true)
    setUpgradeDetail(null)
    try {
      const result = await api.upgradeOpencode()
      setUpgradeDetail(result.detail || result.error || '')
      check()
      if (result.ok) window.setTimeout(() => window.location.reload(), 2500)
    } catch (err) {
      setUpgradeDetail(friendlyError(err))
    } finally {
      setBusy(false)
    }
  }

  const openUI = async () => {
    try {
      const result = await api.opencodePair()
      window.open(result.url, '_blank', 'noopener')
    } catch (err) {
      setUpgradeDetail(friendlyError(err))
    }
  }

  const copyCLI = async () => {
    if (!status?.url) return
    try {
      await navigator.clipboard.writeText(`opencode --server ${status.url}`)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1600)
    } catch (err) {
      setUpgradeDetail(friendlyError(err))
    }
  }

  return (
    <div className="page home">
      <header className="page-head">
        <div>
          <span className="eyebrow">nexus</span>
          <h1>Proyectos</h1>
          <p className="muted">Proyectos, planes y runs reales sobre opencode.</p>
        </div>
        <div className="head-actions">
          <Link className="btn btn-ghost" to="/assistant"><Sparkle size={15} /> Asistente</Link>
          <button className="btn btn-accent" onClick={onNew}><Plus size={15} weight="bold" /> Nuevo proyecto</button>
        </div>
      </header>

      <section className={`opencode-card ${statusLoaded && !statusError && status?.running ? 'online' : 'offline'}`}>
        <div className="opencode-main">
          <span className={`dot ${statusLoaded && !statusError && status?.running ? 'dot-on' : 'dot-off'}`} />
          <div>
            <strong>
              {!statusLoaded ? 'opencode…' : statusError ? 'opencode sin conexión' : `opencode ${status?.version ?? 'offline'}`}
            </strong>
            <small>
              {!statusLoaded
                ? 'consultando estado…'
                : statusError
                  ? 'sin respuesta del daemon; reintentando…'
                  : status?.running
                    ? status.url
                    : status?.error ?? 'no disponible'}
            </small>
          </div>
        </div>
        <div className="opencode-meta">
          {update?.latest && (
            <span className={update.update_available ? 'update-available' : 'update-current'}>
              {update.update_available ? `nueva ${update.latest}` : `última ${update.latest}`}
            </span>
          )}
          {update?.error && <span className="muted">update check: {update.error}</span>}
          {updateError && <span className="muted">update check: {updateError}</span>}
        </div>
        <div className="opencode-actions">
          {status?.running && (
            <button className="btn btn-ghost" onClick={() => void openUI()}>
              <ArrowSquareOut size={14} /> Abrir UI
            </button>
          )}
          <button className="btn btn-ghost" onClick={() => void copyCLI()} disabled={!status?.url}>
            {copied ? <Check size={14} /> : <Copy size={14} />} {copied ? 'Copiado' : 'CLI'}
          </button>
          {update?.update_available && (
            <button className="btn btn-ghost" onClick={() => void upgrade()} disabled={busy}>
              <ArrowsClockwise size={14} /> {busy ? 'Actualizando…' : 'Actualizar'}
            </button>
          )}
          {update?.url && (
            <a className="btn btn-ghost" href={update.url} target="_blank" rel="noreferrer">
              <Terminal size={14} /> changelog
            </a>
          )}
        </div>
      </section>
      {upgradeDetail && <pre className="code-block">{upgradeDetail}</pre>}

      <section className="section">
        <div className="section-head">
          <h2>Proyectos</h2>
          <span className="muted">
            {loading ? 'Cargando…' : error ? '—' : `${projects.length} ${projects.length === 1 ? 'proyecto' : 'proyectos'}`}
          </span>
        </div>
        {loading ? (
          <div className="panel">
            <Spinner label="Cargando proyectos…" />
          </div>
        ) : error ? (
          <div className="empty">
            <div className="empty-orb"><FolderOpen size={28} /></div>
            <h3>No pude cargar los proyectos</h3>
            <p>{error}</p>
            <button className="btn btn-accent" onClick={onRetry}>Reintentar</button>
          </div>
        ) : projects.length === 0 ? (
          <div className="empty">
            <div className="empty-orb"><FolderOpen size={28} /></div>
            <h3>No hay proyectos</h3>
            <p>Elegí una ruta de opencode o escribí una nueva.</p>
            <button className="btn btn-accent" onClick={onNew}><Plus size={16} /> Crear proyecto</button>
          </div>
        ) : (
          <div className="project-grid">
            {projects.map((project) => (
              <Link key={project.id} to={`/projects/${project.id}`} className="project-card">
                <span className="project-icon"><FolderOpen size={22} /></span>
                <div>
                  <h3>{project.name}</h3>
                  <p>{project.description || 'Sin descripción.'}</p>
                  <code>{project.path}</code>
                </div>
                <ArrowRight className="project-arrow" size={18} />
              </Link>
            ))}
          </div>
        )}
      </section>
    </div>
  )
}
