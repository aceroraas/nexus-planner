import { useEffect, useState } from 'react'
import { ChatCircleDots, PaperPlaneTilt, Trash } from '@phosphor-icons/react'
import { api } from '../api'
import type { TelegramChannel } from '../types'

export function ChannelsPage() {
  const [channels, setChannels] = useState<TelegramChannel[]>([])
  const [name, setName] = useState('')
  const [token, setToken] = useState('')
  const [chatID, setChatID] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const load = () => {
    void api.telegramChannels().then((r) => setChannels(r.data)).catch((err) => setError((err as Error).message))
  }
  useEffect(load, [])

  const add = async (event: React.FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await api.createTelegramChannel({ name, token, chat_id: chatID })
      setName('')
      setToken('')
      setChatID('')
      load()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const toggle = async (channel: TelegramChannel) => {
    await api.updateTelegramChannel(channel.id, { enabled: !channel.enabled })
    load()
  }

  const remove = async (channel: TelegramChannel) => {
    if (!window.confirm(`¿Borrar el bot ${channel.name || channel.id}?`)) return
    await api.deleteTelegramChannel(channel.id)
    load()
  }

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <span className="eyebrow"><ChatCircleDots size={14} /> canal global</span>
          <h1>Telegram</h1>
          <p className="muted">Un bot global para hablar con el asistente sobre cualquier proyecto. No pertenece a una carpeta.</p>
        </div>
      </header>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h2>Bots</h2>
            <p>El primer <code>/start</code> vincula el chat. El asistente avisa de qué proyecto habla.</p>
          </div>
        </div>
        <div className="channel-list">
          {channels.length === 0 && <p className="muted">No hay bots conectados.</p>}
          {channels.map((channel) => (
            <div key={channel.id} className="channel-row">
              <span className={`dot ${channel.enabled ? 'dot-on' : 'dot-off'}`} />
              <div>
                <strong>{channel.name || 'Telegram'}</strong>
                <small>{channel.chat_id ? `chat ${channel.chat_id}` : 'esperando /start'} · token {channel.token_set ? 'configurado' : 'falta'}</small>
              </div>
              <button className="btn btn-ghost" onClick={() => void toggle(channel)}>{channel.enabled ? 'Pausar' : 'Activar'}</button>
              <button className="icon-btn danger" onClick={() => void remove(channel)}><Trash size={15} /></button>
            </div>
          ))}
        </div>

        <form className="form channel-form" onSubmit={add}>
          <div className="form-row">
            <label>
              Nombre
              <input value={name} onChange={(e) => setName(e.target.value)} placeholder="Asistente" />
            </label>
            <label>
              Bot token
              <input type="password" value={token} onChange={(e) => setToken(e.target.value)} placeholder="123456:ABC…" />
            </label>
            <label>
              Chat ID (opcional)
              <input value={chatID} onChange={(e) => setChatID(e.target.value)} placeholder="se vincula con /start" />
            </label>
          </div>
          {error && <div className="error-box">{error}</div>}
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
