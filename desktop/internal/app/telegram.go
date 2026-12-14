package app

import (
	"fmt"
	"strings"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

// Telegram global, alertas por proyecto y canales legacy (P1 entrega 2,
// paridad con /channels y la tab telegram del proyecto en la web).
//
// Honestidad de estado, según el bot real (internal/telegram/bot.go):
// solo pollea los bots globales habilitados; el primer mensaje que un
// bot sin chat recibe vincula ese chat y después solo responde ahí. El
// token nunca sale del daemon (la API solo expone token_set): acá se
// escribe en un campo enmascarado para crear o rotar, y en edición
// dejarlo vacío conserva el guardado. Si se cambia token o chat de un
// bot activo, el poller en curso sigue con la config anterior hasta
// pausar/activar el bot o reiniciar nexusd; la UI lo dice en vez de
// fingir que ya aplicó. Los canales legacy por proyecto no los lee
// nadie: se muestran rotulados sin uso y solo se pueden borrar.

// ---- Telegram global ----

type telegramDraft struct {
	id         string // "" = bot nuevo
	wasEnabled bool
	tokenSet   bool
	origName   string
	origChatID string
	name       *ui.Signal[string]
	token      *ui.Signal[string] // enmascarado; vacío al editar = conservar
	chatID     *ui.Signal[string]
	enabled    *ui.Signal[bool]
}

func newTelegramDraft(ch *nexusapi.TelegramChannel) *telegramDraft {
	d := &telegramDraft{
		name:    ui.NewSignal(""),
		token:   ui.NewSignal(""),
		chatID:  ui.NewSignal(""),
		enabled: ui.NewSignal(true),
	}
	if ch != nil {
		d.id = ch.ID
		d.wasEnabled = ch.Enabled
		d.tokenSet = ch.TokenSet
		d.origName = ch.Name
		d.origChatID = ch.ChatID
		d.name.Set(ch.Name)
		d.chatID.Set(ch.ChatID)
		d.enabled.Set(ch.Enabled)
	}
	return d
}

// problems validates the draft in Spanish, all at once, mirroring what
// the daemon accepts: token required only on create (on edit, empty
// keeps the stored one) and a name that cannot be cleared on edit
// because the PATCH ignores empty names.
func (d *telegramDraft) problems() []string {
	var problems []string
	if d.id == "" && strings.TrimSpace(d.token.Peek()) == "" {
		problems = append(problems, "El token del bot es obligatorio para conectar uno nuevo (lo da @BotFather).")
	}
	if d.id != "" && d.origName != "" && strings.TrimSpace(d.name.Peek()) == "" {
		problems = append(problems, "El nombre no se puede dejar vacío al editar: la API conservaría el anterior. Escribí un nombre.")
	}
	return problems
}

// patch builds the partial update: token only when a new one was typed,
// name only when non-empty, chat and enabled always (clearing the chat
// is meaningful: the next message rebinds it).
func (d *telegramDraft) patch() nexusapi.TelegramChannelPatch {
	chatID := strings.TrimSpace(d.chatID.Peek())
	enabled := d.enabled.Peek()
	patch := nexusapi.TelegramChannelPatch{ChatID: &chatID, Enabled: &enabled}
	if name := strings.TrimSpace(d.name.Peek()); name != "" {
		patch.Name = &name
	}
	if token := strings.TrimSpace(d.token.Peek()); token != "" {
		patch.Token = &token
	}
	return patch
}

// pollerStale reports whether saving this draft changes what the running
// poller should use (token or chat of an enabled bot): the daemon only
// picks that up on pause/activate or restart.
func (d *telegramDraft) pollerStale() bool {
	if d.id == "" || !d.wasEnabled {
		return false
	}
	return strings.TrimSpace(d.token.Peek()) != "" ||
		strings.TrimSpace(d.chatID.Peek()) != d.origChatID
}

func telegramBotName(ch nexusapi.TelegramChannel) string {
	if strings.TrimSpace(ch.Name) != "" {
		return ch.Name
	}
	return "Telegram"
}

// telegramBotStatus is the honest one-liner for a global bot.
func telegramBotStatus(ch nexusapi.TelegramChannel) string {
	parts := []string{}
	if ch.Enabled {
		parts = append(parts, "activo")
	} else {
		parts = append(parts, "pausado")
	}
	if ch.TokenSet {
		parts = append(parts, "token configurado")
	} else {
		parts = append(parts, "sin token")
	}
	if strings.TrimSpace(ch.ChatID) != "" {
		parts = append(parts, "chat "+ch.ChatID+" vinculado")
	} else {
		parts = append(parts, "esperando el primer mensaje para vincular el chat")
	}
	return strings.Join(parts, " · ")
}

func (a *App) openTelegram() {
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenTelegram, false, "", ""
		st.telegramDraft = nil
		st.confirmTelegramID, st.confirmTelegramName = "", ""
	})
	a.loadTelegram()
}

