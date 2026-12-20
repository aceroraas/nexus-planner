import { useEffect, useRef, useState } from 'react'
import { ShieldWarning } from '@phosphor-icons/react'
import { api } from '../api'
import { friendlyError } from '../errors'
import type { PermissionRequest } from '../types'

export function AssistantPermissions({ active }: { active: boolean }) {
  const [items, setItems] = useState<PermissionRequest[]>([])
  const [error, setError] = useState<string | null>(null)
  const [replying, setReplying] = useState<string | null>(null)
  const epochRef = useRef(0)

  useEffect(() => {
    if (!active) {
      setItems([])
      return
    }
    let cancelled = false
    const tick = async () => {
      const epoch = epochRef.current
      try {
        const result = await api.globalAssistantPermissions()
        if (!cancelled && epochRef.current === epoch) {
          setItems(result.data)
          setError(null)
        }
      } catch (err) {
        if (!cancelled && epochRef.current === epoch) setError(friendlyError(err))
      }
    }
    void tick()
    const timer = window.setInterval(() => void tick(), 1500)
    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [active])

  const reply = async (request: PermissionRequest, decision: 'once' | 'always' | 'reject') => {
    if (replying) return
    epochRef.current += 1
    setReplying(request.id)
    setError(null)
    try {
      await api.replyGlobalAssistantPermission(request.id, decision)
      setItems((prev) => prev.filter((item) => item.id !== request.id))
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      epochRef.current += 1
      setReplying(null)
    }
  }

  if (!active || items.length === 0) return null

  return (
    <section className="panel permission-panel assistant-permissions">
      <div className="panel-head tight">
        <div>
          <h2><ShieldWarning size={16} /> Permiso del asistente</h2>
          <p>opencode espera tu decisión para seguir. La etiqueta determinística (allowlist / destructivo) funciona sin key y nunca aprueba sola. <strong>Permitir siempre</strong> queda guardado para el asistente global.</p>
        </div>
      </div>
      <div className="permission-list">
        {items.map((request) => (
          <div key={request.id} className="permission-card">
            <div>
              <strong>{request.action}</strong>
              {request.classification && (
                <span className={`mini-badge ${request.classification.destructive ? 'jev-inactive' : request.classification.allowlisted ? 'jev-active' : ''}`}>
                  {request.classification.label === 'destructive' ? 'destructivo · humano' : request.classification.allowlisted ? 'allowlisted' : 'manual · humano'}
                </span>
              )}
              <small>{request.resources.join(', ') || request.message || 'sin detalle'}</small>
              {request.classification?.reason && <small>{request.classification.reason}</small>}
            </div>
            <div className="permission-actions">
              <button className="btn btn-accent" disabled={replying === request.id} onClick={() => void reply(request, 'once')}>Permitir una vez</button>
              <button className="btn btn-ghost" disabled={replying === request.id} onClick={() => void reply(request, 'always')}>Permitir siempre</button>
              <button className="btn btn-ghost danger" disabled={replying === request.id} onClick={() => void reply(request, 'reject')}>Rechazar</button>
            </div>
          </div>
        ))}
      </div>
      {error && <div className="error-box" role="alert">{error}</div>}
    </section>
  )
}
