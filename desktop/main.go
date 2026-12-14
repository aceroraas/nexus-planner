package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/app"
)

func main() {
	// Una sola instancia: si Nexus Desktop ya está abierto, esta segunda
	// instancia le pasa su línea de comandos (incluido un enlace nexus://)
	// y sale; la primera muestra la ventana y navega al destino exacto.
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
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

	// Enlaces nexus://: registrar el esquema en cada arranque (barato e
	// idempotente) deja el handler puesto también en el portable, sin
	// depender solo del instalador/.desktop; y sin este registro, un
	// binario compilado sin empaquetar no recibiría el enlace de
	// lanzamiento por OnOpenURL. Si el registro falla se anota y la app
	// sigue: el handler del instalador puede alcanzar igual.
	if err := mygo.App.RegisterURLScheme("nexus"); err != nil {
		log.Printf("nexus-desktop: no pude registrar el handler nexus://: %v", err)
	}
	// Antes de Run, para recibir también el enlace con el que se lanzó
	// la app. La navegación y la validación viven en internal/app.
	mygo.App.OnOpenURL(a.HandleOpenURL)

	// showWindow se completa en WhenReady; una segunda instancia sin
	// enlace (doble click en el icono) solo trae la ventana al frente.
	var showWindow func()
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		if showWindow != nil {
			showWindow()
		}
		// A second launch carries the nexus:// URL in its args. OnOpenURL
		// only covers the first launch, so hand these to the same path.
		a.HandleSecondInstance(args)
	})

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
		showWindow = show
		a.SetWindowVisibleFunc(func() bool {
			return !win.IsDestroyed() && win.IsVisible() && win.IsFocused()
		})
		a.SetShowMainWindow(show)
		if err := mygo.GlobalShortcut.RegisterWith("CmdOrCtrl+Shift+Space", mygo.GlobalShortcutOptions{
			ID:          "assistant",
			Description: "Abrir el asistente de Nexus",
		}, func() {
			show()
			a.OpenAssistantFromShortcut()
		}); err != nil {
			log.Printf("nexus-desktop: atajo global: %v", err)
		}
		if err := a.InstallTray(show, mygo.App.Quit); err != nil {
			log.Printf("nexus-desktop: %v (sigo sin bandeja)", err)
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
