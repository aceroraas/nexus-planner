export const JEV_MODE_OPTIONS = [
  { value: 'off', label: 'Apagado' },
  { value: 'shadow', label: 'Sombra (registra, no actúa)' },
  { value: 'on', label: 'Activo (auditoría por ahora; actúa en la próxima entrega)' },
] as const

export const JEV_ACTION_LABELS: Record<string, string> = {
  continue: 'Continuar',
  retry: 'Reintentar',
  escalate: 'Escalar a modelo fuerte',
  human: 'Pedir humano',
}

export function jevModeLabel(mode: string | undefined): string {
  switch (mode) {
    case 'shadow': return 'Sombra'
    case 'on': return 'Activo'
    case 'off': return 'Apagado'
    case '': return 'Heredar'
    default: return mode || 'Heredar'
  }
}

export function jevActionLabel(action: string | undefined): string {
  if (!action) return '—'
  return JEV_ACTION_LABELS[action] ?? action
}
