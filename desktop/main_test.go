package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/app"
	"nexus/desktop/internal/nexusapi"
)

func TestShellView(t *testing.T) {
	a := app.New(nexusapi.New("http://127.0.0.1:8080", "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 820)
	if !tt.HasText("Nexus") || !tt.HasText("PLANNER") {
		t.Fatalf("la sidebar no muestra la marca: %q", tt.Texts())
	}
	if !tt.HasText("Buscar…") {
		t.Fatalf("la sidebar no muestra el buscador: %q", tt.Texts())
	}
	if !tt.HasText("Ajustes") {
		t.Fatalf("la sidebar no muestra Ajustes: %q", tt.Texts())
	}
	// Sin daemon en 127.0.0.1:8080 la carga puede fallar antes del primer
	// frame: vale "Conectando…" o ya "Sin conexión…", ambos son el estado.
	if !tt.HasText("Conectando con nexusd") && !tt.HasText("Sin conexión con nexusd") {
		t.Fatalf("la vista no muestra el estado de conexión: %q", tt.Texts())
	}
}
