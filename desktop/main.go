package main

import (
	"log"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/app"
	"nexus/desktop/internal/nexusapi"
)

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func main() {
	client := nexusapi.New(
		env("NEXUS_URL", "http://127.0.0.1:8080"),
		env("NEXUS_AUTH_USER", "nexus"),
		os.Getenv("NEXUS_AUTH_PASSWORD"),
	)
	a := app.New(client)

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     "Nexus Desktop",
			Width:     1280,
			Height:    820,
			MinWidth:  1080,
			MinHeight: 720,
			StateKey:  "main",
			Content:   ui.View(a.View),
		})
		// Bandeja y notificaciones: NewTray exige la app lista, por eso va
		// acá. No carga datos ni toca ui.Current (eso sigue en View, dentro
		// del contexto de la ventana). Si la bandeja no existe en este
		// escritorio, se registra y la app sigue con notificaciones.
		show := func() {
			if win.IsDestroyed() {
				return
			}
			win.Restore()
			win.Show()
			win.Focus()
		}
		a.SetWindowVisibleFunc(func() bool {
			return !win.IsDestroyed() && win.IsVisible() && win.IsFocused()
		})
		if err := a.InstallTray(show, mygo.App.Quit); err != nil {
			log.Printf("nexus-desktop: %v (sigo sin bandeja)", err)
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
