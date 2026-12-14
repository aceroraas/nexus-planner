package app

import (
	"fmt"
	"strings"

	"nexus/desktop/internal/nexusapi"
)

// This file is the window-free core of tray + notifications: given one
// observation of the daemon (runs across projects, assistant job and
// permissions) it decides what is worth notifying and what the tray should
// say. The watcher goroutine feeds it; tests drive it directly.

// runSnapshot is one run as the watcher sees it, with its project so a
// notification can name both and open the exact run.
type runSnapshot struct {
	ID          string
	Title       string
	Status      string
	ProjectID   string
	ProjectName string
	// WaitingStepID identifies the step gated on approval, so a second
	// approval gate in the same run notifies again instead of deduping
	// against the first.
	WaitingStepID string
	FinishedKey   string // finished_at stamp, part of the dedupe key
	// Permissions are the asks opencode is waiting on for this run
	// (GET /api/runs/{id}/permissions, only polled for active runs).
	// A run blocked on a permission still says "running", so without
	// this the tray would look busy instead of needing a decision.
	Permissions []nexusapi.PermissionRequest
}

func snapshotRuns(project nexusapi.Project, runs []nexusapi.Run) []runSnapshot {
	out := make([]runSnapshot, 0, len(runs))
	for _, run := range runs {
		snap := runSnapshot{
			ID: run.ID, Title: runTitle(run), Status: run.Status,
			ProjectID: project.ID, ProjectName: project.Name,
		}
		for _, step := range run.Steps {
			if step.Status == "waiting_approval" {
				snap.WaitingStepID = step.ID
				break
			}
		}
		if run.FinishedAt != nil {
			snap.FinishedKey = run.FinishedAt.UTC().Format("2006-01-02T15:04:05Z")
		}
		out = append(out, snap)
	}
	return out
}

// notifyEvent is one desktop notification worth showing. Key dedupes: the
// same event never notifies twice, and reusing it as the notification ID
// makes the OS replace rather than stack duplicates.
type notifyEvent struct {
	Key     string
	Title   string
	Body    string
	RunID   string // open this run on click; empty opens the assistant
	Project string
}

// eventDetector remembers what it has already seen across observations.
// The first observation is a baseline: pre-existing finished or waiting
// runs update the tray count but never notify, so starting the app does
// not replay history. Only transitions (or runs first seen already in a
// notifiable state after the baseline) produce events.
type eventDetector struct {
	baselineDone bool
	runStatus    map[string]string
	notified     map[string]bool
	jobStatus    string
	jobID        string
	permSeen     map[string]bool
}

func newEventDetector() *eventDetector {
	return &eventDetector{
		runStatus: map[string]string{},
		notified:  map[string]bool{},
		permSeen:  map[string]bool{},
	}
}

func terminalStatus(status string) bool {
	return status == "completed" || status == "failed" || status == "canceled"
}

// observe folds one watcher observation in and returns the events to
// notify, in observation order.
func (d *eventDetector) observe(runs []runSnapshot, job nexusapi.AssistantJob, perms []nexusapi.PermissionRequest) []notifyEvent {
	var events []notifyEvent
	emit := func(ev notifyEvent) {
		if d.baselineDone && !d.notified[ev.Key] {
			d.notified[ev.Key] = true
			events = append(events, ev)
		}
	}

	for _, run := range runs {
		prev, seen := d.runStatus[run.ID]
		d.runStatus[run.ID] = run.Status
		if seen && prev == run.Status && run.Status != "waiting_approval" {
			continue
		}
		switch {
		case run.Status == "waiting_approval":
			// Notify on entering the gate; the step ID in the key lets a
			// later gate in the same run notify again, while repeated
			// observations of the same gate dedupe.
			if !seen || prev != "waiting_approval" || run.WaitingStepID != "" {
				emit(notifyEvent{
					Key:     "run-waiting:" + run.ID + ":" + run.WaitingStepID,
					Title:   "Nexus: aprobación pendiente",
					Body:    fmt.Sprintf("«%s» (%s) espera tu aprobación.", run.Title, run.ProjectName),
					RunID:   run.ID,
					Project: run.ProjectID,
				})
			}
		case terminalStatus(run.Status):
			if seen && terminalStatus(prev) {
				continue // already finished when first seen in this state
			}
			title := "Nexus: run completado"
			if run.Status == "failed" {
				title = "Nexus: run falló"
			} else if run.Status == "canceled" {
				title = "Nexus: run cancelado"
			}
			emit(notifyEvent{
				Key:     "run-done:" + run.ID + ":" + run.Status + ":" + run.FinishedKey,
				Title:   title,
				Body:    fmt.Sprintf("«%s» (%s) terminó: %s.", run.Title, run.ProjectName, statusLabel(run.Status)),
				RunID:   run.ID,
				Project: run.ProjectID,
			})
		}
	}

	// Assistant job: notify when a turn we saw running finishes.
	if d.jobStatus == "running" && (job.Status == "completed" || job.Status == "failed") {
		if job.ID == "" || d.jobID == "" || job.ID == d.jobID {
			title := "Nexus: el asistente respondió"
			body := "La respuesta está en el asistente global."
			if job.Status == "failed" {
				title = "Nexus: el asistente falló"
				body = "El turno terminó con error. Revisá el asistente global."
				if job.Error != "" {
					body = truncate(job.Error, 160)
				}
			}
			emit(notifyEvent{Key: "assistant-job:" + job.ID + ":" + job.Status, Title: title, Body: body})
		}
	}
	d.jobStatus, d.jobID = job.Status, job.ID

	// New permission asks inside runs: click opens that exact run,
	// where Permitir una vez / siempre / Rechazar live.
	for _, run := range runs {
		for _, perm := range run.Permissions {
			key := "run:" + run.ID + ":" + perm.ID
			if d.permSeen[key] {
				continue
			}
			d.permSeen[key] = true
			body := fmt.Sprintf("«%s» (%s) pide permiso", run.Title, run.ProjectName)
			if perm.Action != "" {
				body += " para " + perm.Action
			}
			body += ". Decidilo en el run."
			emit(notifyEvent{
				Key:   "run-perm:" + run.ID + ":" + perm.ID,
				Title: "Nexus: permiso pendiente", Body: body,
				RunID: run.ID, Project: run.ProjectID,
			})
		}
	}

	// New assistant permission asks.
	for _, perm := range perms {
		key := "assistant:" + perm.ID
		if d.permSeen[key] {
			continue
		}
		d.permSeen[key] = true
		body := "El asistente pide permiso"
		if perm.Action != "" {
			body += " para " + perm.Action
		}
		body += ". Decidilo en el asistente global."
		emit(notifyEvent{Key: "assistant-perm:" + perm.ID, Title: "Nexus: permiso pendiente", Body: body})
	}

	d.baselineDone = true
	return events
}

