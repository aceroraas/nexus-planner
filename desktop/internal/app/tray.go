package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"time"

	"github.com/egoist/mygo"
)

// Bandeja y notificaciones nativas vía MyGo beta.13:
//
//   - Bandeja: mygo.NewTray existe en Linux (StatusNotifierItem sobre
//     D-Bus; necesita un panel que lo muestre — KDE Plasma, waybar,
//     quickshell o la extensión AppIndicator en GNOME) y en Windows
//     (área de notificación). Menú con estado (aprobaciones y permisos
//     contados por separado), Abrir, Asistente, cada decisión pendiente
//     como ítem que abre el run exacto (o el asistente), Ajustes y
//     Salir; el tooltip y el color del icono siguen el estado: ámbar
//     cuando algo espera decisión. En Linux el título junto al icono no
//     se muestra (es de macOS) y Bounds viene vacío: no se usa.
//   - Notificaciones: mygo.NewNotification + Show; en Linux van al
//     servicio del escritorio (org.freedesktop.Notifications, necesita
//     sesión D-Bus), en Windows son globos/toasts del área de
//     notificación. El click abre el run o el asistente exactos. El
//     nivel (pasiva/activa) se ignora en Linux y en Windows la pasiva
//     igual se muestra, así que no se finge control de eso.
//
// Nada de esto toca el núcleo: el watcher lee la API HTTP existente
// (proyectos, runs por proyecto, permisos de los runs activos, job y
// permisos del asistente) con un polling prudente, reporta presencia
// (/api/presence) y la detección/dedupe vive en notify.go.

// platformHooks are the native side effects, replaced in tests.
type platformHooks struct {
	notify     func(ev notifyEvent, onClick func())
	updateTray func(st trayStatus)
	showWindow func()
	quit       func()
	// windowVisible reports visible+focused for /api/presence; nil means
	// presence is not reported (tests, no window wired yet).
	windowVisible func() bool
	// Ajustes: tray create/show-hide and open-at-login, wired by
	// InstallTray; nil in tests that do not exercise them.
	createTray     func() error
	setTrayVisible func(bool)
	openAtLogin    func() bool
	setOpenAtLogin func(bool) error
}

// InstallTray wires the real MyGo tray and notifications. It must be
// called from App.WhenReady (NewTray requires a ready application); it
// does not load data or touch ui.Current, so the window-context lesson
// still holds: data loading starts in View as before. showWindow brings
// the main window forward; quit exits the app. If the tray cannot be
// created (p. ej. Linux sin host StatusNotifier), notifications still
// work and the error is returned for logging, never fatal.
func (a *App) InstallTray(showWindow, quit func()) error {
	a.mu.Lock()
	a.hooks.showWindow = showWindow
	a.hooks.quit = quit
	a.hooks.notify = func(ev notifyEvent, onClick func()) {
		if !mygo.NotificationsSupported() {
			return
		}
		n := mygo.NewNotification(mygo.NotificationOptions{
			ID:    "nexus-desktop:" + ev.Key,
			Title: ev.Title,
			Body:  ev.Body,
		})
		n.OnClick(func() {
			n.Close()
			if onClick != nil {
				onClick()
			}
		})
		if err := n.Show(); err != nil {
			log.Printf("nexus-desktop: notificación: %v", err)
		}
	}
	a.hooks.openAtLogin = mygo.App.OpenAtLogin
	a.hooks.setOpenAtLogin = mygo.App.SetOpenAtLogin
	a.hooks.createTray = a.createTray
	a.mu.Unlock()

	if !a.currentSettings().TrayEnabled {
		// Ajustes lo apagó: notificaciones sí, bandeja no. Si lo vuelve a
		// encender, createTray la crea en caliente (la app ya está lista).
		return nil
	}
	return a.createTray()
}

// createTray builds the real tray once and wires update/visibility hooks.
func (a *App) createTray() error {
	a.mu.Lock()
	already := a.tray != nil
	a.mu.Unlock()
	if already {
		return nil
	}
	st := a.traySnapshot()
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "nexus-desktop",
		Icon:    trayIconPNG(st.iconKind()),
		ToolTip: "Nexus Desktop — " + st.line(),
		Menu:    a.trayMenu(st),
	})
	if err != nil {
		return fmt.Errorf("bandeja no disponible: %w", err)
	}
	a.mu.Lock()
	a.tray = tray
	a.traySig = st.signature()
	a.hooks.updateTray = func(next trayStatus) {
		tray.SetToolTip("Nexus Desktop — " + next.line())
		_ = tray.SetIcon(trayIconPNG(next.iconKind()), false)
		tray.SetMenu(a.trayMenu(next))
	}
	a.hooks.setTrayVisible = tray.SetVisible
	a.mu.Unlock()
	// Click without menu would open Nexus, but the tray always has a menu,
	// so on Linux a click opens the menu (KDE/waybar) — that is the
	// platform behavior, not something to fight.
	return nil
}

