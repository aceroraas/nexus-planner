package app

import (
	"fmt"
	"strings"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

// Decisiones con Jev (global, paridad con /jev en la web). La key de
// OpenRouter se pide al activar, se prueba contra el proveedor antes de
// guardar y solo un resultado positivo queda persistido cifrado en nexusd.
// El campo enmascarado se limpia tras activar; un error conserva la key
// escrita para reintentar y nunca la incluye en el mensaje.

func jevModeLabel(mode string) string {
	switch mode {
	case "shadow":
		return "Sombra (registra, no actúa)"
	case "on":
		return "Activo (decide con umbral 0.90)"
	case "off", "":
		return "Apagado"
	default:
		return mode
	}
}

func jevShortModeLabel(mode string) string {
	switch mode {
	case "shadow":
		return "Sombra"
	case "on":
		return "Activo"
	case "off", "":
		return "Apagado"
	default:
		return mode
	}
}

func jevActionLabel(action string) string {
	switch action {
	case "continue":
		return "Continuar"
	case "retry":
		return "Reintentar"
	case "escalate":
		return "Escalar a modelo fuerte"
	case "human":
		return "Pedir humano"
	default:
		return action
	}
}

func (a *App) saveProjectJevMode() {
	st := a.snapshot()
	if st.busy || st.projectID == "" {
		return
	}
	projectID, mode := st.projectID, a.projectJevMode.Peek()
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := a.client.UpdateProjectJevMode(ctx, projectID, mode)
		if err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude guardar Decisiones con Jev del proyecto: " + err.Error()
				if st.detail.Project.ID == projectID {
					m := st.detail.Project.JevMode
					if m == "" {
						m = "off"
					}
					a.projectJevMode.Set(m)
				}
			})
			return
		}
		a.post(func(st *state) {
			st.busy, st.err = false, ""
			if st.detail.Project.ID == projectID {
				st.detail.Project = updated
			}
			st.notice = "Decisiones con Jev del proyecto: " + jevShortModeLabel(updated.JevMode) + "."
		})
	}()
}

type jevDraft struct {
	key *ui.Signal[string]
}

func newJevDraft() *jevDraft {
	return &jevDraft{key: ui.NewSignal("")}
}

func (a *App) openJev() {
	a.post(func(st *state) {
		st.screen, st.err, st.notice = screenJev, "", ""
		st.jevDraft = nil
		st.jevConfirmRemove = false
	})
	a.loadJev()
}

func (a *App) loadJev() {
	a.post(func(st *state) { st.jevLoading, st.err = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		jev, err := a.client.JevStatus(ctx)
		calibration, calErr := a.client.JevCalibration(ctx, "")
		a.post(func(st *state) {
			if st.screen != screenJev {
				return
			}
			st.jevLoading = false
			if err != nil {
				st.err = "No pude cargar el estado de Jev: " + err.Error()
				return
			}
			st.connected, st.jev, st.err = true, jev, ""
			st.jevCalibration = calibration
			if calErr != nil {
				st.jevCalibrationErr = calErr.Error()
			} else {
				st.jevCalibrationErr = ""
			}
		})
	}()
}

func jevCalibrationTypeLabel(name string) string {
	switch name {
	case "step":
		return "Pasos"
	case "failure":
		return "Fallos"
	case "route":
		return "Ruteo"
	case "permission":
		return "Permisos"
	case "analysis":
		return "Análisis tipado"
	default:
		return name
	}
}

func (a *App) jevCalibrationView(st state) {
	report := st.jevCalibration
	ui.Column().Style(card).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Text("Calibración y coherencia de datos").Style(head)
			if report.ReadyForOn {
				ui.Badge("criterio cumplido · promoción manual")
			} else {
				ui.Badge("falta muestra o hay falsos positivos")
			}
			ui.Spacer()
			ui.Text(fmt.Sprintf("%d decisiones", report.Records)).Style(small)
		})
		ui.Text("Resultado real por decisión y por rango de probabilidad. Un permiso permitido no equivale a correcto; la cota FP 95% usa Wilson.").Style(muted)
		if st.jevCalibrationErr != "" {
			ui.Text("No pude cargar la calibración: " + st.jevCalibrationErr).Style(small)
			return
		}
		c := report.Criterion
		ui.Text(fmt.Sprintf("Criterio: permisos ≥ %d etiquetados · pasos/fallos/ruteo ≥ %d por tipo · cerca del umbral ≥ %d por tipo · 0 dañinos · 0 destructivos auto-aprobados. Activar `on` siempre es manual.",
			c.MinPermissionDecisions, c.MinOtherTypeDecisions, c.MinNearThresholdDecisions)).Style(small)
		for _, reason := range c.Reasons {
			ui.Text("• " + reason).Style(small)
		}
		for _, item := range report.Types {
			ui.Text(fmt.Sprintf("%s · total %d · etiquetados %d · aciertos %d · FP %d · dañinos %d · destructivos auto %d · cota %.1f%% · cerca umbral %d/%d · US$ %.6f",
				jevCalibrationTypeLabel(item.Type), item.Total, item.Labeled, item.Hits, item.FalsePositives,
				item.DamagingFalsePositives, item.DestructiveAutoApproved, item.FPUpper95*100,
				item.NearThresholdLabeled, item.NearThreshold, item.CostUSD)).Style(body)
			for _, bucket := range item.Buckets {
				if bucket.Total == 0 {
					continue
				}
				ui.Text(fmt.Sprintf("  %s · total %d · etiquetados %d · aciertos %d · FP %d · dañinos %d · cota %.1f%% · US$ %.6f",
					bucket.Label, bucket.Total, bucket.Labeled, bucket.Hits, bucket.FalsePositives,
					bucket.DamagingFalsePositives, bucket.FPUpper95*100, bucket.CostUSD)).Style(small)
			}
		}
	})
}

