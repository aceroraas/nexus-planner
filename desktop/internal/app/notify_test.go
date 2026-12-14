package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"nexus/desktop/internal/nexusapi"
)

func runSnap(id, status, step string) runSnapshot {
	return runSnapshot{ID: id, Title: "Carril " + id, Status: status,
		ProjectID: "p1", ProjectName: "Nexus", WaitingStepID: step, FinishedKey: "2026-12-13T10:05:00Z"}
}

func TestEventDetectorBaselineAndTransitions(t *testing.T) {
	d := newEventDetector()
	idle := nexusapi.AssistantJob{Status: "idle"}

	// Baseline: lo que ya terminó o espera al arrancar no notifica.
	events := d.observe([]runSnapshot{runSnap("r1", "completed", ""), runSnap("r2", "waiting_approval", "s1")}, idle, nil)
	if len(events) != 0 {
		t.Fatalf("baseline no debe notificar: %+v", events)
	}

	// Run nuevo activo -> termina: notifica una vez, sin duplicar.
	d.observe([]runSnapshot{runSnap("r3", "running", "")}, idle, nil)
	events = d.observe([]runSnapshot{runSnap("r3", "completed", "")}, idle, nil)
	if len(events) != 1 || events[0].RunID != "r3" || !strings.Contains(events[0].Title, "completado") {
		t.Fatalf("fin de run: %+v", events)
	}
	if events = d.observe([]runSnapshot{runSnap("r3", "completed", "")}, idle, nil); len(events) != 0 {
		t.Fatalf("mismo evento no duplica: %+v", events)
	}

	// Aprobación: cada gate (paso) notifica; repetir la observación no.
	d.observe([]runSnapshot{runSnap("r4", "running", "")}, idle, nil)
	events = d.observe([]runSnapshot{runSnap("r4", "waiting_approval", "s1")}, idle, nil)
	if len(events) != 1 || !strings.Contains(events[0].Title, "aprobación pendiente") {
		t.Fatalf("gate 1: %+v", events)
	}
	if events = d.observe([]runSnapshot{runSnap("r4", "waiting_approval", "s1")}, idle, nil); len(events) != 0 {
		t.Fatalf("mismo gate no duplica: %+v", events)
	}
	d.observe([]runSnapshot{runSnap("r4", "running", "")}, idle, nil)
	events = d.observe([]runSnapshot{runSnap("r4", "waiting_approval", "s2")}, idle, nil)
	if len(events) != 1 {
		t.Fatalf("segundo gate debe notificar de nuevo: %+v", events)
	}

	// Run que aparece ya fallido tras el baseline (empezó y terminó entre
	// ticks, o lo lanzó otro cliente): notifica.
	events = d.observe([]runSnapshot{runSnap("r5", "failed", "")}, idle, nil)
	if len(events) != 1 || !strings.Contains(events[0].Title, "falló") {
		t.Fatalf("fallo nuevo: %+v", events)
	}
}

func TestEventDetectorAssistantJobAndPermissions(t *testing.T) {
	d := newEventDetector()
	running := nexusapi.AssistantJob{ID: "j1", Status: "running"}
	done := nexusapi.AssistantJob{ID: "j1", Status: "completed"}
	perm := []nexusapi.PermissionRequest{{ID: "perm1", Action: "bash"}}

	// Baseline con job corriendo y permiso ya presente: nada.
	if events := d.observe(nil, running, perm); len(events) != 0 {
		t.Fatalf("baseline asistente: %+v", events)
	}
	events := d.observe(nil, done, perm)
	if len(events) != 1 || events[0].RunID != "" || !strings.Contains(events[0].Title, "respondió") {
		t.Fatalf("fin de turno: %+v", events)
	}
	if events := d.observe(nil, done, perm); len(events) != 0 {
		t.Fatalf("turno no duplica: %+v", events)
	}
	// Permiso nuevo tras el baseline.
	events = d.observe(nil, done, []nexusapi.PermissionRequest{{ID: "perm2", Action: "edit"}})
	if len(events) != 1 || !strings.Contains(events[0].Body, "edit") {
		t.Fatalf("permiso nuevo: %+v", events)
	}
}

