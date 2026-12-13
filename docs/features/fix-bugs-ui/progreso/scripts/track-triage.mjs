import { chromium } from '/home/raas/.npm/_npx/e41f203b7505f1fb/node_modules/playwright/index.mjs'
import fs from 'node:fs'
import path from 'node:path'

const ROOT = '/home/raas/dev/nexus'
const OUT = path.join(ROOT, 'docs/features/fix-bugs-ui/progreso')
const SHOTS = path.join(OUT, 'evidencia')
const LOGS = path.join(OUT, 'evidencia/logs')
fs.mkdirSync(SHOTS, { recursive: true })
fs.mkdirSync(LOGS, { recursive: true })

const env = Object.fromEntries(
  fs.readFileSync(path.join(ROOT, 'data/nexusd.env'), 'utf8').split('\n').filter((l) => l.includes('='))
    .map((l) => [l.slice(0, l.indexOf('=')), l.slice(l.indexOf('=') + 1)]),
)
const AUTH = { username: env.NEXUS_AUTH_USER || 'nexus', password: env.NEXUS_AUTH_PASSWORD }
const API = 'http://127.0.0.1:8080'
const BASE = 'http://localhost:5173'

async function apiJSON(p) {
  const res = await fetch(API + p, { headers: { Authorization: 'Basic ' + Buffer.from(`${AUTH.username}:${AUTH.password}`).toString('base64') } })
  if (!res.ok) throw new Error(`${p} -> ${res.status}`)
  return res.json()
}

const REAL_RUNNING = await apiJSON('/api/runs/894604b0-2cd4-40da-9304-69d5bb957717')
const REAL_COMPLETED6 = await apiJSON('/api/runs/a61f5c6d-45cc-4a66-85fe-709fc13e0577')
const REAL_COMPLETED4 = await apiJSON('/api/runs/fbc02080-a0a7-4b63-a887-5ffa06fa4860')

const clone = (o) => JSON.parse(JSON.stringify(o))

function mockRun(base, id, statuses, opts = {}) {
  const run = clone(base)
  run.id = id
  run.status = opts.runStatus || 'running'
  run.steps = statuses.map((st, i) => {
    const src = base.steps[i % base.steps.length]
    return {
      ...src,
      id: `${id}-step-${i}`,
      step_id: `${id}-src-${i}`,
      position: i,
      status: st,
      title: opts.titles?.[i] ?? src.title,
      stage: opts.stages?.[i] ?? src.stage,
      session_id: st === 'running' || st === 'waiting_approval' ? src.session_id : '',
      started_at: src.started_at,
    }
  })
  return run
}

const MOCKS = {
  'mock-failed': mockRun(REAL_COMPLETED4, 'mock-failed', ['completed', 'completed', 'failed', 'pending'], {
    runStatus: 'failed',
    titles: ['Triage del defecto', 'Medir geometría', 'Corregir riel y dots', 'Verificar en build'],
    stages: ['triage', 'fix', 'fix', 'verify'],
  }),
  'mock-waiting': mockRun(REAL_COMPLETED4, 'mock-waiting', ['completed', 'waiting_approval', 'pending', 'pending'], {
    runStatus: 'waiting_approval',
    titles: ['Triage del defecto', 'Aprobar migración del riel', 'Corregir riel y dots', 'Verificar en build'],
    stages: ['triage', 'approval', 'fix', 'verify'],
  }),
  'mock-all': mockRun(REAL_COMPLETED6, 'mock-all', ['completed', 'running', 'waiting_approval', 'failed', 'pending'], {
    titles: ['Triage del defecto', 'Medir geometría del track', 'Aprobar cambio de estilos', 'Aplicar fix del riel', 'Verificar desktop y mobile'],
    stages: ['triage', 'measure', 'approval', 'fix', 'verify'],
  }),
  'mock-long-8': mockRun(REAL_COMPLETED6, 'mock-long-8', ['completed', 'completed', 'completed', 'completed', 'running', 'pending', 'pending', 'pending'], {
    titles: ['Triage del defecto reportado', 'Medir geometría del riel', 'Aprobar cambio de estilos', 'Aplicar fix en Track.tsx',
      'Verificar desktop 1440', 'Verificar mobile 375', 'Rebuild embebido', 'Documentar resultado'],
    stages: ['triage', 'measure', 'approval', 'fix', 'verify', 'verify', 'deploy', 'docs'],
  }),
  'mock-12': mockRun(REAL_COMPLETED6, 'mock-12', ['completed', 'completed', 'completed', 'completed', 'completed', 'running', 'pending', 'pending', 'pending', 'pending', 'pending', 'pending'], {
    titles: Array.from({ length: 12 }, (_, i) => `Paso ${i + 1} del recorrido largo`),
    stages: Array.from({ length: 12 }, (_, i) => ['triage', 'measure', 'fix', 'verify'][i % 4]),
  }),
}