// pendingItem is one decision waiting for the person, as a tray menu
// entry that opens the exact screen where it is decided.
type pendingItem struct {
	Label     string
	RunID     string // empty = assistant permission
	ProjectID string
}

// trayStatus is everything the tray icon, tooltip and menu show.
// Approvals (human gates) and Permissions (opencode asks, in runs and in
// the assistant) are counted apart: they are decided in different places
// and the menu lists each one.
type trayStatus struct {
	Connected        bool
	ActiveRuns       int
	Approvals        int // runs waiting_approval
	Permissions      int // run permission asks + assistant permission asks
	AssistantRunning bool
	Pending          []pendingItem // capped for the menu; counts stay exact
}

// PendingTotal is every decision waiting, gates plus permission asks.
func (st trayStatus) PendingTotal() int { return st.Approvals + st.Permissions }

const maxTrayPendingItems = 6

func summarizeTray(connected bool, runs []runSnapshot, job nexusapi.AssistantJob, perms []nexusapi.PermissionRequest) trayStatus {
	st := trayStatus{Connected: connected, AssistantRunning: job.Running()}
	add := func(item pendingItem) {
		if len(st.Pending) < maxTrayPendingItems {
			st.Pending = append(st.Pending, item)
		}
	}
	for _, run := range runs {
		switch {
		case run.Status == "waiting_approval":
			st.Approvals++
			add(pendingItem{
				Label:     "Aprobación: «" + run.Title + "» (" + run.ProjectName + ")",
				RunID:     run.ID,
				ProjectID: run.ProjectID,
			})
		case runActive(run.Status):
			st.ActiveRuns++
		}
		for _, perm := range run.Permissions {
			st.Permissions++
			label := "Permiso"
			if perm.Action != "" {
				label += " " + perm.Action
			}
			add(pendingItem{
				Label:     label + ": «" + run.Title + "» (" + run.ProjectName + ")",
				RunID:     run.ID,
				ProjectID: run.ProjectID,
			})
		}
	}
	for _, perm := range perms {
		st.Permissions++
		label := "Permiso del asistente"
		if perm.Action != "" {
			label += " (" + perm.Action + ")"
		}
		add(pendingItem{Label: label})
	}
	return st
}

// line is the one-line state shown in the tray menu and tooltip.
func (st trayStatus) line() string {
	if !st.Connected {
		return "Sin conexión con nexusd"
	}
	parts := []string{}
	if st.Approvals > 0 {
		parts = append(parts, fmt.Sprintf("%d aprobación(es) pendiente(s)", st.Approvals))
	}
	if st.Permissions > 0 {
		parts = append(parts, fmt.Sprintf("%d permiso(s) pendiente(s)", st.Permissions))
	}
	if st.ActiveRuns > 0 {
		parts = append(parts, fmt.Sprintf("%d run(s) activo(s)", st.ActiveRuns))
	}
	if st.AssistantRunning {
		parts = append(parts, "asistente respondiendo")
	}
	if len(parts) == 0 {
		return "Nexus en reposo"
	}
	return strings.Join(parts, " · ")
}

// signature changes only when the visible tray state changes, so the menu
// is rebuilt on change instead of every watcher tick.
func (st trayStatus) signature() string {
	labels := make([]string, len(st.Pending))
	for i, item := range st.Pending {
		labels[i] = item.Label + "|" + item.RunID
	}
	return fmt.Sprintf("%t|%d|%d|%d|%t|%s", st.Connected, st.ActiveRuns,
		st.Approvals, st.Permissions, st.AssistantRunning, strings.Join(labels, ";"))
}

// iconKind picks the tray icon color: error, attention, busy or idle.
func (st trayStatus) iconKind() string {
	switch {
	case !st.Connected:
		return "error"
	case st.PendingTotal() > 0:
		return "attention"
	case st.ActiveRuns > 0 || st.AssistantRunning:
		return "busy"
	default:
		return "idle"
	}
}
