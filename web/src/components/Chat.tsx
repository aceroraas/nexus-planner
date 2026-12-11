import { Link } from 'react-router-dom'
import { ArrowRight, Sparkle, User } from '@phosphor-icons/react'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import type { AssistantActionResult, AssistantMessage } from '../types'

export function ChatMessage({ message, compact = false }: { message: AssistantMessage; compact?: boolean }) {
  const actions = parseActions(message.actions)
  const isUser = message.role === 'user'
  return (
    <div className={`chat-msg ${isUser ? 'user' : 'assistant'}`}>
      <span className="chat-avatar">{isUser ? <User size={14} /> : <Sparkle size={14} />}</span>
      <div className="chat-content">
        <div className="chat-bubble markdown">
          <ReactMarkdown remarkPlugins={[remarkGfm]}>{message.content}</ReactMarkdown>
        </div>
        {!compact && actions.length > 0 && (
          <div className="chat-actions">
            {actions.map((action, index) => <ActionCard key={index} action={action} />)}
          </div>
        )}
      </div>
    </div>
  )
}

export function ActionCard({ action }: { action: AssistantActionResult }) {
  const link =
    action.run_id ? `/runs/${action.run_id}` :
    action.plan_id ? `/plans/${action.plan_id}` :
    null
  return (
    <div className={`action-card ${action.ok ? 'ok' : 'bad'}`}>
      <span className="action-type">{action.type}</span>
      <span>{action.detail}</span>
      {link && <Link to={link}>Abrir <ArrowRight size={12} /></Link>}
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