func (a *App) loadTelegram() {
	a.post(func(st *state) { st.configLoading, st.err = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		channels, err := a.client.TelegramChannels(ctx)
		a.post(func(st *state) {
			if st.screen != screenTelegram {
				return
			}
			st.configLoading = false
			if err != nil {
				st.err = "No pude cargar los bots de Telegram: " + err.Error()
				return
			}
			st.connected, st.telegramChannels, st.err = true, channels, ""
		})
	}()
}

func (a *App) saveTelegram() {
	st := a.snapshot()
	draft := st.telegramDraft
	if draft == nil || st.busy {
		return
	}
	if problems := draft.problems(); len(problems) > 0 {
		a.editorError(problems)
		return
	}
	stale := draft.pollerStale()
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		var saved nexusapi.TelegramChannel
		var err error
		if draft.id == "" {
			saved, err = a.client.CreateTelegramChannel(ctx,
				draft.name.Peek(), draft.token.Peek(), draft.chatID.Peek(),
				draft.enabled.Peek())
		} else {
			saved, err = a.client.UpdateTelegramChannel(ctx, draft.id, draft.patch())
		}
		if err != nil {
			// The typed token stays in the masked field for the retry;
			// the error never includes it.
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude guardar el bot de Telegram: " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy = false
			st.telegramDraft = nil
			st.notice = "Bot guardado: " + telegramBotName(saved) + "."
			if stale {
				st.notice += " Como estaba activo, pausalo y activalo (o reiniciá nexusd) para que el bot que escucha mensajes tome el token/chat nuevo."
			}
		})
		a.loadTelegram()
	}()
}

func (a *App) toggleTelegram(ch nexusapi.TelegramChannel) {
	if a.snapshot().busy {
		return
	}
	enabled := !ch.Enabled
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		_, err := a.client.UpdateTelegramChannel(ctx, ch.ID,
			nexusapi.TelegramChannelPatch{Enabled: &enabled})
		if err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude " + map[bool]string{true: "activar", false: "pausar"}[enabled] +
					" el bot " + telegramBotName(ch) + ": " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy = false
			if enabled {
				st.notice = "Bot activado: " + telegramBotName(ch) + ". Empieza a escuchar en unos segundos."
			} else {
				st.notice = "Bot pausado: " + telegramBotName(ch) + ". Deja de escuchar y de enviar alertas."
			}
		})
		a.loadTelegram()
	}()
}

func (a *App) deleteTelegram(ch nexusapi.TelegramChannel) {
	if a.snapshot().busy {
		return
	}
	a.post(func(st *state) {
		st.busy, st.err, st.notice = true, "", ""
		st.confirmTelegramID, st.confirmTelegramName = "", ""
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := a.client.DeleteTelegramChannel(ctx, ch.ID); err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude borrar el bot " + telegramBotName(ch) + ": " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy = false
			st.notice = "Bot borrado: " + telegramBotName(ch) + "."
		})
		a.loadTelegram()
	}()
}

