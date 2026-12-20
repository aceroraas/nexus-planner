package app

import (
	"fmt"
	"strings"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

// ---- asistente global ----

// openAssistant loads history, job and pending permissions together. Each
// endpoint may fail on its own (sin opencode los permisos responden vacío,
// sin daemon todo falla): whatever arrived is shown and the first error is
// reported in Spanish instead of blanking the screen.
// OpenAssistantFromShortcut is called by the system-wide shortcut on the
// main thread after the window was restored. It never leaves a task or plan
// editor with an unsaved draft: in those screens the window only comes to
// the front.
func (a *App) OpenAssistantFromShortcut() {
	st := a.snapshot()
	if st.screen == screenTaskEditor || st.screen == screenPlanEditor {
		return
	}
	a.openAssistant()
}

func (a *App) beginAssistantAction() bool {
	a.assistantActionMu.Lock()
	defer a.assistantActionMu.Unlock()
	if a.assistantActionBusy {
		return false
	}
	a.assistantActionBusy = true
	return true
}

func (a *App) endAssistantAction() {
	a.assistantActionMu.Lock()
	a.assistantActionBusy = false
	a.assistantActionMu.Unlock()
}

func assistantMessagesLastID(messages []nexusapi.AssistantMessage) string {
	if len(messages) == 0 {
		return ""
	}
	return messages[len(messages)-1].ID
}

func clearAssistantConfirm(st *state) {
	st.assistantConfirmMode, st.assistantConfirmID, st.assistantConfirmPreview, st.assistantConfirmDiscard, st.assistantConfirmLastID = "", "", "", 0, ""
}

// invalidateStaleAssistantConfirm drops an open resend/undo (or clear)
// confirmation when the chat moved under it: a newer last message or a
// running job means confirming would act on a turn the person did not see.
func invalidateStaleAssistantConfirm(st *state) {
	if st.assistantConfirmMode != "" &&
		(st.assistantJob.Running() || assistantMessagesLastID(st.assistantMessages) != st.assistantConfirmLastID) {
		clearAssistantConfirm(st)
		st.err = "El chat cambió mientras se confirmaba; cancelé la confirmación. Revisá el último turno y volvé a intentar."
	}
	if st.confirmClear &&
		(st.assistantJob.Running() || assistantMessagesLastID(st.assistantMessages) != st.assistantClearLastID) {
		st.confirmClear = false
		st.assistantClearLastID = ""
		st.err = "El historial cambió mientras se confirmaba la limpieza; no borré nada. Revisá el chat y volvé a intentar."
	}
}

func (a *App) openAssistant() {
	epoch := a.assistantEpoch.Add(1)
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenAssistant, true, "", ""
		st.confirmClear = false
		st.assistantClearLastID = ""
		clearAssistantConfirm(st)
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		messages, msgErr := a.client.GlobalAssistantMessages(ctx)
		job, jobErr := a.client.GlobalAssistantJob(ctx)
		perms, permErr := a.client.GlobalAssistantPermissions(ctx)
		a.post(func(st *state) {
			if st.screen != screenAssistant {
				return
			}
			if a.assistantEpoch.Load() != epoch {
				// A mutation (or a newer open) superseded this load; keep
				// its state, just don't leave the screen loading forever.
				st.loading = false
				return
			}
			st.loading = false
			if msgErr == nil {
				st.assistantMessages = messages
			}
			if jobErr == nil {
				st.assistantJob = job
			}
			if permErr == nil {
				st.assistantPerms = perms
			}
			invalidateStaleAssistantConfirm(st)
			switch {
			case msgErr != nil && jobErr != nil:
				st.connected = false
				st.err = "No pude cargar el asistente: " + msgErr.Error()
			case msgErr != nil:
				st.err = "No pude cargar el historial: " + msgErr.Error()
			case jobErr != nil:
				st.err = "No pude leer el estado del asistente: " + jobErr.Error()
			case permErr != nil:
				st.err = "No pude leer los permisos pendientes: " + permErr.Error()
			default:
				st.connected, st.err = true, ""
			}
		})
	}()
}

