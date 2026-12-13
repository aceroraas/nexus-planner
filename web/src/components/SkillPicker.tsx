import { useState } from 'react'
import type { SkillInfo } from '../types'

export function SkillPicker({
  catalog,
  selected,
  onChange,
  hint = 'Sin skills. opencode puede usar las suyas igual.',
}: {
  catalog: SkillInfo[]
  selected: string[]
  onChange: (next: string[]) => void
  hint?: string
}) {
  const [query, setQuery] = useState('')
  const [open, setOpen] = useState(false)
  const filtered = catalog
    .filter((skill) =>
      !query ||
      skill.id.toLowerCase().includes(query.toLowerCase()) ||
      skill.name.toLowerCase().includes(query.toLowerCase()) ||
      skill.description.toLowerCase().includes(query.toLowerCase()),
    )
    .slice(0, 60)
  const toggle = (id: string) => {
    onChange(selected.includes(id) ? selected.filter((item) => item !== id) : [...selected, id])
  }
  return (
    <div className="skill-picker">
      <div className="skill-selected">
        {selected.length === 0 && <span className="muted">{hint}</span>}
        {selected.map((id) => (
          <button key={id} type="button" className="skill-chip" onClick={() => toggle(id)} aria-label={`Quitar la skill ${id}`}>
            {id} <span aria-hidden="true">×</span>
          </button>
        ))}
        <button type="button" className="btn btn-ghost skill-toggle" onClick={() => setOpen((v) => !v)}>
          {open ? 'Cerrar catálogo' : `Elegir skills (${catalog.length})`}
        </button>
      </div>
      {open && (
        <div className="skill-catalog">
          <input autoFocus value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Buscar skill…" aria-label="Buscar skill" />
          <div className="skill-list">
            {filtered.map((skill) => (
              <label key={skill.id} className={`skill-option ${selected.includes(skill.id) ? 'active' : ''}`}>
                <input type="checkbox" checked={selected.includes(skill.id)} onChange={() => toggle(skill.id)} />
                <span>
                  <strong>{skill.id}</strong>
                  <small>{skill.description.slice(0, 110)}</small>
                </span>
              </label>
            ))}
            {filtered.length === 0 && <p className="muted">No hay skills con ese filtro.</p>}
          </div>
        </div>
      )}
    </div>
  )
}
