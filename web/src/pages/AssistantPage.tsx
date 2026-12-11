import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { CornersOut, Gear, Image, Paperclip, PaperPlaneTilt, SpeakerHigh, Sparkle, Trash, X } from '@phosphor-icons/react'
import { api } from '../api'
import type { AssistantMessage, ModelInfo, Project, PromptFile } from '../types'
import { Spinner } from '../components/Ui'
import { ChatMessage } from '../components/Chat'
import { ModelPicker } from '../components/ModelPicker'
import { openFloatingAssistant } from '../floating'
import { resolvePageContext } from '../pageContext'

type Attachment = PromptFile & { size: number }

export function AssistantPage({ projects, onNewProject }: { projects: Project[]; onNewProject: () => void }) {
  const [messages, setMessages] = useState<AssistantMessage[]>([])
  const [text, setText] = useState('')
  const [files, setFiles] = useState<Attachment[]>([])
  const [loading, setLoading] = useState(false)
  const [posting, setPosting] = useState(false)
  const [sending, setSending] = useState(false)
  const [clearing, setClearing] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [models, setModels] = useState<ModelInfo[]>([])
  const [model, setModel] = useState('')
  const [effort, setEffort] = useState('')
  const [draftModel, setDraftModel] = useState('')
  const [draftEffort, setDraftEffort] = useState('')
  const [showSettings, setShowSettings] = useState(false)
  const [saved, setSaved] = useState(false)
  const chatRef = useRef<HTMLDivElement>(null)
  const fileRef = useRef<HTMLInputElement>(null)
  const postingRef = useRef(false)
  const stickToBottom = useRef(true)
  const forceScroll = useRef(false)

  useEffect(() => {
    void api.models().then((r) => setModels(r.data)).catch(() => undefined)
    void api.assistantSettings().then((s) => {
      setModel(s.model)
      setEffort(s.effort)
      setDraftModel(s.model)
      setDraftEffort(s.effort)
    }).catch(() => undefined)
  }, [])

  useEffect(() => {
    let cancelled = false
    let first = true
    const tick = async () => {
      try {
        const [result, jobResult] = await Promise.all([api.globalAssistantMessages(), api.globalAssistantJob()])
        if (cancelled) return
        if (!postingRef.current) {
          setMessages(result.data)
        }
        setSending(jobResult.job.status === 'running')
      } catch (err) {
        if (!cancelled) setError((err as Error).message)
      } finally {
        if (first && !cancelled) {
          first = false
          setLoading(false)
        }
      }
    }
    void tick()
    const timer = window.setInterval(() => void tick(), 2000)
    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [])

  useEffect(() => {
    if (loading) return
    const el = chatRef.current
    if (!el) return
    if (!forceScroll.current && !stickToBottom.current) return
    el.scrollTop = el.scrollHeight
    forceScroll.current = false
    stickToBottom.current = true
  }, [messages, sending, posting, loading])

  const onChatScroll = () => {
    const el = chatRef.current
    if (!el) return
    stickToBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40
  }

  const tour: AssistantMessage = {
    id: 'tour',
    project_id: '',
    role: 'assistant',
    actions: '[]',
    created_at: new Date().toISOString(),
    content: `# Primeros pasos

Nexus ordena el trabajo y **opencode lo ejecuta**. El camino corto es este:

1. **Proyecto** — una carpeta real de tu máquina.
2. **Plan** — etapas y pasos; cada paso es una instrucción para opencode.
3. **Modelo** — elegí modelo y esfuerzo; el asistente usa el mismo.
4. **Ejecutar** — se abre una sesión real y ves tokens, costo y resultado.
5. **Permisos** — si opencode pide shell/edit/write, decidís desde el run.
6. **Secretos** — \`NEXUS_GLOBAL_X\` global y \`NEXUS_X\` por proyecto.
7. **Telegram** — un bot global; las alertas se configuran por proyecto.

${projects.length === 0 ? 'Empezá creando tu primer proyecto.' : 'Abrí un proyecto y creá un plan cuando quieras.'} También podés pedirme que te arme un plan o una skill.`,
  }

  const selectedModel = models.find((m) => `${m.provider_id}/${m.id}` === model)
  const draft = models.find((m) => `${m.provider_id}/${m.id}` === draftModel)
  const draftVariants = draft?.variants.map((v) => v.id) ?? []

  const saveSettings = async () => {
    const result = await api.updateAssistantSettings(draftModel, draftEffort)
    setModel(result.model)
    setEffort(result.effort)
    setSaved(true)
    window.setTimeout(() => setSaved(false), 1600)
  }

  const addFiles = async (list: FileList | null) => {
    if (!list) return
    const next: Attachment[] = []
    for (const file of Array.from(list)) {
      if (file.size > 12 * 1024 * 1024) {
        setError('El archivo supera 12 MB.')
        continue
      }
      const uri = await readDataURL(file)
      next.push({ uri, name: file.name, size: file.size })
    }
    setFiles((prev) => [...prev, ...next])
    if (fileRef.current) fileRef.current.value = ''
  }

  const send = async (value?: string) => {
    const content = (value ?? text).trim()
    if (!content || sending || posting || postingRef.current) return
    const pending: AssistantMessage = {
      id: `pending-${Date.now()}`,
      project_id: '',
      role: 'user',
      content,
      actions: '[]',
      created_at: new Date().toISOString(),
    }
    forceScroll.current = true
    setPosting(true)
    postingRef.current = true
    setError(null)
    setText('')
    setMessages((prev) => [...prev, pending])
    const outgoing = files
    setFiles([])
    try {
      const result = await api.globalAssistantSend(
        content,
        outgoing.map(({ uri, name }) => ({ uri, name })),
        { route: '/assistant', title: 'Asistente' },
      )
      setMessages((prev) => [...prev.filter((msg) => msg.id !== pending.id), result.user])
      setSending(result.job.status === 'running')
    } catch (err) {
      setMessages((prev) => prev.filter((msg) => msg.id !== pending.id))
      setText(content)
      setError((err as Error).message)
      setFiles(outgoing)
    } finally {
      postingRef.current = false
      setPosting(false)
    }
  }

  const openFloating = async () => {
    if (window.documentPictureInPicture) {
      try {
        await openFloatingAssistant(() => resolvePageContext('/assistant'))
      } catch (err) {
        setError((err as Error).message)
      }
      return
    }
    window.open('/floating', 'nexus-floating', 'width=420,height=680,menubar=no,toolbar=no,location=no,status=no')
  }

  const clear = async () => {
    if (!window.confirm('¿Limpiar todo el chat del asistente? También se reinicia el contexto de opencode.')) return
    setClearing(true)
    setError(null)
    try {
      await api.clearGlobalAssistantChat()
      setMessages([])
      setSending(false)
      stickToBottom.current = true
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setClearing(false)
    }
  }


  return (
    <div className="page assistant-page">
      <header className="page-head">
        <div>
          <span className="eyebrow"><Sparkle size={14} /> asistente</span>
          <h1>Asistente</h1>
          <p className="muted">Planes, tareas, skills y dudas de opencode. Sabe qué corre en esta máquina.</p>
        </div>
        <div className="head-actions">
          <span className="assistant-project-count">{projects.length} proyecto{projects.length === 1 ? '' : 's'}</span>
          <button className="btn btn-ghost" onClick={() => void openFloating()}>
            <CornersOut size={15} /> Flotante
          </button>
          {messages.length > 0 && (
            <button className="btn btn-ghost" onClick={() => void clear()} disabled={clearing || sending || posting}>
              <Trash size={15} /> {clearing ? 'Limpiando…' : 'Limpiar chat'}
            </button>
          )}
          <button className="btn btn-ghost" onClick={() => setShowSettings((v) => !v)}>
            <Gear size={15} /> Modelo
          </button>
        </div>
      </header>

      {showSettings && (
        <section className="panel assistant-settings">
          <div className="panel-head tight">
            <div>
              <h2>Modelo del asistente</h2>
              <p>También lo usa Telegram. Para audio o imagen, elegí un modelo con esa capacidad.</p>
            </div>
            <div className="head-actions">
              {saved && <span className="dirty-dot">guardado</span>}
              <button className="btn btn-accent" onClick={() => void saveSettings()}>Guardar modelo</button>
            </div>
          </div>
          <div className="form-row two">
            <div className="field-block">
              <span className="field-label">Modelo</span>
              <ModelPicker
                models={models}
                value={draftModel}
                onChange={(next) => { setDraftModel(next); setDraftEffort('') }}
              />
            </div>
            <label>
              Esfuerzo
              <select value={draftEffort} onChange={(e) => setDraftEffort(e.target.value)} disabled={draftVariants.length === 0}>
                <option value="">Default</option>
                {draftVariants.map((v) => <option key={v} value={v}>{v}</option>)}
              </select>
            </label>
          </div>
        </section>
      )}

      <section className="assistant-shell">
        <div className="assistant-head">
          <span className="dot dot-on" />
          <div>
            <strong>Asistente global</strong>
            <small>{selectedModel ? `${selectedModel.name}${effort ? ' · ' + effort : ''}` : model || 'modelo default de opencode'}</small>
          </div>
        </div>

        <div className="chat" ref={chatRef} onScroll={onChatScroll}>
          {loading ? (
            <Spinner label="Cargando conversación…" />
          ) : messages.length === 0 ? (
            <div className="chat-messages tour">
              <ChatMessage message={tour} />
              <div className="tour-actions">
                <button className="btn btn-accent" onClick={onNewProject}>Crear proyecto</button>
                {projects[0] && <Link className="btn" to={`/projects/${projects[0].id}`}>Abrir {projects[0].name}</Link>}
                <button className="btn btn-ghost" onClick={() => setShowSettings(true)}><Gear size={14} /> Modelo</button>
              </div>
              <div className="chat-suggestions">
                <button onClick={() => void send('Guíame paso a paso para crear mi primer plan en Nexus.')}>Guíame paso a paso</button>
                <button onClick={() => void send('Explicame qué es opencode y cómo lo usa Nexus.')}>Cómo funciona</button>
                <button onClick={() => void send('Armá un plan de ejemplo para revisar un deploy cada mañana.')}>Plan de ejemplo</button>
              </div>
            </div>
          ) : (
            <div className="chat-messages">
              {messages.map((msg) => <ChatMessage key={msg.id} message={msg} />)}
              {(posting || sending) && (
                <div className="chat-msg assistant">
                  <span className="chat-avatar"><Sparkle size={14} /></span>
                  <div className="chat-bubble typing"><span /><span /><span /></div>
                </div>
              )}
            </div>
          )}
        </div>

        {error && <div className="error-box">{error}</div>}

        {files.length > 0 && (
          <div className="attachment-row">
            {files.map((file, index) => (
              <span key={index} className="attachment-chip">
                <Paperclip size={12} /> {file.name}
                <button onClick={() => setFiles((prev) => prev.filter((_, i) => i !== index))}><X size={11} /></button>
              </span>
            ))}
          </div>
        )}

        <div className="composer">
          <input ref={fileRef} type="file" hidden multiple onChange={(e) => void addFiles(e.target.files)} />
          <button className="icon-btn attach-btn" onClick={() => fileRef.current?.click()} title="Adjuntar archivo o foto">
            <Paperclip size={18} />
          </button>
          <textarea
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder="Pedí un plan, una skill o una explicación…"
            rows={2}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey) {
                e.preventDefault()
                void send()
              }
            }}
          />
          <button className="btn btn-accent" disabled={posting || sending || !text.trim()} onClick={() => void send()}>
            <PaperPlaneTilt size={16} weight="fill" /> Enviar
          </button>
        </div>
        {model && (
          <div className="assistant-capabilities">
            {selectedModel?.input.includes('audio') && <span><SpeakerHigh size={12} /> audio</span>}
            {selectedModel?.input.includes('image') && <span><Image size={12} /> imagen</span>}
            <span>{selectedModel?.name ?? model}</span>
          </div>
        )}
      </section>
    </div>
  )
}

function readDataURL(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result))
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(file)
  })
}
