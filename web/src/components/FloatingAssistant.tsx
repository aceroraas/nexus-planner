import { useEffect, useRef, useState } from 'react'
import { PaperPlaneTilt, Sparkle, Trash, X } from '@phosphor-icons/react'
import { api } from '../api'
import { newClientId } from '../client'
import type { AssistantMessage, PageContext } from '../types'
import { ChatMessage } from './Chat'
import { Spinner } from './Ui'

type FloatingAssistantProps = {
  embedded?: boolean
  onClose?: () => void
  getPageContext?: () => Promise<PageContext>
}

export function FloatingAssistant({ embedded = false, onClose, getPageContext }: FloatingAssistantProps) {
  const [messages, setMessages] = useState<AssistantMessage[]>([])
  const [text, setText] = useState('')
  const [posting, setPosting] = useState(false)
  const [sending, setSending] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const chatRef = useRef<HTMLDivElement>(null)
  const composerRef = useRef<HTMLTextAreaElement>(null)
  const presenceId = useRef(newClientId())
  const postingRef = useRef(false)
  const stickToBottom = useRef(true)
  const forceScroll = useRef(false)

  useEffect(() => {
    let cancelled = false
    let first = true
    const tick = async () => {
      try {
        const [result, jobResult] = await Promise.all([api.globalAssistantMessages(), api.globalAssistantJob()])
        if (cancelled) return
        if (!postingRef.current) setMessages(result.data)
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
    if (!content || posting || sending || postingRef.current) return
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
      setText(content)
      setError((err as Error).message)
    } finally {
      postingRef.current = false
      setPosting(false)
    }
  }

  const clear = async () => {
    if (!window.confirm('¿Limpiar todo el chat del asistente?')) return
    try {
      await api.clearGlobalAssistantChat()
      setMessages([])
      setSending(false)
      stickToBottom.current = true
    } catch (err) {
      setError((err as Error).message)
    }
  }

  const busy = posting || sending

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

      <div className="floating-chat" ref={chatRef} onScroll={onChatScroll}>
        {loading ? (
          <Spinner label="Cargando…" />
        ) : messages.length === 0 ? (
          <div className="floating-empty">
            <span className="empty-orb"><Sparkle size={22} /></span>
            <p>Escribí y el asistente sigue trabajando aunque cierres esta ventana.</p>
          </div>
        ) : (
          <div className="chat-messages">
            {messages.map((msg) => <ChatMessage key={msg.id} message={msg} compact />)}
            {busy && (
              <div className="chat-msg assistant">
                <span className="chat-avatar"><Sparkle size={14} /></span>
                <div className="chat-bubble typing"><span /><span /><span /></div>
              </div>
            )}
          </div>
        )}
      </div>

      {error && <div className="error-box">{error}</div>}

      <div className="floating-composer">
        <textarea
          ref={composerRef}
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder="Preguntá algo…"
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
