package app

import (
	"strings"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

// Secretos globales y de proyecto (P1, paridad con /secrets y la tab
// Secretos del proyecto en la web). Solo se listan nombres y alcance: el
// daemon nunca devuelve valores, así que acá tampoco existen. El valor
// nuevo vive en un campo enmascarado hasta guardar y se limpia al guardar,
// al salir de la pantalla y si el guardado falla queda para reintentar sin
// reescribirlo. Nunca se loguea ni entra en mensajes de error.

const (
	globalSecretPrefix  = "NEXUS_GLOBAL_"
	projectSecretPrefix = "NEXUS_"
)

func (a *App) openGlobalSecrets() {
	a.secretName.Set("")
	a.secretValue.Set("")
	a.secretsSearch.Set("")
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenSecrets, false, "", ""
		st.secretsProjectID, st.secretsProjectName = "", ""
		st.secrets = nil
		st.confirmSecretID, st.confirmSecretName = "", ""
	})
	a.loadSecretsFor("")
}

func (a *App) openProjectSecrets(projectID, projectName string) {
	a.secretName.Set("")
	a.secretValue.Set("")
	a.secretsSearch.Set("")
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenSecrets, false, "", ""
		st.secretsProjectID, st.secretsProjectName = projectID, projectName
		st.secrets = nil
		st.confirmSecretID, st.confirmSecretName = "", ""
	})
	a.loadSecretsFor(projectID)
}

// loadSecrets reloads the current scope. A stale answer (the user already
// moved to another scope or screen) is dropped instead of painting the
// wrong project's names.
func (a *App) loadSecrets() { a.loadSecretsFor(a.snapshot().secretsProjectID) }

// loadSecretsFor takes the scope explicitly: right after navigating, the
// posted state may not be applied yet, and reading it back would load the
// previous scope and drop the answer as stale.
func (a *App) loadSecretsFor(projectID string) {
	a.post(func(st *state) { st.configLoading, st.err = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		var items []nexusapi.SecretMeta
		var err error
		if projectID == "" {
			items, err = a.client.GlobalSecrets(ctx)
		} else {
			items, err = a.client.ProjectSecrets(ctx, projectID)
		}
		a.post(func(st *state) {
			if st.screen != screenSecrets || st.secretsProjectID != projectID {
				return
			}
			st.configLoading = false
			if err != nil {
				st.err = "No pude cargar los secretos: " + err.Error()
				return
			}
			st.connected, st.secrets, st.err = true, items, ""
		})
	}()
}

// secretSuffix mirrors the daemon's name cleaning (secret_names.go) and the
// web field: uppercase, separators to "_", any pasted NEXUS_/NEXUS_GLOBAL_
// prefix removed. It only drives the live preview and validation; the name
// sent is prefix+suffix and the daemon normalizes again, so the two can
// never disagree about what got stored.
func secretSuffix(raw string) string {
	name := strings.ToUpper(strings.TrimSpace(raw))
	name = strings.NewReplacer(" ", "_", "-", "_", ".", "_", "/", "_").Replace(name)
	var b strings.Builder
	lastUnderscore := false
	for _, r := range name {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastUnderscore = false
		} else if !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	name = strings.Trim(b.String(), "_")
	if name == "NEXUS" || name == "NEXUS_GLOBAL" {
		return "" // solo el prefijo, sin nombre (como el daemon)
	}
	name = strings.TrimPrefix(name, "NEXUS_GLOBAL_")
	name = strings.TrimPrefix(name, "NEXUS_")
	return strings.Trim(name, "_")
}

// secretFullName is the name as it will be stored, or "" while the field
// has nothing usable yet.
func secretFullName(projectID, raw string) string {
	suffix := secretSuffix(raw)
	if suffix == "" {
		return ""
	}
	if projectID == "" {
		return globalSecretPrefix + suffix
	}
	return projectSecretPrefix + suffix
}

func (a *App) saveSecret() {
	st := a.snapshot()
	if st.busy {
		return
	}
	projectID := st.secretsProjectID
	fullName := secretFullName(projectID, a.secretName.Peek())
	value := a.secretValue.Peek()
	switch {
	case fullName == "":
		a.post(func(st *state) {
			st.err = "Escribí un nombre para el secreto; el prefijo se agrega solo."
		})
		return
	case strings.TrimSpace(value) == "":
		a.post(func(st *state) { st.err = "El valor del secreto es obligatorio." })
		return
	case len(fullName) > 128:
		a.post(func(st *state) {
			st.err = "El nombre es demasiado largo: máximo 128 caracteres con el prefijo incluido."
		})
		return
	}
	existing := false
	for _, secret := range st.secrets {
		if secret.Name == fullName {
			existing = true
		}
	}
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		var err error
		if projectID == "" {
			_, err = a.client.SetGlobalSecret(ctx, fullName, value)
		} else {
			_, err = a.client.SetProjectSecret(ctx, projectID, fullName, value)
		}
		if err != nil {
			// The typed value stays in the masked field for the retry;
			// the error never includes it.
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude guardar el secreto " + fullName + ": " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy = false
			a.secretName.Set("")
			a.secretValue.Set("")
			if existing {
				st.notice = "Secreto actualizado: " + fullName + " (el valor anterior quedó reemplazado)."
			} else {
				st.notice = "Secreto guardado: " + fullName + "."
			}
		})
		a.loadSecretsFor(projectID)
	}()
}

