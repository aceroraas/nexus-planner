package app

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

// planDraft is the editable copy of a plan and its whole lane. Saving sends
// every step: the daemon replaces the lane and reassigns positions from
// array order, so reordering here is just moving drafts in the slice.
type planDraft struct {
	id        string // "" creates
	projectID string
	enabled   bool // preserved as-is; the web editor does not toggle it either

	name, description, model, effort, jevMode *ui.Signal[string]
	steps                                     []*stepDraft
	initial                                   string
}

type stepDraft struct {
	id                              string // "" creates
	stage, title, prompt, directory *ui.Signal[string]
	model, effort, jevMode          *ui.Signal[string]
	approval                        *ui.Signal[bool]
	skills, secrets                 *nameChecks
	skillAdd, secretAdd             *ui.Signal[string]
}

func newStepDraft(stage string, step *nexusapi.Step) *stepDraft {
	d := &stepDraft{
		stage:     ui.NewSignal(stage),
		title:     ui.NewSignal(""),
		prompt:    ui.NewSignal(""),
		directory: ui.NewSignal(""),
		model:     ui.NewSignal(""),
		effort:    ui.NewSignal(""),
		jevMode:   ui.NewSignal(""),
		approval:  ui.NewSignal(false),
		skills:    newNameChecks(nil),
		secrets:   newNameChecks(nil),
		skillAdd:  ui.NewSignal(""),
		secretAdd: ui.NewSignal(""),
	}
	if step != nil {
		d.id = step.ID
		d.stage.Set(step.Stage)
		d.title.Set(step.Title)
		d.prompt.Set(step.Prompt)
		d.directory.Set(step.Directory)
		d.model.Set(step.Model)
		d.effort.Set(step.Effort)
		d.jevMode.Set(step.JevMode)
		d.approval.Set(step.Approval)
		d.skills = newNameChecks(step.Skills)
		d.secrets = newNameChecks(step.Secrets)
	}
	return d
}

func newPlanDraft(projectID string, plan *nexusapi.Plan) *planDraft {
	d := &planDraft{
		projectID:   projectID,
		enabled:     true,
		name:        ui.NewSignal(""),
		description: ui.NewSignal(""),
		model:       ui.NewSignal(""),
		effort:      ui.NewSignal(""),
		jevMode:     ui.NewSignal(""),
	}
	if plan != nil {
		d.id = plan.ID
		d.enabled = plan.Enabled
		d.name.Set(plan.Name)
		d.description.Set(plan.Description)
		d.model.Set(plan.Model)
		d.effort.Set(plan.Effort)
		d.jevMode.Set(plan.JevMode)
		steps := append([]nexusapi.Step(nil), plan.Steps...)
		sort.Slice(steps, func(i, j int) bool { return steps[i].Position < steps[j].Position })
		for i := range steps {
			d.steps = append(d.steps, newStepDraft("", &steps[i]))
		}
	} else {
		d.steps = append(d.steps, newStepDraft("Etapa 1", nil))
	}
	d.initial = d.snapshot()
	return d
}

func (d *planDraft) ensureCatalog(cat catalog) {
	for _, step := range d.steps {
		step.skills.ensureSkills(cat.skills)
		step.secrets.ensureSecrets(cat.secrets)
	}
}

func (d *stepDraft) snapshot() string {
	parts := []string{
		d.id, d.stage.Peek(), d.title.Peek(), d.prompt.Peek(), d.directory.Peek(),
		d.model.Peek(), d.effort.Peek(), d.jevMode.Peek(), fmt.Sprint(d.approval.Peek()),
		strings.Join(d.skills.selected(), ","), strings.Join(d.secrets.selected(), ","),
	}
	return strings.Join(parts, "\x00")
}

func (d *planDraft) snapshot() string {
	parts := []string{d.name.Peek(), d.description.Peek(), d.model.Peek(), d.effort.Peek(), d.jevMode.Peek()}
	for _, step := range d.steps {
		parts = append(parts, step.snapshot())
	}
	return strings.Join(parts, "\x01")
}

func (d *planDraft) dirty() bool { return d.snapshot() != d.initial }

