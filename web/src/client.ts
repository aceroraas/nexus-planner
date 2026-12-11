export function newClientId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    try {
      return crypto.randomUUID()
    } catch {
      /* fall through for insecure contexts */
    }
  }
  return `web-${Date.now()}-${Math.random().toString(36).slice(2)}`
}
