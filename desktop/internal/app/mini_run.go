package app

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"time"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type miniRunState struct {
	runID   string
	run     nexusapi.Run
	loading bool
	err     string
}

// miniRunStateEqual avoids rebuilding the whole mini window when the 2s
// poller returns the same finished run. MyGo beta.13 is sensitive to
// redundant full-view updates in a second native window.
func miniRunStateEqual(a, b miniRunState) bool { return reflect.DeepEqual(a, b) }

var (
	miniPage = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(10))
)

// SetShowMainWindow lets the mini window restore and focus the main window
// before opening a run there. main sets it once the window exists.
func (a *App) SetShowMainWindow(fn func()) {
	a.miniMu.Lock()
	a.showMain = fn
	a.miniMu.Unlock()
}

// OpenMiniRun is the exported entry point for deep links and future tray
// actions. It opens or reuses the compact always-on-top run window.
func (a *App) OpenMiniRun(runID string) { a.openMiniRun(runID) }

// openMiniRun opens (or reuses) the compact always-on-top run window and
// starts its own poller. The main app keeps working; this window follows the
// pinned run even if the main screen changes.
func (a *App) openMiniRun(runID string) {
	if runID == "" {
		return
	}
	a.miniMu.Lock()
	if a.miniWindow != nil && !a.miniWindow.IsDestroyed() {
		w := a.miniWindow
		a.miniMu.Unlock()
		w.Show()
		w.Focus()
		w.SetAlwaysOnTop(true)
		a.startMiniPoll(runID)
		return
	}
	a.miniState.Set(miniRunState{runID: runID, loading: true})
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:       "Nexus · Run",
		Width:       380,
		Height:      280,
		MinWidth:    320,
		MinHeight:   220,
		AlwaysOnTop: true,
		StateKey:    "mini-run",
		Content:     ui.View(a.miniRunView),
	})
	a.miniWindow = w
	// Do not touch the mini signal before the window's first frame; MyGo
	// builds the native view during creation and a posted signal update can
	// interleave with that frame. OnReadyToShow runs after it.
	w.OnReadyToShow(func() { a.startMiniPoll(runID) })
	w.OnClosed(func() {
		a.miniMu.Lock()
		if a.miniWindow == w {
			a.miniWindow = nil
		}
		cancel := a.miniCancel
		a.miniCancel = nil
		a.miniRunID = ""
		a.miniMu.Unlock()
		if cancel != nil {
			cancel()
		}
	})
	a.miniMu.Unlock()
}

func (a *App) startMiniPoll(runID string) {
	ctx, cancel := context.WithCancel(context.Background())
	a.miniMu.Lock()
	if a.miniCancel != nil {
		a.miniCancel()
	}
	a.miniCancel = cancel
	a.miniRunID = runID
	a.miniMu.Unlock()
	a.miniState.Set(miniRunState{runID: runID, loading: true})

	go func() {
		defer cancel()
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		fetch := func() {
			reqCtx, reqCancel := context.WithTimeout(ctx, 8*time.Second)
			run, err := a.client.Run(reqCtx, runID)
			reqCancel()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				a.miniState.Set(miniRunState{runID: runID, err: err.Error()})
				return
			}
			a.miniState.Set(miniRunState{runID: runID, run: run})
		}
		fetch()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				fetch()
			}
		}
	}()
}

func (a *App) miniRunView() {
	ui.Column().Style(miniPage).Children(func() {
		ui.Dynamic(func() {
			a.miniRunContent(a.miniState.Get())
		})
	})
}

