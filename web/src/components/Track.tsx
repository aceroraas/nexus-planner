import { Check, X, Clock, CircleNotch } from '@phosphor-icons/react'

export type TrackItem = {
  id: string
  title: string
  stage?: string
  status: string
}

function NodeIcon({ status }: { status: string }) {
  if (status === 'completed') return <Check size={15} weight="bold" />
  if (status === 'failed') return <X size={15} weight="bold" />
  if (status === 'running') return <CircleNotch size={15} weight="bold" className="spin" />
  return <Clock size={14} />
}

function statusLabel(status: string): string {
  switch (status) {
    case 'pending': return 'pendiente'
    case 'queued': return 'en cola'
    case 'running': return 'ejecutando'
    case 'waiting_approval': return 'esperando aprobación'
    case 'completed': return 'completado'
    case 'failed': return 'falló'
    case 'canceled': return 'cancelado'
    case 'skipped': return 'salteado'
    default: return status
  }
}

/**
 * Tono del tramo que llega a un paso. El conector se pinta por segmento
 * (cada paso dibuja el tramo desde el dot anterior) y se colorea según el
 * estado del paso al que llega. `advancing` es el tramo que sale de un paso
 * en ejecución, para que el avance se vea aunque el run esté en el paso 1.
 */
function segmentTone(status: string, previous?: string): string {
  if (status === 'completed') return 'completed'
  if (status === 'running') return 'running'
  if (status === 'failed') return 'failed'
  if (status === 'waiting_approval') return 'waiting_approval'
  if (status === 'canceled' || status === 'skipped') return 'pending'
  return previous === 'running' ? 'advancing' : 'pending'
}

export function Track({
  items,
  selected,
  onSelect,
  compact,
  label = 'Recorrido de pasos',
}: {
  items: TrackItem[]
  selected?: string
  onSelect?: (id: string) => void
  compact?: boolean
  label?: string
}) {
  return (
    <div className={`track ${compact ? 'track-compact' : ''}`} role="group" aria-label={label}>
      {items.map((item, index) => {
        const previous = items[index - 1]
        const next = items[index + 1]
        const className = [
          'track-item',
          selected === item.id ? 'is-selected' : '',
          previous ? `seg-${segmentTone(item.status, previous.status)}` : '',
          next ? `out-${segmentTone(next.status, item.status)}` : '',
        ].filter(Boolean).join(' ')

        return (
          <button
            key={item.id}
            type="button"
            className={className}
            aria-pressed={selected === item.id}
            aria-label={`Paso ${index + 1}: ${item.title}${item.stage ? `, ${item.stage}` : ''}, ${statusLabel(item.status)}`}
            onClick={() => onSelect?.(item.id)}
          >
            <span className={`track-dot status-${item.status}`} aria-hidden="true">
              <NodeIcon status={item.status} />
            </span>
            <span className="track-copy">
              <span className="track-index" aria-hidden="true">{String(index + 1).padStart(2, '0')}</span>
              <span className="track-title">{item.title}</span>
              {item.stage && <span className="track-stage">{item.stage}</span>}
            </span>
          </button>
        )
      })}
    </div>
  )
}
