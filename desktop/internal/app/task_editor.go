package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

// taskDraft is the editable copy of a task. Selects hold string values;
// parsing and validation happen once, at save.
type taskDraft struct {
	id        string // "" creates
	projectID string
	hadDue    bool // an existing due date the API cannot clear (see TaskInput)

	title, description, status, priority, due, mode, repeat, planID *ui.Signal[string]
	directPrompt, directory, model, effort                          *ui.Signal[string]
	skills, secrets                                                 *nameChecks
	skillAdd, secretAdd                                             *ui.Signal[string]
	attachments                                                     []nexusapi.Attachment
	attachmentsRev                                                  *ui.Signal[int]
	initial                                                         string
}

var taskStatuses = []struct{ value, label string }{
	{"inbox", "Bandeja"},
	{"todo", "Por hacer"},
	{"doing", "En curso"},
	{"waiting", "Esperando"},
	{"done", "Hecho"},
	{"canceled", "Cancelado"},
}

var repeatOptions = []struct {
	seconds int
	label   string
}{
	{0, "No repetir"},
	{300, "Cada 5 minutos"},
	{900, "Cada 15 minutos"},
	{3600, "Cada hora"},
	{21600, "Cada 6 horas"},
	{86400, "Cada día"},
}

func newTaskDraft(projectID string, task *nexusapi.Task) *taskDraft {
	d := &taskDraft{
		projectID:      projectID,
		title:          ui.NewSignal(""),
		description:    ui.NewSignal(""),
		status:         ui.NewSignal("inbox"),
		priority:       ui.NewSignal("1"),
		due:            ui.NewSignal(""),
		mode:           ui.NewSignal("plan"),
		repeat:         ui.NewSignal("0"),
		planID:         ui.NewSignal(""),
		directPrompt:   ui.NewSignal(""),
		directory:      ui.NewSignal(""),
		model:          ui.NewSignal(""),
		effort:         ui.NewSignal(""),
		skills:         newNameChecks(nil),
		secrets:        newNameChecks(nil),
		skillAdd:       ui.NewSignal(""),
		secretAdd:      ui.NewSignal(""),
		attachmentsRev: ui.NewSignal(0),
		attachments:    []nexusapi.Attachment{},
	}
	if task != nil {
		d.id = task.ID
		d.title.Set(task.Title)
		d.description.Set(task.Description)
		if task.Status != "" {
			d.status.Set(task.Status)
		}
		d.priority.Set(strconv.Itoa(task.Priority))
		if task.DueAt != nil {
			d.hadDue = true
			// Due dates are calendar dates stored at UTC midnight.
			d.due.Set(task.DueAt.UTC().Format("2006-01-02"))
		}
		if task.Mode != "" {
			d.mode.Set(task.Mode)
		}
		d.repeat.Set(strconv.Itoa(task.RepeatSeconds))
		if task.PlanID != nil {
			d.planID.Set(*task.PlanID)
		}
		d.directPrompt.Set(task.DirectPrompt)
		d.directory.Set(task.Directory)
		d.model.Set(task.Model)
		d.effort.Set(task.Effort)
		d.skills = newNameChecks(task.Skills)
		d.secrets = newNameChecks(task.Secrets)
		d.attachments = append([]nexusapi.Attachment{}, task.Attachments...)
	}
	d.initial = d.snapshot()
	return d
}

func (d *taskDraft) ensureCatalog(cat catalog) {
	d.skills.ensureSkills(cat.skills)
	d.secrets.ensureSecrets(cat.secrets)
}

func (d *taskDraft) snapshot() string {
	parts := []string{
		d.title.Peek(), d.description.Peek(), d.status.Peek(), d.priority.Peek(),
		d.due.Peek(), d.mode.Peek(), d.repeat.Peek(), d.planID.Peek(),
		d.directPrompt.Peek(), d.directory.Peek(), d.model.Peek(), d.effort.Peek(),
		strings.Join(d.skills.selected(), ","), strings.Join(d.secrets.selected(), ","),
		attachmentSignature(d.attachments),
	}
	return strings.Join(parts, "\x00")
}

func (d *taskDraft) dirty() bool { return d.snapshot() != d.initial }

