import { useCallback, useEffect, useState } from 'react'
import { ArrowsClockwise, Brain, DownloadSimple, Key, Trash } from '@phosphor-icons/react'
import { api } from '../api'
import { friendlyError } from '../errors'
import { Modal, Spinner } from '../components/Ui'
import type { CalibrationReport, JevState, Project, TelemetryState } from '../types'

const calibrationTypeLabel: Record<string, string> = {
  step: 'Pasos',
  failure: 'Fallos',
  route: 'Ruteo',
  permission: 'Permisos',
  analysis: 'Análisis tipado',
  review: 'Revisión de plan',
}

function percent(value: number): string {
  return `${(value * 100).toFixed(1)}%`
}

export function JevPage() {
  const [state, setState] = useState<JevState | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [formOpen, setFormOpen] = useState(false)
  const [apiKey, setApiKey] = useState('')
  const [formError, setFormError] = useState<string | null>(null)
  const [busy, setBusy] = useState<'activate' | 'test' | 'remove' | null>(null)
  const [projects, setProjects] = useState<Project[]>([])
  const [projectId, setProjectId] = useState('')
  const [calibration, setCalibration] = useState<CalibrationReport | null>(null)
  const [calibrationError, setCalibrationError] = useState<string | null>(null)
  const [calibrationLoading, setCalibrationLoading] = useState(false)
  const [telemetry, setTelemetry] = useState<TelemetryState | null>(null)
  const [telemetryError, setTelemetryError] = useState<string | null>(null)
  const [telemetryBusy, setTelemetryBusy] = useState<'toggle' | 'clear' | 'learning' | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const next = await api.jevStatus()
      setState(next)
      setLoadError(null)
    } catch (err) {
      setLoadError(friendlyError(err))
    } finally {
      setLoading(false)
    }
  }, [])
  useEffect(() => { void load() }, [load])

  const loadCalibration = useCallback(async (selectedProject: string) => {
    setCalibrationLoading(true)
    try {
      const report = await api.jevCalibration(selectedProject || undefined)
      setCalibration(report)
      setCalibrationError(null)
    } catch (err) {
      setCalibrationError(friendlyError(err))
    } finally {
      setCalibrationLoading(false)
    }
  }, [])

  const loadTelemetry = useCallback(async () => {
    try {
      const next = await api.telemetry()
      setTelemetry(next)
      setTelemetryError(null)
    } catch (err) {
      setTelemetryError(friendlyError(err))
    }
  }, [])

  useEffect(() => {
    void api.projects().then((result) => setProjects(result.data)).catch(() => undefined)
  }, [])
  useEffect(() => {
    void loadTelemetry()
    void loadCalibration(projectId)
  }, [loadTelemetry, loadCalibration, projectId])

  const toggleTelemetry = async () => {
    if (!telemetry || telemetryBusy) return
    setTelemetryBusy('toggle')
    setTelemetryError(null)
    try {
      const next = await api.updateTelemetry(!telemetry.enabled)
      setTelemetry(next)
      await loadCalibration(projectId)
    } catch (err) {
      setTelemetryError(friendlyError(err))
    } finally {
      setTelemetryBusy(null)
    }
  }

  const clearTelemetry = async () => {
    if (telemetryBusy) return
    if (!window.confirm('¿Borrar los registros simples de telemetría (pasos, eventos, esperas y revisiones)? No se borra lo aprendido ni la auditoría de seguridad.')) return
    setTelemetryBusy('clear')
    setTelemetryError(null)
    try {
      const result = await api.clearTelemetry()
      setTelemetry(result.state)
      await loadCalibration(projectId)
      setNotice(`Telemetría simple borrada: ${result.cleared} registros. Lo aprendido se conserva.`)
    } catch (err) {
      setTelemetryError(friendlyError(err))
    } finally {
      setTelemetryBusy(null)
    }
  }

  const clearLearning = async () => {
    if (telemetryBusy) return
    if (!window.confirm('¿Vaciar todo el aprendizaje y la auditoría de seguridad? Esto borra agregados, outcomes, seguridad y también los registros simples. No se puede deshacer.')) return
    setTelemetryBusy('learning')
    setTelemetryError(null)
    try {
      const result = await api.clearLearning()
      setTelemetry(result.state)
      await loadCalibration(projectId)
      setNotice('Aprendizaje y auditoría de seguridad vaciados. La telemetría queda en cero.')
    } catch (err) {
      setTelemetryError(friendlyError(err))
    } finally {
      setTelemetryBusy(null)
    }
  }

  const openForm = () => {
    setApiKey('')
    setFormError(null)
    setFormOpen(true)
  }

  const activate = async (event: React.FormEvent) => {
    event.preventDefault()
    const key = apiKey.trim()
    if (!key || busy) return
    setBusy('activate')
    setFormError(null)
    setNotice(null)
    try {
      const next = await api.activateJev({ provider: 'openrouter', api_key: key })
      setState(next)
      setFormOpen(false)
      setApiKey('')
      setNotice(`Decisiones con Jev activadas · OpenRouter respondió en ${next.latency_ms} ms.`)
      void loadTelemetry()
      void loadCalibration(projectId)
    } catch (err) {
      setFormError(friendlyError(err))
    } finally {
      setBusy(null)
    }
  }

  const testConnection = async () => {
    if (busy) return
    setBusy('test')
    setLoadError(null)
    setNotice(null)
    try {
      const next = await api.testJev()
      setState(next)
      if (next.status === 'ok') {
        setNotice(`Conexión OK · ${next.status_message} · ${next.latency_ms} ms.`)
      }
    } catch (err) {
      setLoadError(friendlyError(err))
    } finally {
      setBusy(null)
    }
  }

  const removeKey = async () => {
    if (busy) return
    if (!window.confirm('¿Quitar la API key de OpenRouter y desactivar Decisiones con Jev? El comportamiento vuelve a ser el de siempre.')) return
    setBusy('remove')
    setLoadError(null)
    setNotice(null)
    try {
      await api.removeJev()
      await load()
      setNotice('Decisiones con Jev desactivadas. La key se borró del daemon.')
      void loadTelemetry()
      void loadCalibration(projectId)
    } catch (err) {
      setLoadError(friendlyError(err))
    } finally {
      setBusy(null)
    }
  }

  const configured = Boolean(state?.key_set)
  const ok = configured && state?.status === 'ok' && state?.activated

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <span className="eyebrow"><Brain size={14} /> Jev Ready</span>
          <h1>Decisiones con Jev</h1>
          <p className="muted">
            Jev juzga con una probabilidad y el código actúa según esa probabilidad. Es una capacidad detectada, no una dependencia:
            sin key, Nexus funciona exactamente igual que hoy.
          </p>
        </div>
        <div className="head-actions">
          <button className="btn btn-ghost" onClick={() => void load()} disabled={loading || busy !== null}>
            <ArrowsClockwise size={15} /> Refrescar
          </button>
        </div>
      </header>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h2>Conexión</h2>
            <p>Proveedor único por ahora: OpenRouter. La key se prueba antes de guardarse y se cifra en el daemon.</p>
          </div>
        </div>

        {loadError && (
          <div className="error-box" role="alert">
            {loadError}
            <button className="btn btn-ghost" onClick={() => void load()}>Reintentar</button>
          </div>
        )}
        {notice && <div className="jev-notice" role="status">{notice}</div>}

        {loading && !state ? (
          <Spinner label="Consultando estado de Jev…" />
        ) : loadError && !state ? null : !configured ? (
          <div className="empty compact jev-empty">
            <div className="empty-orb"><Brain size={24} /></div>
            <h3>Jev no configurado</h3>
            <p>
              Sin API key de OpenRouter esta capacidad queda apagada: no hay errores, no hay toggles rotos y no se paga latencia.
              Al activar, Nexus pide credenciales, prueba la conexión con una llamada mínima y solo guarda si responde bien.
            </p>
            <div className="head-actions">
              <button className="btn btn-accent" onClick={openForm}>
                <Key size={15} /> Activar Decisiones con Jev
              </button>
            </div>
          </div>
        ) : (
          <div className={`channel-row jev-status-row ${ok ? 'is-ok' : 'is-bad'}`}>
            <span className={`dot ${ok ? 'dot-on' : 'dot-off'}`} />
            <div className="channel-main">
              <div className="channel-title">
                <strong>{state?.status_message}</strong>
                <span className={`mini-badge ${ok ? 'jev-active' : 'jev-inactive'}`}>{ok ? 'activado' : 'revisar'}</span>
              </div>
              <small>{state?.provider_label} · modelo {state?.model} · umbral {state?.threshold?.toFixed(2)}</small>
              <small>API key cifrada: •••••••••• (no se devuelve por API){ok ? ` · latencia ${state?.latency_ms} ms` : ''}</small>
              {state?.last_check_at && <small>Última prueba: {new Date(state.last_check_at).toLocaleString('es')}</small>}
              {state?.breaker_open && <small className="danger">Circuit breaker abierto: llamadas automáticas en pausa{state.breaker_until ? ` hasta ${new Date(state.breaker_until).toLocaleTimeString('es')}` : ''}.</small>}
            </div>
            <div className="channel-actions">
              <button className="btn btn-ghost btn-sm" disabled={busy !== null} onClick={() => void testConnection()}>
                {busy === 'test' ? 'Probando…' : 'Probar conexión'}
              </button>
              <button className="btn btn-ghost btn-sm" disabled={busy !== null} onClick={openForm}>
                Cambiar key
              </button>
              <button
                className="icon-btn danger"
                disabled={busy !== null}
                aria-label="Quitar key de OpenRouter"
                title="Quitar key y desactivar"
                onClick={() => void removeKey()}
              >
                <Trash size={15} aria-hidden="true" />
              </button>
            </div>
          </div>
        )}
      </section>

      <section className="panel jev-telemetry">
        <div className="panel-head">
          <div>
            <h2>Telemetría para mejoras</h2>
            <p>
              Recolectar métricas de pasos, esperas, outcomes y calibración. Por defecto queda encendida solo si hay key de Jev configurada;
              tu preferencia guardada manda siempre. Con la telemetría apagada no se guarda nada nuevo para calibración/harness/tokens ni se exporta;
              la auditoría mínima de seguridad de permisos (allowlist, destructivo, riesgo, probabilidad, auto-aprobado) se conserva.
            </p>
          </div>
          <div className="head-actions">
            <button className={`btn btn-sm ${telemetry?.enabled ? 'btn-accent' : 'btn-ghost'}`} disabled={!telemetry || telemetryBusy !== null} onClick={() => void toggleTelemetry()}>
              {telemetryBusy === 'toggle' ? 'Guardando…' : telemetry?.enabled ? 'Recolectar telemetría: encendida' : 'Recolectar telemetría: apagada'}
            </button>
          </div>
        </div>
        {telemetryError && (
          <div className="error-box" role="alert">
            {telemetryError}
            <button className="btn btn-ghost" onClick={() => void loadTelemetry()}>Reintentar</button>
          </div>
        )}
        {telemetry && (
          <>
            <div className="jev-review-stats">
              <span>Estado: <strong>{telemetry.enabled ? 'encendida' : 'apagada'}</strong></span>
              <span>Preferencia explícita: <strong>{telemetry.explicit === 'on' ? 'encendida' : telemetry.explicit === 'off' ? 'apagada' : 'sin preferencia (default según key Jev)'}</strong></span>
              <span>Key Jev configurada: <strong>{telemetry.derived_from_jev ? 'sí' : 'no'}</strong></span>
              <span>Retención: <strong>{telemetry.retention_days} días</strong></span>
              {telemetry.max_learning_rows ? <span>Tope detalle aprendido: <strong>{telemetry.max_learning_rows} decisiones</strong></span> : null}
              {telemetry.window_start && <span>Ventana desde: <strong>{new Date(telemetry.window_start).toLocaleString('es')}</strong></span>}
              {telemetry.last_purge_at && <span>Última purga: <strong>{new Date(telemetry.last_purge_at).toLocaleString('es')}</strong></span>}
            </div>
            <div className="jev-review-stats">
              <span>Registros simples: <strong>{telemetry.simple_records}</strong></span>
              <span>Decisiones aprendidas: <strong>{telemetry.learned_outcomes}</strong></span>
              <span>Auditoría de seguridad: <strong>{telemetry.security_records}</strong></span>
            </div>
            <div className="head-actions">
              <button className="btn btn-ghost btn-sm" disabled={telemetryBusy !== null} onClick={() => void clearTelemetry()}>
                {telemetryBusy === 'clear' ? 'Borrando…' : 'Borrar telemetría guardada'}
              </button>
              <button className="btn btn-ghost btn-sm danger" disabled={telemetryBusy !== null} onClick={() => void clearLearning()}>
                {telemetryBusy === 'learning' ? 'Vaciando…' : 'Vaciar aprendizaje'}
              </button>
            </div>
            <p className="hint">“Borrar telemetría guardada” elimina solo registros simples (pasos, eventos, esperas, revisiones). “Vaciar aprendizaje” es el borrado total manual y también elimina la auditoría de seguridad.</p>
          </>
        )}
      </section>

      <section className="panel jev-calibration">
        <div className="panel-head">
          <div>
            <h2>Calibración y coherencia de datos</h2>
            <p>
              Resultado real por decisión: aciertos, falsos positivos, falsos negativos (propuesta correcta que no se aplicó),
              fallbacks por motivo, latencia y costo, por tipo y rango de probabilidad. Los agregados aprendidos sobreviven al borrado de runs y a la limpieza de telemetría.
            </p>
          </div>
          <div className="head-actions">
            <select value={projectId} onChange={(event) => setProjectId(event.target.value)} aria-label="Proyecto para calibrar">
              <option value="">Todos los proyectos</option>
              {projects.map((project) => <option key={project.id} value={project.id}>{project.name}</option>)}
            </select>
            {calibration?.telemetry_enabled ? (
              <a className="btn btn-ghost btn-sm" href={api.jevCalibrationExportURL(projectId || undefined)} download>
                <DownloadSimple size={14} /> Exportar JSONL
              </a>
            ) : (
              <button className="btn btn-ghost btn-sm" disabled title="Activá la telemetría para exportar">
                <DownloadSimple size={14} /> Exportar JSONL
              </button>
            )}
          </div>
        </div>
        {calibrationError && (
          <div className="error-box" role="alert">
            {calibrationError}
            <button className="btn btn-ghost" onClick={() => void loadCalibration(projectId)}>Reintentar</button>
          </div>
        )}
        {calibrationLoading && !calibration && <Spinner label="Calculando calibración…" />}
        {calibration && (
          <>
            {!calibration.telemetry_enabled && (
              <div className="jev-notice">Telemetría apagada: la vista muestra solo lo ya aprendido; no se recolecta ni se exporta nada nuevo.</div>
            )}
            <div className={`jev-calibration-summary ${calibration.ready_for_on ? 'is-ready' : 'is-blocked'}`}>
              <div>
                <strong>{calibration.ready_for_on ? 'Criterio escrito cumplido (promoción manual)' : 'Todavía no cumple el criterio para modo on'}</strong>
                <p className="muted">
                  {calibration.records} decisiones registradas · permisos low aplicados concluyentes ≥ {calibration.criterion.min_permission_decisions} ·
                  pasos/fallos/ruteo ≥ {calibration.criterion.min_other_type_decisions} cada uno · cerca del umbral (≥ {calibration.criterion.near_threshold_low.toFixed(2)}) ≥{' '}
                  {calibration.criterion.min_near_threshold_decisions} por tipo · permisos low con 0 FP y 0 dañinos · 0 destructivos auto-aprobados ·
                  tope FP juicio/ruteo/análisis ≤ {(calibration.criterion.max_judgment_false_positive_rate * 100).toFixed(1)}%.
                  Activar `on` siempre es manual por proyecto; para un canary, dejá el proyecto en `shadow` y activá `on` solo en un plan o paso.
                </p>
                {calibration.criterion.reasons.length > 0 && (
                  <ul className="jev-review-issues">
                    {calibration.criterion.reasons.map((reason) => <li key={reason}>{reason}</li>)}
                  </ul>
                )}
                {calibration.baseline && (
                  <p className="muted">
                    Línea base de éxitos: {calibration.baseline.runs_completed}/{calibration.baseline.runs_total} runs completados ·
                    {' '}{calibration.baseline.steps_completed}/{calibration.baseline.steps_total} pasos completados
                    {' '}({percent(calibration.baseline.step_success_rate)}) · costo US$ {calibration.baseline.cost_usd.toFixed(6)} ·
                    {' '}tokens {calibration.baseline.input_tokens} entrada / {calibration.baseline.output_tokens} salida ·
                    {' '}caché {calibration.baseline.cache_read_tokens} leída / {calibration.baseline.cache_write_tokens} escrita ·
                    {' '}razonamiento {calibration.baseline.reasoning_tokens}.
                  </p>
                )}
              </div>
            </div>
            {calibration.fallbacks_by_reason.length > 0 && (
              <p className="muted">
                Fallbacks por motivo: {calibration.fallbacks_by_reason.map((f) => `${f.reason} ×${f.count}`).join(' · ')}
              </p>
            )}
            <div className="table-wrap">
              <table className="table jev-calibration-table">
                <thead>
                  <tr>
                    <th>Tipo</th>
                    <th>Total</th>
                    <th>Etiquetados</th>
                    <th>Aciertos</th>
                    <th>FP</th>
                    <th>FN</th>
                    <th>Gate humano</th>
                    <th>Dañinos</th>
                    <th>Destructivos auto</th>
                    <th>Fallbacks</th>
                    <th>Latencia media</th>
                    <th>Cota FP 95%</th>
                    <th>Cerca umbral</th>
                    <th>Costo</th>
                  </tr>
                </thead>
                <tbody>
                  {calibration.types.map((type) => (
                    <tr key={type.type}>
                      <td>{calibrationTypeLabel[type.type] ?? type.type}</td>
                      <td>{type.total}</td>
                      <td>{type.labeled} {type.unlabeled > 0 ? <span className="muted">({type.unlabeled} sin etiquetar)</span> : null}</td>
                      <td>{type.hits}</td>
                      <td>{type.false_positives}</td>
                      <td>{type.false_negatives}</td>
                      <td>{type.human_gate_hits}</td>
                      <td>{type.damaging_false_positives}</td>
                      <td>{type.destructive_auto_approved}</td>
                      <td>{type.fallbacks}</td>
                      <td>{type.avg_latency_ms > 0 ? `${type.avg_latency_ms.toFixed(0)} ms` : '—'}</td>
                      <td>{percent(type.fp_upper_95)}</td>
                      <td>{type.near_threshold_labeled}/{type.near_threshold}</td>
                      <td>US$ {type.cost_usd.toFixed(6)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div className="jev-calibration-buckets">
              {calibration.types.map((type) => (
                <div key={type.type} className="jev-decision jev-calibration-type">
                  <div className="jev-decision-head">
                    <Brain size={14} aria-hidden="true" />
                    <strong>{calibrationTypeLabel[type.type] ?? type.type}</strong>
                  </div>
                  <div className="table-wrap">
                    <table className="table">
                      <thead>
                        <tr>
                          <th>Probabilidad</th>
                          <th>Total</th>
                          <th>Etiquetados</th>
                          <th>Aciertos</th>
                          <th>FP</th>
                          <th>FN</th>
                          <th>Fallbacks</th>
                          <th>Dañinos</th>
                          <th>Latencia media</th>
                          <th>Cota FP 95%</th>
                          <th>Costo</th>
                        </tr>
                      </thead>
                      <tbody>
                        {type.buckets.map((bucket) => (
                          <tr key={bucket.label}>
                            <td>{bucket.label}</td>
                            <td>{bucket.total}</td>
                            <td>{bucket.labeled}</td>
                            <td>{bucket.hits}</td>
                            <td>{bucket.false_positives}</td>
                            <td>{bucket.false_negatives}</td>
                            <td>{bucket.fallbacks}</td>
                            <td>{bucket.damaging_false_positives}</td>
                            <td>{bucket.avg_latency_ms > 0 ? `${bucket.avg_latency_ms.toFixed(0)} ms` : '—'}</td>
                            <td>{bucket.labeled > 0 ? percent(bucket.fp_upper_95) : '—'}</td>
                            <td>US$ {bucket.cost_usd.toFixed(6)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              ))}
            </div>
            <ul className="jev-facts">
              {calibration.notes.map((note) => <li key={note}>{note}</li>)}
            </ul>
          </>
        )}
      </section>

      <section className="panel jev-info">
        <h2>Cómo se comporta</h2>
        <ul className="jev-facts">
          <li>Al activar se pide la <strong>API key de OpenRouter</strong>; si la prueba falla, no se guarda nada.</li>
          <li>La detección se cachea: se prueba al guardar la key, al arrancar el daemon y cuando una llamada real falla. No en cada run.</li>
          <li>La key se guarda cifrada con AES-256-GCM y nunca se muestra de vuelta.</li>
          <li>Umbral de decisión por defecto: <strong>{state?.threshold?.toFixed(2) ?? '0.90'}</strong>. Se activa por proyecto, primero en modo sombra y luego `on` con promoción manual.</li>
          <li>El clasificador determinístico de permisos (allowlist / destructivo / manual) funciona sin key; solo etiqueta y ordena, nunca aprueba solo.</li>
          <li>El análisis tipado del run usa una sola llamada con preguntas cerradas; en `on` reemplaza al análisis LLM solo en runs simples y arriba del umbral.</li>
        </ul>
      </section>

      {formOpen && (
        <Modal
          title={configured ? 'Cambiar key de OpenRouter' : 'Activar Decisiones con Jev'}
          onClose={() => { if (busy !== 'activate') setFormOpen(false) }}
        >
          <form className="form" onSubmit={activate} autoComplete="off" data-form-type="other">
            <div className="form-row two">
              <label>
                Proveedor
                <input value="OpenRouter" readOnly aria-readonly="true" />
              </label>
              <label>
                API key de OpenRouter
                <input
                  type="password"
                  name="nexus-jev-api-key"
                  value={apiKey}
                  onChange={(event) => setApiKey(event.target.value)}
                  placeholder="sk-or-…"
                  autoFocus
                  autoComplete="new-password"
                  data-form-type="other"
                  data-lpignore="true"
                  data-1p-ignore="true"
                  spellCheck={false}
                />
              </label>
            </div>
            <p className="hint">
              La key se prueba contra OpenRouter con una llamada mínima de juicio. Solo si responde bien se cifra y queda guardada como
              Decisiones con Jev activadas. Podés crear una key en <a href="https://openrouter.ai/keys" target="_blank" rel="noreferrer">openrouter.ai/keys</a>.
            </p>
            {formError && <div className="error-box" role="alert">{formError}</div>}
            <div className="form-actions">
              <button type="button" className="btn btn-ghost" disabled={busy === 'activate'} onClick={() => setFormOpen(false)}>
                Cancelar
              </button>
              <button className="btn btn-accent" disabled={!apiKey.trim() || busy === 'activate'}>
                {busy === 'activate' ? 'Probando conexión…' : 'Probar conexión y activar'}
              </button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  )
}