func (a *App) deleteSecret(secret nexusapi.SecretMeta) {
	st := a.snapshot()
	if st.busy {
		return
	}
	projectID := st.secretsProjectID
	// A global secret listed inside a project is edited from Secretos
	// globales, never deleted from the project screen (web parity, and
	// DeleteProjectSecret asks scope=project besides).
	if projectID != "" && secret.Scope == "global" {
		a.post(func(st *state) {
			st.err = secret.Name + " es global: se borra desde Secretos globales, no desde el proyecto."
			st.confirmSecretID, st.confirmSecretName = "", ""
		})
		return
	}
	a.post(func(st *state) {
		st.busy, st.err, st.notice = true, "", ""
		st.confirmSecretID, st.confirmSecretName = "", ""
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		var err error
		if projectID == "" {
			err = a.client.DeleteSecret(ctx, secret.ID)
		} else {
			err = a.client.DeleteProjectSecret(ctx, projectID, secret.Name)
		}
		if err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude borrar el secreto " + secret.Name + ": " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy = false
			st.notice = "Secreto borrado: " + secret.Name + "."
		})
		a.loadSecretsFor(projectID)
	}()
}

func (a *App) secretsView(st state) {
	global := st.secretsProjectID == ""
	prefix := projectSecretPrefix
	title := "Secretos del proyecto"
	if global {
		prefix = globalSecretPrefix
		title = "Secretos globales"
	}
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			if global {
				ui.Button("← Inicio").OnClick(func() { a.loadHome() })
			} else {
				projectID := st.secretsProjectID
				ui.Button("← Proyecto").OnClick(func() { a.openProject(projectID) })
			}
			ui.Text(title).Style(head)
			if !global && st.secretsProjectName != "" {
				ui.Badge(st.secretsProjectName)
			}
			ui.Spacer()
			ui.Button("Refrescar secretos").Disabled(st.configLoading || st.busy).
				OnClick(func() { a.loadSecrets() })
		})
		if global {
			ui.Text("Variables cifradas compartidas por todos los proyectos. NEXUS_GLOBAL_DEPLOY_TOKEN se expone a cada proyecto como NEXUS_DEPLOY_TOKEN; un secreto de proyecto con ese nombre lo pisa.").Style(muted)
		} else {
			ui.Text("Credenciales de este proyecto, cifradas. Los globales también aparecen acá (badge global) pero se editan en Secretos globales. Un secreto de proyecto pisa al global equivalente: NEXUS_X gana sobre NEXUS_GLOBAL_X.").Style(muted)
		}
		ui.Text("Solo se ven nombres: Nexus cifra los valores y nunca los devuelve. Guardar con un nombre que ya existe reemplaza su valor.").Style(small)

		ui.Text("Buscar por nombre").Style(body)
		ui.TextInput(a.secretsSearch).Placeholder("Ej.: TOKEN").Label("Buscar secreto")

		if st.configLoading && len(st.secrets) == 0 {
			ui.Text("Cargando secretos…").Style(muted)
		} else if st.err != "" && len(st.secrets) == 0 {
			ui.Column().Style(card).Children(func() {
				ui.Text("No se pudieron cargar los secretos.").Style(body)
				ui.Button("Reintentar").OnClick(func() { a.loadSecrets() })
			})
		} else {
			a.secretListView(st, global)
		}

		if st.confirmSecretID != "" {
			confirm := nexusapi.SecretMeta{ID: st.confirmSecretID, Name: st.confirmSecretName}
			// Recover the scope so deleteSecret can refuse globals here.
			for _, secret := range st.secrets {
				if secret.ID == confirm.ID {
					confirm = secret
				}
			}
			ui.Column().Style(card).Children(func() {
				ui.Text("¿Borrar el secreto " + confirm.Name + "? Los pasos que lo pidan van a fallar hasta que lo vuelvas a cargar. No hay forma de recuperar el valor.").Style(body)
				ui.Row().Style(rowGap).Children(func() {
					ui.Button("No borrar").Disabled(st.busy).OnClick(func() {
						a.post(func(st *state) { st.confirmSecretID, st.confirmSecretName = "", "" })
					})
					ui.PrimaryButton("Sí, borrar secreto").Disabled(st.busy).
						OnClick(func() { a.deleteSecret(confirm) })
				})
			})
		}

		ui.Text("Nuevo secreto o actualizar uno existente").Style(head)
		ui.Text("Nombre (el prefijo " + prefix + " se agrega solo)").Style(body)
		ui.TextInput(a.secretName).Placeholder("Ej.: DEPLOY_TOKEN").Label("Nombre del secreto")
		ui.Dynamic(func() {
			if full := secretFullName(st.secretsProjectID, a.secretName.Get()); full != "" {
				ui.Text("Se guarda como " + full).Style(small)
			} else {
				ui.Text("Solo letras, números y guión bajo; espacios, guiones y puntos pasan a guión bajo.").Style(small)
			}
		})
		ui.Text("Valor (enmascarado, nunca se muestra de vuelta)").Style(body)
		ui.TextInput(a.secretValue).Password(true).
			Placeholder("Valor del secreto").Label("Valor del secreto")
		ui.Row().Style(rowGap).Children(func() {
			label := "Guardar secreto"
			if st.busy {
				label = "Guardando…"
			}
			ui.PrimaryButton(label).Disabled(st.busy || st.configLoading).
				OnClick(func() { a.saveSecret() })
		})
	})
}

