import { memo } from 'react'
import { Link } from 'react-router-dom'
import { ArrowRight, Sparkle, User } from '@phosphor-icons/react'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import type { AssistantActionResult, AssistantMessage } from '../types'
import { attachmentURL } from '../api'

export const ChatMessage = memo(function ChatMessage({
  message,
  compact = false,
  onResend,
  onUndo,
  actionsDisabled = false,
}: {
  message: AssistantMessage
  compact?: boolean
  onResend?: () => void
  onUndo?: () => void
  actionsDisabled?: boolean
}) {
  const actions = parseActions(message.actions)
  const isUser = message.role === 'user'
  return (
    <div className={`chat-msg ${isUser ? 'user' : 'assistant'}`}>
      <span className="chat-avatar">{isUser ? <User size={14} /> : <Sparkle size={14} />}</span>
      <div className="chat-content">
        {message.attachments && message.attachments.length > 0 && (
          <div className="chat-attachments">
            {message.attachments.map((a, index) => (
              a.mime.startsWith('image/') ? (
                <a key={index} href={a.data || attachmentURL(a.id ?? '')} target="_blank" rel="noreferrer">
                  <img src={a.data || attachmentURL(a.id ?? '')} alt={a.name} loading="lazy" />
                </a>
              ) : (
                <span key={index} className="attachment-chip">{a.name}</span>
              )
            ))}
          </div>
        )}
        <div className="chat-bubble markdown">
          <ReactMarkdown remarkPlugins={[remarkGfm]}>{message.content}</ReactMarkdown>
        </div>
        {!compact && actions.length > 0 && (
          <div className="chat-actions">
            {actions.map((action, index) => <ActionCard key={index} action={action} />)}
          </div>
        )}
        {(onResend || onUndo) && (
          <div className="chat-msg-actions">
            {onResend && (
              <button type="button" className="chat-msg-action" disabled={actionsDisabled} onClick={onResend}>
                Reenviar
              </button>
            )}
            {onUndo && (
              <button type="button" className="chat-msg-action" disabled={actionsDisabled} onClick={onUndo}>
                Deshacer
              </button>
            )}
          </div>
        )}
      </div>
    </div>
  )
})

// Polling returns a fresh array every tick. Keeping the previous array when the
// content is identical stops every markdown bubble from re-rendering.
export function messagesEqual(a: AssistantMessage[], b: AssistantMessage[]): boolean {
  if (a === b) return true
  if (a.length !== b.length) return false
  for (let i = 0; i < a.length; i++) {
    if (a[i].id !== b[i].id || a[i].content !== b[i].content || a[i].actions !== b[i].actions) return false
  }
  return true
}

export function ActionCard({ action }: { action: AssistantActionResult }) {
  const link = action.link ??
    (action.run_id ? `/runs/${action.run_id}` :
    action.plan_id ? `/plans/${action.plan_id}` :
    action.project_id ? `/projects/${action.project_id}` :
    null)
  return (
    <div className={`action-card ${action.handoff ? 'handoff' : action.ok ? 'ok' : 'bad'}`}>
      <span className="action-type">{action.type}</span>
      <span>{action.detail}</span>
      {link && <Link to={link}>{action.handoff ? 'Ir a decidir' : 'Abrir'} <ArrowRight size={12} /></Link>}
    </div>
  )
}

export function parseActions(raw: string): AssistantActionResult[] {
  if (!raw) return []
  try {
    const parsed = JSON.parse(raw) as AssistantActionResult[]
    return Array.isArray(parsed) ? parsed : []
  } catch {
    return []
  }
}
