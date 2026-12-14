package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// Pantalla de Ajustes + primer arranque/sin conexión. Todo lo que se
// muestra sale de una sonda real (health, opencode, descubrimiento del
// binario, fuente de la password): si algo no se puede saber, se dice.

func (a *App) openSettings() {
	st := a.currentSettings()
	a.setURL.Set(st.URL)
	a.setUser.Set(st.Username)
	a.setPassword.Set("")
	a.setNexusdPath.Set(st.NexusdPath)
	a.setDataDir.Set(st.DataDir)
	a.setTray.Set(st.TrayEnabled)
	a.setNotify.Set(st.NotificationsEnabled)
	a.setAutoDaemon.Set(st.AutoStartDaemon)
	a.post(func(s *state) {
		s.screen, s.loading, s.err, s.notice = screenSettings, false, "", ""
	})
	// El arranque con el sistema lo manda el sistema, no nuestro JSON.
	// Se lee sincrónico (es una consulta local) para que Guardar nunca
	// pise el valor real con un checkbox todavía sin cargar.
	a.mu.Lock()
	getOpenAtLogin := a.hooks.openAtLogin
	a.mu.Unlock()
	if getOpenAtLogin != nil {
		a.setOpenAtLogin.Set(getOpenAtLogin())
	}
	a.refreshSettingsDiag()
}

