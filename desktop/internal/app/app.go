// Package app holds the native client's state and screens: Inicio, Proyecto,
// Plan and Run, over the nexusd HTTP API. The daemon stays the source of
// truth; this package only renders what the API returns and sends actions.
package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"nexus/desktop/internal/nexusapi"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type screen int

const (
	screenHome screen = iota
	screenProject
	screenPlan
	screenRun
)

type state struct {
	screen  screen
	loading bool
	busy    bool // an action (run/cancel/retry/approve) is in flight
	err     string
	notice  string

	connected bool
	health    nexusapi.Health
	opencode  nexusapi.OpenCodeStatus
	projects  []nexusapi.Project

	projectID string
	detail    nexusapi.ProjectDetail
	runs      []nexusapi.Run

	plan nexusapi.Plan
	run  nexusapi.Run
}

type App struct {
	client *nexusapi.Client
	state  *ui.Signal[state]

	mu        sync.Mutex
	ctx       *ui.Context
	polling   bool
	startOnce sync.Once
}

var (
	page    = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Gap(14))
	title   = s.Of(s.FontSize(26), s.FontWeight(s.Bold))
	head    = s.Of(s.FontSize(17), s.FontWeight(s.Bold))
	body    = s.Of(s.FontSize(14))
	muted   = s.Of(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
	small   = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	card    = s.Of(s.Padding(14), s.Gap(6), s.Radius(12), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Surface))
	rowGap  = s.Of(s.Gap(10), s.Align(s.Center))
	section = s.Of(s.Gap(8))
)

func New(client *nexusapi.Client) *App {
	return &App{
		client: client,
		state: ui.NewSignalFunc(state{screen: screenHome, loading: true},
			func(a, b state) bool { return false }),
	}
}

// Start loads Inicio and begins the run poller. It must run while the window
// context exists, so View calls it; sync.Once keeps it safe if View runs again.
func (a *App) Start() {
	a.startOnce.Do(func() {
		a.captureContext()
		a.loadHome()
		a.mu.Lock()
		defer a.mu.Unlock()
		if !a.polling {
			a.polling = true
			go a.pollLoop()
		}
	})
}

func (a *App) captureContext() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx == nil {
		a.ctx = ui.Current()
	}
}

// post applies a state change on the UI thread, as MyGo requires.
func (a *App) post(fn func(*state)) {
	apply := func() {
		st := a.state.Peek()
		fn(&st)
		a.state.Set(st)
	}
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()
	if ctx == nil {
		apply()
		return
	}
	ctx.Post(apply)
}

func (a *App) snapshot() state { return a.state.Peek() }

// pollLoop refreshes an active run every few seconds while it is on screen.
// It never hammers the API: one request per tick, only for a live run.
func (a *App) pollLoop() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		st := a.snapshot()
		if st.screen != screenRun || st.busy || st.loading || !runActive(st.run.Status) {
			continue
		}
		runID := st.run.ID
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		run, err := a.client.Run(ctx, runID)
		cancel()
		if err != nil {
			continue // transient: keep the last good state on screen
		}
		a.post(func(st *state) {
			if st.screen == screenRun && st.run.ID == runID {
				st.run = run
			}
		})
	}
}

func runActive(status string) bool {
	return status == "queued" || status == "running" || status == "waiting_approval"
}

func apiCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 12*time.Second)
}

func (a *App) loadHome() {
	a.post(func(st *state) { st.screen, st.loading, st.err = screenHome, true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		health, err := a.client.Health(ctx)
		if err != nil {
			a.post(func(st *state) {
				st.loading, st.connected, st.err = false, false, err.Error()
			})
			return
		}
		oc, _ := a.client.OpenCodeStatus(ctx) // shown as-is; absence is not fatal
		projects, err := a.client.Projects(ctx)
		a.post(func(st *state) {
			st.loading = false
			st.connected = true
			st.health, st.opencode = health, oc
			if err != nil {
				st.err = err.Error()
				return
			}
			st.projects, st.err = projects, ""
		})
	}()
}

func (a *App) openProject(id string) {
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenProject, true, "", ""
		st.projectID = id
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		detail, err := a.client.Project(ctx, id)
		if err != nil {
			a.post(func(st *state) { st.loading, st.err = false, err.Error() })
			return
		}
		runs, err := a.client.ProjectRuns(ctx, id)
		a.post(func(st *state) {
			st.loading, st.detail = false, detail
			if err != nil {
				st.err = err.Error()
				return
			}
			st.runs, st.err = runs, ""
		})
	}()
}