// refreshAssistant is the prudent poll while the screen is visible: job and
// permissions every tick, history only while a turn runs or just finished
// (when the reply lands). It never overwrites an action error with silence
// and keeps the last good state on transient failures.
func (a *App) refreshAssistant() {
	st := a.snapshot()
	if st.screen != screenAssistant || st.busy || st.loading {
		return
	}
	wasRunning := st.assistantJob.Running()
	epoch := a.assistantEpoch.Load()
	ctx, cancel := apiCtx()
	defer cancel()
	job, jobErr := a.client.GlobalAssistantJob(ctx)
	perms, permErr := a.client.GlobalAssistantPermissions(ctx)
	var messages []nexusapi.AssistantMessage
	var msgErr error
	// While the clear confirmation is open, always re-read the history: an
	// external turn may arrive without a running Nexus job and the obsolete
	// card must disappear before it can delete that turn.
	if wasRunning || (jobErr == nil && job.Running()) || st.confirmClear || st.assistantConfirmMode != "" {
		messages, msgErr = a.client.GlobalAssistantMessages(ctx)
	}
	a.post(func(st *state) {
		if st.screen != screenAssistant || a.assistantEpoch.Load() != epoch {
			// A mutation landed while polling: never overwrite its state
			// with this stale snapshot.
			return
		}
		if jobErr == nil {
			st.assistantJob = job
			st.connected = true
		}
		if permErr == nil {
			st.assistantPerms = perms
		}
		if messages != nil && msgErr == nil {
			st.assistantMessages = messages
		}
		invalidateStaleAssistantConfirm(st)
	})
}

func (a *App) sendAssistant() {
	text := strings.TrimSpace(a.assistantDraft.Peek())
	st := a.snapshot()
	if text == "" {
		a.post(func(st *state) { st.err = "Escribí un mensaje antes de enviar." })
		return
	}
	if st.busy || st.assistantJob.Running() || !a.beginAssistantAction() {
		if st.assistantJob.Running() {
			a.post(func(st *state) { st.err = "El asistente está respondiendo; esperá a que termine para enviar." })
		}
		return
	}
	a.assistantEpoch.Add(1)
	files := append([]nexusapi.Attachment{}, st.assistantFiles...)
	a.post(func(st *state) {
		st.busy, st.err, st.notice = true, "", ""
		st.confirmClear = false
		st.assistantClearLastID = ""
		clearAssistantConfirm(st)
		a.assistantDraft.Set("")
		st.assistantFiles = nil
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		user, job, err := a.client.SendGlobalAssistantWithFiles(ctx, text, promptFiles(files))
		a.assistantEpoch.Add(1)
		a.post(func(st *state) {
			st.busy = false
			a.endAssistantAction()
			if err != nil {
				// Give the text and images back, but never overwrite a new
				// draft typed while the send was in flight.
				if strings.TrimSpace(a.assistantDraft.Peek()) == "" {
					a.assistantDraft.Set(text)
				}
				if len(st.assistantFiles) == 0 {
					st.assistantFiles = files
				}
				st.err = "No pude enviar el mensaje: " + err.Error()
				return
			}
			st.connected = true
			st.confirmClear = false
			st.assistantClearLastID = ""
			st.assistantMessages = append(st.assistantMessages, user)
			st.assistantJob = job
			st.notice = "Mensaje enviado. El asistente está respondiendo…"
		})
	}()
}

func (a *App) replyAssistantPermission(requestID, decision string) {
	if a.snapshot().busy || !a.beginAssistantAction() {
		return
	}
	a.assistantEpoch.Add(1)
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := a.client.ReplyGlobalAssistantPermission(ctx, requestID, decision)
		var perms []nexusapi.PermissionRequest
		var permErr error
		if err == nil {
			perms, permErr = a.client.GlobalAssistantPermissions(ctx)
		}
		a.assistantEpoch.Add(1)
		a.post(func(st *state) {
			st.busy = false
			a.endAssistantAction()
			if err != nil {
				st.err = "No pude responder el permiso: " + err.Error()
				return
			}
			if permErr == nil {
				st.assistantPerms = perms
			} else {
				kept := st.assistantPerms[:0]
				for _, perm := range st.assistantPerms {
					if perm.ID != requestID {
						kept = append(kept, perm)
					}
				}
				st.assistantPerms = kept
			}
			switch decision {
			case nexusapi.PermissionAlways:
				st.notice = "Permiso concedido siempre."
			case nexusapi.PermissionReject:
				st.notice = "Permiso rechazado."
			default:
				st.notice = "Permiso concedido una vez."
			}
		})
	}()
}