const CASES = [
  { name: 'real-running-3', url: '/runs/894604b0-2cd4-40da-9304-69d5bb957717' },
  { name: 'real-completed-6', url: '/runs/a61f5c6d-45cc-4a66-85fe-709fc13e0577' },
  { name: 'mock-failed', url: '/runs/mock-failed' },
  { name: 'mock-waiting-approval', url: '/runs/mock-waiting' },
  { name: 'mock-all-5-states', url: '/runs/mock-all' },
  { name: 'mock-long-8-steps', url: '/runs/mock-long-8' },
  { name: 'mock-12-steps', url: '/runs/mock-12' },
]

const VIEWPORTS = [
  { tag: '1440x900', width: 1440, height: 900 },
  { tag: '375x812', width: 375, height: 812 },
]

// Self-contained in-page measurement (serialized by page.evaluate).
function measure(scrollToEnd = false) {
  const track = document.querySelector('.track')
  if (!track) return { error: 'no .track' }
  if (scrollToEnd) track.scrollLeft = track.scrollWidth
  const trackRect = track.getBoundingClientRect()
  const cs = getComputedStyle(track)
  const rail = document.querySelector('.track-rail')
  const fill = document.querySelector('.track-fill')

  const box = (el) => {
    const r = el.getBoundingClientRect()
    return { left: +r.left.toFixed(2), right: +r.right.toFixed(2), top: +r.top.toFixed(2), bottom: +r.bottom.toFixed(2), height: +r.height.toFixed(2), width: +r.width.toFixed(2) }
  }

  const railInfo = rail ? (() => {
    const r = box(rail)
    const s = getComputedStyle(rail)
    return {
      ...r, relLeft: +(r.left - trackRect.left).toFixed(2), relRight: +(r.right - trackRect.left).toFixed(2),
      cssLeft: s.left, cssRight: s.right, cssTop: s.top, cssHeight: s.height,
      display: s.display, opacity: s.opacity, zIndex: s.zIndex, background: s.backgroundColor, position: s.position,
      visible: s.display !== 'none' && +s.opacity > 0 && r.width > 0,
    }
  })() : null

  const fillInfo = fill ? (() => {
    const r = box(fill)
    const s = getComputedStyle(fill)
    return {
      ...r, relLeft: +(r.left - trackRect.left).toFixed(2), relRight: +(r.right - trackRect.left).toFixed(2),
      cssLeft: s.left, cssWidth: s.width, cssTop: s.top, opacity: s.opacity, zIndex: s.zIndex,
      backgroundImage: s.backgroundImage.slice(0, 120), boxShadow: s.boxShadow, animation: s.animationName,
      visible: s.display !== 'none' && r.width > 0,
    }
  })() : null

  const parseColor = (str) => {
    const m = str.match(/rgba?\(([^)]+)\)/)
    if (!m) return null
    const p = m[1].split(/[,\s/]+/).filter(Boolean).map(Number)
    return { r: p[0], g: p[1], b: p[2], a: p.length > 3 ? p[3] : 1 }
  }
  const lum = ({ r, g, b }) => {
    const f = (v) => { const c = v / 255; return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4) }
    return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b)
  }
  const contrast = (a, b) => ((Math.max(lum(a), lum(b)) + 0.05) / (Math.min(lum(a), lum(b)) + 0.05))
  const over = (top, under) => ({ r: top.a * top.r + (1 - top.a) * under.r, g: top.a * top.g + (1 - top.a) * under.g, b: top.a * top.b + (1 - top.a) * under.b })

  const items = [...track.querySelectorAll('.track-item')]
  const n = items.length
  const railColor = parseColor(railInfo?.background || 'rgb(35,42,52)')
  const dots = items.map((item, index) => {
    const dot = item.querySelector('.track-dot')
    const dr = dot.getBoundingClientRect()
    const ds = getComputedStyle(dot)
    const bg = parseColor(ds.backgroundColor)
    // interior of the dot, inside its 2px border
    const inner = { left: dr.left + 2, right: dr.right - 2, top: dr.top + 2, bottom: dr.bottom - 2 }
    const overlap = (r) => {
      if (!r) return { x: 0, y: 0 }
      const x = Math.max(0, Math.min(inner.right, r.right) - Math.max(inner.left, r.left))
      const y = Math.max(0, Math.min(inner.bottom, r.top + r.height) - Math.max(inner.top, r.top))
      return { x: +x.toFixed(2), y: +y.toFixed(2) }
    }
    const railIn = overlap(railInfo?.visible ? railInfo : null)
    const fillIn = overlap(fillInfo?.visible ? fillInfo : null)
    // icon ink area: 15px glyph centred in the 30px dot
    const inkTop = dr.top + dr.height / 2 - 7.5
    const inkBottom = dr.top + dr.height / 2 + 7.5
    const inkY = railInfo?.visible ? Math.max(0, Math.min(inkBottom, railInfo.top + railInfo.height) - Math.max(inkTop, railInfo.top)) : 0
    const inkX = railInfo?.visible ? Math.max(0, Math.min(dr.right - 2, railInfo.right) - Math.max(dr.left + 2, railInfo.left)) : 0
    const expectedCenter = trackRect.left + ((index + 0.5) / n) * trackRect.width
    const comp = bg ? over(bg, railColor) : null
    const itemRect = item.getBoundingClientRect()
    return {
      index,
      status: [...dot.classList].filter((c) => c.startsWith('status-')).join(' ').replace('status-', ''),
      title: item.querySelector('.track-title')?.textContent,
      item: { width: +itemRect.width.toFixed(2), left: +itemRect.left.toFixed(2) },
      dot: { left: +dr.left.toFixed(2), right: +dr.right.toFixed(2), top: +dr.top.toFixed(2), bottom: +dr.bottom.toFixed(2), width: +dr.width.toFixed(2), height: +dr.height.toFixed(2), centerX: +(dr.left + dr.width / 2).toFixed(2), centerY: +(dr.top + dr.height / 2).toFixed(2) },
      dotBackground: ds.backgroundColor,
      dotBgAlpha: bg ? bg.a : 1,
      dotBorder: ds.borderColor,
      dotBorderStyle: ds.borderStyle,
      dotBorderWidth: ds.borderWidth,
      itemZIndex: getComputedStyle(item).zIndex,
      dotZIndex: ds.zIndex,
      railOverlapInsideDot: railIn,
      fillOverlapInsideDot: fillIn,
      railVisibleThroughDot: bg ? bg.a < 0.98 && railIn.x > 0 && railIn.y > 0 : false,
      compositeThroughDot: comp ? `rgb(${comp.r.toFixed(1)}, ${comp.g.toFixed(1)}, ${comp.b.toFixed(1)})` : null,
      compositeContrastVsPanel: comp ? +contrast(comp, { r: 17, g: 21, b: 27 }).toFixed(2) : null,
      centerDriftPx: +(dr.left + dr.width / 2 - expectedCenter).toFixed(2),
      iconInkOverlap: { x: +inkX.toFixed(2), y: +inkY.toFixed(2), area: +(inkX * inkY).toFixed(2) },
    }
  })

  const lastDot = dots[dots.length - 1]
  const firstDot = dots[0]
  return {
    viewport: { w: innerWidth, h: innerHeight },
    scrollLeft: +track.scrollLeft.toFixed(2),
    track: {
      left: +trackRect.left.toFixed(2), width: +trackRect.width.toFixed(2), padding: cs.padding, gap: cs.gap,
      overflowX: cs.overflowX, scrollWidth: track.scrollWidth, clientWidth: track.clientWidth,
      hasHorizontalScroll: track.scrollWidth > track.clientWidth + 1, scrollRange: track.scrollWidth - track.clientWidth,
      background: cs.backgroundColor, flexDirection: cs.flexDirection,
    },
    rail: railInfo,
    fill: fillInfo,
    dots,
    geometry: {
      railStartVsFirstDotCenter: railInfo ? +(railInfo.left - firstDot.dot.centerX).toFixed(2) : null,
      railEndVsLastDotCenter: railInfo ? +(railInfo.right - lastDot.dot.centerX).toFixed(2) : null,
      railEndVsLastDotRightEdge: railInfo ? +(railInfo.right - lastDot.dot.right).toFixed(2) : null,
      railEndVsTrackRight: railInfo ? +(railInfo.right - trackRect.right).toFixed(2) : null,
      fillEndVsLastDotCenter: fillInfo ? +(fillInfo.right - lastDot.dot.centerX).toFixed(2) : null,
      fillEndVsLastDotLeftEdge: fillInfo ? +(fillInfo.right - lastDot.dot.left).toFixed(2) : null,
      fillEndVsFirstDotCenter: fillInfo ? +(fillInfo.right - firstDot.dot.centerX).toFixed(2) : null,
      railTopVsDotCenterY: railInfo ? +(railInfo.top - dots[0].dot.centerY).toFixed(2) : null,
      maxDotDriftPx: Math.max(...dots.map((d) => Math.abs(d.centerDriftPx))),
    },
    queries: {
      dotsCrossedByRail: dots.filter((d) => d.railVisibleThroughDot).length,
      dotsWithIconInkCrossed: dots.filter((d) => d.iconInkOverlap.area > 0 && d.railVisibleThroughDot).length,
    },
  }
}

