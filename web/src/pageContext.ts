import { api } from './api'
import type { PageContext } from './types'

const FIXED_TITLES: Record<string, string> = {
  '/': 'Inicio',
  '/assistant': 'Asistente',
  '/channels': 'Telegram',
  '/jev': 'Decisiones con Jev',
  '/secrets': 'Secretos',
  '/mcp': 'MCP',
  '/floating': 'Asistente flotante',
}

const FETCH_TIMEOUT_MS = 1500

/**
 * Resolves the page snapshot sent with a global assistant turn. It only reads
 * the router pathname and the persisted name of the visible entity: never
 * forms, secrets, the DOM or the URL query/hash. Any fetch failure falls back
 * to the route so it can never block sending.
 */
export async function resolvePageContext(pathname: string): Promise<PageContext> {
  const route = pathname || '/'
  const fixedTitle = FIXED_TITLES[route]
  if (fixedTitle) return { route, title: fixedTitle }

  const projectID = idFrom(route, '/projects/')
  if (projectID) {
    try {
      const { project } = await api.project(projectID, timeoutSignal())
      return contextOf(route, { projectID: project.id, title: project.name })
    } catch {
      return { route }
    }
  }

  const planID = idFrom(route, '/plans/')
  if (planID) {
    try {
      const plan = await api.plan(planID, timeoutSignal())
      return contextOf(route, { planID: plan.id, projectID: plan.project_id, title: plan.name })
    } catch {
      return { route }
    }
  }

  const runID = idFrom(route, '/runs/')
  if (runID) {
    try {
      const run = await api.run(runID, timeoutSignal())
      const context: PageContext = contextOf(route, { runID: run.id, planID: run.plan_id })
      try {
        const plan = await api.plan(run.plan_id, timeoutSignal())
        context.project_id = plan.project_id
        context.title = run.title || plan.name
      } catch {
        context.title = run.title
      }
      return context
    } catch {
      return { route }
    }
  }

  return { route }
}

/**
 * Copies only the five allowlisted fields. It never spreads an API entity, so
 * path, description, steps, secrets and output can not leak into the request.
 */
function contextOf(
  route: string,
  fields: { projectID?: string; planID?: string; runID?: string; title?: string } = {},
): PageContext {
  const context: PageContext = { route }
  if (fields.projectID) context.project_id = fields.projectID
  if (fields.planID) context.plan_id = fields.planID
  if (fields.runID) context.run_id = fields.runID
  if (fields.title) context.title = fields.title
  return context
}

function idFrom(pathname: string, prefix: string): string {
  if (!pathname.startsWith(prefix)) return ''
  const rest = pathname.slice(prefix.length)
  if (!rest || rest.includes('/')) return ''
  return rest
}

function timeoutSignal(): AbortSignal | undefined {
  return typeof AbortSignal.timeout === 'function' ? AbortSignal.timeout(FETCH_TIMEOUT_MS) : undefined
}