func (a *App) telegramView(st state) {
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Inicio").OnClick(func() { a.loadHome() })
			ui.Text("Telegram").Style(head)
			ui.Badge("canal global")
			ui.Spacer()
			ui.Button("Refrescar bots").Disabled(st.configLoading || st.busy).
				OnClick(func() { a.loadTelegram() })
		})
		ui.Text("Un bot global para hablar con el asistente sobre cualquier proyecto y para enviar las alertas. No pertenece a un proyecto: las alertas de cada proyecto se configuran desde el proyecto.").Style(muted)
		ui.Text("El token se guarda en nexusd y nunca se muestra de vuelta: solo se ve si está configurado. El primer mensaje que recibe un bot sin chat vincula ese chat; después solo responde ahí.").Style(small)

		if st.telegramDraft != nil {
			a.telegramFormView(st)
			return
		}

		ui.Row().Style(rowGap).Children(func() {
			ui.PrimaryButton("Conectar bot").Disabled(st.busy).
				OnClick(func() {
					a.post(func(st *state) { st.telegramDraft, st.err, st.notice = newTelegramDraft(nil), "", "" })
				})
		})

		if st.configLoading && len(st.telegramChannels) == 0 {
			ui.Text("Cargando bots…").Style(muted)
			return
		}
		if st.err != "" && len(st.telegramChannels) == 0 {
			ui.Column().Style(card).Children(func() {
				ui.Text("No se pudieron cargar los bots de Telegram.").Style(body)
				ui.Button("Reintentar").OnClick(func() { a.loadTelegram() })
			})
			return
		}
		if len(st.telegramChannels) == 0 {
			ui.Text("Todavía no hay bots conectados. Creá uno con @BotFather en Telegram, pegá su token con «Conectar bot» y mandale /start para vincular tu chat.").Style(body)
			return
		}
		active := 0
		for _, ch := range st.telegramChannels {
			if ch.Enabled && ch.TokenSet {
				active++
			}
		}
		ui.Text(botCountLabel(len(st.telegramChannels), active)).Style(small)
		for _, ch := range st.telegramChannels {
			ch := ch
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(telegramBotName(ch)).Style(body)
					if ch.Enabled {
						ui.Badge("activo")
					} else {
						ui.Badge("pausado")
					}
					ui.Spacer()
					toggleLabel := "Pausar " + telegramBotName(ch)
					if !ch.Enabled {
						toggleLabel = "Activar " + telegramBotName(ch)
					}
					ui.Button(toggleLabel).Disabled(st.busy).
						OnClick(func() { a.toggleTelegram(ch) })
					ui.Button("Editar " + telegramBotName(ch)).Disabled(st.busy).
						OnClick(func() {
							a.post(func(st *state) { st.telegramDraft, st.err, st.notice = newTelegramDraft(&ch), "", "" })
						})
					ui.Button("Borrar " + telegramBotName(ch)).Disabled(st.busy).
						OnClick(func() {
							a.post(func(st *state) {
								st.confirmTelegramID, st.confirmTelegramName = ch.ID, telegramBotName(ch)
							})
						})
				})
				ui.Text(telegramBotStatus(ch)).Style(small)
			})
		}

		if st.confirmTelegramID != "" {
			confirm := nexusapi.TelegramChannel{ID: st.confirmTelegramID, Name: st.confirmTelegramName}
			for _, ch := range st.telegramChannels {
				if ch.ID == confirm.ID {
					confirm = ch
				}
			}
			ui.Column().Style(card).Children(func() {
				ui.Text("¿Borrar el bot " + telegramBotName(confirm) + "? Deja de escuchar mensajes y de enviar alertas. El token guardado se pierde: para volver a conectarlo hay que pegarlo de nuevo.").Style(body)
				ui.Row().Style(rowGap).Children(func() {
					ui.Button("No borrar").Disabled(st.busy).OnClick(func() {
						a.post(func(st *state) { st.confirmTelegramID, st.confirmTelegramName = "", "" })
					})
					ui.PrimaryButton("Sí, borrar bot").Disabled(st.busy).
						OnClick(func() { a.deleteTelegram(confirm) })
				})
			})
		}
	})
}