func (a *App) settingsView(st state) {
	_, source := a.currentPassword()
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Inicio").OnClick(func() { a.loadHome() })
			ui.Text("Ajustes").Style(head)
		})

		ui.Text("Conexión con nexusd").Style(head)
		ui.Text("URL de nexusd").Style(body)
		ui.TextInput(a.setURL).Placeholder(defaultNexusURL).Label("URL de nexusd")
		ui.Text("Usuario de Basic Auth").Style(body)
		ui.TextInput(a.setUser).Placeholder(defaultAuthUser).Label("Usuario de Basic Auth")
		ui.Text("Password (se guarda en el keyring del sistema, nunca en un archivo)").Style(body)
		ui.TextInput(a.setPassword).Password(true).
			Placeholder("Vacío = mantener la actual").Label("Password de nexusd")
		ui.Text("Password actual: " + string(source) + ". Si lanzás con NEXUS_AUTH_PASSWORD, esa variable manda sobre el keyring.").Style(small)
		ui.Dynamic(func() {
			if !isLoopbackURL(a.setURL.Get()) {
				ui.Text("Ojo: la URL no es local. Con http la password viaja sin cifrar; usá https o una red privada.").Style(body)
			}
		})
		ui.Row().Style(rowGap).Children(func() {
			if source != passwordKeyring && source != passwordGenerate && source != passwordNone {
				ui.Button("Guardar password actual en el keyring").Disabled(st.busy).
					OnClick(func() { a.saveCurrentPasswordToKeyring() })
			}
			ui.Button("Borrar password del keyring").Disabled(st.busy).
				OnClick(func() { a.deleteKeyringPassword() })
		})

		ui.Text("Arranque de nexusd").Style(head)
		ui.Text("Binario nexusd (vacío = autodetectar: junto a la app, PATH, instalación estándar)").Style(body)
		ui.Row().Style(rowGap).Children(func() {
			ui.TextInput(a.setNexusdPath).Placeholder("Autodetectar").Label("Binario nexusd")
			ui.Button("Elegir binario").OnClick(func() { a.chooseNexusdBinary() })
		})
		ui.Text("Carpeta de datos (vacío = la de la instalación estándar: " + defaultDataDirText() + ")").Style(body)
		ui.Row().Style(rowGap).Children(func() {
			ui.TextInput(a.setDataDir).Placeholder("Instalación estándar").Label("Carpeta de datos")
			ui.Button("Elegir carpeta de datos").OnClick(func() { a.chooseDataDir() })
		})
		ui.Checkbox(a.setAutoDaemon, "Iniciar nexusd automáticamente si no responde al abrir")
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("Iniciar nexusd ahora").Disabled(st.daemonBusy || st.connected).
				OnClick(func() { a.startDaemonFromUI(true) })
			if st.daemonBusy {
				ui.Text("Iniciando nexusd y esperando health…").Style(muted)
			} else if st.connected {
				ui.Text("nexusd ya está corriendo: no se inicia otro.").Style(muted)
			}
		})

		ui.Text("Escritorio").Style(head)
		ui.Checkbox(a.setTray, "Mostrar icono en la bandeja del sistema")
		ui.Checkbox(a.setNotify, "Notificaciones nativas (runs, aprobaciones, asistente)")
		ui.Text("Atajo global: Ctrl+Shift+Space (Cmd+Shift+Space en macOS) abre el asistente desde cualquier app; requiere Nexus en la bandeja.").Style(small)
		ui.Checkbox(a.setOpenAtLogin, "Abrir Nexus Desktop al iniciar sesión")
		ui.Text("Cerrar la ventana sigue saliendo de la app; el daemon que inicies desde acá queda corriendo.").Style(small)

		ui.Row().Style(rowGap).Children(func() {
			ui.PrimaryButton("Guardar ajustes").Disabled(st.busy || st.daemonBusy).
				OnClick(func() { a.saveSettings() })
			ui.Button("Probar conexión").Disabled(st.busy || st.daemonBusy).
				OnClick(func() { a.refreshSettingsDiag() })
		})

		ui.Text("Actualizaciones").Style(head)
		ui.Text("Suite " + suiteVersion() + " · daemon " + daemonVersionLabel(st.health.Version)).Style(body)
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("Buscar actualización").Disabled(st.updateChecking || st.updateInstalling).
				OnClick(func() { a.checkForUpdate() })
			if st.updateAvailable != "" {
				ui.PrimaryButton("Instalar " + st.updateAvailable + " y reiniciar").Disabled(st.updateInstalling).
					OnClick(func() { a.installUpdate() })
			}
		})
		if st.updateChecking {
			ui.Text("Buscando actualizaciones firmadas…").Style(muted)
		}
		if st.updateInstalling {
			ui.Text(fmt.Sprintf("Instalando la suite y reiniciando… %d%%", st.updateProgress)).Style(body)
		}
		if st.updateAvailable != "" {
			ui.Text("Nueva versión " + st.updateAvailable + " disponible.").Style(body)
			if st.updateNotes != "" {
				ui.Text(truncate(st.updateNotes, 1200)).Style(small)
			}
		} else if !st.updateChecking && !st.updateInstalling && st.updateErr == "" {
			ui.Text("Sin actualizaciones pendientes. La suite reemplaza daemon, web y desktop juntos.").Style(small)
		}
		if st.updateErr != "" {
			ui.Text(st.updateErr).Style(body)
		}
		ui.Text("Los datos, ajustes y la password quedan fuera de la versión y no se tocan.").Style(small)

		ui.Text("Diagnóstico").Style(head)
		if st.settingsDiag == "" {
			ui.Text("Probando conexión…").Style(muted)
		} else {
			for _, line := range strings.Split(st.settingsDiag, "\n") {
				ui.Text(line).Style(small)
			}
		}
	})
}

func defaultDataDirText() string {
	if dir := defaultSettings().effectiveDataDir(); dir != "" {
		return dir
	}
	return "sin resolver"
}

// offlineView is the first-run / no-connection card on Inicio: detect,
// offer to start the daemon, or go to Ajustes to pick the binary.
func (a *App) offlineView(st state) {
	ui.Column().Style(card).Children(func() {
		if a.firstRun {
			ui.Text("Primer arranque: todavía no hay conexión con nexusd").Style(head)
			ui.Text("Nexus Desktop habla con el daemon local nexusd. Si ya lo tenés instalado, puedo iniciarlo; si no responde, revisá la URL y las credenciales en Ajustes.").Style(body)
		} else {
			ui.Text("Sin conexión con nexusd").Style(head)
			ui.Text("nexusd no responde en " + a.client.BaseURL() + ". Puedo iniciarlo si encuentro el binario, o revisá la conexión en Ajustes.").Style(body)
		}
		ui.Row().Style(rowGap).Children(func() {
			ui.PrimaryButton("Iniciar nexusd").Disabled(st.daemonBusy).
				OnClick(func() { a.startDaemonFromUI(false) })
			ui.Button("Ajustes").OnClick(func() { a.openSettings() })
			ui.Button("Reintentar").Disabled(st.daemonBusy).
				OnClick(func() { a.loadHome() })
		})
		if st.daemonBusy {
			ui.Text("Iniciando nexusd y esperando health…").Style(muted)
		}
	})
}

