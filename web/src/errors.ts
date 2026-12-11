export function friendlyError(err: unknown): string {
  const message = err instanceof Error ? err.message : String(err)
  if (/NetworkError|Failed to fetch|Load failed|fetch resource|network error/i.test(message)) {
    return 'No pude conectar con Nexus. Revisá que el daemon esté activo y reintentá.'
  }
  return message
}
