import { useCallback, useEffect, useState } from 'react'
import { Key, Trash } from '@phosphor-icons/react'
import { SecretNameField } from '../components/SecretNameField'
import { GLOBAL_SECRET_PREFIX, secretSuffixForSubmit } from '../secrets'
import { api } from '../api'
import { friendlyError } from '../errors'
import { Spinner } from '../components/Ui'
import type { SecretMeta } from '../types'

export function SecretsPage() {
  const [secrets, setSecrets] = useState<SecretMeta[]>([])
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [name, setName] = useState('')
  const [value, setValue] = useState('')
  const [busy, setBusy] = useState(false)
  const [removing, setRemoving] = useState<string | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const result = await api.globalSecrets()
      setSecrets(result.data)
      setLoadError(null)
    } catch (err) {
      setLoadError(friendlyError(err))
    } finally {
      setLoading(false)
    }
  }, [])
  useEffect(() => { void load() }, [load])

  const suffix = secretSuffixForSubmit(name)

  const add = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!suffix || busy) return
    setBusy(true)
    setError(null)
    try {
      const created = await api.setGlobalSecret({ name: `${GLOBAL_SECRET_PREFIX}${suffix}`, value })
      setSecrets((prev) => [...prev.filter((secret) => secret.id !== created.id), created])
      setName('')
      setValue('')
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setBusy(false)
    }
  }

  const remove = async (secret: SecretMeta) => {
    if (removing) return
    if (!window.confirm(`¿Borrar el secreto global ${secret.name}?`)) return
    setRemoving(secret.id)
    setError(null)
    try {
      await api.deleteSecret(secret.id)
      setSecrets((prev) => prev.filter((item) => item.id !== secret.id))
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setRemoving(null)
    }
  }

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <span className="eyebrow"><Key size={14} /> global</span>
          <h1>Secretos globales</h1>
          <p className="muted">Se definen una vez y cualquier proyecto los puede usar como <code>NEXUS_*</code>.</p>
        </div>
      </header>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h2>Globales</h2>
            <p><code>NEXUS_GLOBAL_DEPLOY_TOKEN</code> se expone al proyecto como <code>NEXUS_DEPLOY_TOKEN</code>. Un secreto de proyecto con ese nombre lo pisa.</p>
          </div>
        </div>
        {loadError && (
          <div className="error-box" role="alert">
            {loadError}
            <button className="btn btn-ghost" onClick={() => void load()}>Reintentar</button>
          </div>
        )}
        {loading ? (
          <Spinner label="Cargando secretos…" />
        ) : (
          <div className="channel-list">
            {secrets.length === 0 && !loadError && <p className="muted">No hay secretos globales.</p>}
            {secrets.map((secret) => (
              <div key={secret.id} className="channel-row">
                <span className="secret-icon"><Key size={15} /></span>
                <div>
                  <strong>{secret.name}</strong>
                  <small>global · valor oculto</small>
                </div>
                <button className="icon-btn danger" disabled={removing === secret.id} aria-label={`Borrar el secreto global ${secret.name}`} onClick={() => void remove(secret)}><Trash size={15} aria-hidden="true" /></button>
              </div>
            ))}
          </div>
        )}
        <form className="form channel-form" onSubmit={add} autoComplete="off" data-form-type="other">
          <div className="form-row two">
            <SecretNameField
              label="Nombre global"
              prefix={GLOBAL_SECRET_PREFIX}
              value={name}
              onChange={setName}
            />
            <label>
              Valor
              <input
                type="password"
                name="nexus-global-secret-value"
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
              {busy ? 'Guardando…' : 'Guardar global'}
            </button>
          </div>
          <p className="hint">El prefijo <code>NEXUS_GLOBAL_</code> se agrega solo. Solo A-Z, 0-9 y <code>_</code>; espacios, guiones y puntos pasan a <code>_</code>. Los valores se cifran con AES-256-GCM; Nexus no los devuelve por API.</p>
        </form>
      </section>
    </div>
  )
}