// discover resolves the daemon binary with the resources dir main gave us.
func (a *App) discover(configured string) (string, error) {
	env := defaultDiscovery()
	a.settingsMu.Lock()
	if a.resourcesDir != "" {
		env.resourcesDir = a.resourcesDir
	}
	a.settingsMu.Unlock()
	return discoverNexusd(configured, env)
}

// refreshSettingsDiag probes health/opencode and rebuilds the diagnostic.
func (a *App) refreshSettingsDiag() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		result, detail := probeClient(a.client)(ctx)
		var ocLine string
		connected := result == probeHealthy
		if connected {
			oc, err := a.client.OpenCodeStatus(ctx)
			switch {
			case err != nil:
				ocLine = "opencode: no pude consultar su estado (" + err.Error() + ")"
			case oc.Running:
				ocLine = "opencode: en línea"
				if oc.Version != "" {
					ocLine += " " + oc.Version
				}
				if oc.URL != "" {
					ocLine += " en " + oc.URL
				}
			default:
				ocLine = "opencode: no disponible"
				if oc.Error != "" {
					ocLine += " (" + oc.Error + ")"
				}
				ocLine += "; nexusd igual funciona, pero runs y asistente lo necesitan"
			}
		}
		st := a.currentSettings()
		_, source := a.currentPassword()
		binary, binErr := a.discover(st.NexusdPath)
		diag := buildDiagnostic(diagnosticInput{
			URL: st.URL, Username: st.Username, Probe: result, ProbeDetail: detail,
			OpenCodeLine: ocLine, Binary: binary, BinaryErr: binErr,
			DataDir: st.effectiveDataDir(), ConfigPath: a.store.Path(),
			PasswordSource: source, BootDiagnostic: a.bootDiagnostic,
		})
		a.post(func(s *state) {
			s.settingsDiag = diag
			if connected {
				s.connected = true
			} else if result != probeHealthy {
				s.connected = false
			}
		})
	}()
}

type diagnosticInput struct {
	URL, Username  string
	Probe          probeResult
	ProbeDetail    string
	OpenCodeLine   string
	Binary         string
	BinaryErr      error
	DataDir        string
	ConfigPath     string
	PasswordSource passwordSource
	BootDiagnostic string
}

func buildDiagnostic(in diagnosticInput) string {
	lines := []string{}
	switch in.Probe {
	case probeHealthy:
		lines = append(lines, "nexusd: conectado en "+in.URL+" como "+in.Username)
	case probeUnauthorized:
		lines = append(lines, "nexusd: corriendo en "+in.URL+" pero rechazó la autenticación de "+in.Username+"; el daemon está, el problema es la credencial (no inicies otro)")
	case probeForeign:
		lines = append(lines, "nexusd: algo responde en "+in.URL+" pero no es nexusd ("+in.ProbeDetail+"); puerto ocupado por otro proceso")
	default:
		lines = append(lines, "nexusd: no responde en "+in.URL+"; podés iniciarlo desde acá si el binario se encuentra")
	}
	if in.OpenCodeLine != "" {
		lines = append(lines, in.OpenCodeLine)
	} else {
		lines = append(lines, "opencode: sin datos hasta que nexusd responda (su estado lo reporta el daemon)")
	}
	if in.BinaryErr != nil {
		lines = append(lines, "binario nexusd: "+in.BinaryErr.Error())
	} else {
		lines = append(lines, "binario nexusd: "+in.Binary)
	}
	lines = append(lines,
		"carpeta de datos: "+in.DataDir,
		"password: "+string(in.PasswordSource),
		"ajustes (sin secretos): "+in.ConfigPath,
	)
	if strings.TrimSpace(in.BootDiagnostic) != "" {
		lines = append(lines, strings.Split(strings.TrimSpace(in.BootDiagnostic), "\n")...)
	}
	return strings.Join(lines, "\n")
}