// input validates the draft. A step without a title is an error here
// because the daemon silently drops such steps on save; better to say so
// than to lose a step.
func (d *planDraft) input(cat catalog) (nexusapi.PlanInput, []string) {
	var problems []string
	name := strings.TrimSpace(d.name.Peek())
	if name == "" {
		problems = append(problems, "El plan necesita un nombre.")
	}
	if problem := validateEffort(cat, strings.TrimSpace(d.model.Peek()), strings.TrimSpace(d.effort.Peek()), "Plan"); problem != "" {
		problems = append(problems, problem)
	}
	steps := make([]nexusapi.StepInput, 0, len(d.steps))
	for i, step := range d.steps {
		title := strings.TrimSpace(step.title.Peek())
		if title == "" {
			problems = append(problems, fmt.Sprintf("El paso %d necesita un título: sin título, nexusd lo descarta al guardar.", i+1))
		}
		where := fmt.Sprintf("Paso %d", i+1)
		if title != "" {
			where = fmt.Sprintf("Paso %d «%s»", i+1, title)
		}
		if problem := validateEffort(cat, strings.TrimSpace(step.model.Peek()), strings.TrimSpace(step.effort.Peek()), where); problem != "" {
			problems = append(problems, problem)
		}
		steps = append(steps, nexusapi.StepInput{
			ID:        step.id,
			Stage:     strings.TrimSpace(step.stage.Peek()),
			Title:     title,
			Prompt:    strings.TrimSpace(step.prompt.Peek()),
			Directory: strings.TrimSpace(step.directory.Peek()),
			Model:     strings.TrimSpace(step.model.Peek()),
			Effort:    strings.TrimSpace(step.effort.Peek()),
			JevMode:   strings.TrimSpace(step.jevMode.Peek()),
			Skills:    step.skills.selected(),
			Secrets:   step.secrets.selected(),
			Approval:  step.approval.Peek(),
		})
	}
	enabled := d.enabled
	model := strings.TrimSpace(d.model.Peek())
	effort := strings.TrimSpace(d.effort.Peek())
	jevMode := strings.TrimSpace(d.jevMode.Peek())
	return nexusapi.PlanInput{
		ProjectID:   d.projectID,
		Name:        name,
		Description: strings.TrimSpace(d.description.Peek()),
		Enabled:     &enabled,
		Model:       &model,
		Effort:      &effort,
		JevMode:     &jevMode,
		Steps:       steps,
	}, problems
}

func (a *App) openPlanEditor(plan *nexusapi.Plan) {
	// El borrador crea signals: va dentro de post, en el hilo de la ventana.
	// Crearlo en la goroutine de openPlanEditorByID corría contra el frame
	// (race cazada con -race).
	projectID := a.snapshot().projectID
	if projectID == "" && plan != nil {
		projectID = plan.ProjectID
	}
	a.post(func(st *state) {
		pid := st.projectID
		if pid == "" {
			pid = projectID
			st.projectID = pid
		}
		st.screen, st.err, st.notice = screenPlanEditor, "", ""
		st.planDraft, st.taskDraft = newPlanDraft(pid, plan), nil
		st.confirmDelete, st.confirmDiscard = false, false
	})
	a.loadCatalog(projectID)
}