// input validates the draft and builds the API shape. Every problem is
// reported at once, in Spanish, instead of one round-trip per error.
func (d *taskDraft) input(cat catalog) (nexusapi.TaskInput, []string) {
	var problems []string
	title := strings.TrimSpace(d.title.Peek())
	if title == "" {
		problems = append(problems, "El objetivo es obligatorio.")
	}
	mode := d.mode.Peek()
	directPrompt := strings.TrimSpace(d.directPrompt.Peek())
	if mode == "direct" && directPrompt == "" {
		problems = append(problems, "Una tarea directa necesita su instrucción: qué debe hacer opencode sin plan intermedio.")
	}
	var dueAt *time.Time
	if due := strings.TrimSpace(d.due.Peek()); due != "" {
		parsed, err := time.Parse("2006-01-02", due)
		if err != nil {
			problems = append(problems, "El vencimiento debe ser una fecha válida con formato AAAA-MM-DD.")
		} else {
			dueAt = &parsed
		}
	} else if d.hadDue {
		problems = append(problems, "La API todavía no permite quitar el vencimiento de una tarea existente: dejá una fecha o cambiala por otra.")
	}
	priority, err := strconv.Atoi(d.priority.Peek())
	if err != nil || priority < 0 || priority > 3 {
		problems = append(problems, "La prioridad debe ser P0, P1, P2 o P3.")
	}
	repeat, err := strconv.Atoi(d.repeat.Peek())
	if err != nil || repeat < 0 {
		problems = append(problems, "La repetición no es válida.")
	}
	if problem := validateEffort(cat, strings.TrimSpace(d.model.Peek()), strings.TrimSpace(d.effort.Peek()), "Tarea directa"); problem != "" {
		problems = append(problems, problem)
	}
	planID := d.planID.Peek()
	if mode == "direct" {
		planID = ""
	}
	return nexusapi.TaskInput{
		ProjectID:     d.projectID,
		Title:         title,
		Description:   strings.TrimSpace(d.description.Peek()),
		Status:        d.status.Peek(),
		Priority:      priority,
		DueAt:         dueAt,
		PlanID:        planID,
		RepeatSeconds: repeat,
		Mode:          mode,
		DirectPrompt:  directPrompt,
		Directory:     strings.TrimSpace(d.directory.Peek()),
		Model:         strings.TrimSpace(d.model.Peek()),
		Effort:        strings.TrimSpace(d.effort.Peek()),
		Skills:        d.skills.selected(),
		Secrets:       d.secrets.selected(),
		Attachments:   append([]nexusapi.Attachment{}, d.attachments...),
	}, problems
}

func (a *App) openTaskEditor(task *nexusapi.Task) {
	st := a.snapshot()
	draft := newTaskDraft(st.projectID, task)
	a.post(func(st *state) {
		st.screen, st.err, st.notice = screenTaskEditor, "", ""
		st.taskDraft, st.planDraft = draft, nil
		st.confirmDelete, st.confirmDiscard = false, false
	})
	a.loadCatalog(st.projectID)
}

func (a *App) saveTask() {
	st := a.snapshot()
	draft := st.taskDraft
	if draft == nil {
		return
	}
	in, problems := draft.input(st.catalog)
	if len(problems) > 0 {
		a.editorError(problems)
		return
	}
	projectID := draft.projectID
	a.saveEditor(func(ctx context.Context) error {
		if draft.id == "" {
			_, err := a.client.CreateTask(ctx, in)
			return err
		}
		_, err := a.client.UpdateTask(ctx, draft.id, in)
		return err
	}, func() {
		a.openProject(projectID)
		notice := "Tarea guardada: " + in.Title
		if draft.id == "" {
			notice = "Tarea creada: " + in.Title
		}
		a.post(func(st *state) { st.notice = notice })
	})
}

func (a *App) deleteTask() {
	st := a.snapshot()
	draft := st.taskDraft
	if draft == nil || draft.id == "" {
		return
	}
	projectID, title := draft.projectID, strings.TrimSpace(draft.title.Peek())
	a.saveEditor(func(ctx context.Context) error {
		return a.client.DeleteTask(ctx, draft.id)
	}, func() {
		a.openProject(projectID)
		a.post(func(st *state) { st.notice = "Tarea borrada: " + title })
	})
}