// saveSettings persists non-secret settings, stores a new password in the
// keyring when typed, applies everything live and re-probes.
func (a *App) saveSettings() {
	if a.snapshot().busy {
		return
	}
	urlValue, err := validateNexusURL(a.setURL.Peek())
	if err != nil {
		a.post(func(s *state) { s.err = err.Error() })
		return
	}
	username := strings.TrimSpace(a.setUser.Peek())
	if username == "" {
		a.post(func(s *state) { s.err = "El usuario de Basic Auth no puede estar vacío." })
		return
	}
	current := a.currentSettings()
	next := Settings{
		URL:                  urlValue,
		Username:             username,
		NexusdPath:           strings.TrimSpace(a.setNexusdPath.Peek()),
		DataDir:              strings.TrimSpace(a.setDataDir.Peek()),
		TrayEnabled:          a.setTray.Peek(),
		NotificationsEnabled: a.setNotify.Peek(),
		AutoStartDaemon:      a.setAutoDaemon.Peek(),
		WatchedProjects:      cloneWatchedProjects(current.WatchedProjects),
	}
	typedPassword := a.setPassword.Peek()
	openAtLogin := a.setOpenAtLogin.Peek()
	a.post(func(s *state) { s.busy, s.err, s.notice = true, "", "" })
	go func() {
		var warnings []string
		if err := a.store.Save(next); err != nil {
			a.post(func(s *state) {
				s.busy = false
				s.err = "No pude guardar los ajustes en " + a.store.Path() + ": " + err.Error()
			})
			return
		}
		password, source := a.currentPassword()
		if typedPassword != "" {
			password = typedPassword
			if a.keyring == nil {
				source = passwordSession
				warnings = append(warnings, "esta build no tiene keyring: la password queda solo en esta sesión; para persistirla usá NEXUS_AUTH_PASSWORD")
			} else if err := a.keyring.Set(typedPassword); err != nil {
				source = passwordSession
				warnings = append(warnings, keyringUnavailableNote(err)+"; la password nueva queda solo en esta sesión, no la guardé en texto plano")
			} else {
				source = passwordKeyring
			}
		}
		a.applySettings(next, password, source)
		a.settingsMu.Lock()
		a.firstRun = false
		a.bootDiagnostic = ""
		a.settingsMu.Unlock()
		if err := a.applyOpenAtLogin(openAtLogin); err != nil {
			warnings = append(warnings, err.Error())
		}
		a.applyTrayEnabled(next.TrayEnabled)
		notice := "Ajustes guardados."
		if len(warnings) > 0 {
			notice += " " + strings.Join(warnings, " ")
		}
		a.post(func(s *state) {
			s.busy = false
			s.notice = notice
			a.setPassword.Set("")
		})
		a.refreshSettingsDiag()
	}()
}

// applySettings swaps the live configuration and resets the notification
// baseline when the daemon identity changed, so events from the old
// daemon never replay against the new one.
func (a *App) applySettings(next Settings, password string, source passwordSource) {
	a.settingsMu.Lock()
	changed := a.settings.URL != next.URL || a.settings.Username != next.Username
	a.settings = next
	a.password = password
	a.passwordSource = source
	a.settingsMu.Unlock()
	a.client.Configure(next.URL, next.Username, password)
	if changed {
		a.detectorMu.Lock()
		a.detector = newEventDetector()
		a.detectorMu.Unlock()
	}
}