const outcomes = []
const logLines = []

const browser = await chromium.launch({ headless: true, channel: 'chrome' })

async function openCase(context, c, vp) {
  const page = await context.newPage()
  const errors = []
  page.on('console', (m) => { if (m.type() === 'error') errors.push(m.text()) })
  page.on('pageerror', (e) => errors.push('pageerror: ' + e.message))
  page.on('response', (r) => { if (r.status() >= 400) errors.push(`HTTP ${r.status()} ${r.url().replace(BASE, '')}`) })
  await page.route('**/api/runs/**', async (route) => {
    const url = route.request().url()
    const id = url.split('/api/runs/')[1].split(/[/?]/)[0]
    if (id.startsWith('mock-')) {
      if (url.includes('/chat')) return route.fulfill({ status: 200, contentType: 'application/json', body: '{"data":[]}' })
      if (url.includes('/permissions')) return route.fulfill({ status: 200, contentType: 'application/json', body: '{"data":[]}' })
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(MOCKS[id]) })
    }
    return route.continue()
  })
  await page.goto(BASE + c.url, { waitUntil: 'networkidle' })
  await page.waitForSelector('.track-dot', { timeout: 20000 })
  await page.addStyleTag({ content: '*{animation-play-state:paused !important; caret-color:transparent !important}' })
  await page.waitForTimeout(600)
  return { page, errors }
}

