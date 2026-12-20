import { useEffect, useRef, useState } from 'react'
import { PaperPlaneTilt, Sparkle, Trash, X } from '@phosphor-icons/react'
import { api } from '../api'
import { newClientId } from '../client'
import { errorWithDetail } from '../errors'
import type { AssistantMessage, PageContext } from '../types'
import { AssistantPermissions } from './AssistantPermissions'
import { ChatMessage, messagesEqual } from './Chat'
import { Spinner } from './Ui'

type FloatingAssistantProps = {
  embedded?: boolean
  onClose?: () => void
  getPageContext?: () => Promise<PageContext>
  draft?: { text: string; nonce: number } | null
  onDraftConsumed?: () => void
}

export function FloatingAssistant({ embedded = false, onClose, getPageContext, draft, onDraftConsumed }: FloatingAssistantProps) {
  const [messages, setMessages] = useState<AssistantMessage[]>([])
  const [text, setText] = useState('')
  const [posting, setPosting] = useState(false)
  const [sending, setSending] = useState(false)
  const [mutating, setMutating] = useState(false)
  const [clearing, setClearing] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [pollError, setPollError] = useState<string | null>(null)
  const chatRef = useRef<HTMLDivElement>(null)
  const composerRef = useRef<HTMLTextAreaElement>(null)
  const presenceId = useRef(newClientId())
  const postingRef = useRef(false)
  const mutatingRef = useRef(false)
  const clearingRef = useRef(false)
  const pollEpochRef = useRef(0)
  const stickToBottom = useRef(true)
  const forceScroll = useRef(false)

  useEffect(() => {
    let cancelled = false
    let first = true
    const tick = async () => {
      const epoch = pollEpochRef.current
      try {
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
          setPollError(failures[0] ?? null)
        }
      } finally {
        if (first && !cancelled) {
          first = false
          setLoading(false)
        }
      }
    }
    void tick()
    const timer = window.setInterval(() => void tick(), 1800)
    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [])

  useEffect(() => {
    if (!embedded) return
    composerRef.current?.focus()
  }, [embedded])

  useEffect(() => {
    if (!draft) return
    setText(draft.text)
    composerRef.current?.focus()
    onDraftConsumed?.()
  }, [draft?.nonce])

  useEffect(() => {
    const id = presenceId.current
    const ping = (visible: boolean) => {
      void api.presence(visible, id).catch(() => undefined)
    }
    ping(true)
    const timer = window.setInterval(() => ping(document.visibilityState === 'visible'), 10000)
    const onVisibility = () => ping(document.visibilityState === 'visible')
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisibility)
      void fetch('/api/presence', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ visible: false, client_id: id }),
        keepalive: true,
      }).catch(() => undefined)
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

  const send = async () => {
    const content = text.trim()
    if (!content || posting || sending || mutating || clearing || postingRef.current || mutatingRef.current || clearingRef.current) return
    const pending: AssistantMessage = {
      id: `pending-${Date.now()}`,
      project_id: '',
      role: 'user',
      content,
      actions: '[]',
      created_at: new Date().toISOString(),
    }
    forceScroll.current = true
    pollEpochRef.current += 1
    setPosting(true)
    postingRef.current = true
    setError(null)
    setPollError(null)
    setText('')
    setMessages((prev) => [...prev, pending])
    try {
      // The caller captured the router pathname when sending, so navigating
      // while the turn runs does not change the context of this message.
      let context: PageContext | undefined
      if (getPageContext) {
        try {
          context = await getPageContext()
        } catch {
          context = undefined
        }
      }
      const result = await api.globalAssistantSend(content, [], context)
      setMessages((prev) => [...prev.filter((msg) => msg.id !== pending.id), result.user])
      setSending(result.job.status === 'running')
    } catch (err) {
      setMessages((prev) => prev.filter((msg) => msg.id !== pending.id))
      // Restore the failed text only if no new draft was typed meanwhile.
      setText((prev) => (prev.trim() ? prev : content))
      setError(errorWithDetail(err))
    } finally {
      pollEpochRef.current += 1
      postingRef.current = false
      setPosting(false)
    }
  }

  const resend = async (messageID: string) => {
    if (posting || sending || mutating || clearing || mutatingRef.current || clearingRef.current) return
    const index = messages.findIndex((msg) => msg.id === messageID)
    if (index < 0) return
    const target = messages[index]
    const discard = messages.length - index
    const preview = target.content.length > 140 ? `${target.content.slice(0, 140)}…` : target.content
    if (!window.confirm(`¿Reenviar este mensaje?\n\n"${preview}"\n\nSe descartan ${discard} mensaje(s) del chat desde este turno (incluido el mensaje y sus respuestas posteriores) y se rebobina el contexto de opencode. Se reenvía el texto${target.attachments?.length ? ' con sus imágenes' : ''} como un turno nuevo. No se deshacen archivos del proyecto ni acciones de Nexus ya aplicadas.`)) return
    pollEpochRef.current += 1
    mutatingRef.current = true
    setMutating(true)
    setError(null)
    setPollError(null)
    let context: PageContext | undefined
    if (getPageContext) {
      try {
        context = await getPageContext()
      } catch {
        context = undefined
      }
    }
    try {
      const result = await api.globalAssistantResend(messageID, context)
      setMessages((prev) => [...prev.slice(0, index), result.user])
      setSending(result.job.status === 'running')
      forceScroll.current = true
    } catch (err) {
      setError(errorWithDetail(err))
    } finally {
      pollEpochRef.current += 1
      mutatingRef.current = false
      setMutating(false)
    }
  }

  const undo = async (messageID: string) => {
    if (posting || sending || mutating || clearing || mutatingRef.current || clearingRef.current) return
    const index = messages.findIndex((msg) => msg.id === messageID)
    if (index < 0) return
    const target = messages[index]
    const discard = messages.length - index
    const preview = target.content.length > 140 ? `${target.content.slice(0, 140)}…` : target.content
    if (!window.confirm(`¿Deshacer este turno?\n\n"${preview}"\n\nSe eliminarán ${discard} mensaje(s) del chat desde este turno y se rebobina el contexto de opencode. El texto vuelve al composer si está vacío. No se deshacen archivos del proyecto ni acciones de Nexus ya aplicadas.`)) return
    pollEpochRef.current += 1
    mutatingRef.current = true
    setMutating(true)
    setError(null)
    setPollError(null)
    try {
      await api.globalAssistantUndo(messageID)
      setMessages((prev) => prev.slice(0, index))
      setText((prev) => (prev.trim() ? prev : target.content))
      setSending(false)
      forceScroll.current = true
    } catch (err) {
      setError(errorWithDetail(err))
    } finally {
      pollEpochRef.current += 1
      mutatingRef.current = false
      setMutating(false)
    }
  }

  const clear = async () => {
    if (posting || sending || mutating || clearing || postingRef.current || mutatingRef.current || clearingRef.current) return
    const expectedLastId = messages.length > 0 ? messages[messages.length - 1].id : ''
    if (!window.confirm('¿Limpiar todo el chat del asistente?')) return
    clearingRef.current = true
    pollEpochRef.current += 1
    setClearing(true)
    setError(null)
    setPollError(null)
    try {
      await api.clearGlobalAssistantChat(expectedLastId)
      setMessages([])
      setSending(false)
      stickToBottom.current = true
    } catch (err) {
      setError(errorWithDetail(err))
    } finally {
      pollEpochRef.current += 1
      clearingRef.current = false
      setClearing(false)
    }
  }

  const busy = posting || sending || mutating || clearing
  const visibleError = error ?? pollError

  const lastUser = (() => {
    for (let i = messages.length - 1; i >= 0; i--) {
      if (messages[i].role === 'user') return messages[i]
    }
    return null
  })()
  const lastMessageID = messages.length > 0 ? messages[messages.length - 1].id : ''

  const body = (
    <>
      <header className="floating-head">
        <span className="dot dot-on" />
        <div>
          <strong>Nexus</strong>
          <small>Asistente</small>
        </div>
        <button
          className="icon-btn"
          title="Limpiar chat"
          aria-label="Limpiar chat"
          disabled={busy || messages.length === 0}
          onClick={() => void clear()}
        >
          <Trash size={14} />
        </button>
        {embedded && (
          <button className="icon-btn" title="Cerrar asistente" aria-label="Cerrar asistente" onClick={onClose}>
            <X size={16} />
          </button>
        )}
      </header>

      <div
        className="floating-chat"
        ref={chatRef}
        onScroll={onChatScroll}
        role="log"
        aria-live="polite"
        aria-relevant="additions text"
        aria-label="Conversación del asistente"
      >
        {loading ? (
          <Spinner label="Cargando…" />
        ) : messages.length === 0 ? (
          <div className="floating-empty">
            <span className="empty-orb"><Sparkle size={22} /></span>
            <p>Escribí y el asistente sigue trabajando aunque cierres esta ventana.</p>
          </div>
        ) : (
          <div className="chat-messages">
            {messages.map((msg) => {
              const latest = msg.id === lastMessageID && lastUser && !posting && !sending && !mutating && !clearing
              return (
                <ChatMessage
                  key={msg.id}
                  message={msg}
                  compact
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

      {visibleError && <div className="error-box" role="alert">{visibleError}</div>}

      <AssistantPermissions active={sending} />
      <div className="floating-composer">
        <textarea
          ref={composerRef}
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder="Preguntá algo…"
          aria-label="Mensaje para el asistente"
          rows={2}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey) {
              e.preventDefault()
              void send()
            }
          }}
        />
        <button
          className="btn btn-accent"
          aria-label="Enviar mensaje"
          disabled={busy || !text.trim()}
          onClick={() => void send()}
        >
          <PaperPlaneTilt size={16} weight="fill" />
        </button>
      </div>
    </>
  )

  if (!embedded) return <div className="floating-assistant">{body}</div>

  return (
    <div
      className="floating-panel"
      role="dialog"
      aria-label="Asistente"
      id="floating-assistant-panel"
    >
      <div className="floating-assistant">{body}</div>
    </div>
  )
}
