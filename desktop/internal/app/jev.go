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
		telemetry, telErr := a.client.Telemetry(ctx)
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
			st.jevTelemetry = telemetry
			if telErr != nil {
				st.jevTelemetryErr = telErr.Error()
			} else {
				st.jevTelemetryErr = ""
			}
		})
	}()
}

func (a *App) toggleTelemetry() {
	st := a.snapshot()
	if st.jevTelemetryBusy {
		return
	}
	nextEnabled := !st.jevTelemetry.Enabled
	a.post(func(st *state) { st.jevTelemetryBusy, st.jevTelemetryErr = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		nextState, err := a.client.UpdateTelemetry(ctx, nextEnabled)
		cal, _ := a.client.JevCalibration(ctx, "")
		a.post(func(st *state) {
			st.jevTelemetryBusy = false
			if err != nil {
				st.jevTelemetryErr = "No pude guardar el interruptor de telemetría: " + err.Error()
				return
			}
			st.jevTelemetry = nextState
			st.jevCalibration = cal
			st.notice = "Telemetría: " + map[bool]string{true: "encendida", false: "apagada"}[nextState.Enabled] + "."
		})
	}()
}

func (a *App) clearTelemetryRecords() {
	if a.snapshot().jevTelemetryBusy {
		return
	}
	a.post(func(st *state) {
		st.jevConfirmClearTelemetry = false
		st.jevTelemetryBusy, st.jevTelemetryErr = true, ""
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		cleared, nextState, err := a.client.ClearTelemetry(ctx)
		cal, _ := a.client.JevCalibration(ctx, "")
		a.post(func(st *state) {
			st.jevTelemetryBusy = false
			if err != nil {
				st.jevTelemetryErr = "No pude borrar la telemetría: " + err.Error()
				return
			}
			st.jevTelemetry = nextState
			st.jevCalibration = cal
			st.notice = fmt.Sprintf("Telemetría simple borrada (%d registros). Lo aprendido se conserva.", cleared)
		})
	}()
}

func (a *App) clearLearning() {
	if a.snapshot().jevTelemetryBusy {
		return
	}
	a.post(func(st *state) {
		st.jevConfirmClearLearning = false
		st.jevTelemetryBusy, st.jevTelemetryErr = true, ""
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		nextState, err := a.client.ClearLearning(ctx)
		cal, _ := a.client.JevCalibration(ctx, "")
		a.post(func(st *state) {
			st.jevTelemetryBusy = false
			if err != nil {
				st.jevTelemetryErr = "No pude vaciar el aprendizaje: " + err.Error()
				return
			}
			st.jevTelemetry = nextState
			st.jevCalibration = cal
			st.notice = "Aprendizaje y auditoría de seguridad vaciados."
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
	case "review":
		return "Revisión de plan"
	default:
		return name
	}
}

func (a *App) jevTelemetryView(st state) {
	t := st.jevTelemetry
	ui.Column().Style(card).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Text("Telemetría para mejoras").Style(head)
			if t.Enabled {
				ui.Badge("encendida")
			} else {
				ui.Badge("apagada")
			}
			ui.Spacer()
			label := "Recolectar telemetría: apagada"
			if t.Enabled {
				label = "Recolectar telemetría: encendida"
			}
			if st.jevTelemetryBusy {
				label = "Guardando…"
			}
			ui.Button(label).Disabled(st.jevTelemetryBusy).OnClick(func() { a.toggleTelemetry() })
		})
		ui.Text("Default sin preferencia: encendida con key de Jev y apagada sin key; tu preferencia explícita manda siempre. Apagada no se guarda nada nuevo para calibración/harness/tokens ni se exporta; la auditoría mínima de seguridad de permisos se conserva.").Style(muted)
		if st.jevTelemetryErr != "" {
			ui.Text("Error de telemetría: " + st.jevTelemetryErr).Style(small)
		}
		explicit := "sin preferencia (default según key Jev)"
		if t.Explicit == "on" {
			explicit = "encendida (preferencia guardada)"
		} else if t.Explicit == "off" {
			explicit = "apagada (preferencia guardada)"
		}
		ui.Text(fmt.Sprintf("Estado: %v · preferencia: %s · key Jev: %v · retención %d días · tope detalle %d · simples %d · aprendidas %d · seguridad %d",
			t.Enabled, explicit, t.DerivedFromJev, t.RetentionDays, t.MaxLearningRows, t.SimpleRecords, t.LearnedOutcomes, t.SecurityRecords)).Style(small)
		if t.WindowStart != nil {
			ui.Text("Ventana desde: " + t.WindowStart.Local().Format("2006-01-02 15:04")).Style(small)
		}
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("Borrar telemetría guardada").Disabled(st.jevTelemetryBusy).OnClick(func() {
				a.post(func(st *state) { st.jevConfirmClearTelemetry = true })
			})
			ui.Button("Vaciar aprendizaje").Disabled(st.jevTelemetryBusy).OnClick(func() {
				a.post(func(st *state) { st.jevConfirmClearLearning = true })
			})
		})
		if st.jevConfirmClearTelemetry {
			ui.Text("¿Borrar los registros simples de telemetría? No se borra lo aprendido ni la auditoría de seguridad.").Style(body)
			ui.Row().Style(rowGap).Children(func() {
				ui.PrimaryButton("Sí, borrar telemetría").Disabled(st.jevTelemetryBusy).OnClick(func() { a.clearTelemetryRecords() })
				ui.Button("Cancelar").Disabled(st.jevTelemetryBusy).OnClick(func() { a.post(func(st *state) { st.jevConfirmClearTelemetry = false }) })
			})
		}
		if st.jevConfirmClearLearning {
			ui.Text("¿Vaciar todo el aprendizaje y la auditoría de seguridad? También borra los registros simples; no se puede deshacer.").Style(body)
			ui.Row().Style(rowGap).Children(func() {
				ui.PrimaryButton("Sí, vaciar aprendizaje").Disabled(st.jevTelemetryBusy).OnClick(func() { a.clearLearning() })
				ui.Button("Cancelar").Disabled(st.jevTelemetryBusy).OnClick(func() { a.post(func(st *state) { st.jevConfirmClearLearning = false }) })
			})
		}
	})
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
		ui.Text("Aciertos, falsos positivos, falsos negativos (propuesta correcta no aplicada), fallbacks por motivo, latencia y costo. Los agregados aprendidos sobreviven al borrado de runs y a limpiar telemetría.").Style(muted)
		if st.jevCalibrationErr != "" {
			ui.Text("No pude cargar la calibración: " + st.jevCalibrationErr).Style(small)
			return
		}
		if !report.TelemetryEnabled {
			ui.Text("Telemetría apagada: se muestra solo lo ya aprendido; no se recolecta ni exporta nada nuevo.").Style(small)
		}
		c := report.Criterion
		ui.Text(fmt.Sprintf("Criterio: permisos low aplicados concluyentes ≥ %d · pasos/fallos/ruteo ≥ %d por tipo · cerca umbral (≥ %.2f) ≥ %d por tipo · permisos low 0 FP/0 dañinos · 0 destructivos auto-aprobados · tope FP juicio/ruteo/análisis ≤ %.1f%%. Activar `on` siempre es manual.",
			c.MinPermissionDecisions, c.MinOtherTypeDecisions, c.NearThresholdLow, c.MinNearThresholdDecisions, c.MaxJudgmentFalsePositiveRate*100)).Style(small)
		for _, reason := range c.Reasons {
			ui.Text("• " + reason).Style(small)
		}
		if b := report.Baseline; b != nil {
			ui.Text(fmt.Sprintf("Línea base: %d/%d runs completados · %d/%d pasos completados (%.1f%%) · costo US$ %.6f · tokens %d→%d · caché %d/%d · razonamiento %d.",
				b.RunsCompleted, b.RunsTotal, b.StepsCompleted, b.StepsTotal, b.StepSuccessRate*100, b.CostUSD, b.InputTokens, b.OutputTokens,
				b.CacheReadTokens, b.CacheWriteTokens, b.ReasoningTokens)).Style(small)
		}
		if len(report.FallbacksByReason) > 0 {
			parts := make([]string, 0, len(report.FallbacksByReason))
			for _, f := range report.FallbacksByReason {
				parts = append(parts, fmt.Sprintf("%s ×%d", f.Reason, f.Count))
			}
			ui.Text("Fallbacks por motivo: " + strings.Join(parts, " · ")).Style(small)
		}
		for _, item := range report.Types {
			ui.Text(fmt.Sprintf("%s · total %d · etiquetados %d · aciertos %d · FP %d · FN %d · gate humano %d · dañinos %d · destructivos auto %d · fallbacks %d · latencia %.0f ms · cota %.1f%% · cerca umbral %d/%d · US$ %.6f",
				jevCalibrationTypeLabel(item.Type), item.Total, item.Labeled, item.Hits, item.FalsePositives, item.FalseNegatives,
				item.HumanGateHits, item.DamagingFalsePositives, item.DestructiveAutoApproved, item.Fallbacks, item.AvgLatencyMS,
				item.FPUpper95*100, item.NearThresholdLabeled, item.NearThreshold, item.CostUSD)).Style(body)
			for _, bucket := range item.Buckets {
				if bucket.Total == 0 {
					continue
				}
				ui.Text(fmt.Sprintf("  %s · total %d · etiquetados %d · aciertos %d · FP %d · FN %d · fallbacks %d · dañinos %d · latencia %.0f ms · cota %.1f%% · US$ %.6f",
					bucket.Label, bucket.Total, bucket.Labeled, bucket.Hits, bucket.FalsePositives, bucket.FalseNegatives,
					bucket.Fallbacks, bucket.DamagingFalsePositives, bucket.AvgLatencyMS, bucket.FPUpper95*100, bucket.CostUSD)).Style(small)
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
		a.loadJev()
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
			a.jevTelemetryView(st)
			a.jevCalibrationView(st)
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
		a.jevTelemetryView(st)
		a.jevCalibrationView(st)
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
