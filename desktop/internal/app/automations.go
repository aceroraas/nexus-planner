package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

// Automatizaciones y disparadores (P1 entrega 2, paridad con las tabs
// automations y triggers del proyecto en la web). Son dos cosas
// distintas y la pantalla las separa:
//
//   - Automatizaciones: rutinas que opencode ya ejecuta para el
//     proyecto. Nexus solo las muestra y las controla (pausar, activar,
//     ejecutar ahora); crearlas/editarlas sigue en opencode, la API no
//     ofrece otra cosa. Si el opencode instalado es viejo, el daemon
//     responde available:false y se muestra ese estado en español sin
//     romper el resto de la pantalla.
//   - Disparadores: intervalos y webhooks propios de Nexus que arrancan
//     un plan o una tarea directa. Se crean acá; editarlos no existe en
//     la API (solo activar/pausar con PATCH de enabled), así que para
//     cambiar nombre, destino o intervalo hay que borrar y crear otro.

// intervalOptions are the trigger intervals offered, in seconds: the web
// set plus 1 and 30 minutes (the daemon minimum is 5 seconds).
var intervalOptions = []string{"60", "300", "900", "1800", "3600", "21600", "86400"}

// formatIntervalEs renders a duration in seconds like the web UI.
func formatIntervalEs(seconds int) string {
	switch {
	case seconds <= 0:
		return "sin intervalo"
	case seconds%86400 == 0:
		if days := seconds / 86400; days == 1 {
			return "1 día"
		} else {
			return fmt.Sprintf("%d días", days)
		}
	case seconds%3600 == 0:
		if hours := seconds / 3600; hours == 1 {
			return "1 hora"
		} else {
			return fmt.Sprintf("%d horas", hours)
		}
	case seconds%60 == 0:
		if minutes := seconds / 60; minutes == 1 {
			return "1 minuto"
		} else {
			return fmt.Sprintf("%d minutos", minutes)
		}
	default:
		return fmt.Sprintf("%d segundos", seconds)
	}
}

func automationStatusLabel(status string) string {
	switch status {
	case "active":
		return "activo"
	case "paused":
		return "pausado"
	case "":
		return "sin estado"
	default:
		return status
	}
}

// automationMeta is the one-liner under an automation's name: schedule,
// state, runs and next/last run when opencode reports them.
func automationMeta(auto nexusapi.Automation) string {
	parts := []string{}
	if auto.Trigger != nil {
		switch {
		case auto.Trigger.Every != "":
			parts = append(parts, "cada "+auto.Trigger.Every)
		case auto.Trigger.Cron != "":
			parts = append(parts, "cron "+auto.Trigger.Cron)
		case auto.Trigger.At != "":
			parts = append(parts, "a las "+auto.Trigger.At)
		case auto.Trigger.Type != "":
			parts = append(parts, auto.Trigger.Type)
		}
	}
	parts = append(parts, automationStatusLabel(auto.Status))
	if auto.Running {
		parts = append(parts, "ejecutando ahora")
	}
	if auto.RunCount == 1 {
		parts = append(parts, "1 ejecución")
	} else {
		parts = append(parts, fmt.Sprintf("%d ejecuciones", auto.RunCount))
	}
	if auto.LastRunAt > 0 {
		parts = append(parts, "última "+epochMsLabel(auto.LastRunAt))
	}
	if auto.LastOutcome != "" {
		parts = append(parts, "resultado: "+auto.LastOutcome)
	}
	if auto.NextDueAt > 0 {
		parts = append(parts, "próxima "+epochMsLabel(auto.NextDueAt))
	}
	return strings.Join(parts, " · ")
}

func epochMsLabel(ms float64) string {
	return time.UnixMilli(int64(ms)).Local().Format("2006-01-02 15:04")
}

