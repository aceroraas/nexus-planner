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

	// New assistant permission asks.
	for _, perm := range perms {
		if d.permSeen[perm.ID] {
			continue
		}
		d.permSeen[perm.ID] = true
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

// trayStatus is everything the tray icon, tooltip and menu show.
type trayStatus struct {
	Connected        bool
	ActiveRuns       int
	WaitingApprovals int // runs waiting_approval + assistant permissions
	AssistantRunning bool
	// FirstWaitingRunID/ProjectID let the menu open the exact run that is
	// waiting; empty when only assistant permissions are pending.
	FirstWaitingRunID     string
	FirstWaitingProjectID string
}

func summarizeTray(connected bool, runs []runSnapshot, job nexusapi.AssistantJob, perms []nexusapi.PermissionRequest) trayStatus {
	st := trayStatus{Connected: connected, AssistantRunning: job.Running()}
	for _, run := range runs {
		switch {
		case run.Status == "waiting_approval":
			st.WaitingApprovals++
			if st.FirstWaitingRunID == "" {
				st.FirstWaitingRunID, st.FirstWaitingProjectID = run.ID, run.ProjectID
			}
		case runActive(run.Status):
			st.ActiveRuns++
		}
	}
	st.WaitingApprovals += len(perms)
	return st
}

// line is the one-line state shown in the tray menu and tooltip.
func (st trayStatus) line() string {
	if !st.Connected {
		return "Sin conexión con nexusd"
	}
	parts := []string{}
	if st.WaitingApprovals > 0 {
		parts = append(parts, fmt.Sprintf("%d aprobación(es) pendiente(s)", st.WaitingApprovals))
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
	return fmt.Sprintf("%t|%d|%d|%t|%s", st.Connected, st.ActiveRuns,
		st.WaitingApprovals, st.AssistantRunning, st.FirstWaitingRunID)
}

// iconKind picks the tray icon color: error, attention, busy or idle.
func (st trayStatus) iconKind() string {
	switch {
	case !st.Connected:
		return "error"
	case st.WaitingApprovals > 0:
		return "attention"
	case st.ActiveRuns > 0 || st.AssistantRunning:
		return "busy"
	default:
		return "idle"
	}
}
