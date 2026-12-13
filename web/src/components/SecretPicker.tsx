import type { SecretMeta } from '../types'

export function SecretPicker({
  catalog,
  selected,
  onChange,
}: {
  catalog: SecretMeta[]
  selected: string[]
  onChange: (next: string[]) => void
}) {
  const toggle = (name: string) => {
    onChange(selected.includes(name) ? selected.filter((item) => item !== name) : [...selected, name])
  }
  return (
    <div className="secret-picker">
      {catalog.length === 0 ? (
        <span className="muted">No hay secretos en el proyecto. Creálos en la pestaña Secretos.</span>
      ) : (
        <div className="secret-options">
          {catalog.map((secret) => (
            <label key={secret.id} className={`secret-option ${selected.includes(secret.name) ? 'active' : ''}`}>
              <input
                type="checkbox"
                checked={selected.includes(secret.name)}
                onChange={() => toggle(secret.name)}
              />
              <span>
                <strong>{secret.name}</strong>
                <small>{secret.scope === 'global' ? 'global' : 'proyecto'}</small>
              </span>
            </label>
          ))}
        </div>
      )}
      {selected.length > 0 && (
        <div className="skill-selected">
          {selected.map((name) => (
            <button key={name} type="button" className="skill-chip" onClick={() => toggle(name)} aria-label={`Quitar el secreto ${name}`}>
              {name} <span aria-hidden="true">×</span>
            </button>
          ))}
        </div>
      )}
    </div>
  )
}