// triggerTargetLabel names a trigger's plan or task from the loaded
// project detail, falling back to the short ID.
func triggerTargetLabel(trigger nexusapi.Trigger, detail nexusapi.ProjectDetail) string {
	if trigger.PlanID != nil && *trigger.PlanID != "" {
		for _, plan := range detail.Plans {
			if plan.ID == *trigger.PlanID {
				return "Plan · " + plan.Name
			}
		}
		return "Plan " + shortID(*trigger.PlanID)
	}
	if trigger.TaskID != nil && *trigger.TaskID != "" {
		for _, task := range detail.Tasks {
			if task.ID == *trigger.TaskID {
				return "Tarea · " + task.Title
			}
		}
		return "Tarea " + shortID(*trigger.TaskID)
	}
	return "sin destino"
}

func triggerMeta(trigger nexusapi.Trigger, detail nexusapi.ProjectDetail) string {
	parts := []string{}
	if trigger.Kind == "webhook" {
		parts = append(parts, "webhook")
	} else {
		parts = append(parts, "cada "+formatIntervalEs(trigger.IntervalSeconds))
	}
	parts = append(parts, triggerTargetLabel(trigger, detail))
	if trigger.Enabled {
		parts = append(parts, "activo")
	} else {
		parts = append(parts, "pausado")
	}
	if trigger.LastRunAt != nil {
		parts = append(parts, "último "+trigger.LastRunAt.Local().Format("2006-01-02 15:04"))
	}
	if trigger.NextRunAt != nil && trigger.Enabled {
		parts = append(parts, "próximo "+trigger.NextRunAt.Local().Format("2006-01-02 15:04"))
	}
	return strings.Join(parts, " · ")
}

func (a *App) openAutomations(projectID, projectName string) {
	a.triggerName.Set("")
	a.triggerKind.Set("interval")
	a.triggerTarget.Set("")
	a.triggerEvery.Set("3600")
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenAutomations, false, "", ""
		st.autoProjectID, st.autoProjectName = projectID, projectName
		if st.detail.Project.ID != projectID {
			// Never offer another project's plans/tasks as targets.
			st.detail = nexusapi.ProjectDetail{}
		}
		st.automations, st.automationsErr, st.automationsDetail = nil, "", ""
		st.triggers, st.triggersErr = nil, ""
		st.confirmTriggerID, st.confirmTriggerName = "", ""
	})
	a.loadAutomationsScreenFor(projectID)
}

func (a *App) loadAutomationsScreen() {
	a.loadAutomationsScreenFor(a.snapshot().autoProjectID)
}

// loadAutomationsScreenFor loads both sections (and the project detail
// the trigger form needs for its target select) independently: opencode
// being down or old must not hide the Nexus triggers, and vice versa.
func (a *App) loadAutomationsScreenFor(projectID string) {
	a.post(func(st *state) {
		st.automationsLoading, st.triggersLoading, st.err = true, true, ""
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		result, autoErr := a.client.ProjectAutomations(ctx, projectID)
		triggers, triggersErr := a.client.ProjectTriggers(ctx, projectID)
		detail, detailErr := a.client.Project(ctx, projectID)
		a.post(func(st *state) {
			if st.screen != screenAutomations || st.autoProjectID != projectID {
				return
			}
			st.automationsLoading, st.triggersLoading = false, false
			if autoErr != nil {
				st.automationsErr = "No pude cargar las automatizaciones de opencode: " + autoErr.Error()
			} else {
				st.connected = true
				st.automations = result.Data
				st.automationsAvailable = result.Available
				st.automationsDetail = result.Detail
				st.automationsErr = ""
			}
			if triggersErr != nil {
				st.triggersErr = "No pude cargar los disparadores: " + triggersErr.Error()
			} else {
				st.triggers, st.triggersErr = triggers, ""
			}
			if detailErr == nil {
				st.detail = detail
				if st.autoProjectName == "" {
					st.autoProjectName = detail.Project.Name
				}
			}
		})
	}()
}

func (a *App) loadAutomationsOnly() {
	projectID := a.snapshot().autoProjectID
	a.post(func(st *state) { st.automationsLoading = true })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		result, err := a.client.ProjectAutomations(ctx, projectID)
		a.post(func(st *state) {
			if st.screen != screenAutomations || st.autoProjectID != projectID {
				return
			}
			st.automationsLoading = false
			if err != nil {
				st.automationsErr = "No pude cargar las automatizaciones de opencode: " + err.Error()
				return
			}
			st.automations = result.Data
			st.automationsAvailable = result.Available
			st.automationsDetail = result.Detail
			st.automationsErr = ""
		})
	}()
}