func botCountLabel(total, active int) string {
	bots := "bots"
	if total == 1 {
		bots = "bot"
	}
	activos := "activos con token"
	if active == 1 {
		activos = "activo con token"
	}
	return fmt.Sprintf("%d %s · %d %s", total, bots, active, activos)
}

func (a *App) telegramFormView(st state) {
	draft := st.telegramDraft
	title := "Conectar bot de Telegram"
	if draft.id != "" {
		title = "Editar bot · " + draft.origName
		if draft.origName == "" {
			title = "Editar bot de Telegram"
		}
	}
	ui.Text(title).Style(head)
	ui.Text("Nombre").Style(body)
	ui.TextInput(draft.name).Placeholder("Asistente").Label("Nombre del bot")
	ui.Text("Token del bot (enmascarado, nunca se muestra de vuelta)").Style(body)
	ui.TextInput(draft.token).Password(true).
		Placeholder("123456:ABC…").Label("Token del bot")
	if draft.id != "" {
		if draft.tokenSet {
			ui.Text("Ya hay un token guardado. Dejar el campo vacío lo conserva; escribir uno nuevo lo reemplaza.").Style(small)
		} else {
			ui.Text("Este bot no tiene token guardado: sin token no puede escuchar ni enviar.").Style(small)
		}
	} else {
		ui.Text("Creá el bot con @BotFather en Telegram y pegá acá el token que te da.").Style(small)
	}
	ui.Text("Chat ID (opcional)").Style(body)
	ui.TextInput(draft.chatID).Placeholder("Se vincula con el primer mensaje").Label("Chat ID del bot")
	ui.Text("Vacío: el primer chat que le escriba queda vinculado y es el único al que responde. Borrar un chat vinculado hace que el próximo mensaje vincule otro.").Style(small)
	ui.Checkbox(draft.enabled, "Activo")
	if draft.wasEnabled {
		ui.Text("Si cambiás el token o el chat de un bot activo, pausalo y activalo (o reiniciá nexusd) para que el bot que escucha mensajes tome el cambio.").Style(small)
	}
	ui.Row().Style(rowGap).Children(func() {
		ui.Button("Cancelar").Disabled(st.busy).OnClick(func() {
			a.post(func(st *state) { st.telegramDraft, st.err = nil, "" })
		})
		label := "Guardar bot"
		if st.busy {
			label = "Guardando…"
		}
		ui.PrimaryButton(label).Disabled(st.busy).OnClick(func() { a.saveTelegram() })
	})
}

// ---- Alertas por proyecto + canales legacy ----

type alertsDraft struct {
	enabled        *ui.Signal[bool]
	useGlobalChat  *ui.Signal[bool]
	chatID         *ui.Signal[string]
	notifySuccess  *ui.Signal[bool]
	notifyFailure  *ui.Signal[bool]
	notifyApproval *ui.Signal[bool]
	notifyProgress *ui.Signal[bool]
}

func newAlertsDraft(settings nexusapi.ProjectTelegram) *alertsDraft {
	return &alertsDraft{
		enabled:        ui.NewSignal(settings.Enabled),
		useGlobalChat:  ui.NewSignal(settings.UseGlobalChat),
		chatID:         ui.NewSignal(settings.ChatID),
		notifySuccess:  ui.NewSignal(settings.NotifySuccess),
		notifyFailure:  ui.NewSignal(settings.NotifyFailure),
		notifyApproval: ui.NewSignal(settings.NotifyApproval),
		notifyProgress: ui.NewSignal(settings.NotifyProgress),
	}
}

