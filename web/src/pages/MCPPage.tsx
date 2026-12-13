import { useEffect, useState } from 'react'
import { ArrowsClockwise, PencilSimple, Plugs, Plus, Sparkle, Trash } from '@phosphor-icons/react'
import { api } from '../api'
import { askAssistant } from '../assistantBus'
import { friendlyError } from '../errors'
import { Modal, Spinner } from '../components/Ui'
import type { MCPConfig, MCPInfo } from '../types'

const MCP_PROMPT = 'Quiero agregar un MCP global a opencode. Guiame paso a paso: preguntame nombre, si es local o remoto, comando o URL, environment/headers y si queda activo. Antes revisá los MCP que ya existen para no duplicar. Cuando tenga todo, usá mcp_upsert.'

export function MCPPage() {
  const [mcps, setMCPs] = useState<MCPInfo[]>([])
  const [configs, setConfigs] = useState<MCPConfig[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [form, setForm] = useState<MCPConfig | null>(null)

  const load = async () => {
    setLoading(true)
    setError(null)
    const [status, config] = await Promise.allSettled([api.mcps(), api.mcpConfigs()])
    if (config.status === 'fulfilled') setConfigs(config.value.data)
    else setError(friendlyError(config.reason))
    if (status.status === 'fulfilled') setMCPs(status.value.data)
    else if (config.status === 'fulfilled') setError(friendlyError(status.reason))
    setLoading(false)
  }

  useEffect(() => { void load() }, [])

  const remove = async (name: string) => {
    if (!window.confirm(`¿Quitar el MCP global «${name}» de la config de opencode?`)) return
    try {
      await api.deleteMCPConfig(name)
      await load()
    } catch (err) {
      setError(friendlyError(err))
    }
  }

  const statusOf = (name: string) => mcps.find((item) => item.name === name)
  const configuredNames = new Set(configs.map((item) => item.name))
  const connectedCount = mcps.filter((item) => item.status.status === 'connected').length

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <span className="eyebrow"><Plugs size={14} /> global</span>
          <h1>MCP de opencode</h1>
          <p className="muted">Leé y editá la config global de opencode. Los cambios se aplican sin reiniciar.</p>
        </div>
        <div className="head-actions">
          <button className="btn btn-accent" onClick={() => askAssistant(MCP_PROMPT)}>
            <Sparkle size={15} /> Agregar con IA
          </button>
          <button className="btn btn-ghost" onClick={() => setForm({ name: '', type: 'local', enabled: true })}>
            <Plus size={15} /> Manual
          </button>
          <button className="btn btn-ghost" onClick={() => void load()} disabled={loading}>
            <ArrowsClockwise size={15} /> Refrescar
          </button>
        </div>
      </header>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h2>Servidores</h2>
            <p>Engram, ClickUp, GitLab y cualquier otro MCP viven en opencode. Editá comando/URL, entorno y estado.</p>
          </div>
          <span className="muted">{configs.length} configurados · {connectedCount} conectados</span>
        </div>
        {error && (
          <div className="error-box" role="alert">
            {error}
            <button className="btn btn-ghost" onClick={() => void load()}>Reintentar</button>
          </div>
        )}
        {loading ? (
          <Spinner label="Consultando MCP…" />
        ) : (
          <div className="channel-list">
            {configs.length === 0 && !error && (
              <div className="empty compact">
                <div className="empty-orb"><Plugs size={24} /></div>
                <h3>No hay MCP configurados</h3>
                <p>Agregá uno con el asistente o con el formulario manual.</p>
                <div className="head-actions">
                  <button className="btn btn-accent" onClick={() => askAssistant(MCP_PROMPT)}><Sparkle size={15} /> Agregar con IA</button>
                  <button className="btn btn-ghost" onClick={() => setForm({ name: '', type: 'local', enabled: true })}><Plus size={15} /> Manual</button>
                </div>
              </div>
            )}
            {configs.map((config) => {
              const status = statusOf(config.name)
              const state = status?.status.status ?? 'sin estado'
              const connected = state === 'connected'
              const target = config.type === 'local' ? (config.command ?? []).join(' ') : config.url ?? ''
              return (
                <div key={config.name} className="channel-row mcp-row">
                  <span className={`dot ${connected ? 'dot-on' : 'dot-off'}`} />
                  <div className="channel-main">
                    <div className="channel-title">
                      <strong>{config.name}</strong>
                      <span className="mcp-kind">{config.type}</span>
                      {!config.enabled && <span className="mcp-kind mcp-paused">pausado</span>}
                      {config.name === 'engram' && <span className="engram-badge">Engram</span>}
                    </div>
                    <div className="mcp-meta">
                      <span className={`mcp-status ${connected ? 'is-ok' : ''}`}>{connected ? 'conectado' : state}</span>
                      {status?.status.detail && <span className="mcp-detail">{status.status.detail}</span>}
                      <code className="mcp-target" title={target}>{target}</code>
                    </div>
                  </div>
                  <div className="channel-actions">
                    <button className="btn btn-ghost btn-sm" onClick={() => setForm(config)}>
                      <PencilSimple size={13} /> Editar
                    </button>
                    <button className="icon-btn danger" title={`Quitar ${config.name}`} onClick={() => void remove(config.name)}>
                      <Trash size={14} />
                    </button>
                  </div>
                </div>
              )
            })}
            {mcps.filter((item) => !configuredNames.has(item.name)).map((item) => (
              <div key={item.name} className="channel-row">
                <span className={`dot ${item.status.status === 'connected' ? 'dot-on' : 'dot-off'}`} />
                <div className="channel-main">
                  <div className="channel-title">
                    <strong>{item.name}</strong>
                    <span className="mcp-kind">runtime</span>
                  </div>
                  <small>{item.status.status}{item.status.detail ? ' · ' + item.status.detail : ''} · no está en la config global</small>
                </div>
              </div>
            ))}
          </div>
        )}
        <p className="hint">
          Los valores sensibles se muestran como <code>••••</code>. Si dejás ese valor, se conserva; si borrás la línea, se elimina.
          La config vive en <code>~/.config/opencode/opencode.json</code> y se guarda un backup <code>.nexus.bak</code>.
        </p>
      </section>

      {form && (
        <MCPForm
          initial={form}
          onClose={() => setForm(null)}
          onSaved={async () => {
            setForm(null)
            await load()
            window.setTimeout(() => void load(), 1000)
          }}
        />
      )}
    </div>
  )
}

