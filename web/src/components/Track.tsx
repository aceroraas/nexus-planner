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

export function Track({
  items,
  selected,
  onSelect,
  compact,
}: {
  items: TrackItem[]
  selected?: string
  onSelect?: (id: string) => void
  compact?: boolean
}) {
  const n = Math.max(items.length, 1)
  const center = (index: number) => ((index + 0.5) / n) * 100
  const first = center(0)
  const last = center(items.length - 1)
  let lastActive = -1
  items.forEach((item, index) => {
    if (item.status === 'completed' || item.status === 'running') lastActive = index
  })
  const fillTo = lastActive < 0 ? first : center(lastActive)

  return (
    <div className={`track ${compact ? 'track-compact' : ''}`}>
      <div className="track-rail" style={{ left: `${first}%`, right: `${100 - last}%` }} />
      {lastActive >= 0 && (
        <div
          className="track-fill"
          style={{
            left: `${first}%`,
            width: `${Math.max(fillTo - first, 0)}%`,
            animation: items[lastActive]?.status === 'running' ? 'flow 1.6s linear infinite' : undefined,
          }}
        />
      )}
      {items.map((item, index) => (
        <button
          key={item.id}
          type="button"
          className={`track-item ${selected === item.id ? 'is-selected' : ''}`}
          onClick={() => onSelect?.(item.id)}
        >
          <span className={`track-dot status-${item.status}`}>
            <NodeIcon status={item.status} />
          </span>
          <span className="track-copy">
            <span className="track-index">{String(index + 1).padStart(2, '0')}</span>
            <span className="track-title">{item.title}</span>
            {item.stage && <span className="track-stage">{item.stage}</span>}
          </span>
        </button>
      ))}
    </div>
  )
}