func (a *App) activateJev() {
	st := a.snapshot()
	if st.busy || st.jevDraft == nil {
		return
	}
	key := strings.TrimSpace(st.jevDraft.key.Peek())
	if key == "" {
		a.post(func(st *state) { st.err = "La API key de OpenRouter es obligatoria." })
		return
	}
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		next, err := a.client.ActivateJev(ctx, "openrouter", key)
		if err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude activar Decisiones con Jev: " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy, st.err = false, ""
			st.jev = next
			st.jevDraft = nil
			st.notice = fmt.Sprintf("Decisiones con Jev activadas · OpenRouter respondió en %d ms.", next.LatencyMS)
		})
	}()
}

func (a *App) testJev() {
	if a.snapshot().busy {
		return
	}
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		next, err := a.client.TestJev(ctx)
		if err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude probar la conexión con Jev: " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy, st.err = false, ""
			st.jev = next
			if next.Status == "ok" {
				st.notice = fmt.Sprintf("Conexión con Jev OK · %d ms.", next.LatencyMS)
			}
		})
	}()
}

func (a *App) removeJev() {
	if a.snapshot().busy {
		return
	}
	a.post(func(st *state) {
		st.busy, st.err, st.notice = true, "", ""
		st.jevConfirmRemove = false
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := a.client.RemoveJev(ctx)
		if err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude quitar la key de Jev: " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy = false
			st.jev = nexusapi.JevState{}
			st.notice = "Decisiones con Jev desactivadas. La key se borró del daemon."
		})
		a.loadJev()
	}()
}

