import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useBlocker, useNavigate, useParams } from 'react-router-dom'
import {
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  FloppyDisk,
  Play,
  Plus,
  Trash,
} from '@phosphor-icons/react'
import { api } from '../api'
import { friendlyError, isAbortError, isNotFound } from '../errors'
import type { ModelInfo, Plan, SecretMeta, SkillInfo, Step } from '../types'
import { Track } from '../components/Track'
import { EmptyState, ErrorBox, Spinner, StatusPill } from '../components/Ui'
import { SkillPicker } from '../components/SkillPicker'
import { SecretPicker } from '../components/SecretPicker'
import { ModelPicker } from '../components/ModelPicker'
import { stepsLabel } from '../text'
import { JEV_MODE_OPTIONS, jevModeLabel } from '../jev'

function variantsFor(models: ModelInfo[], value: string): string[] {
  const found = models.find((m) => `${m.provider_id}/${m.id}` === value)
  return found?.variants.map((v) => v.id) ?? []
}

function shortModel(value: string): string {
  const [, ...rest] = value.split('/')
  return rest.join('/') || value
}

function planRunLabel(status: string): string {
  switch (status) {
    case 'queued': return 'En cola'
    case 'running': return 'Ejecutando'
    case 'waiting_approval': return 'Esperando aprobación'
    case 'completed': return 'Completado'
    case 'failed': return 'Falló'
    case 'canceled': return 'Cancelado'
    default: return 'Sin ejecutar'
  }
}

const blankStep = (stage: string): Step => ({
  id: '',
  plan_id: '',
  position: 0,
  stage,
  title: 'Nuevo paso',
  prompt: '',
  directory: '',
  model: '',
  effort: '',
  jev_mode: '',
  skills: [],
  secrets: [],
  approval: false,
})

