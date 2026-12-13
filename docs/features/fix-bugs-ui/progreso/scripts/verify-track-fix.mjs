import { chromium } from '/home/raas/.npm/_npx/e41f203b7505f1fb/node_modules/playwright/index.mjs'
import fs from 'node:fs'
import path from 'node:path'

const ROOT = '/home/raas/dev/nexus'
const OUT = path.join(ROOT, 'docs/features/fix-bugs-ui/progreso')
const SHOTS = path.join(OUT, 'evidencia/fix')
const LOGS = path.join(OUT, 'evidencia/logs')
fs.mkdirSync(SHOTS, { recursive: true })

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
  'mock-running-first': mockRun(REAL_COMPLETED4, 'mock-running-first', ['running', 'pending', 'pending', 'pending'], {
    titles: ['Triage del defecto', 'Medir geometría', 'Corregir riel y dots', 'Verificar en build'],
    stages: ['triage', 'measure', 'fix', 'verify'],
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
  { name: 'mock-running-first', url: '/runs/mock-running-first' },
  { name: 'mock-all-5-states', url: '/runs/mock-all' },
  { name: 'mock-long-8-steps', url: '/runs/mock-long-8' },
  { name: 'mock-12-steps', url: '/runs/mock-12' },
]

const VIEWPORTS = [
  { tag: '1440x900', width: 1440, height: 900 },
  { tag: '375x812', width: 375, height: 812 },
]

// Runs in the page: verifica el conector de cada tramo por geometría resuelta.
function measure() {
  const track = document.querySelector('.track')
  if (!track) return { error: 'no .track' }
  const tr = track.getBoundingClientRect()
  const cs = getComputedStyle(track)
  const items = [...track.querySelectorAll('.track-item')]
  const px = (v) => Math.round((parseFloat(v) || 0) * 100) / 100
  const rect = (el) => {
    const r = el.getBoundingClientRect()
    return { left: +r.left.toFixed(2), right: +r.right.toFixed(2), top: +r.top.toFixed(2), bottom: +r.bottom.toFixed(2), width: +r.width.toFixed(2), height: +r.height.toFixed(2) }
  }
  const vertical = cs.flexDirection === 'column'
  const rows = items.map((item, i) => {
    const dot = item.querySelector('.track-dot')
    const ir = rect(item)
    const dr = rect(dot)
    const before = getComputedStyle(item, '::before')
    const after = getComputedStyle(item, '::after')
    const bWidth = px(before.width)
    const bHeight = px(before.height)
    return {
      index: i,
      status: [...dot.classList].find((c) => c.startsWith('status-'))?.replace('status-', ''),
      classes: [...item.classList].filter((c) => /^(seg|out)-/.test(c)),
      title: item.querySelector('.track-title')?.textContent,
      item: ir,
      dot: dr,
      dotCenterX: +(dr.left + dr.width / 2).toFixed(2),
      dotCenterY: +(dr.top + dr.height / 2).toFixed(2),
      dotBackground: getComputedStyle(dot).backgroundColor,
      dotOpaque: !/rgba\(/.test(getComputedStyle(dot).backgroundColor),
      titleFits: (() => {
        const t = item.querySelector('.track-title')
        const r = t.getBoundingClientRect()
        return r.right <= ir.right + 0.6 && r.left >= ir.left - 0.6
      })(),
      connector: {
        before: {
          visible: before.display !== 'none' && bWidth > 0 && bHeight > 0,
          left: +bWidth && +(ir.left + px(before.left)).toFixed(2),
          right: +(ir.left + px(before.left) + bWidth).toFixed(2),
          top: +(ir.top + px(before.top)).toFixed(2),
          bottom: +(ir.top + px(before.top) + bHeight).toFixed(2),
          width: bWidth, height: bHeight, animation: before.animationName,
          background: before.backgroundImage !== 'none' ? before.backgroundImage.slice(0, 100) : before.backgroundColor,
        },
        after: {
          visible: after.display !== 'none' && px(after.width) > 0 && px(after.height) > 0,
          left: +(ir.left + px(after.left)).toFixed(2),
          top: +(ir.top + px(after.top)).toFixed(2),
          bottom: +(ir.top + px(after.top) + px(after.height)).toFixed(2),
          width: px(after.width), height: px(after.height), animation: after.animationName,
          background: after.backgroundImage !== 'none' ? after.backgroundImage.slice(0, 100) : after.backgroundColor,
        },
      },
    }
  })
  const checks = []
  rows.forEach((r, i) => {
    if (i === 0) return
    const prev = rows[i - 1]
    if (vertical) {
      checks.push({
        check: `tramo ${i - 1}->${i} vertical: continuo desde la salida del paso previo hasta el borde del dot actual`,
        continuityVsPrevOut: +(r.connector.before.top - prev.connector.after.bottom).toFixed(2),
        endVsDotTop: +(r.connector.before.bottom - r.dot.top).toFixed(2),
        sameColumn: +(r.connector.before.left - (r.dot.left + r.dot.width / 2 - 1)).toFixed(2),
        visible: r.connector.before.visible && prev.connector.after.visible,
      })
      checks.push({
        check: `salida ${i - 1}->${i} vertical: del dot previo al borde inferior de su fila`,
        startVsPrevDotBottom: +(prev.connector.after.top - prev.dot.bottom).toFixed(2),
        endVsPrevItemBottom: +(prev.connector.after.bottom - prev.item.bottom).toFixed(2),
        visible: prev.connector.after.visible,
      })
    } else {
      checks.push({
        check: `tramo ${i - 1}->${i}: llega al borde del dot actual`,
        endVsDotLeft: +(r.connector.before.right - r.dot.left).toFixed(2),
        startVsPrevDotRight: +(r.connector.before.left - prev.dot.right).toFixed(2),
        overlapsPreviousDotInterior: +Math.max(0, Math.min(r.connector.before.right, prev.dot.right - 2) - Math.max(r.connector.before.left, prev.dot.left + 2)).toFixed(2),
        overlapsCurrentDotInterior: +Math.max(0, Math.min(r.connector.before.right, r.dot.right - 2) - Math.max(r.connector.before.left, r.dot.left + 2)).toFixed(2),
        topVsDotCenterY: +(r.connector.before.top + 1 - (r.dot.top + r.dot.height / 2)).toFixed(2),
        visible: r.connector.before.visible,
      })
    }
  })
  return {
    viewport: { w: innerWidth, h: innerHeight },
    vertical,
    scroll: { left: +track.scrollLeft.toFixed(2), scrollWidth: track.scrollWidth, clientWidth: track.clientWidth, documentScrollWidth: document.documentElement.scrollWidth },
    track: { ...rect(track), gap: cs.gap, overflowX: cs.overflowX },
    items: rows.map((r) => ({ index: r.index, status: r.status, classes: r.classes, itemWidth: r.item.width, titleFits: r.titleFits, dotOpaque: r.dotOpaque, dotBackground: r.dotBackground, animation: r.connector.before.animation, before: r.connector.before, after: r.connector.after })),
    geometryChecks: checks,
    asserts: {
      legacyRailAbsent: !document.querySelector('.track-rail') && !document.querySelector('.track-fill'),
      equalItemWidths: Math.max(...rows.map((r) => r.item.width)) - Math.min(...rows.map((r) => r.item.width)) < 0.6,
      titlesFit: rows.every((r) => r.titleFits),
      dotsOpaque: rows.every((r) => r.dotOpaque),
      noRailInsideDots: vertical
        ? checks.every((c) => !('overlapsPreviousDotInterior' in c) || c.overlapsPreviousDotInterior === 0)
        : checks.every((c) => c.overlapsPreviousDotInterior === 0 && c.overlapsCurrentDotInterior === 0),
      allSegmentsReach: checks
        .filter((c) => c.check.startsWith('tramo'))
        .every((c) => (vertical
          ? c.visible && Math.abs(c.continuityVsPrevOut) <= 1 && Math.abs(c.endVsDotTop) <= 1
          : c.visible && Math.abs(c.endVsDotLeft) <= 1 && Math.abs(c.startVsPrevDotRight) <= 1)),
      animationsOnlyRunning: rows.every((r) => {
        const beforeAnimated = r.connector.before.animation !== 'none'
        const afterAnimated = r.connector.after.animation !== 'none'
        const beforeAllowed = r.classes.includes('seg-running') || r.classes.includes('seg-advancing')
        const afterAllowed = r.classes.includes('out-running') || r.classes.includes('out-advancing')
        return (!beforeAnimated || beforeAllowed) && (!afterAnimated || afterAllowed)
      }),
      noPageOverflow: document.documentElement.scrollWidth <= innerWidth + 1,
    },
  }
}

const logLines = []
const outcomes = []
const browser = await chromium.launch({ headless: true, channel: 'chrome' })

for (const vp of VIEWPORTS) {
  const context = await browser.newContext({
    viewport: { width: vp.width, height: vp.height }, deviceScaleFactor: 1, httpCredentials: AUTH,
    locale: 'es-AR', timezoneId: 'America/Argentina/Buenos_Aires',
  })
  for (const c of CASES) {
    const page = await context.newPage()
    const errors = []
    page.on('console', (m) => { if (m.type() === 'error') errors.push(m.text()) })
    page.on('response', (r) => { if (r.status() >= 500) errors.push(`HTTP ${r.status()} ${r.url().replace(BASE, '')}`) })
    page.on('pageerror', (e) => errors.push('pageerror: ' + e.message))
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
    await page.addStyleTag({ content: '.spin,.track-item::before,.track-item::after{animation-play-state:paused !important}' })
    await page.waitForTimeout(900)
    if (!vp.tag.startsWith('375')) {
      const canScroll = await page.evaluate(() => { const t = document.querySelector('.track'); return t.scrollWidth > t.clientWidth + 1 })
      if (canScroll) await page.evaluate(() => { document.querySelector('.track').scrollLeft = document.querySelector('.track').scrollWidth })
    }
    const data = await page.evaluate(measure)
    const failed = Object.entries(data.asserts).filter(([, v]) => !v).map(([k]) => k)
    await page.locator('.track').first().screenshot({ path: path.join(SHOTS, `${c.name}-${vp.tag}.png`) })
    await page.screenshot({ path: path.join(SHOTS, `${c.name}-${vp.tag}-page.png`), fullPage: true })
    outcomes.push({ case: c.name, viewport: vp.tag, failedAsserts: failed, consoleErrors: errors, data })
    logLines.push(`[${vp.tag}] ${c.name}: vertical=${data.vertical} scroll=${data.scroll.left}/${data.scroll.scrollWidth - data.scroll.clientWidth} docW=${data.scroll.documentScrollWidth} segs=${data.items.map((i) => i.classes.find((x) => x.startsWith('seg-')) || '-').join(',')} anim=${data.items.map((i) => i.animation).join(',')} asserts=${failed.length ? 'FAIL:' + failed.join('+') : 'ok'} errs=${errors.length}`)
    await page.close()
  }
  await context.close()
}
await browser.close()

fs.writeFileSync(path.join(LOGS, 'fix-track-verify.json'), JSON.stringify(outcomes, null, 2))
fs.writeFileSync(path.join(LOGS, 'fix-track-verify.log'), logLines.join('\n') + '\n')
console.log(logLines.join('\n'))