// SetWindowVisibleFunc lets main report window visibility/focus for
// /api/presence, so the daemon skips the Telegram duplicate while the
// person is looking at Nexus Desktop.
func (a *App) SetWindowVisibleFunc(fn func() bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.hooks.windowVisible = fn
}

func (a *App) traySnapshot() trayStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.trayState
}

// trayMenu builds the menu for one status. Click handlers run on the main
// thread; they only navigate through post()/loaders, never ui.Current.
// Each pending decision is its own item opening the exact run (or the
// assistant) where it is decided; the menu never decides blind.
func (a *App) trayMenu(st trayStatus) *mygo.Menu {
	items := []*mygo.MenuItem{
		{Label: "Nexus Desktop — " + st.line(), Disabled: true},
		mygo.Separator(),
		{Label: "Abrir Nexus", Click: func(*mygo.MenuItem, *mygo.Window) { a.showAnd(nil) }},
		{Label: "Asistente", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.showAnd(func() { a.openAssistant() })
		}},
	}
	if !st.Connected {
		items = append(items, &mygo.MenuItem{
			Label: "Sin conexión con nexusd", Disabled: true,
		})
	} else if st.PendingTotal() == 0 {
		items = append(items, &mygo.MenuItem{
			Label: "Sin aprobaciones ni permisos pendientes", Disabled: true,
		})
	} else {
		items = append(items, mygo.Separator())
		for _, pending := range st.Pending {
			pending := pending
			items = append(items, &mygo.MenuItem{
				Label: pending.Label,
				Click: func(*mygo.MenuItem, *mygo.Window) { a.openPending(pending) },
			})
		}
		if hidden := st.PendingTotal() - len(st.Pending); hidden > 0 {
			first := st.Pending[0]
			items = append(items, &mygo.MenuItem{
				Label: fmt.Sprintf("…y %d decisión(es) más", hidden),
				Click: func(*mygo.MenuItem, *mygo.Window) { a.openPending(first) },
			})
		}
	}
	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{Label: "Ajustes", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.showAnd(func() { a.openSettings() })
		}},
		mygo.Separator(),
		&mygo.MenuItem{Label: "Salir", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.mu.Lock()
			quit := a.hooks.quit
			a.mu.Unlock()
			if quit != nil {
				quit()
			}
		}},
	)
	return mygo.NewMenu(items)
}

// openPending goes to the exact place that decides: the run that waits
// for approval or permission, or the assistant for its own asks.
func (a *App) openPending(item pendingItem) {
	if item.RunID == "" {
		a.showAnd(func() { a.openAssistant() })
		return
	}
	runID, projectID := item.RunID, item.ProjectID
	a.showAnd(func() {
		if projectID != "" {
			a.post(func(s *state) { s.projectID = projectID })
		}
		a.openRun(runID)
	})
}

func (a *App) showAnd(navigate func()) {
	a.mu.Lock()
	show := a.hooks.showWindow
	a.mu.Unlock()
	if show != nil {
		show()
	}
	if navigate != nil {
		navigate()
	}
}