// settings reads with Get, not Peek: the status line renders inside a
// Dynamic and must re-render as the form changes. Outside a Dynamic,
// Get is just a read.
func (d *alertsDraft) settings(projectID string) nexusapi.ProjectTelegram {
	return nexusapi.ProjectTelegram{
		ProjectID:      projectID,
		Enabled:        d.enabled.Get(),
		ChatID:         strings.TrimSpace(d.chatID.Get()),
		UseGlobalChat:  d.useGlobalChat.Get(),
		NotifySuccess:  d.notifySuccess.Get(),
		NotifyFailure:  d.notifyFailure.Get(),
		NotifyApproval: d.notifyApproval.Get(),
		NotifyProgress: d.notifyProgress.Get(),
	}
}

// alertsDirty compares the form against the last loaded/saved settings.
func (a *App) alertsDirty(st state) bool {
	if st.alertsDraft == nil || !st.alertsLoaded {
		return false
	}
	return st.alertsDraft.settings(st.alertsProjectID) != st.alertsSaved
}

// alertsStatusLine explains, with the real bot state, whether alerts
// would actually go out and where — the same resolution the daemon
// does in alertTarget.
func alertsStatusLine(settings nexusapi.ProjectTelegram, channels []nexusapi.TelegramChannel) string {
	if !settings.Enabled {
		return "Alertas desactivadas para este proyecto: no sale ningún aviso."
	}
	var bot *nexusapi.TelegramChannel
	for i := range channels {
		if channels[i].Enabled && channels[i].TokenSet {
			bot = &channels[i]
			break
		}
	}
	if bot == nil {
		return "Sin bot global activo con token: las alertas no salen. Conectá o activá un bot en Telegram global."
	}
	if chat := strings.TrimSpace(settings.ChatID); chat != "" {
		return "Las alertas salen por el bot global " + telegramBotName(*bot) + " al chat propio " + chat + "."
	}
	if settings.UseGlobalChat {
		for _, ch := range channels {
			if ch.Enabled && strings.TrimSpace(ch.ChatID) != "" {
				return "Las alertas salen por el bot global " + telegramBotName(*bot) +
					" al chat global " + ch.ChatID + "."
			}
		}
		return "El bot global todavía no vinculó chat: mandale /start en Telegram para que las alertas tengan destino, o cargá un chat propio acá."
	}
	return "Sin chat de destino: cargá un chat propio o activá «usar el chat global». Así como está, las alertas no salen."
}

func (a *App) openProjectTelegram(projectID, projectName string) {
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenProjectTelegram, false, "", ""
		st.alertsProjectID, st.alertsProjectName = projectID, projectName
		st.alertsDraft, st.alertsLoaded, st.alertsBotErr = nil, false, ""
		st.legacyChannels, st.legacyErr, st.confirmLegacyID = nil, "", ""
	})
	a.loadProjectTelegramFor(projectID)
}

func (a *App) loadProjectTelegram() {
	a.loadProjectTelegramFor(a.snapshot().alertsProjectID)
}

// loadProjectTelegramFor fetches alerts, the global bots (for the honest
// status line) and the legacy channels independently: one failing does
// not blank the others.
func (a *App) loadProjectTelegramFor(projectID string) {
	a.post(func(st *state) { st.configLoading, st.err = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		settings, settingsErr := a.client.ProjectTelegramSettings(ctx, projectID)
		channels, channelsErr := a.client.TelegramChannels(ctx)
		legacy, legacyErr := a.client.ProjectLegacyChannels(ctx, projectID)
		a.post(func(st *state) {
			if st.screen != screenProjectTelegram || st.alertsProjectID != projectID {
				return
			}
			st.configLoading = false
			if settingsErr != nil {
				st.err = "No pude cargar las alertas de Telegram: " + settingsErr.Error()
			} else {
				st.connected = true
				st.alertsSaved, st.alertsLoaded = settings, true
				st.alertsDraft = newAlertsDraft(settings)
			}
			if channelsErr != nil {
				st.alertsBotErr = "No pude leer los bots globales: " + channelsErr.Error()
			} else {
				st.telegramChannels, st.alertsBotErr = channels, ""
			}
			if legacyErr != nil {
				st.legacyErr = "No pude cargar los canales legacy: " + legacyErr.Error()
			} else {
				st.legacyChannels, st.legacyErr = legacy, ""
			}
		})
	}()
}

func (a *App) loadLegacyChannels() {
	projectID := a.snapshot().alertsProjectID
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		legacy, err := a.client.ProjectLegacyChannels(ctx, projectID)
		a.post(func(st *state) {
			if st.screen != screenProjectTelegram || st.alertsProjectID != projectID {
				return
			}
			if err != nil {
				st.legacyErr = "No pude cargar los canales legacy: " + err.Error()
				return
			}
			st.legacyChannels, st.legacyErr = legacy, ""
		})
	}()
}