func (a *App) miniRunContent(st miniRunState) {
	ui.Row().Style(rowGap).Children(func() {
		ui.Text("Run").Style(small)
		ui.Spacer()
		ui.Button("Minimizar").OnClick(func() { mygo.CurrentWindow().Minimize() })
		ui.Button("Cerrar").OnClick(func() { mygo.CurrentWindow().Close() })
	})

	if st.runID == "" {
		ui.Text("No hay un run para seguir.").Style(muted)
		return
	}
	if st.loading && st.run.ID == "" {
		ui.Text("Cargando run…").Style(muted)
		return
	}
	if st.err != "" && st.run.ID == "" {
		ui.Text("Sin conexión: " + st.err).Style(body)
		ui.Button("Reintentar").OnClick(func() { a.startMiniPoll(st.runID) })
		return
	}

	run := st.run
	ui.Row().Style(rowGap).Children(func() {
		ui.Text(runTitle(run)).Style(head)
		ui.Badge(statusLabel(run.Status))
	})
	ui.Text(miniStepLine(run)).Style(body)
	ui.Text(miniMetrics(run)).Style(small)
	if st.err != "" {
		ui.Text("Último error de red: " + st.err).Style(small)
	}

	if step, ok := pendingApprovalStep(run); ok {
		ui.Row().Style(rowGap).Children(func() {
			ui.PrimaryButton("Aprobar paso").OnClick(func() { a.approveStep(run.ID, step.ID, true) })
			ui.Button("Rechazar paso").OnClick(func() { a.approveStep(run.ID, step.ID, false) })
		})
	}

	ui.Row().Style(rowGap).Children(func() {
		if runActive(run.Status) {
			ui.Button("Cancelar").OnClick(func() { a.cancelRun(run.ID) })
		}
		if run.Status == "failed" || run.Status == "canceled" {
			ui.PrimaryButton("Reintentar").OnClick(func() { a.retryRun(run.ID, "") })
		}
		ui.Spacer()
		ui.PrimaryButton("Abrir run completo").OnClick(func() {
			a.miniMu.Lock()
			show := a.showMain
			a.miniMu.Unlock()
			a.openRun(run.ID)
			if show != nil {
				show()
			}
		})
	})
	if run.Error != "" {
		ui.Text("Error: " + truncate(run.Error, 240)).Style(small)
	}
}

func miniStepLine(run nexusapi.Run) string {
	step, ok := miniCurrentStep(run)
	if !ok {
		return "Sin paso activo."
	}
	total := len(run.Steps)
	return fmt.Sprintf("Paso %d/%d · %s", step.Position+1, total, stepTitle(step.Stage, step.Title))
}

func miniMetrics(run nexusapi.Run) string {
	var input, output int
	var cost float64
	for _, step := range run.Steps {
		input += step.InputTokens
		output += step.OutputTokens
		cost += step.CostUSD
	}
	line := fmt.Sprintf("tokens %s / %s · costo $%.4f", formatInt(input), formatInt(output), cost)
	if step, ok := miniCurrentStep(run); ok && step.ModelUsed != "" {
		line += " · " + step.ModelUsed
	}
	return line
}

func formatInt(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	return fmt.Sprintf("%d,%03d", n/1000, n%1000)
}

// miniCurrentStep prefers what the person must act on or watch now: the
// running step, then an approval gate, then a failure, then the next pending.
func miniCurrentStep(run nexusapi.Run) (nexusapi.RunStep, bool) {
	steps := append([]nexusapi.RunStep(nil), run.Steps...)
	sort.Slice(steps, func(i, j int) bool { return steps[i].Position < steps[j].Position })
	for _, step := range steps {
		if step.Status == "running" {
			return step, true
		}
	}
	for _, step := range steps {
		if step.Status == "waiting_approval" {
			return step, true
		}
	}
	for _, step := range steps {
		if step.Status == "failed" {
			return step, true
		}
	}
	for _, step := range steps {
		if step.Status == "pending" {
			return step, true
		}
	}
	if len(steps) > 0 {
		return steps[len(steps)-1], true
	}
	return nexusapi.RunStep{}, false
}

func pendingApprovalStep(run nexusapi.Run) (nexusapi.RunStep, bool) {
	for _, step := range run.Steps {
		if step.Status == "waiting_approval" {
			return step, true
		}
	}
	return nexusapi.RunStep{}, false
}