func (a *App) loadTriggersOnly() {
	projectID := a.snapshot().autoProjectID
	a.post(func(st *state) { st.triggersLoading = true })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		triggers, err := a.client.ProjectTriggers(ctx, projectID)
		a.post(func(st *state) {
			if st.screen != screenAutomations || st.autoProjectID != projectID {
				return
			}
			st.triggersLoading = false
			if err != nil {
				st.triggersErr = "No pude cargar los disparadores: " + err.Error()
				return
			}
			st.triggers, st.triggersErr = triggers, ""
		})
	}()
}

func (a *App) automationAction(auto nexusapi.Automation, action string) {
	if a.snapshot().busy {
		return
	}
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := a.client.AutomationControl(ctx, auto.ID, action)
		a.post(func(st *state) {
			st.busy = false
			if err != nil {
				st.err = "No pude " + map[string]string{
					"pause": "pausar", "resume": "activar", "run": "ejecutar",
				}[action] + " la automatización " + auto.Name + ": " + err.Error()
				return
			}
			st.notice = map[string]string{
				"pause":  "Automatización pausada: " + auto.Name + ".",
				"resume": "Automatización activada: " + auto.Name + ".",
				"run":    "Automatización ejecutada ahora: " + auto.Name + ".",
			}[action]
		})
		if err == nil {
			a.loadAutomationsOnly()
		}
	}()
}

// triggerProblems validates the create form in Spanish, all at once.
func (a *App) triggerProblems() []string {
	var problems []string
	if strings.TrimSpace(a.triggerName.Peek()) == "" {
		problems = append(problems, "El disparador necesita un nombre.")
	}
	kind := a.triggerKind.Peek()
	if kind != "interval" && kind != "webhook" {
		problems = append(problems, "El tipo debe ser intervalo o webhook.")
	}
	target := a.triggerTarget.Peek()
	if !strings.HasPrefix(target, "plan:") && !strings.HasPrefix(target, "task:") {
		problems = append(problems, "Elegí un destino: un plan o una tarea directa del proyecto.")
	}
	if kind == "interval" {
		seconds, err := strconv.Atoi(a.triggerEvery.Peek())
		if err != nil || seconds < 5 {
			problems = append(problems, "El intervalo mínimo es de 5 segundos.")
		}
	}
	return problems
}

func (a *App) createTrigger() {
	st := a.snapshot()
	if st.busy {
		return
	}
	if problems := a.triggerProblems(); len(problems) > 0 {
		a.editorError(problems)
		return
	}
	projectID := st.autoProjectID
	name := strings.TrimSpace(a.triggerName.Peek())
	kind := a.triggerKind.Peek()
	target := a.triggerTarget.Peek()
	planID, taskID := "", ""
	if strings.HasPrefix(target, "plan:") {
		planID = strings.TrimPrefix(target, "plan:")
	} else {
		taskID = strings.TrimPrefix(target, "task:")
	}
	seconds, _ := strconv.Atoi(a.triggerEvery.Peek())
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		created, err := a.client.CreateTrigger(ctx, projectID, name, kind, planID, taskID, seconds)
		if err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude crear el disparador: " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy = false
			a.triggerName.Set("")
			st.notice = "Disparador creado: " + created.Name + "."
			if created.Kind == "webhook" {
				st.notice += " La URL del webhook está en la lista; tratala como un secreto."
			}
		})
		a.loadTriggersOnly()
	}()
}

