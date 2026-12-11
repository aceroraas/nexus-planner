import { useEffect, useMemo, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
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
import type { ModelInfo, Plan, SecretMeta, SkillInfo, Step } from '../types'
import { Track } from '../components/Track'
import { EmptyState, ErrorBox, Spinner, StatusPill } from '../components/Ui'
import { SkillPicker } from '../components/SkillPicker'
import { SecretPicker } from '../components/SecretPicker'
import { ModelPicker } from '../components/ModelPicker'

function modelOptions(models: ModelInfo[]) {
  return models.map((m) => ({ value: `${m.provider_id}/${m.id}`, label: `${m.name} · ${m.provider_id}` }))
}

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
    case 'completed': return 'Hecho'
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
  const [steps, setSteps] = useState<Step[]>([])
  const [models, setModels] = useState<ModelInfo[]>([])
  const [skills, setSkills] = useState<SkillInfo[]>([])
  const [secretCatalog, setSecretCatalog] = useState<SecretMeta[]>([])
  const [selected, setSelected] = useState<string>('')
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [dirty, setDirty] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    void (async () => {
      try {
        const p = await api.plan(id)
        setPlan(p)
        setName(p.name)
        setDescription(p.description)
        setModel(p.model ?? '')
        setEffort(p.effort ?? '')
        setSteps(p.steps)
        setSelected(p.steps[0]?.id ?? '')
        void api.skills(p.project_id).then((r) => setSkills(r.data)).catch(() => undefined)
        void api.secrets(p.project_id).then((r) => setSecretCatalog(r.data)).catch(() => undefined)
      } catch (err) {
        setError((err as Error).message)
      } finally {
        setLoading(false)
      }
    })()
  }, [id])

  useEffect(() => {
    void api.models().then((r) => setModels(r.data)).catch(() => undefined)
  }, [])

  const current = useMemo(() => steps.find((step) => step.id === selected) ?? steps[0], [steps, selected])

  const updateStep = (patch: Partial<Step>) => {
    if (!current) return
    setSteps((prev) => prev.map((step) => (step.id === current.id ? { ...step, ...patch } : step)))
    setDirty(true)
  }

  const addStep = () => {
    const stage = current?.stage || 'Etapa 1'
    const step = blankStep(stage)
    // A local id lets the editor select the new row before the server saves it.
    step.id = `new-${crypto.randomUUID()}`
    setSteps((prev) => [...prev, step])
    setSelected(step.id)
    setDirty(true)
  }

  const removeStep = (step: Step) => {
    if (!window.confirm(`¿Quitar el paso «${step.title}»?`)) return
    setSteps((prev) => prev.filter((item) => item.id !== step.id))
    setSelected((prev) => (prev === step.id ? '' : prev))
    setDirty(true)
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
    setDirty(true)
  }

  const save = async (): Promise<Plan | null> => {
    if (!plan) return null
    setBusy(true)
    setError(null)
    try {
      const clean = steps.map((step) => ({
        ...step,
        id: step.id.startsWith('new-') ? '' : step.id,
        prompt: step.prompt,
      }))
      const updated = await api.updatePlan(plan.id, { name, description, model, effort, steps: clean })
      setPlan(updated)
      setSteps(updated.steps)
      setSelected(updated.steps[0]?.id ?? '')
      setDirty(false)
      return updated
    } catch (err) {
      setError((err as Error).message)
      return null
    } finally {
      setBusy(false)
    }
  }

  const run = async () => {
    if (dirty) {
      const updated = await save()
      if (!updated) return
    }
    if (!plan) return
    try {
      const run = await api.runPlan(plan.id)
      navigate(`/runs/${run.id}`)
    } catch (err) {
      setError((err as Error).message)
    }
  }

  if (loading) return <Spinner label="Cargando plan…" />
  if (!plan) return <ErrorBox error={error ?? 'Plan no encontrado'} />

  return (
    <div className="page">
      <header className="page-head plan-head">
        <div className="plan-title-edit">
          <button className="icon-btn" onClick={() => navigate(`/projects/${plan.project_id}`)} title="Volver">
            <ArrowLeft size={18} />
          </button>
          <div>
            <span className="eyebrow">Plan · {steps.length} pasos</span>
            <input
              className="title-input"
              value={name}
              onChange={(e) => { setName(e.target.value); setDirty(true) }}
            />
          </div>
        </div>
        <div className="head-actions">
          {dirty && <span className="dirty-dot">sin guardar</span>}
          <button className="btn btn-ghost" onClick={() => void save()} disabled={busy}>
            <FloppyDisk size={15} /> {busy ? 'Guardando…' : 'Guardar'}
          </button>
          <button className="btn btn-accent" onClick={() => void run()} disabled={busy || steps.length === 0}>
            <Play size={15} weight="fill" /> Ejecutar
          </button>
        </div>
      </header>

      <ErrorBox error={error} />

      {plan.last_run_id && (
        <Link className="run-banner" to={`/runs/${plan.last_run_id}`}>
          <span>
            <small>Última ejecución</small>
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
        <div className="form-row two">
          <div className="field-block">
            <span className="field-label">Modelo por defecto</span>
            <ModelPicker
              models={models}
              value={model}
              onChange={(next) => { setModel(next); setEffort(''); setDirty(true) }}
            />
          </div>
          <label>
            Esfuerzo
            <select value={effort} onChange={(e) => { setEffort(e.target.value); setDirty(true) }} disabled={variantsFor(models, model).length === 0}>
              <option value="">Default</option>
              {variantsFor(models, model).map((v) => <option key={v} value={v}>{v}</option>)}
            </select>
          </label>
        </div>
      </section>

      <section className="panel plan-overview">
        <div className="panel-head">
          <div>
            <h2>Recorrido</h2>
            <p>Los pasos se ejecutan en este orden. Cada uno abre una sesión de opencode.</p>
          </div>
        </div>
        {steps.length === 0 ? (
          <EmptyState title="Plan vacío" hint="Agregá el primer paso: una instrucción, una carpeta y un modelo." />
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
            <button className="btn btn-ghost" onClick={addStep}>
              <Plus size={15} /> Agregar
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
                  <button className="icon-btn" onClick={() => move(index, -1)} disabled={index === 0} title="Subir">
                    <ArrowUp size={14} />
                  </button>
                  <button className="icon-btn" onClick={() => move(index, 1)} disabled={index === steps.length - 1} title="Bajar">
                    <ArrowDown size={14} />
                  </button>
                  <button className="icon-btn danger" onClick={() => removeStep(step)} title="Quitar">
                    <Trash size={14} />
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
                      placeholder={`Heredar del plan (${model ? shortModel(model) : 'default'})`}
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
                      <option value="">Heredar ({effort || 'default'})</option>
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
                  Subcarpeta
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
                    Objetivo del plan
                    <textarea rows={3} value={description} onChange={(e) => { setDescription(e.target.value); setDirty(true) }} />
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