func (a *App) openPlan(id string) {
	a.post(func(st *state) { st.screen, st.loading, st.err, st.notice = screenPlan, true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		plan, err := a.client.Plan(ctx, id)
		a.post(func(st *state) {
			st.loading = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.plan, st.err = plan, ""
			if st.projectID == "" {
				st.projectID = plan.ProjectID
			}
		})
	}()
}

func (a *App) openRun(id string) {
	a.post(func(st *state) { st.screen, st.loading, st.err, st.notice = screenRun, true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		run, err := a.client.Run(ctx, id)
		a.post(func(st *state) {
			st.loading = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.run, st.err = run, ""
		})
	}()
}

func (a *App) refresh() {
	st := a.snapshot()
	switch st.screen {
	case screenHome:
		a.loadHome()
	case screenProject:
		a.openProject(st.projectID)
	case screenPlan:
		a.openPlan(st.plan.ID)
	case screenRun:
		a.openRun(st.run.ID)
	}
}

// action runs a mutating call off the UI thread and applies its result.
func (a *App) action(fn func(ctx context.Context) error, done func(*state)) {
	if a.snapshot().busy {
		return
	}
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := fn(ctx)
		a.post(func(st *state) {
			st.busy = false
			if err != nil {
				st.err = err.Error()
				return
			}
			if done != nil {
				done(st)
			}
		})
		if err == nil && done == nil {
			a.refresh()
		}
	}()
}

func (a *App) runPlan(planID, taskID string) {
	var run nexusapi.Run
	a.action(func(ctx context.Context) error {
		var err error
		run, err = a.client.RunPlan(ctx, planID, taskID)
		return err
	}, func(st *state) {
		st.screen, st.run, st.notice = screenRun, run, "Run iniciado."
	})
}

func (a *App) runTask(taskID string) {
	var run nexusapi.Run
	a.action(func(ctx context.Context) error {
		var err error
		run, err = a.client.RunTask(ctx, taskID)
		return err
	}, func(st *state) {
		st.screen, st.run, st.notice = screenRun, run, "Run iniciado."
	})
}

func (a *App) cancelRun(runID string) {
	a.action(func(ctx context.Context) error {
		return a.client.CancelRun(ctx, runID)
	}, func(st *state) { st.notice = "Cancelación pedida." })
	// The run settles asynchronously; poll/refresh shows the final state.
}

func (a *App) retryRun(runID, stepID string) {
	var run nexusapi.Run
	a.action(func(ctx context.Context) error {
		var err error
		run, err = a.client.RetryRun(ctx, runID, stepID)
		return err
	}, func(st *state) {
		st.screen, st.run, st.notice = screenRun, run, "Reintento iniciado."
	})
}

func (a *App) approveStep(runID, stepID string, approved bool) {
	a.action(func(ctx context.Context) error {
		return a.client.ApproveStep(ctx, runID, stepID, approved)
	}, func(st *state) {
		if approved {
			st.notice = "Paso aprobado."
		} else {
			st.notice = "Paso rechazado."
		}
	})
}

// ---- view ----

func (a *App) View() {
	a.captureContext()
	ui.Column().Style(page).Children(func() {
		a.header()
		ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
			ui.Dynamic(func() {
				st := a.state.Get()
				a.content(st)
			})
		})
	})
	a.Start()
}

func (a *App) header() {
	ui.Row().Style(rowGap).Children(func() {
		ui.Text("Nexus Desktop").Style(title)
		ui.Spacer()
		ui.Dynamic(func() {
			st := a.state.Get()
			if st.screen != screenHome {
				ui.Button("Inicio").OnClick(func() { a.loadHome() })
			}
			ui.Button("Actualizar").Disabled(st.loading || st.busy).
				OnClick(func() { a.refresh() })
		})
	})
	ui.Dynamic(func() {
		st := a.state.Get()
		ui.Text(connectionLine(a.client.BaseURL(), st)).Style(muted)
		if st.notice != "" {
			ui.Text(st.notice).Style(body)
		}
		if st.err != "" && !st.loading {
			ui.Row().Style(rowGap).Children(func() {
				ui.Text("Error: " + st.err).Style(body)
				ui.Button("Reintentar").OnClick(func() { a.refresh() })
			})
		}
	})
}