func (a *App) saveAlerts() {
	st := a.snapshot()
	if st.alertsDraft == nil || st.busy {
		return
	}
	projectID := st.alertsProjectID
	settings := st.alertsDraft.settings(projectID)
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		saved, err := a.client.SetProjectTelegramSettings(ctx, projectID, settings)
		a.post(func(st *state) {
			st.busy = false
			if st.screen != screenProjectTelegram || st.alertsProjectID != projectID {
				return
			}
			if err != nil {
				st.err = "No pude guardar las alertas: " + err.Error()
				return
			}
			st.alertsSaved, st.alertsLoaded = saved, true
			st.alertsDraft = newAlertsDraft(saved)
			st.notice = "Alertas guardadas."
		})
	}()
}

func (a *App) deleteLegacy(ch nexusapi.LegacyChannel) {
	if a.snapshot().busy {
		return
	}
	a.post(func(st *state) {
		st.busy, st.err, st.notice = true, "", ""
		st.confirmLegacyID = ""
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := a.client.DeleteLegacyChannel(ctx, ch.ID); err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude borrar el canal legacy: " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy = false
			st.notice = "Canal legacy borrado."
		})
		a.loadLegacyChannels()
	}()
}

func (a *App) projectTelegramView(st state) {
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			projectID := st.alertsProjectID
			ui.Button("← Proyecto").OnClick(func() { a.openProject(projectID) })
			ui.Text("Alertas de Telegram").Style(head)
			if st.alertsProjectName != "" {
				ui.Badge(st.alertsProjectName)
			}
			ui.Spacer()
			ui.Button("Telegram global").OnClick(func() { a.openTelegram() })
			ui.Button("Refrescar alertas").Disabled(st.configLoading || st.busy).
				OnClick(func() { a.refresh() })
		})
		ui.Text("El bot es global (pantalla Telegram). Acá elegís si este proyecto avisa y a qué chat. Sin configurar nada, el daemon usa: alertas activadas, chat global y todos los avisos.").Style(muted)

		if st.configLoading && !st.alertsLoaded {
			ui.Text("Cargando alertas…").Style(muted)
		} else if st.err != "" && !st.alertsLoaded {
			ui.Column().Style(card).Children(func() {
				ui.Text("No se pudieron cargar las alertas.").Style(body)
				ui.Button("Reintentar").OnClick(func() { a.loadProjectTelegram() })
			})
		} else if st.alertsDraft != nil {
			a.alertsFormView(st)
		}

		a.legacyChannelsView(st)
	})
}

