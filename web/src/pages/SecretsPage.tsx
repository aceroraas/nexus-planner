import { useEffect, useState } from 'react'
import { Key, Trash } from '@phosphor-icons/react'
import { SecretNameField } from '../components/SecretNameField'
import { GLOBAL_SECRET_PREFIX, secretSuffixForSubmit } from '../secrets'
import { api } from '../api'
import type { SecretMeta } from '../types'

export function SecretsPage() {
  const [secrets, setSecrets] = useState<SecretMeta[]>([])
  const [name, setName] = useState('')
  const [value, setValue] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const load = () => {
    void api.globalSecrets().then((r) => setSecrets(r.data)).catch((err) => setError((err as Error).message))
  }
  useEffect(load, [])

  const suffix = secretSuffixForSubmit(name)

  const add = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!suffix) return
    setBusy(true)
    setError(null)
    try {
      await api.setGlobalSecret({ name: `${GLOBAL_SECRET_PREFIX}${suffix}`, value })
      setName('')
      setValue('')
      load()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const remove = async (secret: SecretMeta) => {
    if (!window.confirm(`¿Borrar el secreto global ${secret.name}?`)) return
    await api.deleteSecret(secret.id)
    load()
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
        <div className="channel-list">
          {secrets.length === 0 && <p className="muted">No hay secretos globales.</p>}
          {secrets.map((secret) => (
            <div key={secret.id} className="channel-row">
              <span className="secret-icon"><Key size={15} /></span>
              <div>
                <strong>{secret.name}</strong>
                <small>global · valor oculto</small>
              </div>
              <button className="icon-btn danger" onClick={() => void remove(secret)}><Trash size={15} /></button>
            </div>
          ))}
        </div>
        <form className="form channel-form" onSubmit={add}>
          <div className="form-row two">
            <SecretNameField
              label="Nombre global"
              prefix={GLOBAL_SECRET_PREFIX}
              value={name}
              onChange={setName}
            />
            <label>
              Valor
              <input type="password" value={value} onChange={(e) => setValue(e.target.value)} placeholder="Nunca se muestra de vuelta" />
            </label>
          </div>
          {error && <div className="error-box">{error}</div>}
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
