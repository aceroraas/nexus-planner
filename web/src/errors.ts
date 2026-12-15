/**
 * A failed HTTP request. `status` is 0 when the daemon could not be reached.
 * `detail` keeps the server's technical detail for debugging without dumping
 * it into the user-facing message.
 */
export class ApiError extends Error {
  status: number
  detail?: string

  constructor(status: number, message: string, detail?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.detail = detail
  }
}

export function isAbortError(err: unknown): boolean {
  if (err instanceof DOMException) return err.name === 'AbortError'
  return err instanceof Error && err.name === 'AbortError'
}

export function isApiError(err: unknown): err is ApiError {
  return err instanceof ApiError
}

export function isNotFound(err: unknown): boolean {
  return isApiError(err) && err.status === 404
}

export function friendlyError(err: unknown): string {
  if (isAbortError(err)) return 'La solicitud se canceló.'
  if (isApiError(err)) return err.message
  const message = err instanceof Error ? err.message : String(err)
  if (/NetworkError|Failed to fetch|Load failed|fetch resource|network error/i.test(message)) {
    return 'No pude conectar con Nexus. Revisá que el daemon esté activo y reintentá.'
  }
  return message || 'Ocurrió un error inesperado.'
}

/** Same user-facing error plus the server's detail when it adds information. */
export function errorWithDetail(err: unknown): string {
  const message = friendlyError(err)
  if (isApiError(err) && err.detail && !message.includes(err.detail)) {
    return `${message} — ${err.detail}`
  }
  return message
}
