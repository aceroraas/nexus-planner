import { useEffect, useState } from 'react'
import { ArrowsClockwise, MagnifyingGlass, Sparkle, Stack, X } from '@phosphor-icons/react'
import { api } from '../api'
import { askAssistant } from '../assistantBus'
import { friendlyError } from '../errors'
import { Spinner } from '../components/Ui'
import type { Project, SkillInfo } from '../types'

export function SkillsPage({ projects }: { projects: Project[] }) {
  const [skills, setSkills] = useState<SkillInfo[]>([])
  const [projectId, setProjectId] = useState('')
  const [search, setSearch] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const load = async () => {
    setLoading(true)
    setError(null)
    try {
      const result = projectId ? await api.skills(projectId) : await api.globalSkills()
      setSkills(result.data)
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => { void load() }, [projectId])

  const project = projects.find((item) => item.id === projectId)
  const projectPath = project?.path ?? ''
  const filtered = skills.filter((skill) => {
    const query = search.trim().toLowerCase()
    if (!query) return true
    return `${skill.name} ${skill.description} ${skill.path}`.toLowerCase().includes(query)
  })

  const addPrompt = () => askAssistant(
    `Quiero agregar o actualizar una skill${project ? ` en el proyecto ${project.name}` : ''}. Antes de crearla, buscá en las skills existentes y usá la skill find-skills si está disponible para no duplicar. Preguntame nombre, descripción, instrucciones y en qué proyecto va; si ya existe, proponé update_skill.`,
  )
  const searchPrompt = () => askAssistant(
    `Buscá en las skills existentes (globales y de proyectos) una que sirva para: ${search.trim() || 'lo que necesito'}. Usá find-skills si está disponible. Decime nombre, path y descripción; no dupliques.`,
  )

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <span className="eyebrow"><Stack size={14} /> global</span>
          <h1>Skills</h1>
          <p className="muted">Catálogo de opencode. El asistente busca, crea y actualiza sin duplicar.</p>
        </div>
        <div className="head-actions">
          <button className="btn btn-accent" onClick={addPrompt}><Sparkle size={15} /> Agregar con IA</button>
          <button className="btn btn-ghost" onClick={searchPrompt}><MagnifyingGlass size={15} /> Buscar con IA</button>
          <button className="btn btn-ghost" onClick={() => void load()} disabled={loading}>
            <ArrowsClockwise size={15} /> Refrescar
          </button>
        </div>
      </header>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h2>Catálogo</h2>
            <p>Elegí global o un proyecto. Antes de crear una skill, el asistente busca acá y en <code>find-skills</code>.</p>
          </div>
          <span className="muted">{filtered.length} de {skills.length}</span>
        </div>
        <div className="skill-filters">
          <div className="form skill-filter-grid">
            <label>
              Alcance
              <select value={projectId} onChange={(e) => setProjectId(e.target.value)}>
                <option value="">Global</option>
                {projects.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
              </select>
            </label>
            <label>
              Buscar
              <span className="input-with-icon">
                <MagnifyingGlass size={14} />
                <input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="nombre, descripción o path" />
                {search && (
                  <button type="button" className="icon-btn input-clear" aria-label="Limpiar búsqueda" onClick={() => setSearch('')}>
                    <X size={12} />
                  </button>
                )}
              </span>
            </label>
          </div>
        </div>
        {error && <div className="error-box" role="alert">{error}</div>}
        {loading ? (
          <Spinner label="Consultando skills…" />
        ) : (
          <div className="channel-list">
            {filtered.length === 0 && (
              <div className="empty compact">
                <div className="empty-orb"><Stack size={24} /></div>
                <h3>No hay skills para este filtro</h3>
                <p>Probá otro término o pedile al asistente que busque con <code>find-skills</code>.</p>
                <div className="head-actions">
                  <button className="btn btn-accent" onClick={addPrompt}><Sparkle size={15} /> Agregar con IA</button>
                  <button className="btn btn-ghost" onClick={searchPrompt}><MagnifyingGlass size={15} /> Buscar con IA</button>
                </div>
              </div>
            )}
            {filtered.map((skill) => {
              const global = !projectPath || !skill.path.startsWith(projectPath)
              return (
                <div key={skill.id || skill.path} className="channel-row skill-row">
                  <span className="skill-icon"><Stack size={15} /></span>
                  <div className="channel-main">
                    <div className="channel-title">
                      <strong>{skill.name}</strong>
                      <span className="mcp-kind">{global ? 'global' : 'proyecto'}</span>
                    </div>
                    <small className="skill-desc">{skill.description || 'Sin descripción.'}</small>
                    <code className="skill-path" title={skill.path}>{skill.path}</code>
                  </div>
                </div>
              )
            })}
          </div>
        )}
        <p className="hint">
          El asistente usa <code>find-skills</code> cuando está disponible y consulta este catálogo antes de crear.
          Si la skill ya existe, debe proponer <code>update_skill</code>.
        </p>
      </section>
    </div>
  )
}
