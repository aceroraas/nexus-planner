package app

import (
	"fmt"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

// Permisos por proyecto (P1 entrega 3, paridad con la tab Permisos de la
// web) y pedidos pendientes dentro del run.
//
// Lo que la API permite, y lo que no: las políticas guardadas
// ("Permitir siempre") se pueden listar y revocar; no se pueden crear ni
// editar a mano (nacen al responder "Permitir siempre" en un run o en el
// asistente) y el daemon no expone desde cuándo están guardadas. La
// pantalla lo dice en vez de fingir un editor. Los pedidos pendientes de
// un run se responden acá mismo: una vez, siempre o rechazar.

func (a *App) openProjectPermissions(projectID, projectName string) {
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenPermissions, false, "", ""
		st.permProjectID, st.permProjectName = projectID, projectName
		st.toolPolicies = nil
		st.confirmRevokeAction = ""
	})
	a.loadToolPoliciesFor(projectID)
}

func (a *App) loadToolPolicies() { a.loadToolPoliciesFor(a.snapshot().permProjectID) }

// loadToolPoliciesFor takes the project explicitly: right after navigating
// the posted state may not be applied yet (mismo patrón que secretos).
func (a *App) loadToolPoliciesFor(projectID string) {
	if projectID == "" {
		return
	}
	a.post(func(st *state) { st.configLoading, st.err = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		policies, err := a.client.ToolPolicies(ctx, projectID)
		a.post(func(st *state) {
			if st.screen != screenPermissions || st.permProjectID != projectID {
				return // la persona ya se fue a otra pantalla/proyecto
			}
			st.configLoading = false
			if err != nil {
				st.err = "No pude cargar los permisos del proyecto: " + err.Error()
				return
			}
			st.connected, st.toolPolicies, st.err = true, policies, ""
		})
	}()
}

// revokeToolPolicy deletes one saved policy after the inline confirmation.
// Revoking is safe to undo in practice: the tool just asks again next time.
func (a *App) revokeToolPolicy(action string) {
	st := a.snapshot()
	if st.busy || st.permProjectID == "" {
		return
	}
	projectID := st.permProjectID
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := a.client.RevokeToolPolicy(ctx, projectID, action)
		var policies []nexusapi.ToolPolicy
		var loadErr error
		if err == nil {
			policies, loadErr = a.client.ToolPolicies(ctx, projectID)
		}
		a.post(func(st *state) {
			st.busy = false
			st.confirmRevokeAction = ""
			if err != nil {
				st.err = "No pude revocar el permiso de " + action + ": " + err.Error()
				return
			}
			if loadErr == nil && st.permProjectID == projectID {
				st.toolPolicies = policies
			}
			st.notice = "Permiso de " + action + " revocado: la próxima vez se vuelve a preguntar."
		})
	}()
}

func policyEffectLabel(effect string) string {
	if effect == "allow" {
		return "permitido siempre"
	}
	return effect
}

func (a *App) permissionsView(st state) {
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			projectID := st.permProjectID
			ui.Button("← Proyecto").OnClick(func() { a.openProject(projectID) })
			ui.Text("Permisos de " + st.permProjectName).Style(head)
			ui.Spacer()
			if len(st.toolPolicies) > 0 {
				ui.Badge(policyCountLabel(len(st.toolPolicies)))
			}
			ui.Button("Copiar enlace nexus://").OnClick(func() {
				a.copyDeepLink(deepLink{Kind: linkProject, ID: projectID, Sub: "permisos"})
			})
		})
		ui.Text("Autonomía del proyecto: cuando respondés «Permitir siempre» en un run o en el asistente, Nexus guarda esa herramienta para este proyecto y no vuelve a preguntar en los próximos pasos, runs y sesiones. «Permitir una vez» no se guarda.").Style(muted)
		ui.Text("Desde acá solo se puede ver y revocar: la API no permite crear ni editar políticas a mano, y tampoco guarda desde cuándo están.").Style(small)

		switch {
		case st.configLoading && st.toolPolicies == nil:
			ui.Text("Cargando permisos…").Style(muted)
		case st.err != "" && st.toolPolicies == nil:
			// El error con Reintentar ya lo muestra el header; acá queda
			// claro que la lista no es "vacía" sino que no cargó.
			ui.Text("No se pudieron cargar los permisos guardados.").Style(body)
		case len(st.toolPolicies) == 0:
			ui.Column().Style(card).Children(func() {
				ui.Text("Sin permisos guardados").Style(head)
				ui.Text("La próxima vez que un run pida permiso, elegí «Permitir siempre» para no volver a responder lo mismo.").Style(body)
			})
		default:
			for _, policy := range st.toolPolicies {
				policy := policy
				ui.Column().Style(card).Children(func() {
					ui.Row().Style(rowGap).Children(func() {
						ui.Text(policy.Action).Style(body)
						ui.Badge(policyEffectLabel(policy.Effect))
						ui.Spacer()
						if st.confirmRevokeAction != policy.Action {
							ui.Button("Revocar").Disabled(st.busy).OnClick(func() {
								a.post(func(st *state) { st.confirmRevokeAction = policy.Action })
							})
						}
					})
					ui.Text("Se aplica a los runs y al asistente de este proyecto. Las sesiones nuevas de opencode reciben estas políticas al crearse.").Style(small)
					if st.confirmRevokeAction == policy.Action {
						ui.Row().Style(rowGap).Children(func() {
							ui.Text("¿Revocar «" + policy.Action + "»? La próxima vez se vuelve a preguntar.").Style(body)
							ui.PrimaryButton("Sí, revocar").Disabled(st.busy).
								OnClick(func() { a.revokeToolPolicy(policy.Action) })
							ui.Button("Cancelar").Disabled(st.busy).OnClick(func() {
								a.post(func(st *state) { st.confirmRevokeAction = "" })
							})
						})
					}
				})
			}
		}
	})
}

