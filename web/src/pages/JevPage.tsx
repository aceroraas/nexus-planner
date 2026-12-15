import { useCallback, useEffect, useState } from 'react'
import { ArrowsClockwise, Brain, Key, Trash } from '@phosphor-icons/react'
import { api } from '../api'
import { friendlyError } from '../errors'
import { Modal, Spinner } from '../components/Ui'
import type { JevState } from '../types'

export function JevPage() {
  const [state, setState] = useState<JevState | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [formOpen, setFormOpen] = useState(false)
  const [apiKey, setApiKey] = useState('')
  const [formError, setFormError] = useState<string | null>(null)
  const [busy, setBusy] = useState<'activate' | 'test' | 'remove' | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const next = await api.jevStatus()
      setState(next)
      setLoadError(null)
    } catch (err) {
      setLoadError(friendlyError(err))
    } finally {
      setLoading(false)
    }
  }, [])
  useEffect(() => { void load() }, [load])

  const openForm = () => {
    setApiKey('')
    setFormError(null)
    setFormOpen(true)
  }

  const activate = async (event: React.FormEvent) => {
    event.preventDefault()
    const key = apiKey.trim()
    if (!key || busy) return
    setBusy('activate')
    setFormError(null)
    setNotice(null)
    try {
      const next = await api.activateJev({ provider: 'openrouter', api_key: key })
      setState(next)
      setFormOpen(false)
      setApiKey('')
      setNotice(`Decisiones con Jev activadas · OpenRouter respondió en ${next.latency_ms} ms.`)
    } catch (err) {
      setFormError(friendlyError(err))
    } finally {
      setBusy(null)
    }
  }

  const testConnection = async () => {
    if (busy) return
    setBusy('test')
    setLoadError(null)
    setNotice(null)
    try {
      const next = await api.testJev()
      setState(next)
      if (next.status === 'ok') {
        setNotice(`Conexión OK · ${next.status_message} · ${next.latency_ms} ms.`)
      }
    } catch (err) {
      setLoadError(friendlyError(err))
    } finally {
      setBusy(null)
    }
  }

  const removeKey = async () => {
    if (busy) return
    if (!window.confirm('¿Quitar la API key de OpenRouter y desactivar Decisiones con Jev? El comportamiento vuelve a ser el de siempre.')) return
    setBusy('remove')
    setLoadError(null)
    setNotice(null)
    try {
      await api.removeJev()
      await load()
      setNotice('Decisiones con Jev desactivadas. La key se borró del daemon.')
    } catch (err) {
      setLoadError(friendlyError(err))
    } finally {
      setBusy(null)
    }
  }

  const configured = Boolean(state?.key_set)
  const ok = configured && state?.status === 'ok' && state?.activated

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <span className="eyebrow"><Brain size={14} /> Jev Ready</span>
          <h1>Decisiones con Jev</h1>
          <p className="muted">
            Jev juzga con una probabilidad y el código actúa según esa probabilidad. Es una capacidad detectada, no una dependencia:
            sin key, Nexus funciona exactamente igual que hoy.
          </p>
        </div>
        <div className="head-actions">
          <button className="btn btn-ghost" onClick={() => void load()} disabled={loading || busy !== null}>
            <ArrowsClockwise size={15} /> Refrescar
          </button>
        </div>
      </header>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h2>Conexión</h2>
            <p>Proveedor único por ahora: OpenRouter. La key se prueba antes de guardarse y se cifra en el daemon.</p>
          </div>
        </div>

        {loadError && (
          <div className="error-box" role="alert">
            {loadError}
            <button className="btn btn-ghost" onClick={() => void load()}>Reintentar</button>
          </div>
        )}
        {notice && <div className="jev-notice" role="status">{notice}</div>}

        {loading && !state ? (
          <Spinner label="Consultando estado de Jev…" />
        ) : loadError && !state ? null : !configured ? (
          <div className="empty compact jev-empty">
            <div className="empty-orb"><Brain size={24} /></div>
            <h3>Jev no configurado</h3>
            <p>
              Sin API key de OpenRouter esta capacidad queda apagada: no hay errores, no hay toggles rotos y no se paga latencia.
              Al activar, Nexus pide credenciales, prueba la conexión con una llamada mínima y solo guarda si responde bien.
            </p>
            <div className="head-actions">
              <button className="btn btn-accent" onClick={openForm}>
                <Key size={15} /> Activar Decisiones con Jev
              </button>
            </div>
          </div>
        ) : (
          <div className={`channel-row jev-status-row ${ok ? 'is-ok' : 'is-bad'}`}>
            <span className={`dot ${ok ? 'dot-on' : 'dot-off'}`} />
            <div className="channel-main">
              <div className="channel-title">
                <strong>{state?.status_message}</strong>
                <span className={`mini-badge ${ok ? 'jev-active' : 'jev-inactive'}`}>{ok ? 'activado' : 'revisar'}</span>
              </div>
              <small>{state?.provider_label} · modelo {state?.model} · umbral {state?.threshold?.toFixed(2)}</small>
              <small>API key cifrada: •••••••••• (no se devuelve por API){ok ? ` · latencia ${state?.latency_ms} ms` : ''}</small>
              {state?.last_check_at && <small>Última prueba: {new Date(state.last_check_at).toLocaleString('es')}</small>}
              {state?.breaker_open && <small className="danger">Circuit breaker abierto: llamadas automáticas en pausa{state.breaker_until ? ` hasta ${new Date(state.breaker_until).toLocaleTimeString('es')}` : ''}.</small>}
            </div>
            <div className="channel-actions">
              <button className="btn btn-ghost btn-sm" disabled={busy !== null} onClick={() => void testConnection()}>
                {busy === 'test' ? 'Probando…' : 'Probar conexión'}
              </button>
              <button className="btn btn-ghost btn-sm" disabled={busy !== null} onClick={openForm}>
                Cambiar key
              </button>
              <button
                className="icon-btn danger"
                disabled={busy !== null}
                aria-label="Quitar key de OpenRouter"
                title="Quitar key y desactivar"
                onClick={() => void removeKey()}
              >
                <Trash size={15} aria-hidden="true" />
              </button>
            </div>
          </div>
        )}
      </section>

      <section className="panel jev-info">
        <h2>Cómo se comporta</h2>
        <ul className="jev-facts">
          <li>Al activar se pide la <strong>API key de OpenRouter</strong>; si la prueba falla, no se guarda nada.</li>
          <li>La detección se cachea: se prueba al guardar la key, al arrancar el daemon y cuando una llamada real falla. No en cada run.</li>
          <li>La key se guarda cifrada con AES-256-GCM y nunca se muestra de vuelta.</li>
          <li>Umbral de decisión por defecto: <strong>{state?.threshold?.toFixed(2) ?? '0.90'}</strong>. En la próxima entrega se activa por proyecto en modo sombra.</li>
        </ul>
      </section>

      {formOpen && (
        <Modal
          title={configured ? 'Cambiar key de OpenRouter' : 'Activar Decisiones con Jev'}
          onClose={() => { if (busy !== 'activate') setFormOpen(false) }}
        >
          <form className="form" onSubmit={activate} autoComplete="off" data-form-type="other">
            <div className="form-row two">
              <label>
                Proveedor
                <input value="OpenRouter" readOnly aria-readonly="true" />
              </label>
              <label>
                API key de OpenRouter
                <input
                  type="password"
                  name="nexus-jev-api-key"
                  value={apiKey}
                  onChange={(event) => setApiKey(event.target.value)}
                  placeholder="sk-or-…"
                  autoFocus
                  autoComplete="new-password"
                  data-form-type="other"
                  data-lpignore="true"
                  data-1p-ignore="true"
                  spellCheck={false}
                />
              </label>
            </div>
            <p className="hint">
              La key se prueba contra OpenRouter con una llamada mínima de juicio. Solo si responde bien se cifra y queda guardada como
              Decisiones con Jev activadas. Podés crear una key en <a href="https://openrouter.ai/keys" target="_blank" rel="noreferrer">openrouter.ai/keys</a>.
            </p>
            {formError && <div className="error-box" role="alert">{formError}</div>}
            <div className="form-actions">
              <button type="button" className="btn btn-ghost" disabled={busy === 'activate'} onClick={() => setFormOpen(false)}>
                Cancelar
              </button>
              <button className="btn btn-accent" disabled={!apiKey.trim() || busy === 'activate'}>
                {busy === 'activate' ? 'Probando conexión…' : 'Probar conexión y activar'}
              </button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  )
}