func (a *App) jevView(st state) {
	ui.Column().Style(section).Children(func() {
		pageHeader("JEV READY", "Decisiones con Jev",
			"Jev juzga con una probabilidad y el código decide. Es una capacidad detectada: sin key, Nexus funciona exactamente igual que hoy.",
			func() {
				ui.Button("Refrescar").Disabled(st.jevLoading || st.busy).OnClick(func() { a.loadJev() })
			})

		if st.jevDraft != nil {
			a.jevFormView(st)
			return
		}

		if st.jevLoading && st.jev.Provider == "" {
			ui.Text("Consultando estado de Jev…").Style(muted)
			return
		}
		if st.jev.Provider == "" {
			ui.Column().Style(card).Children(func() {
				ui.Text("No pude cargar el estado de Jev.").Style(body)
				ui.Button("Reintentar").OnClick(func() { a.loadJev() })
			})
			return
		}

		ui.Text(fmt.Sprintf("Proveedor %s · modelo %s · umbral %.2f. La API key se cifra y nunca se muestra de vuelta.",
			st.jev.ProviderLabel, st.jev.Model, st.jev.Threshold)).Style(muted)
		a.jevCalibrationView(st)

		if !st.jev.KeySet {
			ui.Column().Style(card).Children(func() {
				ui.Text("Jev no configurado").Style(head)
				ui.Text("Sin API key de OpenRouter esta capacidad queda apagada: no hay errores, no hay toggles rotos y no se paga latencia. Al activar se pide la credencial, se prueba con una llamada mínima y solo si responde bien se guarda.").Style(body)
				ui.Row().Style(rowGap).Children(func() {
					ui.PrimaryButton("Activar Decisiones con Jev").Disabled(st.busy).OnClick(func() {
						a.post(func(st *state) {
							st.jevDraft = newJevDraft()
							st.err, st.notice = "", ""
						})
					})
				})
			})
			return
		}

		ok := st.jev.Status == "ok" && st.jev.Activated
		ui.Column().Style(card).Children(func() {
			ui.Row().Style(rowGap).Children(func() {
				ui.Text(st.jev.StatusMessage).Style(head)
				if ok {
					ui.Badge("activado")
				} else {
					ui.Badge("revisar")
				}
				ui.Spacer()
				ui.Button("Probar conexión").Disabled(st.busy).OnClick(func() { a.testJev() })
				ui.Button("Cambiar key").Disabled(st.busy).OnClick(func() {
					a.post(func(st *state) {
						st.jevDraft = newJevDraft()
						st.err, st.notice = "", ""
					})
				})
				ui.Button("Quitar key").Disabled(st.busy).OnClick(func() {
					a.post(func(st *state) { st.jevConfirmRemove = true })
				})
			})
			ui.Text("API key cifrada: •••••••••• (no se devuelve por API)").Style(small)
			if ok {
				ui.Text(fmt.Sprintf("Última prueba OK · latencia %d ms", st.jev.LatencyMS)).Style(small)
			}
			if st.jev.LastCheckAt != nil {
				ui.Text("Última comprobación: " + st.jev.LastCheckAt.Local().Format("2006-01-02 15:04")).Style(small)
			}
			if st.jev.BreakerOpen {
				until := ""
				if st.jev.BreakerUntil != nil {
					until = " hasta " + st.jev.BreakerUntil.Local().Format("15:04:05")
				}
				ui.Text("Circuit breaker abierto: llamadas automáticas en pausa" + until + ".").Style(small)
			}
		})

		if st.jevConfirmRemove {
			ui.Column().Style(card).Children(func() {
				ui.Text("¿Quitar la API key de OpenRouter y desactivar Decisiones con Jev? Sin key, todo vuelve exactamente al comportamiento actual y la key se borra del daemon.").Style(body)
				ui.Row().Style(rowGap).Children(func() {
					ui.Button("No quitar").Disabled(st.busy).OnClick(func() {
						a.post(func(st *state) { st.jevConfirmRemove = false })
					})
					ui.PrimaryButton("Sí, quitar key").Disabled(st.busy).OnClick(func() { a.removeJev() })
				})
			})
		}
	})
}

func (a *App) jevFormView(st state) {
	draft := st.jevDraft
	title := "Activar Decisiones con Jev"
	if st.jev.KeySet {
		title = "Cambiar key de OpenRouter"
	}
	ui.Text(title).Style(head)
	ui.Text("Proveedor: OpenRouter (único proveedor por ahora)").Style(body)
	ui.Text("API key de OpenRouter (enmascarada, nunca se muestra de vuelta)").Style(body)
	ui.TextInput(draft.key).Password(true).Placeholder("sk-or-…").Label("API key de OpenRouter")
	ui.Text("Se prueba contra OpenRouter con una llamada mínima antes de guardar. Si responde mal, no se guarda nada; podés crear una en openrouter.ai/keys.").Style(small)
	ui.Row().Style(rowGap).Children(func() {
		ui.Button("Cancelar").Disabled(st.busy).OnClick(func() {
			a.post(func(st *state) { st.jevDraft, st.err = nil, "" })
		})
		label := "Probar conexión y activar"
		if st.busy {
			label = "Probando conexión…"
		}
		ui.PrimaryButton(label).Disabled(st.busy).OnClick(func() { a.activateJev() })
	})
}
