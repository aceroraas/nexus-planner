import { useEffect, useRef, useState } from 'react'
import { Check, MagnifyingGlass, SpeakerHigh, Image as ImageIcon } from '@phosphor-icons/react'
import type { ModelInfo } from '../types'

export function ModelPicker({
  models,
  value,
  onChange,
  allowDefault = true,
  placeholder = 'Predeterminado de opencode',
  ariaLabel = 'Modelo',
}: {
  models: ModelInfo[]
  value: string
  onChange: (value: string) => void
  allowDefault?: boolean
  placeholder?: string
  ariaLabel?: string
}) {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [freeOnly, setFreeOnly] = useState(false)
  const [audioOnly, setAudioOnly] = useState(false)
  const [imageOnly, setImageOnly] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const searchRef = useRef<HTMLInputElement>(null)
  const selected = models.find((m) => `${m.provider_id}/${m.id}` === value)

  const close = (restoreFocus: boolean) => {
    setOpen(false)
    setQuery('')
    if (restoreFocus) triggerRef.current?.focus()
  }

  useEffect(() => {
    const onPointerDown = (event: MouseEvent) => {
      if (ref.current && !ref.current.contains(event.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', onPointerDown)
    return () => document.removeEventListener('mousedown', onPointerDown)
  }, [])

  useEffect(() => {
    if (!open) return
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        // Capture phase + stopImmediatePropagation: an Escape inside a modal
        // must close the picker, not the modal that contains it.
        event.preventDefault()
        event.stopImmediatePropagation()
        close(true)
      }
    }
    document.addEventListener('keydown', onKeyDown, true)
    return () => document.removeEventListener('keydown', onKeyDown, true)
  }, [open])

  const filtered = models.filter((m) => {
    const haystack = `${m.name} ${m.provider_id} ${m.id}`.toLowerCase()
    if (query && !haystack.includes(query.toLowerCase())) return false
    if (freeOnly && !haystack.includes('free')) return false
    if (audioOnly && !m.input.includes('audio')) return false
    if (imageOnly && !m.input.includes('image')) return false
    return true
  })

  const choose = (next: string) => {
    onChange(next)
    close(true)
  }

  return (
    <div className="model-picker" ref={ref}>
      <button
        ref={triggerRef}
        type="button"
        className="model-trigger"
        aria-label={ariaLabel}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        onKeyDown={(event) => {
          if (event.key === 'ArrowDown') {
            event.preventDefault()
            setOpen(true)
            window.requestAnimationFrame(() => searchRef.current?.focus())
          }
        }}
      >
        <span>
          <strong>{selected?.name ?? placeholder}</strong>
          {selected && <small>{selected.provider_id}</small>}
        </span>
        {selected && <span className="model-badges">
          {selected.input.includes('audio') && <SpeakerHigh size={11} />}
          {selected.input.includes('image') && <ImageIcon size={11} />}
        </span>}
      </button>
      {open && (
        <div className="model-popover" role="dialog" aria-label={ariaLabel}>
          <div className="model-search">
            <MagnifyingGlass size={14} aria-hidden="true" />
            <input
              ref={searchRef}
              autoFocus
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Buscar por nombre, proveedor o free…"
              aria-label="Buscar modelo"
            />
          </div>
          <div className="model-filters">
            <button type="button" className={freeOnly ? 'active' : ''} aria-pressed={freeOnly} onClick={() => setFreeOnly((v) => !v)}>free</button>
            <button type="button" className={audioOnly ? 'active' : ''} aria-pressed={audioOnly} onClick={() => setAudioOnly((v) => !v)}>audio</button>
            <button type="button" className={imageOnly ? 'active' : ''} aria-pressed={imageOnly} onClick={() => setImageOnly((v) => !v)}>imagen</button>
            <span>{filtered.length}</span>
          </div>
          <div className="model-list" role="listbox" aria-label={ariaLabel}>
            {allowDefault && (
              <button
                type="button"
                role="option"
                aria-selected={value === ''}
                className={`model-option ${value === '' ? 'active' : ''}`}
                onClick={() => choose('')}
              >
                <span><strong>{placeholder}</strong><small>usa la política de opencode</small></span>
                {value === '' && <Check size={14} aria-hidden="true" />}
              </button>
            )}
            {filtered.map((m) => {
              const id = `${m.provider_id}/${m.id}`
              return (
                <button
                  type="button"
                  role="option"
                  aria-selected={value === id}
                  key={id}
                  className={`model-option ${value === id ? 'active' : ''}`}
                  onClick={() => choose(id)}
                >
                  <span>
                    <strong>{m.name}</strong>
                    <small>{m.provider_id} · {Math.round(m.context / 1000)}k ctx</small>
                  </span>
                  <span className="model-badges">
                    {m.name.toLowerCase().includes('free') && <em>free</em>}
                    {m.input.includes('audio') && <SpeakerHigh size={11} />}
                    {m.input.includes('image') && <ImageIcon size={11} />}
                    {value === id && <Check size={14} aria-hidden="true" />}
                  </span>
                </button>
              )
            })}
            {filtered.length === 0 && <p className="muted model-empty">Sin modelos con ese filtro.</p>}
          </div>
        </div>
      )}
    </div>
  )
}