func TestTrayStatusSummaryAndMenu(t *testing.T) {
	r1 := runSnap("r1", "running", "")
	r1.Permissions = []nexusapi.PermissionRequest{{ID: "req1", Action: "shell"}}
	runs := []runSnapshot{r1, runSnap("r2", "waiting_approval", "s1"), runSnap("r3", "completed", "")}
	st := summarizeTray(true, runs, nexusapi.AssistantJob{Status: "running"},
		[]nexusapi.PermissionRequest{{ID: "perm1", Action: "edit"}})
	// Aprobaciones y permisos se cuentan por separado: 1 gate, 2 permisos
	// (uno en el run r1, uno del asistente), 3 decisiones en total.
	if st.ActiveRuns != 1 || st.Approvals != 1 || st.Permissions != 2 || st.PendingTotal() != 3 ||
		!st.AssistantRunning || len(st.Pending) != 3 {
		t.Fatalf("resumen bandeja = %+v", st)
	}
	if st.iconKind() != "attention" || !strings.Contains(st.line(), "aprobación") ||
		!strings.Contains(st.line(), "permiso") {
		t.Fatalf("línea/icono = %q %q", st.line(), st.iconKind())
	}
	// Cada ítem pendiente sabe a qué run exacto navega (el del asistente, a ninguno).
	byRun := map[string]bool{}
	for _, item := range st.Pending {
		byRun[item.RunID] = true
	}
	if !byRun["r1"] || !byRun["r2"] || !byRun[""] {
		t.Fatalf("ítems pendientes = %+v", st.Pending)
	}
	if got := summarizeTray(false, nil, nexusapi.AssistantJob{}, nil); got.iconKind() != "error" ||
		!strings.Contains(got.line(), "Sin conexión") {
		t.Fatalf("sin conexión = %+v %q", got, got.line())
	}
	if got := summarizeTray(true, nil, nexusapi.AssistantJob{Status: "idle"}, nil); got.iconKind() != "idle" {
		t.Fatalf("reposo = %+v", got)
	}

	a := New(nexusapi.New("http://127.0.0.1:1", "nexus", ""))
	labels := []string{}
	for _, item := range a.trayMenu(st).Items() {
		labels = append(labels, item.Label)
	}
	joined := strings.Join(labels, "|")
	for _, want := range []string{"Abrir Nexus", "Asistente", "Aprobación:", "Permiso shell:", "Permiso del asistente (edit)", "Ajustes", "Salir"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("menú bandeja sin %q: %q", want, joined)
		}
	}

	for _, kind := range []string{"idle", "busy", "attention", "error"} {
		png := trayIconPNG(kind)
		if !bytes.HasPrefix(png, []byte("\x89PNG")) {
			t.Fatalf("icono %s no es PNG", kind)
		}
	}
	if bytes.Equal(trayIconPNG("idle"), trayIconPNG("attention")) {
		t.Fatal("el icono debe cambiar con el estado")
	}
}