// openPlanEditorByID loads the full plan first: the project list may carry
// steps, but the editor must start from the daemon's current lane.
func (a *App) openPlanEditorByID(id string) {
	a.post(func(st *state) { st.loading, st.err = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		plan, err := a.client.Plan(ctx, id)
		a.post(func(st *state) { st.loading = false })
		if err != nil {
			a.post(func(st *state) { st.err = err.Error() })
			return
		}
		a.post(func(st *state) {
			if st.projectID == "" {
				st.projectID = plan.ProjectID
			}
		})
		a.openPlanEditor(&plan)
	}()
}

func (a *App) savePlan() {
	st := a.snapshot()
	draft := st.planDraft
	if draft == nil {
		return
	}
	in, problems := draft.input(st.catalog)
	if len(problems) > 0 {
		a.editorError(problems)
		return
	}
	var saved nexusapi.Plan
	a.saveEditor(func(ctx context.Context) error {
		var err error
		if draft.id == "" {
			saved, err = a.client.CreatePlan(ctx, in)
		} else {
			saved, err = a.client.UpdatePlan(ctx, draft.id, in)
		}
		return err
	}, func() {
		a.openPlan(saved.ID)
		notice := "Plan guardado: " + in.Name
		if draft.id == "" {
			notice = "Plan creado: " + in.Name
		}
		a.post(func(st *state) { st.notice = notice })
	})
}

func (a *App) deletePlan() {
	st := a.snapshot()
	draft := st.planDraft
	if draft == nil || draft.id == "" {
		return
	}
	projectID, name := draft.projectID, strings.TrimSpace(draft.name.Peek())
	a.saveEditor(func(ctx context.Context) error {
		return a.client.DeletePlan(ctx, draft.id)
	}, func() {
		a.openProject(projectID)
		a.post(func(st *state) { st.notice = "Plan borrado: " + name })
	})
}

func (a *App) cancelPlanEditor() {
	st := a.snapshot()
	draft := st.planDraft
	if draft != nil && draft.dirty() && !st.confirmDiscard {
		a.post(func(st *state) { st.confirmDiscard = true })
		return
	}
	a.leavePlanEditor()
}

func (a *App) leavePlanEditor() {
	st := a.snapshot()
	if st.planDraft != nil && st.planDraft.id != "" {
		a.openPlan(st.planDraft.id)
		return
	}
	a.openProject(st.projectID)
}

// Step structure changes go through post so the lane rebuilds once, with
// every field signal carried by its draft.
func (a *App) addStep() {
	a.post(func(st *state) {
		draft := st.planDraft
		if draft == nil {
			return
		}
		stage := "Etapa 1"
		if len(draft.steps) > 0 {
			if last := strings.TrimSpace(draft.steps[len(draft.steps)-1].stage.Peek()); last != "" {
				stage = last
			}
		}
		step := newStepDraft(stage, nil)
		step.skills.ensureSkills(st.catalog.skills)
		step.secrets.ensureSecrets(st.catalog.secrets)
		draft.steps = append(draft.steps, step)
	})
}

func (a *App) removeStep(index int) {
	a.post(func(st *state) {
		draft := st.planDraft
		if draft == nil || index < 0 || index >= len(draft.steps) {
			return
		}
		draft.steps = append(draft.steps[:index], draft.steps[index+1:]...)
	})
}

func (a *App) moveStep(index, delta int) {
	a.post(func(st *state) {
		draft := st.planDraft
		if draft == nil {
			return
		}
		target := index + delta
		if index < 0 || index >= len(draft.steps) || target < 0 || target >= len(draft.steps) {
			return
		}
		draft.steps[index], draft.steps[target] = draft.steps[target], draft.steps[index]
	})
}

func (a *App) planEditorView(st state) {
	draft := st.planDraft
	if draft == nil {
		ui.Text("No hay plan en edición.").Style(muted)
		return
	}
	heading := "Nuevo plan"
	saveLabel := "Crear plan"
	if draft.id != "" {
		heading, saveLabel = "Editar plan", "Guardar plan"
	}
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Volver").OnClick(func() { a.cancelPlanEditor() })
			ui.Text(heading).Style(head)
		})
		ui.Text("El plan es el carril: pasos en orden, cada uno una sesión de opencode. Editarlo no reescribe los runs pasados.").Style(muted)
		if note := catalogNote(st.catalog); note != "" {
			ui.Text(note).Style(small)
		}

		ui.Text("Nombre del plan").Style(body)
		ui.TextInput(draft.name).Placeholder("Code review semanal")
		ui.Text("Descripción / estrategia y criterios de aceptación").Style(body)
		ui.TextArea(draft.description).Placeholder("Carril para cumplir el objetivo: pasos, controles y cómo se verifica")
		ui.Text("Modelo y effort por defecto del plan (los pasos los heredan si no eligen otro)").Style(body)
		a.modelEffortView(st.catalog, draft.model, draft.effort,
			"Predeterminado de opencode",
			func() string { return "Predeterminado" })
		ui.Text("Decisiones con Jev del plan (los pasos lo heredan si no eligen otro)").Style(body)
		ui.SelectNamed(draft.jevMode, []string{"", "off", "shadow", "on"}, func(v string) string {
			if v == "" {
				return "Heredar del proyecto"
			}
			return jevModeLabel(v)
		}).Label("Decisiones con Jev del plan")

		ui.Row().Style(rowGap).Children(func() {
			ui.Text("Pasos").Style(head)
			ui.Spacer()
			ui.Button("Agregar paso").OnClick(func() { a.addStep() })
		})
		if len(draft.steps) == 0 {
			ui.Text("Sin pasos: el plan se puede guardar, pero no ejecutar hasta agregarle uno.").Style(muted)
		}
		for i, step := range draft.steps {
			i, step := i, step
			if i > 0 {
				ui.Text("↓").Style(muted)
			}
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(fmt.Sprintf("Paso %d", i+1)).Style(body)
					ui.Spacer()
					ui.Button(fmt.Sprintf("Subir paso %d", i+1)).Disabled(i == 0).
						OnClick(func() { a.moveStep(i, -1) })
					ui.Button(fmt.Sprintf("Bajar paso %d", i+1)).Disabled(i == len(draft.steps)-1).
						OnClick(func() { a.moveStep(i, 1) })
					ui.Button(fmt.Sprintf("Quitar paso %d", i+1)).
						OnClick(func() { a.removeStep(i) })
				})
				ui.Row().Style(rowGap).Children(func() {
					ui.Column().Style(section).Children(func() {
						ui.Text("Etapa").Style(body)
						ui.TextInput(step.stage).Placeholder("Etapa 1")
					})
					ui.Column().Style(section).Children(func() {
						ui.Text("Título del paso").Style(body)
						ui.TextInput(step.title).Placeholder("Qué hace este paso")
					})
				})
				ui.Text("Instrucción").Style(body)
				ui.TextArea(step.prompt).Placeholder("Instrucción clara para esta sesión, con su criterio de aceptación")
				ui.Text("Directorio (opcional, relativo al proyecto)").Style(body)
				ui.TextInput(step.directory).Placeholder("apps/api")
				// Inheritance is visible: the empty choice names the plan
				// default it falls back to, live as that default changes.
				ui.Dynamic(func() {
					planModel := strings.TrimSpace(draft.model.Get())
					inheritModel := "Heredar del plan"
					if planModel != "" {
						inheritModel += " (" + planModel + ")"
					} else {
						inheritModel += " (predeterminado de opencode)"
					}
					a.modelEffortView(st.catalog, step.model, step.effort, inheritModel,
						func() string {
							if planEffort := strings.TrimSpace(draft.effort.Get()); planEffort != "" {
								return "Heredar del plan (" + planEffort + ")"
							}
							return "Heredar del plan"
						})
				})
				a.checklistView("Skills del paso", step.skills, step.skillAdd,
					fmt.Sprintf("Agregar skill al paso %d", i+1), "id-de-la-skill",
					func() { a.addStepName(step.skills, step.skillAdd) })
				a.checklistView("Secretos del paso (solo nombres)", step.secrets, step.secretAdd,
					fmt.Sprintf("Agregar secreto al paso %d", i+1), "NEXUS_…",
					func() { a.addStepName(step.secrets, step.secretAdd) })
				ui.Text("Decisiones con Jev del paso").Style(body)
				ui.SelectNamed(step.jevMode, []string{"", "off", "shadow", "on"}, func(v string) string {
					if v == "" {
						planMode := jevShortModeLabel(draft.jevMode.Peek())
						return "Heredar del plan (" + planMode + ")"
					}
					return jevModeLabel(v)
				}).Label(fmt.Sprintf("Decisiones con Jev del paso %d", i+1))
				ui.Checkbox(step.approval, "Aprobación humana antes de este paso")
			})
		}
		if len(draft.steps) > 0 {
			ui.Button("Agregar paso al final").OnClick(func() { a.addStep() })
		}

		deleteLabel := ""
		deleteWarning := func() string { return "" }
		if draft.id != "" {
			deleteLabel = "Borrar plan"
			deleteWarning = func() string {
				return "¿Borrar el plan «" + strings.TrimSpace(draft.name.Peek()) + "»? También se borran sus runs y sesiones, y las tareas que lo usaban quedan sin plan. No se puede deshacer."
			}
		}
		a.editorFooter(st, saveLabel, deleteLabel, deleteWarning, draft.dirty,
			func() { a.savePlan() },
			func() { a.leavePlanEditor() },
			func() { a.deletePlan() })
	})
}

func (a *App) addStepName(nc *nameChecks, add *ui.Signal[string]) {
	name := strings.TrimSpace(add.Peek())
	if name == "" {
		return
	}
	a.post(func(*state) {
		nc.add(name)
		add.Set("")
	})
}
