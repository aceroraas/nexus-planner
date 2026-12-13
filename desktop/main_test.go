package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/app"
	"nexus/desktop/internal/nexusapi"
)

func TestShellView(t *testing.T) {
	a := app.New(nexusapi.New("http://127.0.0.1:8080", "nexus", ""))
	tt := ui.NewTester(a.View, 1100, 720)
	if !tt.HasText("Nexus Desktop") {
		t.Fatalf("la vista no muestra el título: %q", tt.Texts())
	}
	if !tt.HasText("Probar conexión") {
		t.Fatalf("la vista no muestra la acción de conexión: %q", tt.Texts())
	}
}
