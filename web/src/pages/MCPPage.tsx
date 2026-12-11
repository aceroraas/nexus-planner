import { useEffect, useState } from 'react'
import { Plugs } from '@phosphor-icons/react'
import { api } from '../api'
import type { MCPInfo } from '../types'

export function MCPPage() {
  const [mcps, setMcps] = useState<MCPInfo[]>([])
  const [error, setError] = useState<string | null>(null)
  const load = () => {
    void api.mcps().then((r) => setMcps(r.data)).catch((err) => setError((err as Error).message))
  }
  useEffect(load, [])

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <span className="eyebrow"><Plugs size={14} /> global</span>
          <h1>MCP de opencode</h1>
          <p className="muted">Servidores MCP configurados en opencode. Nexus solo muestra el estado real.</p>
        </div>
        <button className="btn btn-ghost" onClick={load}>Refrescar</button>
      </header>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h2>Servidores</h2>
            <p>Engram, ClickUp, GitLab y cualquier otro MCP viven en opencode, no en Nexus.</p>
          </div>
        </div>
        {error && <div className="error-box">{error}</div>}
        <div className="channel-list">
          {mcps.length === 0 && !error && <p className="muted">opencode no tiene MCP configurados.</p>}
          {mcps.map((mcp) => (
            <div key={mcp.name} className="channel-row">
              <span className={`dot ${mcp.status.status === 'connected' ? 'dot-on' : 'dot-off'}`} />
              <div>
                <strong>{mcp.name} {mcp.name === 'engram' && <span className="engram-badge">Engram detectado</span>}</strong>
                <small>{mcp.status.status === 'connected' ? 'conectado' : mcp.status.status}{mcp.status.detail ? ' · ' + mcp.status.detail : ''}</small>
              </div>
            </div>
          ))}
        </div>
        <p className="hint">Para agregar, conectar, autenticar o quitar un MCP, usá opencode. Nexus no duplica esa configuración.</p>
      </section>
    </div>
  )
}