func connectionLine(baseURL string, st state) string {
	if st.loading && !st.connected {
		return "Conectando con nexusd en " + baseURL + "…"
	}
	if !st.connected {
		return "Sin conexión con nexusd en " + baseURL
	}
	line := "Conectado a nexusd en " + baseURL
	if st.opencode.Running {
		line += " · opencode en línea"
		if st.opencode.Version != "" {
			line += " " + st.opencode.Version
		}
	} else {
		line += " · opencode no disponible"
		if st.opencode.Error != "" {
			line += ": " + st.opencode.Error
		}
	}
	return line
}

func (a *App) content(st state) {
	if st.loading {
		ui.Text("Cargando…").Style(muted)
		return
	}
	switch st.screen {
	case screenHome:
		a.homeView(st)
	case screenProject:
		a.projectView(st)
	case screenPlan:
		a.planView(st)
	case screenRun:
		a.runView(st)
	}
}

func (a *App) homeView(st state) {
	ui.Column().Style(section).Children(func() {
		ui.Text("Proyectos").Style(head)
		if !st.connected {
			ui.Text("nexusd no responde. Verificá que el daemon esté corriendo y que NEXUS_URL, NEXUS_AUTH_USER y NEXUS_AUTH_PASSWORD sean correctos.").Style(body)
			return
		}
		if len(st.projects) == 0 {
			ui.Text("Todavía no hay proyectos. Creá el primero desde la UI web; el folder picker nativo llega en la próxima entrega del P0.").Style(body)
			return
		}
		for _, project := range st.projects {
			project := project
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(project.Name).Style(head)
					ui.Spacer()
					ui.PrimaryButton("Abrir proyecto").OnClick(func() { a.openProject(project.ID) })
				})
				if project.Path != "" {
					ui.Text(project.Path).Style(small)
				}
				if project.Description != "" {
					ui.Text(truncate(project.Description, 220)).Style(muted)
				}
			})
		}
	})
}

func (a *App) projectView(st state) {
	detail := st.detail
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Proyectos").OnClick(func() { a.loadHome() })
			ui.Text(detail.Project.Name).Style(head)
		})
		if detail.Project.Path != "" {
			ui.Text(detail.Project.Path).Style(small)
		}
		if detail.Project.Description != "" {
			ui.Text(truncate(detail.Project.Description, 400)).Style(muted)
		}

		ui.Text("Tareas").Style(head)
		if len(detail.Tasks) == 0 {
			ui.Text("Sin tareas todavía.").Style(muted)
		}
		for _, task := range detail.Tasks {
			task := task
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(task.Title).Style(body)
					ui.Badge(statusLabel(task.Status))
					ui.Spacer()
					if task.PlanID != nil && *task.PlanID != "" {
						planID := *task.PlanID
						ui.Button("Ver plan").OnClick(func() { a.openPlan(planID) })
					}
					ui.Button("Ejecutar tarea").Disabled(st.busy).
						OnClick(func() { a.runTask(task.ID) })
				})
				if meta := taskMeta(task); meta != "" {
					ui.Text(meta).Style(small)
				}
			})
		}

		ui.Text("Planes").Style(head)
		if len(detail.Plans) == 0 {
			ui.Text("Sin planes todavía.").Style(muted)
		}
		for _, plan := range detail.Plans {
			plan := plan
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(plan.Name).Style(body)
					if plan.LastRunStatus != "" {
						ui.Badge(statusLabel(plan.LastRunStatus))
					}
					ui.Spacer()
					ui.Button("Ver plan").OnClick(func() { a.openPlan(plan.ID) })
					ui.PrimaryButton("Ejecutar plan").Disabled(st.busy).
						OnClick(func() { a.runPlan(plan.ID, "") })
				})
				if meta := planMeta(plan); meta != "" {
					ui.Text(meta).Style(small)
				}
			})
		}

		ui.Text("Runs recientes").Style(head)
		if len(st.runs) == 0 {
			ui.Text("Sin runs todavía.").Style(muted)
		}
		for _, run := range st.runs {
			run := run
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(runTitle(run)).Style(body)
					ui.Badge(statusLabel(run.Status))
					ui.Spacer()
					ui.Button("Ver run").OnClick(func() { a.openRun(run.ID) })
				})
				ui.Text(runMeta(run)).Style(small)
			})
		}
	})
}