func (a *App) applyOpenAtLogin(enabled bool) error {
	a.mu.Lock()
	set := a.hooks.setOpenAtLogin
	get := a.hooks.openAtLogin
	a.mu.Unlock()
	if set == nil || get == nil {
		if enabled {
			return errors.New("el arranque con el sistema se aplica desde la app instalada; en esta sesión no pude cambiarlo")
		}
		return nil
	}
	if get() == enabled {
		return nil
	}
	if err := set(enabled); err != nil {
		return fmt.Errorf("no pude cambiar el arranque con el sistema: %w", err)
	}
	return nil
}

// applyTrayEnabled shows/hides the tray live; creating it on first enable
// goes through the hook InstallTray registered (NewTray needs a ready app).
func (a *App) applyTrayEnabled(enabled bool) {
	a.mu.Lock()
	setVisible := a.hooks.setTrayVisible
	create := a.hooks.createTray
	a.mu.Unlock()
	if !enabled {
		if setVisible != nil {
			setVisible(false)
		}
		return
	}
	if setVisible != nil {
		setVisible(true)
		return
	}
	if create != nil {
		if err := create(); err != nil {
			a.post(func(s *state) { s.err = "No pude crear la bandeja: " + err.Error() })
		}
	}
}

func (a *App) saveCurrentPasswordToKeyring() {
	password, _ := a.currentPassword()
	if password == "" || a.snapshot().busy {
		return
	}
	a.post(func(s *state) { s.busy, s.err = true, "" })
	go func() {
		if a.keyring == nil {
			a.post(func(s *state) {
				s.busy = false
				s.err = "Esta build no tiene keyring; la password solo puede venir de NEXUS_AUTH_PASSWORD."
			})
			return
		}
		if err := a.keyring.Set(password); err != nil {
			a.post(func(s *state) {
				s.busy = false
				s.err = "No pude guardar la password en el keyring: " + keyringUnavailableNote(err)
			})
			return
		}
		a.settingsMu.Lock()
		a.passwordSource = passwordKeyring
		a.settingsMu.Unlock()
		a.post(func(s *state) {
			s.busy = false
			s.notice = "Password guardada en el keyring del sistema."
		})
		a.refreshSettingsDiag()
	}()
}

func (a *App) deleteKeyringPassword() {
	if a.snapshot().busy {
		return
	}
	_, source := a.currentPassword()
	a.post(func(s *state) { s.busy, s.err = true, "" })
	go func() {
		if a.keyring == nil {
			a.post(func(s *state) {
				s.busy = false
				s.err = "Esta build no tiene keyring; no hay password guardada que borrar."
			})
			return
		}
		if err := a.keyring.Delete(); err != nil {
			a.post(func(s *state) {
				s.busy = false
				s.err = "No pude borrar la password del keyring: " + err.Error()
			})
			return
		}
		notice := "Password borrada del keyring."
		if source == passwordEnv {
			notice += " La variable NEXUS_AUTH_PASSWORD sigue aportando la de esta sesión."
		} else {
			st := a.currentSettings()
			a.applySettings(st, "", passwordNone)
		}
		a.post(func(s *state) { s.busy, s.notice = false, notice })
		a.refreshSettingsDiag()
	}()
}

func (a *App) chooseNexusdBinary() {
	go func() {
		path, err := a.pickFile()
		if err != nil {
			a.post(func(s *state) { s.err = "No pude abrir el selector de archivos: " + err.Error() })
			return
		}
		if path == "" {
			return // canceled
		}
		a.post(func(*state) { a.setNexusdPath.Set(path) })
	}()
}

func (a *App) chooseDataDir() {
	go func() {
		path, err := a.pickFolder()
		if err != nil {
			a.post(func(s *state) { s.err = "No pude abrir el selector de carpetas: " + err.Error() })
			return
		}
		if path == "" {
			return
		}
		a.post(func(*state) { a.setDataDir.Set(path) })
	}()
}

