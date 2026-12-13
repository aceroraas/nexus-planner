// Package app holds the native client's state and its first screen.
package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"nexus/desktop/internal/nexusapi"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type App struct {
	client   *nexusapi.Client
	status   *ui.Signal[string]
	projects *ui.Signal[string]
	busy     *ui.Signal[bool]
}

var (
	page  = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(28), s.Gap(18))
	title = s.Of(s.FontSize(28), s.FontWeight(s.Bold))
	head  = s.Of(s.FontSize(18), s.FontWeight(s.Bold))
	muted = s.TextColor(s.Palette.TextMuted)
)

func New(client *nexusapi.Client) *App {
	return &App{
		client:   client,
		status:   ui.NewSignal("Sin probar"),
		projects: ui.NewSignal("Todavía no consulté los proyectos."),
		busy:     ui.NewSignal(false),
	}
}

func (a *App) View() {
	ui.Column().Style(page).Children(func() {
		ui.Text("Nexus Desktop").Style(title)
		ui.Text("Cliente nativo local de Nexus Planner. El daemon y el núcleo siguen siendo los mismos.").Style(muted)

		ui.Row().Style(s.Of(s.Gap(10), s.Align(s.Center))).Children(func() {
			ui.PrimaryButton("Probar conexión").OnClick(func() {
				if a.busy.Peek() {
					return
				}
				go a.connect()
			})
			ui.Text(a.status).Style(muted)
		})

		ui.Text("Proyectos").Style(head)
		ui.Text(a.projects).Style(muted)
	})
}

func (a *App) Start() {
	go a.connect()
}

func (a *App) connect() {
	a.busy.Set(true)
	defer a.busy.Set(false)
	a.status.Set("Conectando con nexusd…")

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	health, err := a.client.Health(ctx)
	if err != nil {
		a.status.Set("Sin conexión: " + err.Error())
		return
	}
	projects, err := a.client.Projects(ctx)
	if err != nil {
		a.status.Set("nexusd responde, pero no pude leer proyectos: " + err.Error())
		return
	}

	a.status.Set(fmt.Sprintf("Conectado · %s · %s", health.Service, a.client.BaseURL()))
	if len(projects) == 0 {
		a.projects.Set("No hay proyectos todavía. El folder picker nativo entra en el próximo paso.")
		return
	}
	var lines []string
	for _, project := range projects {
		line := "• " + project.Name
		if project.Path != "" {
			line += " — " + project.Path
		}
		lines = append(lines, line)
	}
	a.projects.Set(strings.Join(lines, "\n"))
}