func (a *App) taskEditorView(st state) {
	draft := st.taskDraft
	if draft == nil {
		ui.Text("No hay tarea en edición.").Style(muted)
		return
	}
	heading := "Nueva tarea"
	saveLabel := "Crear tarea"
	if draft.id != "" {
		heading, saveLabel = "Editar tarea", "Guardar tarea"
	}
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Proyecto").OnClick(func() { a.cancelTaskEditor() })
			ui.Text(heading).Style(head)
		})
		ui.Text("La tarea es el qué; el plan es el cómo.").Style(muted)
		if note := catalogNote(st.catalog); note != "" {
			ui.Text(note).Style(small)
		}

		ui.Text("Objetivo").Style(body)
		ui.TextInput(draft.title).Placeholder("Qué hay que lograr")
		ui.Text("Detalle / criterios de aceptación").Style(body)
		ui.TextArea(draft.description).Placeholder("Qué significa que esté cumplido")

		ui.Dynamic(func() {
			draft.attachmentsRev.Get()
			ui.Column().Style(section).Children(func() {
				ui.Text("Imágenes adjuntas (opcional)").Style(body)
				ui.Row().Style(rowGap).Children(func() {
					ui.Button("Adjuntar imagen").OnClick(func() { a.attachTaskImages(draft) })
					if len(draft.attachments) > 0 {
						ui.Text(fmt.Sprintf("%d imagen(es), se envían a cada paso; el modelo debe aceptar imágenes", len(draft.attachments))).Style(small)
					}
				})
				for i, att := range draft.attachments {
					i := i
					ui.Row().Style(rowGap).Children(func() {
						ui.Text(att.Name).Style(small)
						ui.Button("Quitar").OnClick(func() { a.removeTaskImage(draft, i) })
					})
				}
			})
		})

		ui.Row().Style(rowGap).Children(func() {
			ui.Column().Style(section).Children(func() {
				ui.Text("Estado").Style(body)
				options := make([]string, 0, len(taskStatuses))
				labels := map[string]string{}
				for _, status := range taskStatuses {
					options = append(options, status.value)
					labels[status.value] = status.label
				}
				ui.SelectNamed(draft.status, options, func(value string) string {
					if label, ok := labels[value]; ok {
						return label
					}
					return value
				})
			})
			ui.Column().Style(section).Children(func() {
				ui.Text("Prioridad").Style(body)
				ui.SelectNamed(draft.priority, []string{"0", "1", "2", "3"},
					func(value string) string { return "P" + value })
			})
			ui.Column().Style(section).Children(func() {
				ui.Text("Vence (AAAA-MM-DD)").Style(body)
				ui.TextInput(draft.due).Placeholder("2026-12-20")
			})
		})

		ui.Row().Style(rowGap).Children(func() {
			ui.Column().Style(section).Children(func() {
				ui.Text("Tipo").Style(body)
				ui.SelectNamed(draft.mode, []string{"plan", "direct"}, func(value string) string {
					if value == "direct" {
						return "Directa (sin plan)"
					}
					return "Con plan"
				})
			})
			ui.Column().Style(section).Children(func() {
				ui.Text("Repetir").Style(body)
				options := []string{}
				labels := map[string]string{}
				for _, option := range repeatOptions {
					value := strconv.Itoa(option.seconds)
					options = append(options, value)
					labels[value] = option.label
				}
				if current := draft.repeat.Peek(); labels[current] == "" {
					options = append(options, current)
					labels[current] = fmt.Sprintf("Cada %s segundos (actual)", current)
				}
				ui.SelectNamed(draft.repeat, options, func(value string) string {
					if label, ok := labels[value]; ok {
						return label
					}
					return value
				})
			})
		})
		ui.Dynamic(func() {
			if draft.repeat.Get() != "0" {
				ui.Text("Se ejecuta con esa repetición y conserva los últimos 3 runs.").Style(small)
			}
		})

		// Plan association or the direct instruction, following Tipo.
		ui.Dynamic(func() {
			if draft.mode.Get() == "direct" {
				ui.Column().Style(section).Children(func() {
					ui.Text("Instrucción directa").Style(body)
					ui.TextArea(draft.directPrompt).Placeholder("Qué debe hacer opencode cuando se ejecute esta tarea, sin plan intermedio")
					ui.Text("Directorio (opcional)").Style(body)
					ui.TextInput(draft.directory).Placeholder("apps/api")
					a.modelEffortView(st.catalog, draft.model, draft.effort,
						"Predeterminado de opencode",
						func() string { return "Predeterminado" })
					a.checklistView("Secretos que necesita (solo nombres)", draft.secrets, draft.secretAdd,
						"Agregar secreto", "NEXUS_…", func() { a.addTaskName(draft.secrets, draft.secretAdd) })
					a.checklistView("Skills de refuerzo (opcional)", draft.skills, draft.skillAdd,
						"Agregar skill", "id-de-la-skill", func() { a.addTaskName(draft.skills, draft.skillAdd) })
				})
				return
			}
			ui.Column().Style(section).Children(func() {
				ui.Text("Plan asociado").Style(body)
				options := []string{""}
				labels := map[string]string{"": "Sin plan"}
				for _, plan := range st.detail.Plans {
					options = append(options, plan.ID)
					labels[plan.ID] = plan.Name
				}
				if current := draft.planID.Peek(); current != "" && labels[current] == "" {
					options = append(options, current)
					labels[current] = current + " (actual)"
				}
				ui.SelectNamed(draft.planID, options, func(value string) string {
					if label, ok := labels[value]; ok {
						return label
					}
					return value
				})
				ui.Text("El objetivo y el plan se envían como contexto a cada paso.").Style(small)
			})
		})

		deleteLabel := ""
		deleteWarning := func() string { return "" }
		if draft.id != "" {
			deleteLabel = "Borrar tarea"
			deleteWarning = func() string {
				return "¿Borrar la tarea «" + strings.TrimSpace(draft.title.Peek()) + "»? También se borran sus runs y sesiones. No se puede deshacer."
			}
		}
		a.editorFooter(st, saveLabel, deleteLabel, deleteWarning, draft.dirty,
			func() { a.saveTask() },
			func() { a.openProject(draft.projectID) },
			func() { a.deleteTask() })
	})
}