// maybeAutoStartDaemon runs once per session when the user enabled it and
// Inicio found no daemon. The manager still refuses to spawn over a 401
// or a foreign process.
func (a *App) maybeAutoStartDaemon() {
	st := a.currentSettings()
	a.settingsMu.Lock()
	tried := a.autoStartTried
	a.autoStartTried = true
	a.settingsMu.Unlock()
	if !st.AutoStartDaemon || tried {
		return
	}
	a.startDaemonFromUI(false)
}

// startDaemonFromUI is the whole "ofrecer iniciarlo" flow: adopt the
// nexusd.env password when we have none, generate+keyring one for a fresh
// install, then let the manager probe-and-spawn.
func (a *App) startDaemonFromUI(fromSettings bool) {
	if a.snapshot().daemonBusy {
		return
	}
	a.post(func(s *state) { s.daemonBusy, s.err = true, "" })
	go func() {
		notice, err := a.ensureDaemonRunning()
		a.post(func(s *state) { s.daemonBusy = false })
		if err != nil {
			a.post(func(s *state) { s.err = err.Error() })
			if fromSettings {
				a.refreshSettingsDiag()
			}
			return
		}
		a.post(func(s *state) { s.notice, s.connected = notice, true })
		if fromSettings {
			a.refreshSettingsDiag()
		} else {
			a.loadHome()
		}
	}()
}

func (a *App) ensureDaemonRunning() (string, error) {
	st := a.currentSettings()
	password, source := a.currentPassword()
	envFile := readDaemonEnvFile(st.effectiveDataDir())
	var notes []string

	if password == "" && envFile["NEXUS_AUTH_PASSWORD"] != "" {
		// Instalación existente: su nexusd.env ya tiene la password.
		// La adoptamos para esta sesión; guardarla en el keyring es un
		// click explícito en Ajustes, no una copia silenciosa.
		password = envFile["NEXUS_AUTH_PASSWORD"]
		source = passwordEnvFile
		a.applySettings(st, password, source)
		notes = append(notes, "Password leída de nexusd.env; en Ajustes podés guardarla en el keyring.")
	}
	if password != "" && envFile["NEXUS_AUTH_PASSWORD"] != "" && envFile["NEXUS_AUTH_PASSWORD"] != password {
		notes = append(notes, "Ojo: la password de Ajustes difiere de la de nexusd.env; el daemon iniciado desde acá usa la de Ajustes y el servicio seguiría usando la de nexusd.env.")
	}
	if password == "" {
		// Solo generar si de verdad vamos a iniciar el daemon: si ya
		// corre (o responde 401/otro proceso), el manager lo reporta sin
		// que hayamos inventado una credencial que no coincide.
		probeCtx, probeCancel := context.WithTimeout(context.Background(), 4*time.Second)
		result, _ := probeClient(a.client)(probeCtx)
		probeCancel()
		if result != probeOffline {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			outcome, err := a.daemon.ensureRunning(ctx, startRequest{
				Settings: st, Username: st.Username, Password: password,
				EnvFile: envFileForChild(envFile), Discover: a.discover,
			})
			if err != nil {
				return "", err
			}
			return outcome.Notice, nil
		}
		// Instalación nueva: generar una y guardarla en el keyring antes
		// de arrancar, así el daemon nunca queda sin auth por descuido.
		// Sin keyring no inventamos un archivo: arranca sin password en
		// loopback y el aviso lo dice.
		if generated, err := generatePassword(); err == nil && a.keyring != nil {
			if err := a.keyring.Set(generated); err == nil {
				password, source = generated, passwordGenerate
				a.applySettings(st, password, source)
			} else {
				notes = append(notes, keyringUnavailableNote(err))
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	outcome, err := a.daemon.ensureRunning(ctx, startRequest{
		Settings: st,
		Username: st.Username,
		Password: password,
		EnvFile:  envFileForChild(envFile),
		Discover: a.discover,
	})
	if err != nil {
		return "", err
	}
	notice := outcome.Notice
	if len(notes) > 0 {
		notice += " " + strings.Join(notes, " ")
	}
	return notice, nil
}

func generatePassword() (string, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