export function PlanPage() {
  const { id = '' } = useParams()
  const navigate = useNavigate()
  const [plan, setPlan] = useState<Plan | null>(null)
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [model, setModel] = useState('')
  const [effort, setEffort] = useState('')
  const [jevMode, setJevMode] = useState('')
  const [steps, setSteps] = useState<Step[]>([])
  const [models, setModels] = useState<ModelInfo[]>([])
  const [skills, setSkills] = useState<SkillInfo[]>([])
  const [secretCatalog, setSecretCatalog] = useState<SecretMeta[]>([])
  const [selected, setSelected] = useState<string>('')
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [dirty, setDirty] = useState(false)
  const dirtyRef = useRef(false)
  const markDirty = (value = true) => {
    dirtyRef.current = value
    setDirty(value)
  }
  const [error, setError] = useState<string | null>(null)
  const [catalogError, setCatalogError] = useState<string | null>(null)
  const [notFound, setNotFound] = useState(false)
  const [reloadNonce, setReloadNonce] = useState(0)
  const startingRef = useRef(false)

  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError(null)
    setCatalogError(null)
    setNotFound(false)
    setPlan(null)
    setSteps([])
    setSelected('')
    setName('')
    setDescription('')
    setModel('')
    setEffort('')
    setJevMode('')
    markDirty(false)
    void (async () => {
      try {
        const p = await api.plan(id, controller.signal)
        if (controller.signal.aborted) return
        setPlan(p)
        setName(p.name)
        setDescription(p.description)
        setModel(p.model ?? '')
        setEffort(p.effort ?? '')
        setJevMode(p.jev_mode ?? '')
        setSteps(p.steps)
        setSelected(p.steps[0]?.id ?? '')
        const [skillsResult, secretsResult] = await Promise.allSettled([
          api.skills(p.project_id, controller.signal),
          api.secrets(p.project_id, controller.signal),
        ])
        if (controller.signal.aborted) return
        const failures: string[] = []
        if (skillsResult.status === 'fulfilled') setSkills(skillsResult.value.data)
        else if (!isAbortError(skillsResult.reason)) failures.push(friendlyError(skillsResult.reason))
        if (secretsResult.status === 'fulfilled') setSecretCatalog(secretsResult.value.data)
        else if (!isAbortError(secretsResult.reason)) failures.push(friendlyError(secretsResult.reason))
        setCatalogError(failures[0] ?? null)
      } catch (err) {
        if (isAbortError(err)) return
        setError(isNotFound(err) ? 'Este plan no existe o fue borrado.' : friendlyError(err))
        setNotFound(isNotFound(err))
      } finally {
        if (!controller.signal.aborted) setLoading(false)
      }
    })()
    return () => controller.abort()
  }, [id, reloadNonce])

  useEffect(() => {
    const controller = new AbortController()
    void api.models(controller.signal)
      .then((r) => setModels(r.data))
      .catch((err) => {
        if (!isAbortError(err)) setCatalogError((prev) => prev ?? friendlyError(err))
      })
    return () => controller.abort()
  }, [])

  const current = useMemo(() => steps.find((step) => step.id === selected) ?? steps[0], [steps, selected])

  const blocker = useBlocker(
    useCallback(
      ({ currentLocation, nextLocation }: { currentLocation: { pathname: string }; nextLocation: { pathname: string } }) =>
        dirtyRef.current && currentLocation.pathname !== nextLocation.pathname,
      [],
    ),
  )

  useEffect(() => {
    if (blocker.state !== 'blocked') return
    if (window.confirm('Tenés cambios sin guardar en el plan. ¿Salir igual y descartarlos?')) {
      blocker.proceed()
    } else {
      blocker.reset()
    }
  }, [blocker.state])

  useEffect(() => {
    if (!dirty) return
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = ''
    }
    window.addEventListener('beforeunload', onBeforeUnload)
    return () => window.removeEventListener('beforeunload', onBeforeUnload)
  }, [dirty])

  const updateStep = (patch: Partial<Step>) => {
    if (!current) return
    setSteps((prev) => prev.map((step) => (step.id === current.id ? { ...step, ...patch } : step)))
    markDirty()
  }

  const addStep = () => {
    const stage = current?.stage || 'Etapa 1'
    const step = blankStep(stage)
    // A local id lets the editor select the new row before the server saves it.
    step.id = `new-${crypto.randomUUID()}`
    setSteps((prev) => [...prev, step])
    setSelected(step.id)
    markDirty()
  }

  const removeStep = (step: Step) => {
    if (!window.confirm(`¿Quitar el paso «${step.title}»?`)) return
    setSteps((prev) => prev.filter((item) => item.id !== step.id))
    setSelected((prev) => (prev === step.id ? '' : prev))
    markDirty()
  }

  const move = (index: number, delta: number) => {
    const target = index + delta
    if (target < 0 || target >= steps.length) return
    setSteps((prev) => {
      const next = [...prev]
      const [item] = next.splice(index, 1)
      next.splice(target, 0, item)
      return next
    })
    markDirty()
  }

  const save = async (): Promise<Plan | null> => {
    if (!plan || busy) return null
    const selectedIndex = steps.findIndex((step) => step.id === selected)
    setBusy(true)
    setError(null)
    try {
      const clean = steps.map((step) => ({
        ...step,
        id: step.id.startsWith('new-') ? '' : step.id,
        prompt: step.prompt,
      }))
      const updated = await api.updatePlan(plan.id, { name, description, model, effort, jev_mode: jevMode, steps: clean })
      setPlan(updated)
      setSteps(updated.steps)
      // Keep the editor on the same step (by position) after saving.
      setSelected(updated.steps[selectedIndex]?.id ?? updated.steps[0]?.id ?? '')
      // Flip the ref before navigating: the router blocker reads it in the
      // same tick and would otherwise ask to discard a plan we just saved.
      markDirty(false)
      return updated
    } catch (err) {
      setError(friendlyError(err))
      return null
    } finally {
      setBusy(false)
    }
  }

  const run = async () => {
    if (busy || startingRef.current || !plan) return
    startingRef.current = true
    try {
      if (dirty) {
        const updated = await save()
        if (!updated) return
      }
      const run = await api.runPlan(plan.id)
      navigate(`/runs/${run.id}`)
    } catch (err) {
      setError(friendlyError(err))
    } finally {
      startingRef.current = false
    }
  }

  if (loading) return <Spinner label="Cargando plan…" />
  if (!plan) {
    return (
      <div className="page">
        <ErrorBox error={error ?? 'Plan no encontrado'} />
        <div className="head-actions">
          {notFound ? (
            <Link className="btn btn-accent" to="/">Volver al inicio</Link>
          ) : (
            <button className="btn btn-accent" onClick={() => setReloadNonce((n) => n + 1)}>Reintentar</button>
          )}
        </div>
      </div>
    )
  }

  return (
    <div className="page">
      <header className="page-head plan-head">
        <div className="plan-title-edit">
          <button className="icon-btn" onClick={() => navigate(`/projects/${plan.project_id}`)} title="Volver" aria-label="Volver al proyecto">
            <ArrowLeft size={18} aria-hidden="true" />
          </button>
          <div>
            <span className="eyebrow">Plan · {stepsLabel(steps.length)}</span>
            {/* The editable title is an input, so the page still needs a real
                heading for screen-reader navigation. */}
            <h1 className="sr-only">{name || 'Plan sin título'}</h1>
            <input
              className="title-input"
              value={name}
              aria-label="Título del plan"
              onChange={(e) => { setName(e.target.value); markDirty() }}
            />
          </div>
        </div>
        <div className="head-actions">
          {dirty && <span className="dirty-dot">sin guardar</span>}
          <button className="btn btn-ghost" onClick={() => void save()} disabled={busy || !dirty}>
            <FloppyDisk size={15} /> {busy ? 'Guardando…' : 'Guardar'}
          </button>
          <button className="btn btn-accent" onClick={() => void run()} disabled={busy || steps.length === 0}>
            <Play size={15} weight="fill" /> Ejecutar
          </button>
        </div>
      </header>

      <ErrorBox error={error} />
      <ErrorBox error={catalogError} />

      {plan.last_run_id && (
        <Link className="run-banner" to={`/runs/${plan.last_run_id}`}>
          <span>
            <small>Último run</small>
            <strong>{planRunLabel(plan.last_run_status ?? '')}</strong>
          </span>
          <StatusPill status={plan.last_run_status ?? 'queued'} label={planRunLabel(plan.last_run_status ?? '')} />
          <ArrowLeft size={15} className="run-banner-arrow" />
        </Link>
      )}

      <section className="panel plan-defaults">
        <div className="panel-head tight">
          <div>
            <h2>Modelo del plan</h2>
            <p>El paso hereda esto si no define su propio modelo o esfuerzo.</p>
          </div>
        </div>
        <div className="form-row">
          <div className="field-block">
            <span className="field-label">Modelo por defecto</span>
            <ModelPicker
              models={models}
              value={model}
              ariaLabel="Modelo predeterminado del plan"
              onChange={(next) => { setModel(next); setEffort(''); markDirty() }}
            />
          </div>
          <label>
            Esfuerzo
            <select value={effort} onChange={(e) => { setEffort(e.target.value); markDirty() }} disabled={variantsFor(models, model).length === 0}>
              <option value="">Predeterminado</option>
              {variantsFor(models, model).map((v) => <option key={v} value={v}>{v}</option>)}
            </select>
          </label>
          <label>
            Decisiones con Jev
            <select value={jevMode} onChange={(e) => { setJevMode(e.target.value); markDirty() }}>
              <option value="">Heredar del proyecto</option>
              {JEV_MODE_OPTIONS.map((option) => (
                <option key={option.value} value={option.value}>{option.label}</option>
              ))}
            </select>
          </label>
        </div>
        <p className="hint">Los pasos heredan el modo del plan si no eligen uno propio. En sombra Jev registra su juicio y no cambia el resultado; en activo decide con umbral 0.90 y topes de reintentos.</p>
      </section>

      <section className="panel plan-overview">
        <div className="panel-head">
          <div>
            <h2>Recorrido</h2>
            <p>Los pasos se ejecutan en este orden. Cada uno abre una sesión de opencode.</p>
          </div>
        </div>
        {steps.length === 0 ? (
          <EmptyState title="Plan vacío" hint="Agregá el primer paso: una instrucción, un directorio y un modelo." />
        ) : (
          <Track
            items={steps.map((step, index) => ({
              id: step.id,
              title: step.title || `Paso ${index + 1}`,
              stage: step.stage,
              status: 'pending',
            }))}
            selected={current?.id}
            onSelect={setSelected}
            compact
          />
        )}
      </section>

      <div className="plan-editor">
        <aside className="panel steps-panel">
          <div className="panel-head tight">
            <h2>Pasos</h2>
            <button className="btn btn-ghost" onClick={addStep} aria-label="Agregar paso">
              <Plus size={15} aria-hidden="true" /> Agregar
            </button>
          </div>
          <div className="step-list">
            {steps.map((step, index) => (
              <div key={step.id} className={`step-row ${step.id === current?.id ? 'active' : ''}`}>
                <button className="step-main" onClick={() => setSelected(step.id)}>
                  <span className="step-num">{String(index + 1).padStart(2, '0')}</span>
                  <span>
                    <strong>{step.title || 'Sin título'}</strong>
                    <small>{step.stage || 'General'}</small>
                  </span>
                </button>
                <div className="step-tools">
                  <button className="icon-btn" onClick={() => move(index, -1)} disabled={index === 0} title="Subir" aria-label={`Subir el paso ${step.title || index + 1}`}>
                    <ArrowUp size={14} aria-hidden="true" />
                  </button>
                  <button className="icon-btn" onClick={() => move(index, 1)} disabled={index === steps.length - 1} title="Bajar" aria-label={`Bajar el paso ${step.title || index + 1}`}>
                    <ArrowDown size={14} aria-hidden="true" />
                  </button>
                  <button className="icon-btn danger" onClick={() => removeStep(step)} title="Quitar" aria-label={`Quitar el paso ${step.title || index + 1}`}>
                    <Trash size={14} aria-hidden="true" />
                  </button>
                </div>
              </div>
            ))}
          </div>
        </aside>

        <section className="panel step-editor">
          {!current ? (
            <EmptyState title="Elegí un paso" hint="O agregá uno nuevo para empezar a escribir el plan." action={<button className="btn btn-accent" onClick={addStep}><Plus size={15} /> Agregar paso</button>} />
          ) : (
            <>
              <div className="panel-head tight">
                <h2>Paso {steps.findIndex((s) => s.id === current.id) + 1}</h2>
                <span className="muted">Lo que opencode recibe como instrucción.</span>
              </div>
              <div className="form">
                <div className="form-row">
                  <label>
                    Etapa
                    <input value={current.stage} onChange={(e) => updateStep({ stage: e.target.value })} placeholder="Etapa 1" />
                  </label>
                  <div className="field-block">
                    <span className="field-label">Modelo</span>
                    <ModelPicker
                      models={models}
                      value={current.model}
                      ariaLabel="Modelo del paso"
                      placeholder={`Heredar del plan (${model ? shortModel(model) : 'predeterminado'})`}
                      onChange={(next) => updateStep({ model: next, effort: '' })}
                    />
                  </div>
                  <label>
                    Esfuerzo
                    <select
                      value={current.effort}
                      onChange={(e) => updateStep({ effort: e.target.value })}
                      disabled={variantsFor(models, current.model || model).length === 0}
                    >
                      <option value="">Heredar ({effort || 'predeterminado'})</option>
                      {variantsFor(models, current.model || model).map((v) => <option key={v} value={v}>{v}</option>)}
                    </select>
                  </label>
                </div>
                <label>
                  Título
                  <input value={current.title} onChange={(e) => updateStep({ title: e.target.value })} />
                </label>
                <label>
                  Instrucción para opencode
                  <textarea
                    rows={12}
                    value={current.prompt}
                    onChange={(e) => updateStep({ prompt: e.target.value })}
                    placeholder="Revisá los cambios de la rama, corré los tests, y dejá un resumen…"
                  />
                </label>
                <label>
                  Directorio
                  <input value={current.directory} onChange={(e) => updateStep({ directory: e.target.value })} placeholder="Opcional: apps/api" />
                </label>
                <label className="check-row">
                  <input
                    type="checkbox"
                    checked={current.approval}
                    onChange={(e) => updateStep({ approval: e.target.checked })}
                  />
                  Pedir aprobación humana antes de ejecutar este paso
                </label>
                <label>
                  Decisiones con Jev del paso
                  <select value={current.jev_mode ?? ''} onChange={(e) => updateStep({ jev_mode: e.target.value })}>
                    <option value="">Heredar del plan{jevMode ? ` (${jevModeLabel(jevMode)})` : ''}</option>
                    {JEV_MODE_OPTIONS.map((option) => (
                      <option key={option.value} value={option.value}>{option.label}</option>
                    ))}
                  </select>
                </label>
                <div className="field-block">
                  <span className="field-label">Secretos que necesita este paso</span>
                  <SecretPicker
                    catalog={secretCatalog}
                    selected={current.secrets ?? []}
                    onChange={(next) => updateStep({ secrets: next })}
                  />
                </div>
                <div className="field-block">
                  <span className="field-label">Skills</span>
                  <SkillPicker
                    catalog={skills}
                    selected={current.skills ?? []}
                    onChange={(next) => updateStep({ skills: next })}
                  />
                </div>
                <div className="plan-objective">
                  <label>
                    Estrategia y criterios de aceptación
                    <textarea rows={3} value={description} onChange={(e) => { setDescription(e.target.value); markDirty() }} placeholder="Carril para cumplir el objetivo: pasos, controles y criterios para darlo por completo. No repitas el objetivo acá." />
                  </label>
                </div>
              </div>
            </>
          )}
        </section>
      </div>
    </div>
  )
}

