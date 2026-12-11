import { X } from '@phosphor-icons/react'
import type { ReactNode } from 'react'

export function Modal({
  title,
  children,
  onClose,
  wide,
}: {
  title: string
  children: ReactNode
  onClose: () => void
  wide?: boolean
}) {
  return (
    <div className="modal-backdrop" onMouseDown={onClose}>
      <div
        className={`modal ${wide ? 'modal-wide' : ''}`}
        onMouseDown={(event) => event.stopPropagation()}
      >
        <div className="modal-head">
          <h2>{title}</h2>
          <button className="icon-btn" onClick={onClose} aria-label="Cerrar">
            <X size={18} />
          </button>
        </div>
        <div className="modal-body">{children}</div>
      </div>
    </div>
  )
}

export function Spinner({ label }: { label?: string }) {
  return (
    <div className="spinner-wrap">
      <span className="spinner" />
      {label && <span>{label}</span>}
    </div>
  )
}

export function EmptyState({
  title,
  hint,
  action,
}: {
  title: string
  hint: string
  action?: ReactNode
}) {
  return (
    <div className="empty">
      <div className="empty-orb" />
      <h3>{title}</h3>
      <p>{hint}</p>
      {action}
    </div>
  )
}

export function StatusPill({ status, label }: { status: string; label?: string }) {
  return <span className={`pill pill-${status}`}>{label ?? status}</span>
}

export function ErrorBox({ error }: { error: string | null }) {
  if (!error) return null
  return <div className="error-box">{error}</div>
}