func (a *App) requestClearAssistant() {
	st := a.snapshot()
	if st.busy || st.assistantJob.Running() || st.confirmClear {
		if st.assistantJob.Running() {
			a.post(func(st *state) {
				st.err = "El asistente está respondiendo; esperá a que termine para limpiar el historial."
			})
		}
		return
	}
	baseline := assistantMessagesLastID(st.assistantMessages)
	a.post(func(st *state) {
		st.err, st.notice = "", ""
		st.confirmClear = true
		st.assistantClearLastID = baseline
		clearAssistantConfirm(st)
	})
}

func (a *App) clearAssistant() {
	st := a.snapshot()
	if st.busy || st.assistantJob.Running() || !st.confirmClear {
		if st.assistantJob.Running() {
			a.post(func(st *state) {
				st.confirmClear = false
				st.assistantClearLastID = ""
				st.err = "El asistente está respondiendo; no limpié el historial. Esperá a que termine y volvé a intentar."
			})
		}
		return
	}
	if !a.beginAssistantAction() {
		return
	}
	a.assistantEpoch.Add(1)
	// Baseline captured when the confirmation opened; the server deletes
	// only if it is still the newest message.
	baseline := st.assistantClearLastID
	a.post(func(st *state) {
		st.busy, st.err, st.notice, st.confirmClear = true, "", "", false
		st.assistantClearLastID = ""
		clearAssistantConfirm(st)
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := a.client.ClearGlobalAssistant(ctx, baseline)
		var messages []nexusapi.AssistantMessage
		if err != nil {
			// Show the current (possibly changed) history with the error.
			messages, _ = a.client.GlobalAssistantMessages(ctx)
		}
		a.assistantEpoch.Add(1)
		a.post(func(st *state) {
			st.busy = false
			a.endAssistantAction()
			if err != nil {
				if messages != nil {
					st.assistantMessages = messages
				}
				st.err = "No pude limpiar el historial: " + err.Error()
				return
			}
			st.assistantMessages = nil
			st.assistantFiles = nil
			st.assistantJob = nexusapi.AssistantJob{Status: "idle"}
			st.notice = "Historial limpio. El asistente empieza de cero."
		})
	}()
}

func (a *App) requestAssistantAction(mode, messageID string) {
	st := a.snapshot()
	if st.busy || st.assistantJob.Running() {
		if st.assistantJob.Running() {
			a.post(func(st *state) {
				st.err = "El asistente está respondiendo; esperá a que termine para reenviar o deshacer."
			})
		}
		return
	}
	idx := -1
	for i, msg := range st.assistantMessages {
		if msg.ID == messageID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	msg := st.assistantMessages[idx]
	preview := truncate(strings.TrimSpace(msg.Content), 180)
	discard := len(st.assistantMessages) - idx
	lastID := assistantMessagesLastID(st.assistantMessages)
	a.post(func(st *state) {
		st.confirmClear = false
		st.assistantClearLastID = ""
		st.assistantConfirmMode = mode
		st.assistantConfirmID = messageID
		st.assistantConfirmPreview = preview
		st.assistantConfirmDiscard = discard
		st.assistantConfirmLastID = lastID
	})
}

func (a *App) cancelAssistantAction() {
	a.post(func(st *state) {
		clearAssistantConfirm(st)
	})
}

func (a *App) confirmAssistantAction() {
	st := a.snapshot()
	mode, id := st.assistantConfirmMode, st.assistantConfirmID
	if mode == "" || id == "" {
		return
	}
	if st.busy || st.assistantJob.Running() ||
		assistantMessagesLastID(st.assistantMessages) != st.assistantConfirmLastID {
		a.post(func(st *state) {
			clearAssistantConfirm(st)
			if st.assistantJob.Running() {
				st.err = "El asistente está respondiendo; cancelé la confirmación. Esperá a que termine y volvé a intentar."
			} else {
				st.err = "El chat cambió mientras se confirmaba; cancelé la confirmación. Revisá el último turno y volvé a intentar."
			}
		})
		return
	}
	a.post(func(st *state) {
		clearAssistantConfirm(st)
	})
	switch mode {
	case "resend":
		a.resendAssistant(id)
	case "undo":
		a.undoAssistant(id)
	}
}

func (a *App) resendAssistant(messageID string) {
	st := a.snapshot()
	if st.busy || st.assistantJob.Running() || !a.beginAssistantAction() {
		if st.assistantJob.Running() {
			a.post(func(st *state) { st.err = "El asistente está respondiendo; no reenvié el mensaje." })
		}
		return
	}
	a.assistantEpoch.Add(1)
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		user, job, err := a.client.ResendGlobalAssistant(ctx, messageID)
		a.assistantEpoch.Add(1)
		a.post(func(st *state) {
			st.busy = false
			a.endAssistantAction()
			if err != nil {
				st.err = "No pude reenviar el mensaje: " + err.Error()
				return
			}
			idx := -1
			for i, msg := range st.assistantMessages {
				if msg.ID == messageID {
					idx = i
					break
				}
			}
			if idx >= 0 {
				kept := append([]nexusapi.AssistantMessage{}, st.assistantMessages[:idx]...)
				st.assistantMessages = append(kept, user)
			} else {
				st.assistantMessages = append(st.assistantMessages, user)
			}
			st.assistantJob = job
			st.connected = true
			st.notice = "Mensaje reenviado. El asistente está respondiendo…"
		})
	}()
}

func (a *App) undoAssistant(messageID string) {
	st := a.snapshot()
	if st.busy || st.assistantJob.Running() || !a.beginAssistantAction() {
		if st.assistantJob.Running() {
			a.post(func(st *state) { st.err = "El asistente está respondiendo; no deshice el turno." })
		}
		return
	}
	a.assistantEpoch.Add(1)
	restoreContent := ""
	for _, msg := range st.assistantMessages {
		if msg.ID == messageID {
			restoreContent = msg.Content
			break
		}
	}
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := a.client.UndoGlobalAssistant(ctx, messageID)
		a.assistantEpoch.Add(1)
		a.post(func(st *state) {
			st.busy = false
			a.endAssistantAction()
			if err != nil {
				st.err = "No pude deshacer el último turno: " + err.Error()
				return
			}
			idx := -1
			for i, msg := range st.assistantMessages {
				if msg.ID == messageID {
					idx = i
					break
				}
			}
			if idx >= 0 {
				st.assistantMessages = st.assistantMessages[:idx]
			}
			restored := false
			if restoreContent != "" && strings.TrimSpace(a.assistantDraft.Peek()) == "" {
				a.assistantDraft.Set(restoreContent)
				restored = true
			}
			st.assistantJob = nexusapi.AssistantJob{Status: "idle"}
			if restored {
				st.notice = "Último turno deshecho. El texto volvió al composer."
			} else {
				st.notice = "Último turno deshecho."
			}
		})
	}()
}