func (a *App) alertsFormView(st state) {
	draft := st.alertsDraft
	// The status line follows the form live, so toggling a checkbox
	// shows immediately whether alerts would go out.
	ui.Dynamic(func() {
		settings := draft.settings(st.alertsProjectID)
		if st.alertsBotErr != "" {
			ui.Text(st.alertsBotErr).Style(body)
		} else {
			ui.Text(alertsStatusLine(settings, st.telegramChannels)).Style(body)
		}
		if a.alertsDirty(st) {
			ui.Text("Cambios sin guardar.").Style(small)
		}
	})
	ui.Checkbox(draft.enabled, "Activar alertas de este proyecto")
	ui.Checkbox(draft.useGlobalChat, "Usar el chat global del asistente")
	ui.Text("Chat o grupo de alertas (opcional)").Style(body)
	ui.TextInput(draft.chatID).Placeholder("Opcional: -100… para un grupo").Label("Chat de alertas")
	ui.Text("Si cargás un chat propio, las alertas van ahí aunque «usar el chat global» esté activo. Vacío + chat global: se usa el chat vinculado al bot.").Style(small)
	ui.Checkbox(draft.notifySuccess, "Avisar runs completados")
	ui.Checkbox(draft.notifyFailure, "Avisar runs fallidos")
	ui.Checkbox(draft.notifyApproval, "Avisar aprobaciones pendientes")
	ui.Checkbox(draft.notifyProgress, "Avisar el avance de cada paso")
	ui.Row().Style(rowGap).Children(func() {
		label := "Guardar alertas"
		if st.busy {
			label = "Guardando…"
		}
		ui.PrimaryButton(label).Disabled(st.busy).OnClick(func() { a.saveAlerts() })
	})
}

func (a *App) legacyChannelsView(st state) {
	ui.Text("Canales legacy del proyecto (sin uso)").Style(head)
	ui.Text("Estos canales por proyecto quedaron de una versión anterior. El bot actual solo pollea los bots globales: estos no reciben ni envían nada, estén activos o no. Se muestran para reconocerlos y poder borrarlos; la configuración que funciona es el bot global más las alertas de arriba.").Style(muted)
	if st.legacyErr != "" {
		ui.Row().Style(rowGap).Children(func() {
			ui.Text(st.legacyErr).Style(body)
			ui.Button("Reintentar legacy").OnClick(func() { a.loadLegacyChannels() })
		})
		return
	}
	if st.configLoading && len(st.legacyChannels) == 0 && !st.alertsLoaded {
		ui.Text("Cargando canales legacy…").Style(muted)
		return
	}
	if len(st.legacyChannels) == 0 {
		ui.Text("No hay canales legacy en este proyecto.").Style(body)
		return
	}
	for _, ch := range st.legacyChannels {
		ch := ch
		ui.Column().Style(card).Children(func() {
			ui.Row().Style(rowGap).Children(func() {
				ui.Text("Canal legacy " + shortID(ch.ID)).Style(body)
				ui.Badge("legacy · sin uso")
				ui.Spacer()
				ui.Button("Borrar canal legacy " + shortID(ch.ID)).Disabled(st.busy).
					OnClick(func() { a.post(func(st *state) { st.confirmLegacyID = ch.ID }) })
			})
			meta := "tipo " + ch.Kind
			if ch.TokenSet {
				meta += " · token guardado (no se usa)"
			} else {
				meta += " · sin token"
			}
			if ch.ChatID != "" {
				meta += " · chat " + ch.ChatID
			}
			if ch.Enabled {
				meta += " · marcado activo, pero nadie lo pollea"
			} else {
				meta += " · marcado inactivo"
			}
			ui.Text(meta).Style(small)
		})
	}
	if st.confirmLegacyID != "" {
		var confirm *nexusapi.LegacyChannel
		for i := range st.legacyChannels {
			if st.legacyChannels[i].ID == st.confirmLegacyID {
				confirm = &st.legacyChannels[i]
			}
		}
		if confirm != nil {
			ch := *confirm
			ui.Column().Style(card).Children(func() {
				ui.Text("¿Borrar el canal legacy " + shortID(ch.ID) + "? No está en uso, así que no se pierde ninguna función; el token guardado sí se pierde.").Style(body)
				ui.Row().Style(rowGap).Children(func() {
					ui.Button("No borrar").Disabled(st.busy).OnClick(func() {
						a.post(func(st *state) { st.confirmLegacyID = "" })
					})
					ui.PrimaryButton("Sí, borrar canal legacy").Disabled(st.busy).
						OnClick(func() { a.deleteLegacy(ch) })
				})
			})
		}
	}
}
