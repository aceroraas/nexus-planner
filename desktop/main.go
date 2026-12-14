package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/app"
)

func main() {
	// Ajustes persistidos (sin secretos) + password del keyring del
	// sistema, con NEXUS_URL/NEXUS_AUTH_USER/NEXUS_AUTH_PASSWORD del
	// entorno mandando sobre lo guardado. Esto no toca UI: la carga de
	// datos sigue empezando en View, dentro del contexto de la ventana.
	a, boot := app.NewRealBootstrap()
	if boot.Diagnostic != "" {
		log.Printf("nexus-desktop: %s", boot.Diagnostic)
	}
	if dir, err := mygo.App.Path(mygo.PathResources); err == nil {
		// Para encontrar un nexusd junto a la app/recursos al iniciarlo.
		a.SetResourcesDir(dir)
	}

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
		// escritorio, se registra y la app sigue con notificaciones. Si
		// Ajustes la apagó, InstallTray solo deja las notificaciones.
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