func (a *App) toggleTrigger(trigger nexusapi.Trigger) {
	if a.snapshot().busy {
		return
	}
	enabled := !trigger.Enabled
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := a.client.SetTriggerEnabled(ctx, trigger.ID, enabled)
		a.post(func(st *state) {
			st.busy = false
			if err != nil {
				st.err = "No pude " + map[bool]string{true: "activar", false: "pausar"}[enabled] +
					" el disparador " + trigger.Name + ": " + err.Error()
				return
			}
			if enabled {
				st.notice = "Disparador activado: " + trigger.Name + "."
			} else {
				st.notice = "Disparador pausado: " + trigger.Name + "."
			}
		})
		if err == nil {
			a.loadTriggersOnly()
		}
	}()
}

func (a *App) deleteTrigger(trigger nexusapi.Trigger) {
	if a.snapshot().busy {
		return
	}
	a.post(func(st *state) {
		st.busy, st.err, st.notice = true, "", ""
		st.confirmTriggerID, st.confirmTriggerName = "", ""
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := a.client.DeleteTrigger(ctx, trigger.ID); err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude borrar el disparador " + trigger.Name + ": " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy = false
			st.notice = "Disparador borrado: " + trigger.Name + "."
		})
		a.loadTriggersOnly()
	}()
}

// copyWebhook copies the full webhook URL (daemon base + path) to the
// clipboard. The URL carries a secret token, so it is never logged and
// the copy is marked concealed where the platform supports it.
func (a *App) copyWebhook(trigger nexusapi.Trigger) {
	url := a.client.BaseURL() + trigger.WebhookURL
	go func() {
		err := a.copyText(url)
		a.post(func(st *state) {
			if err != nil {
				st.err = "No pude copiar la URL del webhook: " + err.Error()
				return
			}
			st.notice = "URL del webhook copiada. Tratala como un secreto: quien la tenga puede disparar el run."
		})
	}()
}

func (a *App) automationsView(st state) {
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			projectID := st.autoProjectID
			ui.Button("← Proyecto").OnClick(func() { a.openProject(projectID) })
			ui.Text("Automatizaciones y disparadores").Style(head)
			if st.autoProjectName != "" {
				ui.Badge(st.autoProjectName)
			}
			ui.Spacer()
			ui.Button("Refrescar todo").Disabled(st.automationsLoading || st.triggersLoading || st.busy).
				OnClick(func() { a.loadAutomationsScreen() })
		})
		a.automationsSectionView(st)
		a.triggersSectionView(st)
	})
}