func (a *App) attachAssistantImages() {
	paths, err := a.pickImages()
	if err != nil {
		a.post(func(st *state) { st.err = "No pude abrir el selector de imágenes: " + err.Error() })
		return
	}
	for _, path := range paths {
		att, err := readImageAttachment(path)
		if err != nil {
			a.post(func(st *state) { st.err = err.Error() })
			continue
		}
		a.post(func(st *state) {
			if len(st.assistantFiles) >= 6 {
				st.err = "Hasta 6 imágenes por mensaje."
				return
			}
			st.assistantFiles = append(st.assistantFiles, att)
		})
	}
}

func assistantJobLine(job nexusapi.AssistantJob) string {
	switch job.Status {
	case "running":
		return "El asistente está respondiendo…"
	case "completed":
		return "Último turno completado."
	case "failed":
		if job.Error != "" {
			return "El último turno falló: " + truncate(job.Error, 200)
		}
		return "El último turno falló."
	default:
		return "Asistente listo."
	}
}

func (a *App) assistantView(st state) {
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Inicio").OnClick(func() { a.loadHome() })
			ui.Text("Asistente global").Style(head)
			ui.Spacer()
			if len(st.assistantMessages) > 0 && !st.confirmClear {
				ui.Button("Limpiar historial").
					Disabled(st.busy || st.assistantJob.Running()).
					OnClick(func() { a.requestClearAssistant() })
			}
		})
		ui.Text("Conversá con Nexus: planes, tareas, skills y dudas de opencode. La respuesta llega en segundo plano; si salís de esta pantalla, te aviso con una notificación.").Style(muted)

		if !st.connected {
			ui.Text("Sin conexión con nexusd. Verificá que el daemon esté corriendo y tocá Reintentar.").Style(body)
		}
		ui.Text(assistantJobLine(st.assistantJob)).Style(body)

		if st.confirmClear {
			ui.Column().Style(card).Children(func() {
				ui.Text("¿Limpiar todo el historial del asistente? También se reinicia su contexto de opencode.").Style(body)
				ui.Row().Style(rowGap).Children(func() {
					ui.PrimaryButton("Sí, limpiar historial").Disabled(st.busy || st.assistantJob.Running()).
						OnClick(func() { a.clearAssistant() })
					ui.Button("Cancelar").Disabled(st.busy).
						OnClick(func() {
							a.post(func(st *state) {
								st.confirmClear = false
								st.assistantClearLastID = ""
							})
						})
				})
			})
		}

		if st.assistantConfirmMode != "" {
			ui.Column().Style(card).Children(func() {
				verb := "reenviar este mensaje"
				action := "Se descartan"
				confirmLabel := "Sí, reenviar"
				extra := " Se reenvía el texto y sus imágenes como un turno nuevo."
				if st.assistantConfirmMode == "undo" {
					verb = "deshacer este turno"
					action = "Se eliminarán"
					confirmLabel = "Sí, deshacer"
					extra = " El texto vuelve al composer si está vacío."
				}
				ui.Text("¿" + strings.ToUpper(verb[:1]) + verb[1:] + "?").Style(head)
				if st.assistantConfirmPreview != "" {
					ui.Text("«" + st.assistantConfirmPreview + "»").Style(small)
				}
				ui.Text(fmt.Sprintf("%s %d mensaje(s) del chat desde este turno y se rebobina el contexto de opencode.%s No se deshacen archivos del proyecto ni acciones de Nexus ya aplicadas.", action, st.assistantConfirmDiscard, extra)).Style(body)
				ui.Row().Style(rowGap).Children(func() {
					ui.PrimaryButton(confirmLabel).Disabled(st.busy || st.assistantJob.Running()).
						OnClick(func() { a.confirmAssistantAction() })
					ui.Button("Cancelar").Disabled(st.busy).
						OnClick(func() { a.cancelAssistantAction() })
				})
			})
		}

		for _, perm := range st.assistantPerms {
			perm := perm
			ui.Column().Style(card).Children(func() {
				ui.Text("Permiso pendiente").Style(head)
				ui.Text(permissionLine(perm)).Style(body)
				ui.Row().Style(rowGap).Children(func() {
					ui.PrimaryButton("Permitir una vez").Disabled(st.busy).
						OnClick(func() { a.replyAssistantPermission(perm.ID, nexusapi.PermissionOnce) })
					ui.Button("Permitir siempre").Disabled(st.busy).
						OnClick(func() { a.replyAssistantPermission(perm.ID, nexusapi.PermissionAlways) })
					ui.Button("Rechazar").Disabled(st.busy).
						OnClick(func() { a.replyAssistantPermission(perm.ID, nexusapi.PermissionReject) })
				})
			})
		}

		if len(st.assistantMessages) == 0 {
			ui.Text("Todavía no hay mensajes. Pedile que arme un plan, revise un proyecto o explique un error.").Style(body)
		}
		lastUserID := ""
		for i := len(st.assistantMessages) - 1; i >= 0; i-- {
			if st.assistantMessages[i].Role == "user" {
				lastUserID = st.assistantMessages[i].ID
				break
			}
		}
		lastMessageID := ""
		if len(st.assistantMessages) > 0 {
			lastMessageID = st.assistantMessages[len(st.assistantMessages)-1].ID
		}
		for _, msg := range st.assistantMessages {
			msg := msg
			ui.Column().Style(card).Children(func() {
				who := "Asistente"
				if msg.Role == "user" {
					who = "Vos"
				}
				label := who
				if !msg.CreatedAt.IsZero() {
					label += " · " + msg.CreatedAt.Local().Format("2006-01-02 15:04")
				}
				ui.Text(label).Style(small)
				if len(msg.Attachments) > 0 {
					ui.Text("Imágenes: " + attachmentNames(msg.Attachments)).Style(small)
				}
				ui.Text(truncate(msg.Content, 4000)).Style(body)
				for _, act := range msg.DecodedActions() {
					if act.Detail != "" {
						mark := "✓"
						if !act.OK {
							mark = "✗"
						}
						ui.Text(fmt.Sprintf("%s %s", mark, truncate(act.Detail, 300))).Style(small)
					}
				}
				if msg.ID == lastMessageID && lastUserID != "" {
					ui.Row().Style(rowGap).Children(func() {
						ui.Button("Reenviar").
							Disabled(st.busy || st.assistantJob.Running() || st.assistantConfirmMode != "").
							OnClick(func() { a.requestAssistantAction("resend", lastUserID) })
						ui.Button("Deshacer").
							Disabled(st.busy || st.assistantJob.Running() || st.assistantConfirmMode != "").
							OnClick(func() { a.requestAssistantAction("undo", lastUserID) })
					})
				}
			})
		}
		if st.assistantJob.Running() {
			ui.Text("Respondiendo… esta pantalla se actualiza sola.").Style(muted)
		}

		ui.Text("Tu mensaje").Style(head)
		ui.TextArea(a.assistantDraft).Placeholder("Ej.: armá un plan para cerrar el P0 del desktop")
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("Adjuntar imagen").OnClick(func() { a.attachAssistantImages() })
			if len(st.assistantFiles) > 0 {
				ui.Text(fmt.Sprintf("%d imagen(es)", len(st.assistantFiles))).Style(small)
			}
		})
		for i, att := range st.assistantFiles {
			i := i
			ui.Row().Style(rowGap).Children(func() {
				ui.Text(att.Name).Style(small)
				ui.Button("Quitar").OnClick(func() {
					a.post(func(st *state) {
						if i >= 0 && i < len(st.assistantFiles) {
							st.assistantFiles = append(st.assistantFiles[:i], st.assistantFiles[i+1:]...)
						}
					})
				})
			})
		}
		ui.Row().Style(rowGap).Children(func() {
			label := "Enviar mensaje"
			if st.assistantJob.Running() {
				label = "Respondiendo…"
			} else if st.busy {
				label = "Enviando…"
			}
			ui.PrimaryButton(label).
				Disabled(st.busy || st.assistantJob.Running() || !st.connected).
				OnClick(func() { a.sendAssistant() })
			ui.Button("Actualizar chat").Disabled(st.busy || st.loading).
				OnClick(func() { a.openAssistant() })
		})
	})
}

func permissionLine(perm nexusapi.PermissionRequest) string {
	parts := []string{}
	if perm.Action != "" {
		parts = append(parts, "Acción: "+perm.Action)
	}
	if len(perm.Resources) > 0 {
		parts = append(parts, "Recursos: "+strings.Join(perm.Resources, ", "))
	}
	if perm.Message != "" {
		parts = append(parts, truncate(perm.Message, 300))
	}
	if perm.Classification != nil {
		label := perm.Classification.Label
		if perm.Classification.Destructive {
			label = "destructivo · humano"
		} else if perm.Classification.Allowlisted {
			label = "allowlisted"
		} else {
			label = "manual · humano"
		}
		parts = append(parts, "clasificación: "+label)
	}
	if len(parts) == 0 {
		return "El asistente pide un permiso de opencode."
	}
	return strings.Join(parts, " · ")
}