function MCPForm({
  initial,
  onClose,
  onSaved,
}: {
  initial: MCPConfig
  onClose: () => void
  onSaved: () => Promise<void>
}) {
  const editing = Boolean(initial.name)
  const [name, setName] = useState(initial.name)
  const [type, setType] = useState<'local' | 'remote'>(initial.type === 'remote' ? 'remote' : 'local')
  const [command, setCommand] = useState((initial.command ?? []).join('\n'))
  const [environment, setEnvironment] = useState(formatPairs(initial.environment))
  const [url, setURL] = useState(initial.url ?? '')
  const [headers, setHeaders] = useState(formatPairs(initial.headers))
  const [enabled, setEnabled] = useState(initial.enabled)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await api.saveMCPConfig(name.trim(), {
        type,
        command: type === 'local' ? command.split('\n').map((line) => line.trim()).filter(Boolean) : undefined,
        environment: type === 'local' ? parsePairs(environment) : undefined,
        url: type === 'remote' ? url.trim() : undefined,
        headers: type === 'remote' ? parsePairs(headers) : undefined,
        enabled,
      })
      await onSaved()
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title={editing ? `Editar MCP · ${initial.name}` : 'Agregar MCP global'} onClose={onClose}>
      <form className="form" onSubmit={submit}>
        <label>
          Nombre
          <input value={name} onChange={(e) => setName(e.target.value)} disabled={editing} autoFocus={!editing} placeholder="gitlab" />
        </label>
        <div className="field-block">
          <span className="field-label">Tipo</span>
          <div className="segmented">
            <button type="button" className={type === 'local' ? 'active' : ''} onClick={() => setType('local')}>Local</button>
            <button type="button" className={type === 'remote' ? 'active' : ''} onClick={() => setType('remote')}>Remoto</button>
          </div>
        </div>
        {type === 'local' ? (
          <>
            <label>
              Comando
              <textarea
                value={command}
                onChange={(e) => setCommand(e.target.value)}
                rows={6}
                placeholder={'Un argumento por línea:\n/home/raas/.local/bin/engram\nmcp\n--tools=agent'}
              />
            </label>
            <label>
              Environment
              <textarea
                value={environment}
                onChange={(e) => setEnvironment(e.target.value)}
                rows={5}
                placeholder={'KEY=VALUE por línea\nGITLAB_API_URL=http://...'}
              />
            </label>
          </>
        ) : (
          <>
            <label>
              URL
              <input value={url} onChange={(e) => setURL(e.target.value)} placeholder="https://mcp.example.com/mcp" />
            </label>
            <label>
              Headers
              <textarea
                value={headers}
                onChange={(e) => setHeaders(e.target.value)}
                rows={5}
                placeholder={'Name=Value por línea\nAuthorization=Bearer ...'}
              />
            </label>
          </>
        )}
        <label className="check-row">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
          Activo
        </label>
        <p className="hint">
          <code>••••</code> conserva el valor actual. Borrar la línea elimina la clave. opencode recarga la config al guardar.
        </p>
        {error && <div className="error-box">{error}</div>}
        <div className="form-actions">
          <button type="button" className="btn" onClick={onClose}>Cancelar</button>
          <button type="submit" className="btn btn-accent" disabled={busy || !name.trim() || (type === 'local' ? !command.trim() : !url.trim())}>
            {busy ? 'Guardando…' : 'Guardar MCP'}
          </button>
        </div>
      </form>
    </Modal>
  )
}

function parsePairs(text: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const raw of text.split('\n')) {
    const line = raw.trim()
    if (!line || line.startsWith('#')) continue
    const index = line.indexOf('=')
    if (index < 1) continue
    out[line.slice(0, index).trim()] = line.slice(index + 1).trim()
  }
  return out
}

function formatPairs(values?: Record<string, string>): string {
  if (!values) return ''
  return Object.entries(values).map(([key, value]) => `${key}=${value}`).join('\n')
}
