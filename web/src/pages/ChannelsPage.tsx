import { useCallback, useEffect, useState } from 'react'
import { ChatCircleDots, PaperPlaneTilt, Trash } from '@phosphor-icons/react'
import { api } from '../api'
import { friendlyError } from '../errors'
import { Spinner } from '../components/Ui'
import type { TelegramChannel } from '../types'

export function ChannelsPage() {
  const [channels, setChannels] = useState<TelegramChannel[]>([])
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [name, setName] = useState('')
  const [token, setToken] = useState('')
  const [chatID, setChatID] = useState('')
  const [busy, setBusy] = useState(false)
  const [pending, setPending] = useState<string | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const result = await api.telegramChannels()
      setChannels(result.data)
      setLoadError(null)
    } catch (err) {
      setLoadError(friendlyError(err))
    } finally {
      setLoading(false)
    }
  }, [])
  useEffect(() => { void load() }, [load])

  const add = async (event: React.FormEvent) => {
    event.preventDefault()
    if (busy) return
    setBusy(true)
    setError(null)
    try {
      const created = await api.createTelegramChannel({ name, token, chat_id: chatID })
      setChannels((prev) => [...prev.filter((channel) => channel.id !== created.id), created])
      setName('')
      setToken('')
      setChatID('')
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setBusy(false)
    }
  }

  const toggle = async (channel: TelegramChannel) => {
    if (pending) return
    setPending(channel.id)
    setError(null)
    try {
      const updated = await api.updateTelegramChannel(channel.id, { enabled: !channel.enabled })
      setChannels((prev) => prev.map((item) => (item.id === updated.id ? updated : item)))
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setPending(null)
    }
  }

  const remove = async (channel: TelegramChannel) => {
    if (pending) return
    if (!window.confirm(`¿Borrar el bot ${channel.name || channel.id}?`)) return
    setPending(channel.id)
    setError(null)
    try {
      await api.deleteTelegramChannel(channel.id)
      setChannels((prev) => prev.filter((item) => item.id !== channel.id))
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setPending(null)
    }
  }

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <span className="eyebrow"><ChatCircleDots size={14} /> canal global</span>
          <h1>Telegram</h1>
          <p className="muted">Un bot global para hablar con el asistente sobre cualquier proyecto. No pertenece a un proyecto.</p>
        </div>
      </header>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h2>Bots</h2>
            <p>El primer <code>/start</code> vincula el chat. El asistente avisa de qué proyecto habla.</p>
          </div>
        </div>
        {loadError && (
          <div className="error-box" role="alert">
            {loadError}
            <button className="btn btn-ghost" onClick={() => void load()}>Reintentar</button>
          </div>
        )}
        {loading ? (
          <Spinner label="Cargando bots…" />
        ) : (
          <div className="channel-list">
            {channels.length === 0 && !loadError && <p className="muted">No hay bots conectados.</p>}
            {channels.map((channel) => (
              <div key={channel.id} className="channel-row">
                <span className={`dot ${channel.enabled ? 'dot-on' : 'dot-off'}`} />
                <div>
                  <strong>{channel.name || 'Telegram'}</strong>
                  <small>{channel.chat_id ? `chat ${channel.chat_id}` : 'esperando /start'} · token {channel.token_set ? 'configurado' : 'falta'}</small>
                </div>
                <button className="btn btn-ghost" disabled={pending === channel.id} aria-label={`${channel.enabled ? 'Pausar' : 'Activar'} el bot ${channel.name || channel.id}`} onClick={() => void toggle(channel)}>{channel.enabled ? 'Pausar' : 'Activar'}</button>
                <button className="icon-btn danger" disabled={pending === channel.id} aria-label={`Borrar el bot ${channel.name || channel.id}`} onClick={() => void remove(channel)}><Trash size={15} aria-hidden="true" /></button>
              </div>
            ))}
          </div>
        )}

        <form className="form channel-form" onSubmit={add} autoComplete="off" data-form-type="other">
          <div className="form-row">
            <label>
              Nombre
              <input
                name="nexus-telegram-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="Asistente"
                autoComplete="off"
                data-form-type="other"
              />
            </label>
            <label>
              Bot token
              <input
                type="password"
                name="nexus-telegram-token"
                value={token}
                onChange={(e) => setToken(e.target.value)}
                placeholder="123456:ABC…"
                autoComplete="new-password"
                data-form-type="other"
                data-lpignore="true"
                data-1p-ignore="true"
                spellCheck={false}
              />
            </label>
            <label>
              Chat ID (opcional)
              <input
                name="nexus-telegram-chat-id"
                value={chatID}
                onChange={(e) => setChatID(e.target.value)}
                placeholder="se vincula con /start"
                autoComplete="off"
                data-form-type="other"
              />
            </label>
          </div>
          {error && <div className="error-box" role="alert">{error}</div>}
          <div className="form-actions">
            <button className="btn btn-accent" disabled={busy || !token.trim()}>
              <PaperPlaneTilt size={15} /> {busy ? 'Conectando…' : 'Conectar bot'}
            </button>
          </div>
          <p className="hint">Creá el bot con @BotFather. El token se guarda localmente; Nexus no lo muestra de vuelta.</p>
        </form>
      </section>
    </div>
  )
}
