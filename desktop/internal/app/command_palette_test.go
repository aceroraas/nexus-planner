package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/nexusapi"
)

func TestCommandPaletteOpensProject(t *testing.T) {
	server := fakeNexusd(t)
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 820)

	waitText(t, tt, "Nexus Planner")
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("Nexus Planner")
	tt.Key(0, ui.KeyEnter)

	waitText(t, tt, "Desktop P0")
	if a.palette.Open.Peek() {
		t.Fatal("la paleta quedó abierta después de elegir")
	}
}

func TestCommandPaletteOpensNewProject(t *testing.T) {
	server := fakeNexusd(t)
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 820)

	waitText(t, tt, "Nexus Planner")
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("nuevo proyecto")
	tt.Key(0, ui.KeyEnter)

	waitText(t, tt, "Todavía no elegiste carpeta.")
}

func TestCommandPaletteSearchesSkill(t *testing.T) {
	server := fakeNexusd(t)
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 820)

	waitText(t, tt, "Nexus Planner")
	tt.Key(ui.Cmd, ui.KeyK)
	// The palette's list updates on a query change; let the catalog finish
	// first, then type, as a person would.
	deadline := time.Now().Add(5 * time.Second)
	for !a.state.Peek().commandLoaded && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	tt.Type("testing")
	waitText(t, tt, "Usar skill: testing")
}

func TestCommandPaletteIndexesP1Screens(t *testing.T) {
	a := New(nexusapi.New("http://127.0.0.1:1", "nexus", ""))
	a.state.Set(state{
		projectID: "p1",
		detail:    nexusapi.ProjectDetail{Project: nexusapi.Project{ID: "p1", Name: "Nexus Planner"}},
	})
	titles := map[string]bool{}
	for _, item := range a.commandItems() {
		titles[item.Title] = true
	}
	for _, want := range []string{
		"Abrir Secretos globales",
		"Abrir Skills",
		"Abrir MCP",
		"Abrir Telegram",
		"Permisos del proyecto: Nexus Planner",
		"Alertas de Telegram: Nexus Planner",
		"Automatizaciones y disparadores: Nexus Planner",
	} {
		if !titles[want] {
			t.Fatalf("la paleta no indexa %q; títulos: %v", want, titles)
		}
	}
}