// El watcher completo contra un nexusd falso: baseline sin spam, transición
// notifica una vez, bandeja refleja el estado y mirar el run suprime.
func TestWatcherNotifiesOnceAndUpdatesTray(t *testing.T) {
	var mu sync.Mutex
	runStatus := "running"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "p1", "name": "Nexus", "path": "/tmp/nexus"},
			}})
		case "/api/projects/p1/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "r1", "plan_id": "pl1", "title": "Carril", "status": runStatus,
					"finished_at": "2026-12-13T10:05:00Z", "steps": []map[string]any{}},
			}})
		case "/api/assistant/global/job":
			_ = json.NewEncoder(w).Encode(map[string]any{"job": map[string]any{"status": "idle"}})
		case "/api/assistant/global/permissions":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	var notified []notifyEvent
	var trayUpdates []trayStatus
	a.hooks.notify = func(ev notifyEvent, _ func()) { notified = append(notified, ev) }
	a.hooks.updateTray = func(st trayStatus) { trayUpdates = append(trayUpdates, st) }

	a.watchOnce() // baseline: run activo, sin notificación
	if len(notified) != 0 {
		t.Fatalf("baseline notificó: %+v", notified)
	}
	if a.traySnapshot().ActiveRuns != 1 {
		t.Fatalf("bandeja baseline = %+v", a.traySnapshot())
	}

	mu.Lock()
	runStatus = "completed"
	mu.Unlock()
	a.watchOnce()
	a.watchOnce() // repetido: no duplica
	if len(notified) != 1 || notified[0].RunID != "r1" {
		t.Fatalf("notificaciones = %+v", notified)
	}
	if len(trayUpdates) == 0 || trayUpdates[len(trayUpdates)-1].ActiveRuns != 0 {
		t.Fatalf("bandeja no se actualizó: %+v", trayUpdates)
	}

	// Mirando ese run, el fin no notifica (ya lo está viendo).
	mu.Lock()
	runStatus = "running"
	mu.Unlock()
	a.watchOnce()
	a.post(func(st *state) { st.screen, st.run.ID = screenRun, "r1" })
	mu.Lock()
	runStatus = "failed"
	mu.Unlock()
	a.watchOnce()
	if len(notified) != 1 {
		t.Fatalf("mirando el run no debe notificar: %+v", notified)
	}
}

// Permisos dentro de un run: el detector avisa una vez por pedido, la
// bandeja los cuenta y el click lleva a ese run.
func TestEventDetectorRunPermissions(t *testing.T) {
	d := newEventDetector()
	idle := nexusapi.AssistantJob{Status: "idle"}
	run := runSnap("r1", "running", "")
	run.Permissions = []nexusapi.PermissionRequest{{ID: "req1", Action: "shell"}}

	// Baseline: un permiso que ya esperaba al arrancar no notifica,
	// pero la bandeja sí lo cuenta.
	if events := d.observe([]runSnapshot{run}, idle, nil); len(events) != 0 {
		t.Fatalf("baseline permiso de run: %+v", events)
	}
	if st := summarizeTray(true, []runSnapshot{run}, idle, nil); st.Permissions != 1 ||
		st.PendingTotal() != 1 || st.iconKind() != "attention" {
		t.Fatalf("bandeja con permiso de run = %+v", st)
	}

	// Pedido nuevo tras el baseline: notifica una vez, con el run exacto.
	run.Permissions = append(run.Permissions, nexusapi.PermissionRequest{ID: "req2", Action: "edit"})
	events := d.observe([]runSnapshot{run}, idle, nil)
	if len(events) != 1 || events[0].RunID != "r1" || !strings.Contains(events[0].Body, "edit") {
		t.Fatalf("permiso nuevo de run: %+v", events)
	}
	if events := d.observe([]runSnapshot{run}, idle, nil); len(events) != 0 {
		t.Fatalf("mismo permiso no duplica: %+v", events)
	}
}

// Sin foco no se suprime: mirar la pantalla interna no alcanza si la
// ventana está oculta en la bandeja.
func TestSuppressNotificationNeedsFocus(t *testing.T) {
	a := New(nexusapi.New("http://127.0.0.1:1", "nexus", ""))
	a.post(func(st *state) { st.screen, st.run.ID = screenRun, "r1" })
	ev := notifyEvent{Key: "k", RunID: "r1"}

	if !a.suppressNotification(ev) {
		t.Fatal("sin hook de visibilidad, la pantalla manda (tests)")
	}
	a.hooks.windowVisible = func() bool { return false }
	if a.suppressNotification(ev) {
		t.Fatal("ventana oculta/sin foco: debe notificar igual")
	}
	a.hooks.windowVisible = func() bool { return true }
	if !a.suppressNotification(ev) {
		t.Fatal("mirando ese run con foco: no debe notificar")
	}
	if a.suppressNotification(notifyEvent{Key: "k2", RunID: "otro"}) {
		t.Fatal("otro run no se suprime")
	}
}