// trayIconPNG draws a 32x32 status dot: gray idle, blue busy, amber
// attention, red sin conexión. A plain colored circle reads at tray size
// on both Linux panels and the Windows notification area.
func trayIconPNG(kind string) []byte {
	var fill color.NRGBA
	switch kind {
	case "attention":
		fill = color.NRGBA{R: 0xf5, G: 0x9e, B: 0x0b, A: 0xff}
	case "busy":
		fill = color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 0xff}
	case "error":
		fill = color.NRGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}
	default:
		fill = color.NRGBA{R: 0x22, G: 0xc5, B: 0x5e, A: 0xff}
	}
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			dx, dy := x-16, y-16
			if dx*dx+dy*dy <= 13*13 {
				img.SetNRGBA(x, y, fill)
			}
		}
	}
	// White center hole so the dot is not a flat blob at small sizes.
	for y := range 32 {
		for x := range 32 {
			dx, dy := x-16, y-16
			if dx*dx+dy*dy <= 5*5 {
				img.SetNRGBA(x, y, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// ---- watcher: polling prudente para bandeja + notificaciones ----

// watchLoop observes the daemon every watchInterval (10s default): one
// projects call, one runs call per project (30 runs max each, daemon
// side), assistant job and permissions. That is the price of having no
// push endpoint; it stays local and bounded. Presence rides the same
// tick. Failures mark the tray sin conexión and never notify.
func (a *App) watchLoop() {
	interval := a.watchInterval
	if interval <= 0 {
		interval = 10 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	a.watchOnce() // baseline right away so the tray is truthful early
	for range ticker.C {
		a.watchOnce()
	}
}

func (a *App) watchOnce() {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	a.reportPresence(ctx)

	projects, err := a.client.Projects(ctx)
	if err != nil {
		a.applyTray(trayStatus{Connected: false})
		return
	}
	var runs []runSnapshot
	for _, project := range projects {
		projectRuns, err := a.client.ProjectRuns(ctx, project.ID)
		if err != nil {
			continue // one broken project must not blind the watcher
		}
		snaps := snapshotRuns(project, projectRuns)
		for i := range snaps {
			if snaps[i].Status != "running" && snaps[i].Status != "waiting_approval" {
				continue // solo los activos pueden estar bloqueados en un permiso
			}
			// Sin opencode esto responde 503: se ignora y el run queda
			// sin permisos conocidos en este tick, sin inventar un cero
			// tranquilizador en notificaciones (no se emite nada).
			if perms, err := a.client.RunPermissions(ctx, snaps[i].ID); err == nil {
				snaps[i].Permissions = perms
			}
		}
		runs = append(runs, snaps...)
	}
	job, _ := a.client.GlobalAssistantJob(ctx)
	perms, _ := a.client.GlobalAssistantPermissions(ctx)

	a.detectorMu.Lock()
	events := a.detector.observe(runs, job, perms)
	a.detectorMu.Unlock()
	a.applyTray(summarizeTray(true, runs, job, perms))
	if !a.currentSettings().NotificationsEnabled {
		// Apagadas en Ajustes: el detector igual observó, así al volver a
		// encenderlas no se reproduce lo que pasó mientras estaban off.
		return
	}
	for _, ev := range events {
		if a.suppressNotification(ev) {
			continue
		}
		ev := ev
		a.mu.Lock()
		notify := a.hooks.notify
		a.mu.Unlock()
		if notify != nil {
			notify(ev, func() { a.openFromNotification(ev) })
		}
	}
}

// suppressNotification skips the OS notification when the person is
// already looking at the exact screen (that run, or the assistant). The
// event is still marked notified by the detector, so it never replays.
func (a *App) suppressNotification(ev notifyEvent) bool {
	a.mu.Lock()
	visibleFn := a.hooks.windowVisible
	a.mu.Unlock()
	if visibleFn != nil && !visibleFn() {
		// La ventana está oculta o sin foco (bandeja, otro escritorio):
		// aunque la pantalla interna sea esa, la persona no la está
		// mirando y la notificación sí hace falta.
		return false
	}
	st := a.snapshot()
	if ev.RunID != "" {
		return st.screen == screenRun && st.run.ID == ev.RunID
	}
	return st.screen == screenAssistant
}

func (a *App) openFromNotification(ev notifyEvent) {
	if ev.RunID != "" {
		runID, projectID := ev.RunID, ev.Project
		a.showAnd(func() {
			if projectID != "" {
				a.post(func(s *state) { s.projectID = projectID })
			}
			a.openRun(runID)
		})
		return
	}
	a.showAnd(func() { a.openAssistant() })
}

func (a *App) applyTray(st trayStatus) {
	a.mu.Lock()
	a.trayState = st
	changed := st.signature() != a.traySig
	if changed {
		a.traySig = st.signature()
	}
	update := a.hooks.updateTray
	a.mu.Unlock()
	if changed && update != nil {
		update(st)
	}
}

func (a *App) reportPresence(ctx context.Context) {
	a.mu.Lock()
	visibleFn := a.hooks.windowVisible
	a.mu.Unlock()
	if visibleFn == nil {
		return
	}
	// Best effort, like the web UI: presence only avoids a Telegram
	// duplicate, it must never surface as an error.
	_ = a.client.Presence(ctx, visibleFn(), a.presenceID)
}