for (const vp of VIEWPORTS) {
  const context = await browser.newContext({
    viewport: { width: vp.width, height: vp.height }, deviceScaleFactor: 1, httpCredentials: AUTH,
    locale: 'es-AR', timezoneId: 'America/Argentina/Buenos_Aires',
  })
  for (const c of CASES) {
    const { page, errors } = await openCase(context, c, vp)
    const data = await page.evaluate(measure, false)
    const scrolled = (await page.evaluate(() => document.querySelector('.track').scrollWidth > document.querySelector('.track').clientWidth + 1))
      ? await page.evaluate(measure, true)
      : null

    fs.writeFileSync(path.join(LOGS, `geom-${c.name}-${vp.tag}.json`), JSON.stringify({ case: c.name, viewport: vp.tag, url: c.url, data, scrolledToEnd: scrolled, consoleErrors: errors }, null, 2))

    await page.screenshot({ path: path.join(SHOTS, `${c.name}-${vp.tag}-page.png`), fullPage: true })
    await page.locator('.run-overview').first().screenshot({ path: path.join(SHOTS, `${c.name}-${vp.tag}-track.png`) }).catch(() => {})
    if (scrolled) {
      await page.screenshot({ path: path.join(SHOTS, `${c.name}-${vp.tag}-scroll-end.png`) })
      await page.evaluate(() => { document.querySelector('.track').scrollLeft = 0 })
    }

    outcomes.push({ case: c.name, viewport: vp.tag, data, scrolled, consoleErrors: errors })
    logLines.push(`[${vp.tag}] ${c.name}: rail=${data.rail ? `x[${data.rail.relLeft},${data.rail.relRight}] w=${data.rail.width} display=${data.rail.display} opacity=${data.rail.opacity} bg=${data.rail.background}` : 'none'} fill=${data.fill ? `x[${data.fill.relLeft},${data.fill.relRight}] w=${data.fill.width} visible=${data.fill.visible}` : 'none'} scroll=${data.track.hasHorizontalScroll}(${data.track.scrollRange}px) geom=${JSON.stringify(data.geometry)} crossed=${data.queries.dotsCrossedByRail}/${data.dots.length} errs=${errors.length}`)
    await page.close()
  }
  await context.close()
}

// zoomed (HiDPI) crops for the 1440 desktop cases where the line crosses the icons
{
  const zoom = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 3, httpCredentials: AUTH, locale: 'es-AR' })
  for (const name of ['real-completed-6', 'mock-failed', 'mock-all-5-states']) {
    const { page } = await openCase(zoom, CASES.find((c) => c.name === name), { tag: '1440x900' })
    await page.locator('.track').first().screenshot({ path: path.join(SHOTS, `${name}-1440x900-track-zoom3x.png`) })
    await page.close()
  }
  await zoom.close()
}

await browser.close()
fs.writeFileSync(path.join(LOGS, 'measure.log'), logLines.join('\n') + '\n')
fs.writeFileSync(path.join(LOGS, 'raw.json'), JSON.stringify(outcomes, null, 2))
console.log(logLines.join('\n'))
