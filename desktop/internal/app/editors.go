package app

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

// Editors (task and plan) share the catalog of models, skills and secret
// names, plus the picker widgets. Draft fields live in their own signals so
// typing never rebuilds the screen; structural changes (steps, checklists)
// go through post like every other state change.

type catalog struct {
	loaded  bool
	models  []nexusapi.Model
	skills  []nexusapi.Skill
	secrets []nexusapi.SecretMeta
	err     string // first catalog failure, shown as a hint, never fatal
}

// loadCatalog fetches models/skills/secret names for an editor. Failures are
// partial by design: without opencode, models and skills answer 503, and
// the editor falls back to writing values by hand.
func (a *App) loadCatalog(projectID string) {
	a.post(func(st *state) { st.catalog = catalog{} })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		var cat catalog
		cat.loaded = true
		models, err := a.client.Models(ctx)
		if err != nil {
			cat.err = err.Error()
		} else {
			cat.models = models
		}
		skills, err := a.client.Skills(ctx, projectID)
		if err != nil {
			if cat.err == "" {
				cat.err = err.Error()
			}
		} else {
			cat.skills = skills
		}
		secrets, err := a.client.ProjectSecrets(ctx, projectID)
		if err != nil {
			if cat.err == "" {
				cat.err = err.Error()
			}
		} else {
			cat.secrets = secrets
		}
		a.post(func(st *state) {
			st.catalog = cat
			if st.taskDraft != nil {
				st.taskDraft.ensureCatalog(cat)
			}
			if st.planDraft != nil {
				st.planDraft.ensureCatalog(cat)
			}
		})
	}()
}

func (cat catalog) modelByValue(value string) (nexusapi.Model, bool) {
	for _, model := range cat.models {
		if model.Value() == value {
			return model, true
		}
	}
	return nexusapi.Model{}, false
}

func (cat catalog) variantsFor(value string) []string {
	model, ok := cat.modelByValue(value)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(model.Variants))
	for _, variant := range model.Variants {
		out = append(out, variant.ID)
	}
	return out
}

// nameChecks is a checklist of names (skill IDs or secret names) with one
// signal per name, created when the draft opens or the catalog arrives —
// never during render, or the check would reset on every rebuild.
type nameChecks struct {
	order  []string
	labels map[string]string
	checks map[string]*ui.Signal[bool]
}

func newNameChecks(selected []string) *nameChecks {
	nc := &nameChecks{
		labels: map[string]string{},
		checks: map[string]*ui.Signal[bool]{},
	}
	for _, name := range selected {
		nc.ensure(name, name, true)
	}
	return nc
}

// ensure adds a name if missing. An existing check keeps its state; only
// its label improves once the catalog knows it.
func (nc *nameChecks) ensure(name, label string, checked bool) {
	if _, ok := nc.checks[name]; ok {
		if label != name {
			nc.labels[name] = label
		}
		return
	}
	nc.order = append(nc.order, name)
	nc.labels[name] = label
	nc.checks[name] = ui.NewSignal(checked)
}

// add checks a name typed by hand, creating its row if needed.
func (nc *nameChecks) add(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	nc.ensure(name, name, true)
	nc.checks[name].Set(true)
}