func (a *App) automationsSectionView(st state) {
	ui.Text("Automatizaciones de opencode").Style(head)
	ui.Text("Rutinas que opencode ya ejecuta para este proyecto. Nexus solo las muestra y las controla; crearlas o editarlas sigue en opencode.").Style(muted)
	ui.Row().Style(rowGap).Children(func() {
		ui.Button("Refrescar automatizaciones").Disabled(st.automationsLoading || st.busy).
			OnClick(func() { a.loadAutomationsOnly() })
	})
	if st.automationsLoading && len(st.automations) == 0 && st.automationsErr == "" {
		ui.Text("Cargando automatizaciones…").Style(muted)
		return
	}
	if st.automationsErr != "" {
		ui.Column().Style(card).Children(func() {
			ui.Text(st.automationsErr).Style(body)
			ui.Text("Los disparadores de Nexus de abajo no dependen de opencode y siguen funcionando.").Style(small)
			ui.Button("Reintentar automatizaciones").OnClick(func() { a.loadAutomationsOnly() })
		})
		return
	}
	if !st.automationsAvailable {
		ui.Column().Style(card).Children(func() {
			ui.Text("Automatizaciones no disponibles en esta versión de opencode.").Style(body)
			ui.Text("Tu opencode no expone automatizaciones, así que Nexus no puede mostrarlas ni controlarlas desde acá. Actualizá opencode y refrescá. Los disparadores de Nexus de abajo sí funcionan.").Style(muted)
			if st.automationsDetail != "" {
				ui.Text("Detalle del daemon: " + st.automationsDetail).Style(small)
			}
		})
		return
	}
	if len(st.automations) == 0 {
		ui.Text("No hay automatizaciones de opencode en este proyecto. Se crean desde opencode; acá van a aparecer para pausarlas, activarlas o ejecutarlas.").Style(body)
		return
	}
	for _, auto := range st.automations {
		auto := auto
		ui.Column().Style(card).Children(func() {
			ui.Row().Style(rowGap).Children(func() {
				ui.Text(auto.Name).Style(body)
				ui.Badge(automationStatusLabel(auto.Status))
				if auto.Running {
					ui.Badge("ejecutando")
				}
				ui.Spacer()
				if auto.Status == "active" {
					ui.Button("Pausar " + auto.Name).Disabled(st.busy).
						OnClick(func() { a.automationAction(auto, "pause") })
				} else {
					ui.Button("Activar " + auto.Name).Disabled(st.busy).
						OnClick(func() { a.automationAction(auto, "resume") })
				}
				ui.Button("Ejecutar " + auto.Name).Disabled(st.busy).
					OnClick(func() { a.automationAction(auto, "run") })
			})
			ui.Text(automationMeta(auto)).Style(small)
			if auto.Action != nil && auto.Action.Prompt != "" {
				ui.Text(truncate(auto.Action.Prompt, 220)).Style(muted)
			}
			if auto.LastOutput != "" {
				ui.Text("Última salida: " + truncate(auto.LastOutput, 220)).Style(small)
			}
		})
	}
}

func (a *App) triggersSectionView(st state) {
	ui.Text("Disparadores de Nexus").Style(head)
	ui.Text("Intervalos o webhooks propios de Nexus que arrancan un plan o una tarea directa. No son automatizaciones de opencode. Editarlos no existe en la API: para cambiar nombre, destino o intervalo, borralo y creá otro.").Style(muted)
	ui.Row().Style(rowGap).Children(func() {
		ui.Button("Refrescar disparadores").Disabled(st.triggersLoading || st.busy).
			OnClick(func() { a.loadTriggersOnly() })
	})
	if st.triggersLoading && len(st.triggers) == 0 && st.triggersErr == "" {
		ui.Text("Cargando disparadores…").Style(muted)
	} else if st.triggersErr != "" && len(st.triggers) == 0 {
		ui.Column().Style(card).Children(func() {
			ui.Text(st.triggersErr).Style(body)
			ui.Button("Reintentar disparadores").OnClick(func() { a.loadTriggersOnly() })
		})
	} else {
		if st.triggersErr != "" {
			ui.Text(st.triggersErr).Style(body)
		}
		if len(st.triggers) == 0 {
			ui.Text("No hay disparadores configurados. Creá el primero abajo: por intervalo o por webhook.").Style(body)
		}
		for _, trigger := range st.triggers {
			trigger := trigger
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(trigger.Name).Style(body)
					if trigger.Enabled {
						ui.Badge("activo")
					} else {
						ui.Badge("pausado")
					}
					ui.Spacer()
					toggleLabel := "Pausar disparador " + trigger.Name
					if !trigger.Enabled {
						toggleLabel = "Activar disparador " + trigger.Name
					}
					ui.Button(toggleLabel).Disabled(st.busy).
						OnClick(func() { a.toggleTrigger(trigger) })
					ui.Button("Borrar disparador " + trigger.Name).Disabled(st.busy).
						OnClick(func() {
							a.post(func(st *state) {
								st.confirmTriggerID, st.confirmTriggerName = trigger.ID, trigger.Name
							})
						})
				})
				ui.Text(triggerMeta(trigger, st.detail)).Style(small)
				if trigger.WebhookURL != "" {
					full := a.client.BaseURL() + trigger.WebhookURL
					ui.Text(full).Style(small)
					ui.Row().Style(rowGap).Children(func() {
						ui.Button("Copiar URL de " + trigger.Name).Disabled(st.busy).
							OnClick(func() { a.copyWebhook(trigger) })
						ui.Text("La URL lleva un token secreto: quien la tenga puede disparar el run con un POST.").Style(small)
					})
				}
			})
		}
		if st.confirmTriggerID != "" {
			confirm := nexusapi.Trigger{ID: st.confirmTriggerID, Name: st.confirmTriggerName}
			for _, trigger := range st.triggers {
				if trigger.ID == confirm.ID {
					confirm = trigger
				}
			}
			ui.Column().Style(card).Children(func() {
				ui.Text("¿Borrar el disparador " + confirm.Name + "? Deja de arrancar runs" +
					map[bool]string{true: " y su URL de webhook deja de funcionar", false: ""}[confirm.Kind == "webhook"] +
					". El plan o la tarea no se borran.").Style(body)
				ui.Row().Style(rowGap).Children(func() {
					ui.Button("No borrar").Disabled(st.busy).OnClick(func() {
						a.post(func(st *state) { st.confirmTriggerID, st.confirmTriggerName = "", "" })
					})
					ui.PrimaryButton("Sí, borrar disparador").Disabled(st.busy).
						OnClick(func() { a.deleteTrigger(confirm) })
				})
			})
		}
	}
	a.triggerFormView(st)
}