func (a *App) planView(st state) {
	plan := st.plan
	steps := append([]nexusapi.Step(nil), plan.Steps...)
	sort.Slice(steps, func(i, j int) bool { return steps[i].Position < steps[j].Position })
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Proyecto").OnClick(func() { a.openProject(st.projectID) })
			ui.Text(plan.Name).Style(head)
			ui.Spacer()
			ui.PrimaryButton("Ejecutar plan").Disabled(st.busy || len(steps) == 0).
				OnClick(func() { a.runPlan(plan.ID, "") })
		})
		if plan.Description != "" {
			ui.Text(truncate(plan.Description, 400)).Style(muted)
		}
		if meta := planMeta(plan); meta != "" {
			ui.Text(meta).Style(small)
		}
		ui.Text("Carril").Style(head)
		if len(steps) == 0 {
			ui.Text("Este plan no tiene pasos.").Style(muted)
		}
		for i, step := range steps {
			if i > 0 {
				ui.Text("↓").Style(muted)
			}
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(fmt.Sprintf("%d. %s", step.Position+1, stepTitle(step.Stage, step.Title))).Style(body)
					if step.Approval {
						ui.Badge("aprobación humana")
					}
				})
				ui.Text(stepMeta(step.Model, step.Effort, plan.Model, plan.Effort, step.Skills, step.Secrets)).Style(small)
				if step.Prompt != "" {
					ui.Text(truncate(step.Prompt, 300)).Style(muted)
				}
			})
		}
	})
}

func (a *App) runView(st state) {
	run := st.run
	steps := append([]nexusapi.RunStep(nil), run.Steps...)
	sort.Slice(steps, func(i, j int) bool { return steps[i].Position < steps[j].Position })
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Proyecto").OnClick(func() { a.openProject(st.projectID) })
			ui.Text(runTitle(run)).Style(head)
			ui.Badge(statusLabel(run.Status))
			ui.Spacer()
			if runActive(run.Status) {
				ui.Button("Cancelar run").Disabled(st.busy).
					OnClick(func() { a.cancelRun(run.ID) })
			}
			if run.Status == "failed" || run.Status == "canceled" {
				ui.PrimaryButton("Reintentar run").Disabled(st.busy).
					OnClick(func() { a.retryRun(run.ID, "") })
			}
		})
		ui.Text(runMeta(run)).Style(small)
		if run.Error != "" {
			ui.Text("Error del run: " + run.Error).Style(body)
		}
		if runActive(run.Status) {
			ui.Text("Run activo: esta pantalla se actualiza sola cada pocos segundos.").Style(muted)
		}
		ui.Text("Carril").Style(head)
		if len(steps) == 0 {
			ui.Text("Este run no tiene pasos.").Style(muted)
		}
		for i, step := range steps {
			step := step
			if i > 0 {
				ui.Text("↓").Style(muted)
			}
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(fmt.Sprintf("%d. %s", step.Position+1, stepTitle(step.Stage, step.Title))).Style(body)
					ui.Badge(statusLabel(step.Status))
					if step.Approval {
						ui.Badge("aprobación humana")
					}
				})
				ui.Text(runStepMeta(step)).Style(small)
				if step.Error != "" {
					ui.Text("Error: " + truncate(step.Error, 300)).Style(body)
				}
				if step.Output != "" {
					ui.Text(truncate(step.Output, 400)).Style(muted)
				}
				if step.Status == "waiting_approval" {
					ui.Row().Style(rowGap).Children(func() {
						ui.PrimaryButton("Aprobar paso").Disabled(st.busy).
							OnClick(func() { a.approveStep(run.ID, step.ID, true) })
						ui.Button("Rechazar paso").Disabled(st.busy).
							OnClick(func() { a.approveStep(run.ID, step.ID, false) })
					})
				}
				if step.Status == "failed" {
					ui.Button("Reintentar desde este paso").Disabled(st.busy).
						OnClick(func() { a.retryRun(run.ID, step.ID) })
				}
			})
		}
	})
}

// ---- labels and metadata ----

