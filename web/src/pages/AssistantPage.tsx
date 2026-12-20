import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { CornersOut, Gear, Image, Paperclip, PaperPlaneTilt, SpeakerHigh, Sparkle, Trash, X } from '@phosphor-icons/react'
import { api, attachmentURL } from '../api'
import { errorWithDetail } from '../errors'
import type { AssistantMessage, Attachment, ModelInfo, Project } from '../types'
import { Spinner } from '../components/Ui'
import { ChatMessage, messagesEqual } from '../components/Chat'
import { AssistantPermissions } from '../components/AssistantPermissions'
import { ModelPicker } from '../components/ModelPicker'
import { openFloatingAssistant } from '../floating'
import { resolvePageContext } from '../pageContext'

type PendingAttachment = Attachment & { uri: string }

export function AssistantPage({ projects, onNewProject }: { projects: Project[]; onNewProject: () => void }) {
  const [messages, setMessages] = useState<AssistantMessage[]>([])
  const [text, setText] = useState('')
  const [files, setFiles] = useState<PendingAttachment[]>([])
  const [loading, setLoading] = useState(true)
  const [retryNonce, setRetryNonce] = useState(0)
  const [posting, setPosting] = useState(false)
  const [sending, setSending] = useState(false)
  const [mutating, setMutating] = useState(false)
  const [clearing, setClearing] = useState(false)
  // Load errors describe the chat fetch; action errors belong to a mutation and
  // must survive the 2s polling, otherwise a failed send vanishes silently.
  const [loadError, setLoadError] = useState<string | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)
  const [models, setModels] = useState<ModelInfo[]>([])
  const [model, setModel] = useState('')
  const [effort, setEffort] = useState('')
  const [draftModel, setDraftModel] = useState('')
  const [draftEffort, setDraftEffort] = useState('')
  const [showSettings, setShowSettings] = useState(false)
  const [saved, setSaved] = useState(false)
  const [savingSettings, setSavingSettings] = useState(false)
  const chatRef = useRef<HTMLDivElement>(null)
  const fileRef = useRef<HTMLInputElement>(null)
  const postingRef = useRef(false)
  const mutatingRef = useRef(false)
  const clearingRef = useRef(false)
  const pollEpochRef = useRef(0)
  const stickToBottom = useRef(true)
  const forceScroll = useRef(false)

  useEffect(() => {
    void api.models().then((r) => setModels(r.data)).catch((err) => setActionError((prev) => prev ?? errorWithDetail(err)))
    void api.assistantSettings().then((s) => {
      setModel(s.model)
      setEffort(s.effort)
      setDraftModel(s.model)
      setDraftEffort(s.effort)
    }).catch((err) => setActionError((prev) => prev ?? errorWithDetail(err)))
  }, [])

  useEffect(() => {
    let cancelled = false
    let first = true
    const tick = async () => {
      const epoch = pollEpochRef.current
      try {
        // One endpoint failing must not hide the messages from the other.
        const [messagesResult, jobResult] = await Promise.allSettled([
          api.globalAssistantMessages(),
          api.globalAssistantJob(),
        ])
        if (cancelled) return
        const failures: string[] = []
        if (messagesResult.status === 'fulfilled') {
          if (!postingRef.current && !mutatingRef.current && !clearingRef.current && pollEpochRef.current === epoch) {
            setMessages((prev) => (messagesEqual(prev, messagesResult.value.data) ? prev : messagesResult.value.data))
          }
        } else {
          failures.push(errorWithDetail(messagesResult.reason))
        }
        if (pollEpochRef.current === epoch) {
          if (jobResult.status === 'fulfilled') setSending(jobResult.value.job.status === 'running')
          else failures.push(errorWithDetail(jobResult.reason))
          setLoadError(failures[0] ?? null)
        }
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
  }, [retryNonce])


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

  const tour = useMemo<AssistantMessage>(() => ({
    id: 'tour',
    project_id: '',
    role: 'assistant',
    actions: '[]',
    created_at: new Date().toISOString(),
    content: `# Primeros pasos

Nexus ordena el trabajo y **opencode lo ejecuta**. El camino corto es este:

1. **Proyecto** — un directorio real de tu máquina.
2. **Plan** — etapas y pasos; cada paso es una instrucción para opencode.
3. **Modelo** — elegí modelo y esfuerzo; el asistente usa el mismo.
4. **Ejecutar** — se abre una sesión real y ves tokens, costo y resultado.
5. **Permisos** — si opencode pide shell/edit/write, decidís desde el run o desde el chat del asistente.
6. **Secretos** — \`NEXUS_GLOBAL_X\` global y \`NEXUS_X\` por proyecto.
7. **Telegram** — un bot global; las alertas se configuran por proyecto.

${projects.length === 0 ? 'Empezá creando tu primer proyecto.' : 'Abrí un proyecto y creá un plan cuando quieras.'} También podés pedirme que te arme un plan o una skill.`,
  }), [projects.length])

  const selectedModel = models.find((m) => `${m.provider_id}/${m.id}` === model)
  const draft = models.find((m) => `${m.provider_id}/${m.id}` === draftModel)
  const draftVariants = draft?.variants.map((v) => v.id) ?? []

  const saveSettings = async () => {
    if (savingSettings) return
    setSavingSettings(true)
    setActionError(null)
    try {
      const result = await api.updateAssistantSettings(draftModel, draftEffort)
      setModel(result.model)
      setEffort(result.effort)
      setSaved(true)
      window.setTimeout(() => setSaved(false), 1600)
    } catch (err) {
      setActionError(errorWithDetail(err))
    } finally {
      setSavingSettings(false)
    }
  }

  const addFiles = async (list: FileList | null) => {
    if (!list) return
    setActionError(null)
    const next: PendingAttachment[] = []
    for (const file of Array.from(list)) {
      if (!file.type.startsWith('image/')) {
        setActionError('Solo se pueden adjuntar imágenes.')
        continue
      }
      if (file.size > 8 * 1024 * 1024) {
        setActionError('Cada imagen puede pesar hasta 8 MB.')
        continue
      }
      if (selectedModel && !selectedModel.input.includes('image')) {
        setActionError('El modelo elegido no acepta imágenes. Elegí uno con capacidad de imagen.')
        continue
      }
      try {
        const uri = await readDataURL(file)
        next.push({ uri, name: file.name, mime: file.type, size: file.size })
      } catch (err) {
        setActionError(errorWithDetail(err))
      }
    }
    setFiles((prev) => {
      const merged = [...prev, ...next]
      if (merged.length > 6) {
        setActionError('Hasta 6 imágenes por mensaje.')
        return merged.slice(0, 6)
      }
      return merged
    })
    if (fileRef.current) fileRef.current.value = ''
  }

  const send = async (value?: string) => {
    const content = (value ?? text).trim()
    if (!content || sending || posting || mutating || clearing || postingRef.current || mutatingRef.current || clearingRef.current) return
    if (files.length > 0 && selectedModel && !selectedModel.input.includes('image')) {
      setActionError('El modelo elegido no acepta imágenes. Elegí uno con capacidad de imagen.')
      return
    }
    const pending: AssistantMessage = {
      id: `pending-${Date.now()}`,
      project_id: '',
      role: 'user',
      content,
      actions: '[]',
      attachments: files.map((f) => ({ name: f.name, mime: f.mime, size: f.size, data: f.uri })),
      created_at: new Date().toISOString(),
    }
    forceScroll.current = true
    pollEpochRef.current += 1
    setPosting(true)
    postingRef.current = true
    setActionError(null)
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
      // Restore the failed draft only if nothing new was typed/attached
      // while the send was in flight.
      setText((prev) => (prev.trim() ? prev : content))
      setActionError(errorWithDetail(err))
      setFiles((prev) => (prev.length > 0 ? prev : outgoing))
    } finally {
      pollEpochRef.current += 1
      postingRef.current = false
      setPosting(false)
    }
  }

  const resend = async (messageID: string) => {
    if (sending || posting || mutating || clearing || mutatingRef.current || clearingRef.current) return
    const index = messages.findIndex((msg) => msg.id === messageID)
    if (index < 0) return
    const target = messages[index]
    const discard = messages.length - index
    const preview = target.content.length > 140 ? `${target.content.slice(0, 140)}…` : target.content
    if (!window.confirm(`¿Reenviar este mensaje?\n\n"${preview}"\n\nSe descartan ${discard} mensaje(s) del chat desde este turno (incluido el mensaje y sus respuestas posteriores) y se rebobina el contexto de opencode. Se reenvía el texto${target.attachments?.length ? ' con sus imágenes' : ''} como un turno nuevo. No se deshacen archivos del proyecto ni acciones de Nexus ya aplicadas.`)) return
    pollEpochRef.current += 1
    mutatingRef.current = true
    setMutating(true)
    setActionError(null)
    let context
    try {
      context = await resolvePageContext('/assistant')
    } catch {
      context = undefined
    }
    try {
      const result = await api.globalAssistantResend(messageID, context)
      setMessages((prev) => [...prev.slice(0, index), result.user])
      setSending(result.job.status === 'running')
      forceScroll.current = true
    } catch (err) {
      setActionError(errorWithDetail(err))
    } finally {
      pollEpochRef.current += 1
      mutatingRef.current = false
      setMutating(false)
    }
  }

  const undo = async (messageID: string) => {
    if (sending || posting || mutating || clearing || mutatingRef.current || clearingRef.current) return
    const index = messages.findIndex((msg) => msg.id === messageID)
    if (index < 0) return
    const target = messages[index]
    const discard = messages.length - index
    const preview = target.content.length > 140 ? `${target.content.slice(0, 140)}…` : target.content
    if (!window.confirm(`¿Deshacer este turno?\n\n"${preview}"\n\nSe eliminarán ${discard} mensaje(s) del chat desde este turno y se rebobina el contexto de opencode. El texto vuelve al composer si está vacío. No se deshacen archivos del proyecto ni acciones de Nexus ya aplicadas.`)) return
    pollEpochRef.current += 1
    mutatingRef.current = true
    setMutating(true)
    setActionError(null)
    try {
      await api.globalAssistantUndo(messageID)
      setMessages((prev) => prev.slice(0, index))
      setText((prev) => (prev.trim() ? prev : target.content))
      setSending(false)
      forceScroll.current = true
    } catch (err) {
      setActionError(errorWithDetail(err))
    } finally {
      pollEpochRef.current += 1
      mutatingRef.current = false
      setMutating(false)
    }
  }

  const openFloating = async () => {
    setActionError(null)
    if (window.documentPictureInPicture) {
      try {
        await openFloatingAssistant(() => resolvePageContext('/assistant'))
      } catch (err) {
        setActionError(errorWithDetail(err))
      }
      return
    }
    window.open('/floating', 'nexus-floating', 'width=420,height=680,menubar=no,toolbar=no,location=no,status=no')
  }

  const clear = async () => {
    if (clearing || posting || sending || mutating || clearingRef.current || postingRef.current || mutatingRef.current) return
    const expectedLastId = messages.length > 0 ? messages[messages.length - 1].id : ''
    if (!window.confirm('¿Limpiar todo el chat del asistente? También se reinicia el contexto de opencode.')) return
    clearingRef.current = true
    pollEpochRef.current += 1
    setClearing(true)
    setActionError(null)
    try {
      await api.clearGlobalAssistantChat(expectedLastId)
      setMessages([])
      setSending(false)
      stickToBottom.current = true
    } catch (err) {
      setActionError(errorWithDetail(err))
    } finally {
      pollEpochRef.current += 1
      clearingRef.current = false
      setClearing(false)
    }
  }

  const retry = () => {
    setLoading(true)
    setLoadError(null)
    setRetryNonce((n) => n + 1)
  }

  const lastUser = useMemo(() => {
    for (let i = messages.length - 1; i >= 0; i--) {
      if (messages[i].role === 'user') return messages[i]
    }
    return null
  }, [messages])
  const lastMessageID = messages.length > 0 ? messages[messages.length - 1].id : ''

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
            <button className="btn btn-ghost" onClick={() => void clear()} disabled={clearing || sending || posting || mutating}>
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
              <button className="btn btn-accent" onClick={() => void saveSettings()} disabled={savingSettings}>
                {savingSettings ? 'Guardando…' : 'Guardar modelo'}
              </button>
            </div>
          </div>
          <div className="form-row two">
            <div className="field-block">
              <span className="field-label">Modelo</span>
              <ModelPicker
                models={models}
                value={draftModel}
                ariaLabel="Modelo del asistente"
                onChange={(next) => { setDraftModel(next); setDraftEffort('') }}
              />
            </div>
            <label>
              Esfuerzo
              <select value={draftEffort} onChange={(e) => setDraftEffort(e.target.value)} disabled={draftVariants.length === 0}>
                <option value="">Predeterminado</option>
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
            <small>{selectedModel ? `${selectedModel.name}${effort ? ' · ' + effort : ''}` : model || 'modelo predeterminado de opencode'}</small>
          </div>
        </div>

        <div
          className="chat"
          ref={chatRef}
          onScroll={onChatScroll}
          role="log"
          aria-live="polite"
          aria-relevant="additions text"
          aria-label="Conversación del asistente"
        >
          {loading ? (
            <Spinner label="Cargando conversación…" />
          ) : messages.length === 0 && loadError ? (
            <div className="empty">
              <div className="empty-orb"><Sparkle size={24} /></div>
              <h3>No pude cargar la conversación</h3>
              <p>{loadError}</p>
              <button className="btn btn-accent" onClick={retry}>Reintentar</button>
            </div>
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
                <button onClick={() => void send('Explícame qué es opencode y cómo lo usa Nexus.')}>Cómo funciona</button>
                <button onClick={() => void send('Armá un plan de ejemplo para revisar un deploy cada mañana.')}>Plan de ejemplo</button>
              </div>
            </div>
          ) : (
            <div className="chat-messages">
              {messages.map((msg) => {
                const latest = msg.id === lastMessageID && lastUser && !sending && !posting && !mutating && !clearing
                return (
                  <ChatMessage
                    key={msg.id}
                    message={msg}
                    onResend={latest ? () => void resend(lastUser.id) : undefined}
                    onUndo={latest ? () => void undo(lastUser.id) : undefined}
                    actionsDisabled={posting || sending || mutating || clearing}
                  />
                )
              })}
              {(posting || sending) && (
                <div className="chat-msg assistant">
                  <span className="chat-avatar"><Sparkle size={14} /></span>
                  <div className="chat-bubble typing"><span /><span /><span /></div>
                </div>
              )}
            </div>
          )}
        </div>

        {(actionError || (loadError && messages.length > 0)) && (
          <div className="error-box" role="alert">{actionError ?? loadError}</div>
        )}

        {files.length > 0 && (
          <div className="attachment-row">
            {files.map((file, index) => (
              <span key={index} className="attachment-chip">
                <Paperclip size={12} /> {file.name}
                <button onClick={() => setFiles((prev) => prev.filter((_, i) => i !== index))} aria-label={`Quitar el archivo ${file.name}`}><X size={11} aria-hidden="true" /></button>
              </span>
            ))}
          </div>
        )}

        <AssistantPermissions active={sending} />
        <div className="composer">
          <input ref={fileRef} type="file" hidden multiple accept="image/*" onChange={(e) => void addFiles(e.target.files)} />
          <button className="icon-btn attach-btn" onClick={() => fileRef.current?.click()} title="Adjuntar imagen" aria-label="Adjuntar imagen">
            <Paperclip size={18} aria-hidden="true" />
          </button>
          <textarea
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder="Pedí un plan, una skill o una explicación…"
            aria-label="Mensaje para el asistente"
            rows={2}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey) {
                e.preventDefault()
                void send()
              }
            }}
          />
          <button className="btn btn-accent" disabled={posting || sending || mutating || !text.trim()} onClick={() => void send()}>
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