func (nc *nameChecks) selected() []string {
	out := []string{}
	for _, name := range nc.order {
		if nc.checks[name].Peek() {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func (nc *nameChecks) ensureSkills(skills []nexusapi.Skill) {
	for _, skill := range skills {
		label := skill.ID
		if skill.Name != "" && skill.Name != skill.ID {
			label = skill.Name + " (" + skill.ID + ")"
		}
		nc.ensure(skill.ID, label, false)
	}
}

func (nc *nameChecks) ensureSecrets(secrets []nexusapi.SecretMeta) {
	for _, secret := range secrets {
		scope := "proyecto"
		if secret.Scope == "global" {
			scope = "global"
		}
		nc.ensure(secret.Name, secret.Name+" ("+scope+")", false)
	}
}

// checklistView renders the checkboxes plus an add-by-name row. addLabel
// must be unique on screen (step editors repeat), for clarity and tests.
func (a *App) checklistView(title string, nc *nameChecks, add *ui.Signal[string], addLabel, placeholder string, onAdd func()) {
	ui.Text(title).Style(body)
	if len(nc.order) == 0 {
		ui.Text("Nada en el catálogo todavía. Podés agregar por nombre.").Style(small)
	}
	for _, name := range nc.order {
		ui.Checkbox(nc.checks[name], nc.labels[name])
	}
	ui.Row().Style(rowGap).Children(func() {
		ui.TextInput(add).Placeholder(placeholder)
		ui.Button(addLabel).OnClick(onAdd)
	})
}

// modelEffortView renders the model picker and its effort picker. With a
// catalog it is a native select (scroll + keyboard); without one — opencode
// down — both stay writable text fields so editing never blocks.
// inheritModel/inheritEffort label the empty choice, e.g. what a step
// inherits from its plan.
func (a *App) modelEffortView(cat catalog, model, effort *ui.Signal[string], inheritModel string, inheritEffort func() string) {
	ui.Row().Style(rowGap).Children(func() {
		ui.Column().Style(section).Children(func() {
			ui.Text("Modelo").Style(body)
			if len(cat.models) == 0 {
				ui.TextInput(model).Placeholder("proveedor/modelo (vacío = " + inheritModel + ")")
			} else {
				options := []string{""}
				names := map[string]string{"": inheritModel}
				for _, m := range cat.models {
					options = append(options, m.Value())
					label := m.Value()
					if m.Name != "" && m.Name != m.ID {
						label = m.Name + " (" + m.Value() + ")"
					}
					names[m.Value()] = label
				}
				if current := model.Peek(); current != "" {
					if _, ok := names[current]; !ok {
						options = append(options, current)
						names[current] = current + " (actual, fuera del catálogo)"
					}
				}
				ui.SelectNamed(model, options, func(value string) string {
					if label, ok := names[value]; ok {
						return label
					}
					return value
				})
			}
		})
		ui.Column().Style(section).Children(func() {
			ui.Text("Effort").Style(body)
			// Effort options follow the chosen model, and the inherited
			// label follows the plan default: rebuild on either change.
			ui.Dynamic(func() {
				currentModel := model.Get()
				inherit := inheritEffort()
				variants := cat.variantsFor(currentModel)
				if len(cat.models) == 0 || (currentModel != "" && variants == nil) {
					ui.TextInput(effort).Placeholder("effort (vacío = " + inherit + ")")
					return
				}
				options := []string{""}
				options = append(options, variants...)
				if current := effort.Peek(); current != "" && !contains(options, current) {
					options = append(options, current)
				}
				ui.SelectNamed(effort, options, func(value string) string {
					if value == "" {
						return inherit
					}
					return value
				})
			})
		})
	})
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// validateEffort rejects an effort the chosen model does not offer, when
// the catalog knows the model. Unknown models pass: the daemon accepts the
// string and opencode decides at run time.
func validateEffort(cat catalog, model, effort, where string) string {
	if effort == "" || model == "" {
		return ""
	}
	variants := cat.variantsFor(model)
	if variants == nil || contains(variants, effort) {
		return ""
	}
	return fmt.Sprintf("%s: el effort %q no existe para el modelo %s (opciones: %s)",
		where, effort, model, strings.Join(variants, ", "))
}

func catalogNote(cat catalog) string {
	if !cat.loaded {
		return "Cargando modelos, skills y secretos…"
	}
	if cat.err != "" {
		return "Catálogo incompleto (" + cat.err + "). Podés escribir el modelo/effort y agregar skills o secretos por nombre; guardar no depende del catálogo."
	}
	return ""
}

// editorFooter is the shared save/cancel/delete block. Delete and discard
// confirm inline: no native dialog dependency, and the consequence is
// spelled out before anything is destroyed.
// dirty is a function, evaluated at click time: typing only touches field
// signals and never rebuilds this footer, so a bool captured at render
// would go stale immediately.
func (a *App) editorFooter(st state, saveLabel, deleteLabel string, deleteWarning func() string, dirty func() bool, onSave, onCancel, onDelete func()) {
	if st.confirmDiscard {
		ui.Column().Style(card).Children(func() {
			ui.Text("Tenés cambios sin guardar. ¿Salir y descartarlos?").Style(body)
			ui.Row().Style(rowGap).Children(func() {
				ui.Button("Seguir editando").OnClick(func() {
					a.post(func(st *state) { st.confirmDiscard = false })
				})
				ui.Button("Descartar cambios").OnClick(onCancel)
			})
		})
		return
	}
	if st.confirmDelete && deleteLabel != "" {
		ui.Column().Style(card).Children(func() {
			ui.Text(deleteWarning()).Style(body)
			ui.Row().Style(rowGap).Children(func() {
				ui.Button("No borrar").OnClick(func() {
					a.post(func(st *state) { st.confirmDelete = false })
				})
				ui.PrimaryButton("Sí, borrar").Disabled(st.busy).OnClick(onDelete)
			})
		})
		return
	}
	ui.Row().Style(rowGap).Children(func() {
		ui.Button("Cancelar").Disabled(st.busy).OnClick(func() {
			if dirty() {
				a.post(func(st *state) { st.confirmDiscard = true })
				return
			}
			onCancel()
		})
		ui.PrimaryButton(saveLabel).Disabled(st.busy).OnClick(onSave)
		if st.busy {
			ui.Text("Guardando…").Style(muted)
		}
		ui.Spacer()
		if deleteLabel != "" {
			ui.Button(deleteLabel).Disabled(st.busy).OnClick(func() {
				a.post(func(st *state) { st.confirmDelete = true })
			})
		}
	})
}

// saveEditor runs a save/delete call off the UI thread, then navigates.
// Errors stay on the editor screen with the daemon's Spanish detail.
func (a *App) saveEditor(fn func(ctx context.Context) error, done func()) {
	if a.snapshot().busy {
		return
	}
	a.post(func(st *state) { st.busy, st.err = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := fn(ctx)
		a.post(func(st *state) { st.busy = false })
		if err != nil {
			a.post(func(st *state) { st.err = err.Error() })
			return
		}
		done()
	}()
}

func (a *App) editorError(problems []string) {
	a.post(func(st *state) { st.err = strings.Join(problems, " · ") })
}