// secretListView renders the filtered names. The filter reads its signal
// inside Dynamic so typing re-filters without rebuilding the screen.
func (a *App) secretListView(st state, global bool) {
	ui.Dynamic(func() {
		query := strings.ToLower(strings.TrimSpace(a.secretsSearch.Get()))
		shown := 0
		for _, secret := range st.secrets {
			if query != "" && !strings.Contains(strings.ToLower(secret.Name), query) {
				continue
			}
			shown++
			secret := secret
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(secret.Name).Style(body)
					if secret.Scope == "global" {
						ui.Badge("global")
					} else {
						ui.Badge("proyecto")
					}
					ui.Spacer()
					if global || secret.Scope != "global" {
						ui.Button("Borrar " + secret.Name).Disabled(st.busy).
							OnClick(func() {
								a.post(func(st *state) {
									st.confirmSecretID, st.confirmSecretName = secret.ID, secret.Name
								})
							})
					} else {
						ui.Button("Editar en Secretos globales").
							OnClick(func() { a.openGlobalSecrets() })
					}
				})
				meta := "valor oculto"
				if !secret.UpdatedAt.IsZero() {
					meta += " · actualizado " + secret.UpdatedAt.Local().Format("2006-01-02 15:04")
				}
				if !global && secret.Scope == "global" {
					exposed := projectSecretPrefix + strings.TrimPrefix(secret.Name, globalSecretPrefix)
					meta += " · en este proyecto se usa como " + exposed
				}
				ui.Text(meta).Style(small)
			})
		}
		if shown == 0 {
			if len(st.secrets) == 0 {
				if global {
					ui.Text("Todavía no hay secretos globales. Cargá el primero abajo: queda disponible para todos los proyectos.").Style(body)
				} else {
					ui.Text("Todavía no hay secretos para este proyecto ni globales. Cargá el primero abajo.").Style(body)
				}
			} else {
				ui.Text("Ningún secreto coincide con la búsqueda.").Style(body)
			}
		}
	})
}