func (a *App) triggerFormView(st state) {
	ui.Text("Nuevo disparador").Style(head)
	ui.Text("Nombre").Style(body)
	ui.TextInput(a.triggerName).Placeholder("Cada mañana").Label("Nombre del disparador")
	ui.Text("Tipo").Style(body)
	ui.SelectNamed(a.triggerKind, []string{"interval", "webhook"}, func(value string) string {
		if value == "webhook" {
			return "Webhook (POST a una URL secreta)"
		}
		return "Intervalo (cada cierto tiempo)"
	})
	ui.Text("Destino").Style(body)
	options := []string{""}
	labels := map[string]string{"": "Elegir plan o tarea…"}
	for _, plan := range st.detail.Plans {
		options = append(options, "plan:"+plan.ID)
		labels["plan:"+plan.ID] = "Plan · " + plan.Name
	}
	for _, task := range st.detail.Tasks {
		if task.Mode != "direct" {
			continue // como la web: el destino tarea corre directo, sin plan
		}
		options = append(options, "task:"+task.ID)
		labels["task:"+task.ID] = "Tarea · " + task.Title
	}
	if len(options) == 1 {
		ui.Text("Este proyecto no tiene planes ni tareas directas todavía: creá uno antes de dispararlo.").Style(body)
	} else {
		ui.SelectNamed(a.triggerTarget, options, func(value string) string {
			if label, ok := labels[value]; ok {
				return label
			}
			return value
		})
	}
	ui.Dynamic(func() {
		if a.triggerKind.Get() == "webhook" {
			ui.Text("Al crear, la URL secreta del webhook aparece en la lista. Un POST a esa URL arranca el run; si el disparador está pausado, el daemon lo rechaza.").Style(small)
		} else {
			ui.Text("Cada").Style(body)
			ui.SelectNamed(a.triggerEvery, intervalOptions, func(value string) string {
				seconds, _ := strconv.Atoi(value)
				return formatIntervalEs(seconds)
			})
		}
	})
	ui.Row().Style(rowGap).Children(func() {
		label := "Crear disparador"
		if st.busy {
			label = "Creando…"
		}
		ui.PrimaryButton(label).Disabled(st.busy).OnClick(func() { a.createTrigger() })
	})
}