func policyCountLabel(n int) string {
	if n == 1 {
		return "1 permitida"
	}
	return fmt.Sprintf("%d permitidas", n)
}

// ---- pedidos pendientes dentro del run ----

// loadRunPermissions refreshes the pending asks of the run on screen. It
// rides openRun and the poll tick; a 503 (sin opencode) is shown as its
// own line instead of pretending there are no pending asks.
func (a *App) loadRunPermissions(runID string) {
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		perms, err := a.client.RunPermissions(ctx, runID)
		a.post(func(st *state) {
			if st.screen != screenRun || st.run.ID != runID {
				return
			}
			if err != nil {
				st.runPermsErr = err.Error()
				return
			}
			st.runPerms, st.runPermsErr = perms, ""
		})
	}()
}

func (a *App) replyRunPermission(runID, requestID, decision string) {
	if a.snapshot().busy {
		return
	}
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := a.client.ReplyRunPermission(ctx, runID, requestID, decision)
		var perms []nexusapi.PermissionRequest
		var permErr error
		if err == nil {
			perms, permErr = a.client.RunPermissions(ctx, runID)
		}
		a.post(func(st *state) {
			st.busy = false
			if err != nil {
				st.err = "No pude responder el permiso: " + err.Error()
				return
			}
			if st.screen == screenRun && st.run.ID == runID {
				if permErr == nil {
					st.runPerms, st.runPermsErr = perms, ""
				} else {
					kept := st.runPerms[:0]
					for _, perm := range st.runPerms {
						if perm.ID != requestID {
							kept = append(kept, perm)
						}
					}
					st.runPerms = kept
				}
			}
			switch decision {
			case nexusapi.PermissionAlways:
				st.notice = "Permiso concedido siempre para este proyecto."
			case nexusapi.PermissionReject:
				st.notice = "Permiso rechazado."
			default:
				st.notice = "Permiso concedido una vez."
			}
		})
	}()
}

// runPermissionsView is the pending-asks section of the run screen: the
// exact place the tray menu and the notifications navigate to.
func (a *App) runPermissionsView(st state) {
	if st.runPermsErr != "" && len(st.runPerms) == 0 {
		if runActive(st.run.Status) {
			ui.Text("No pude leer los permisos pendientes de este run: " + st.runPermsErr).Style(muted)
		}
		return
	}
	if len(st.runPerms) == 0 {
		return
	}
	ui.Text("Permisos de opencode").Style(head)
	for _, perm := range st.runPerms {
		perm := perm
		runID := st.run.ID
		ui.Column().Style(card).Children(func() {
			ui.Text("Permiso pendiente").Style(head)
			ui.Text(permissionLine(perm)).Style(body)
			ui.Row().Style(rowGap).Children(func() {
				ui.PrimaryButton("Permitir una vez").Disabled(st.busy).
					OnClick(func() { a.replyRunPermission(runID, perm.ID, nexusapi.PermissionOnce) })
				ui.Button("Permitir siempre").Disabled(st.busy).
					OnClick(func() { a.replyRunPermission(runID, perm.ID, nexusapi.PermissionAlways) })
				ui.Button("Rechazar").Disabled(st.busy).
					OnClick(func() { a.replyRunPermission(runID, perm.ID, nexusapi.PermissionReject) })
			})
			ui.Text("«Siempre» guarda la herramienta en los permisos del proyecto; «una vez» no se guarda.").Style(small)
		})
	}
}