func statusLabel(status string) string {
	switch status {
	case "inbox":
		return "inbox"
	case "todo":
		return "por hacer"
	case "doing":
		return "en curso"
	case "waiting", "waiting_approval":
		return "esperando aprobación"
	case "done", "completed":
		return "completado"
	case "canceled":
		return "cancelado"
	case "queued":
		return "en cola"
	case "running":
		return "ejecutando"
	case "failed":
		return "falló"
	case "pending":
		return "pendiente"
	case "skipped":
		return "omitido"
	case "":
		return "sin estado"
	default:
		return status
	}
}

func stepTitle(stage, title string) string {
	if stage != "" && title != "" {
		return stage + " · " + title
	}
	if title != "" {
		return title
	}
	if stage != "" {
		return stage
	}
	return "Paso"
}

func runTitle(run nexusapi.Run) string {
	if run.Title != "" {
		return run.Title
	}
	return "Run " + shortID(run.ID)
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func taskMeta(task nexusapi.Task) string {
	parts := []string{}
	if task.Mode == "direct" {
		parts = append(parts, "directa")
	} else if task.PlanID != nil && *task.PlanID != "" {
		parts = append(parts, "con plan")
	}
	if task.Model != "" {
		parts = append(parts, "modelo "+task.Model)
	}
	if task.Effort != "" {
		parts = append(parts, "effort "+task.Effort)
	}
	if len(task.Skills) > 0 {
		parts = append(parts, "skills: "+strings.Join(task.Skills, ", "))
	}
	if task.RepeatSeconds > 0 {
		parts = append(parts, fmt.Sprintf("se repite cada %ds", task.RepeatSeconds))
	}
	return strings.Join(parts, " · ")
}

func planMeta(plan nexusapi.Plan) string {
	parts := []string{fmt.Sprintf("%d pasos", len(plan.Steps))}
	if plan.Model != "" {
		parts = append(parts, "modelo "+plan.Model)
	}
	if plan.Effort != "" {
		parts = append(parts, "effort "+plan.Effort)
	}
	if plan.LastRunAt != nil {
		parts = append(parts, "último run "+plan.LastRunAt.Local().Format("2006-01-02 15:04"))
	}
	return strings.Join(parts, " · ")
}

func stepMeta(model, effort, planModel, planEffort string, skills, secrets []string) string {
	parts := []string{}
	switch {
	case model != "":
		parts = append(parts, "modelo "+model)
	case planModel != "":
		parts = append(parts, "modelo heredado del plan ("+planModel+")")
	default:
		parts = append(parts, "modelo heredado")
	}
	switch {
	case effort != "":
		parts = append(parts, "effort "+effort)
	case planEffort != "":
		parts = append(parts, "effort heredado del plan ("+planEffort+")")
	}
	if len(skills) > 0 {
		parts = append(parts, "skills: "+strings.Join(skills, ", "))
	}
	if len(secrets) > 0 {
		parts = append(parts, "secretos: "+strings.Join(secrets, ", "))
	}
	return strings.Join(parts, " · ")
}

func runStepMeta(step nexusapi.RunStep) string {
	parts := []string{}
	model := step.ModelUsed
	if model == "" {
		model = step.Model
	}
	if model != "" {
		parts = append(parts, "modelo "+model)
	} else {
		parts = append(parts, "modelo heredado")
	}
	if step.Effort != "" {
		parts = append(parts, "effort "+step.Effort)
	}
	if len(step.Skills) > 0 {
		parts = append(parts, "skills: "+strings.Join(step.Skills, ", "))
	}
	if step.InputTokens > 0 || step.OutputTokens > 0 {
		parts = append(parts, fmt.Sprintf("tokens %d→%d", step.InputTokens, step.OutputTokens))
	}
	if step.CostUSD > 0 {
		parts = append(parts, fmt.Sprintf("US$ %.4f", step.CostUSD))
	}
	return strings.Join(parts, " · ")
}

func runMeta(run nexusapi.Run) string {
	parts := []string{}
	if !run.StartedAt.IsZero() {
		parts = append(parts, "inicio "+run.StartedAt.Local().Format("2006-01-02 15:04"))
	}
	if run.Trigger != "" {
		parts = append(parts, "origen "+run.Trigger)
	}
	done := 0
	for _, step := range run.Steps {
		if step.Status == "completed" || step.Status == "skipped" {
			done++
		}
	}
	if len(run.Steps) > 0 {
		parts = append(parts, fmt.Sprintf("%d/%d pasos", done, len(run.Steps)))
	}
	return strings.Join(parts, " · ")
}

func truncate(text string, max int) string {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max]) + "…"
}