func attachmentSignature(atts []nexusapi.Attachment) string {
	parts := make([]string, 0, len(atts))
	for _, a := range atts {
		parts = append(parts, a.ID+"|"+a.Name+"|"+a.MIME+"|"+fmt.Sprint(a.Size)+"|"+fmt.Sprint(a.Data != ""))
	}
	return strings.Join(parts, "\x00")
}

func (a *App) attachTaskImages(draft *taskDraft) {
	paths, err := a.pickImages()
	if err != nil {
		a.post(func(st *state) { st.err = "No pude abrir el selector de imágenes: " + err.Error() })
		return
	}
	next := append([]nexusapi.Attachment{}, draft.attachments...)
	for _, path := range paths {
		att, err := readImageAttachment(path)
		if err != nil {
			a.post(func(st *state) { st.err = err.Error() })
			continue
		}
		next = append(next, att)
	}
	if len(next) > 6 {
		next = next[:6]
		a.post(func(st *state) { st.err = "Hasta 6 imágenes por tarea." })
	}
	draft.attachments = next
	draft.attachmentsRev.Set(draft.attachmentsRev.Peek() + 1)
}

func (a *App) removeTaskImage(draft *taskDraft, index int) {
	if index < 0 || index >= len(draft.attachments) {
		return
	}
	draft.attachments = append(draft.attachments[:index], draft.attachments[index+1:]...)
	draft.attachmentsRev.Set(draft.attachmentsRev.Peek() + 1)
}

func (a *App) cancelTaskEditor() {
	st := a.snapshot()
	if st.taskDraft != nil && st.taskDraft.dirty() && !st.confirmDiscard {
		a.post(func(st *state) { st.confirmDiscard = true })
		return
	}
	a.openProject(st.projectID)
}

// addTaskName checks a hand-typed skill/secret name in the task draft.
func (a *App) addTaskName(nc *nameChecks, add *ui.Signal[string]) {
	name := strings.TrimSpace(add.Peek())
	if name == "" {
		return
	}
	a.post(func(*state) {
		nc.add(name)
		add.Set("")
	})
}
