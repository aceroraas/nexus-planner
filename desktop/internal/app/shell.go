package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Line icons in the spirit of the web's Phosphor set. Parsed once.
func lineIcon(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</svg>`))
}

var (
	iconSearch     = lineIcon(`<circle cx="11" cy="11" r="7"/><path d="m20 20-3.6-3.6"/>`)
	iconSparkle    = lineIcon(`<path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z"/><path d="M18.5 16.5l.6 1.9 1.9.6-1.9.6-.6 1.9-.6-1.9-1.9-.6 1.9-.6z"/>`)
	iconTelegram   = lineIcon(`<path d="m21 4-3 16-6.5-4.5L8 19v-5.2L19 6 6 12.4 3 10.5z"/>`)
	iconJev        = lineIcon(`<path d="M4 6h16M4 12h10M4 18h7"/><circle cx="18" cy="14" r="3"/>`)
	iconKey        = lineIcon(`<circle cx="8" cy="8" r="4"/><path d="m11 11 9 9M17 17l2-2M20 20l2-2"/>`)
	iconStack      = lineIcon(`<path d="m12 3-9 5 9 5 9-5z"/><path d="m3 13 9 5 9-5"/><path d="m3 17 9 5 9-5"/>`)
	iconPlugs      = lineIcon(`<path d="M9 3v6M15 3v6"/><path d="M6 9h12v3a6 6 0 0 1-12 0z"/><path d="M12 18v3"/>`)
	iconSliders    = lineIcon(`<path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="7" cy="17" r="2"/>`)
	iconLogs       = lineIcon(`<path d="M5 5h14M5 9h14M5 13h9M5 17h11"/>`)
	iconFolder     = lineIcon(`<path d="M3 7a2 2 0 0 1 2-2h5l2 2h7a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`)
	iconArrowRight = lineIcon(`<path d="M5 12h14M13 6l6 6-6 6"/>`)
	iconCheck      = lineIcon(`<path d="M20 6 9 17l-5-5"/>`)
)

func iconStyle(size float32, color s.Color) s.Attr {
	return s.Of(s.FontSize(size), s.TextColor(color), s.NoShrink(true))
}

// ---- shell ----

func (a *App) shell() {
	ui.Row().Style(shellStyle).Children(func() {
		a.sidebar()
		ui.Box().Style(sideLine)
		ui.ScrollView().Style(mainScroll).Children(func() {
			ui.Column().Style(mainInner).Children(func() {
				ui.Dynamic(func() {
					st := a.state.Get()
					a.banners(st)
					a.content(st)
				})
			})
		})
	})
}

func (a *App) sidebar() {
	ui.Column().Style(sideStyle).Children(func() {
		ui.Dynamic(func() {
			st := a.state.Get()
			a.sidebarContent(st)
		})
	})
}

func (a *App) sidebarContent(st state) {
	editor := st.screen == screenTaskEditor || st.screen == screenPlanEditor

	// Brand
	brand := ui.Row().Style(s.Of(s.Gap(11), s.Align(s.Center), s.PaddingX(4), s.PaddingBottom(10)))
	if !editor {
		brand.Style(s.Cursor(s.CursorPointer)).OnClick(func() { a.loadHome() })
	}
	brand.Children(func() {
		ui.Row().Style(brandMark).Children(func() {
			ui.Text("N").Style(s.Of(s.FontSize(20), s.FontWeight(s.Bold), s.TextColor(colorBG)))
		})
		ui.Column().Style(s.Of(s.Gap(1))).Children(func() {
			ui.Text("Nexus").Style(brandName)
			ui.Text("PLANNER").Style(brandSmall)
		})
	})

	if !editor {
		ui.PrimaryButton("Nuevo proyecto").Style(s.Width(s.Fill)).OnClick(func() { a.openNewProject() })
	}

	a.navItem("Buscar…", iconSearch, a.palette.Open.Get(), true, func() { a.openCommandPalette() }, "Ctrl K")

	ui.Box().Style(divider)

	ui.Column().Style(s.Of(s.Gap(3))).Children(func() {
		if st.screen != screenTaskEditor && st.screen != screenPlanEditor {
			a.navItem("Asistente", iconSparkle, st.screen == screenAssistant, true, func() { a.openAssistant() }, "")
			a.navItem("Telegram", iconTelegram, st.screen == screenTelegram || st.screen == screenProjectTelegram, true, func() { a.openTelegram() }, "")
			a.navItem("Decisiones con Jev", iconJev, st.screen == screenJev, true, func() { a.openJev() }, "")
			if st.screen != screenSecrets || st.secretsProjectID != "" {
				a.navItem("Secretos", iconKey, st.screen == screenSecrets, true, func() { a.openGlobalSecrets() }, "")
			}
			if st.screen != screenSkills {
				a.navItem("Skills", iconStack, st.screen == screenSkills, true, func() { a.openSkills() }, "")
			}
			if st.screen != screenMCP {
				a.navItem("MCP", iconPlugs, st.screen == screenMCP, true, func() { a.openMCP() }, "")
			}
		}
	})

	if !editor {
		ui.Column().Style(s.Of(s.Gap(7), s.Grow(1), s.MinHeight(0))).Children(func() {
			ui.Text("PROYECTOS").Style(s.Of(s.FontSize(10), s.LetterSpacing(1.4), s.TextColor(colorFaint), s.PaddingX(8)))
			a.projectNav(st)
		})
	} else {
		ui.Spacer()
	}

	if st.updateAvailable != "" {
		ui.Button("Actualizar a "+st.updateAvailable).Style(buttonSmall, buttonAccentGhost).OnClick(func() { a.openSettings() })
	}
	a.navItem("Logs", iconLogs, st.screen == screenLogs, !editor, func() { a.openLogs() }, "")
	if st.screen != screenSettings {
		a.navItem("Ajustes", iconSliders, st.screen == screenSettings, !editor, func() { a.openSettings() }, "")
	}
	ui.Box().Style(divider)
	a.sidebarStatus(st)
}

func (a *App) navItem(label string, icon *ui.SVG, active, enabled bool, onClick func(), hint string) {
	if !enabled {
		return
	}
	rowStyle := navIdle
	labelStyle := navLabelIdle
	iconColor := colorFaint
	if active {
		rowStyle = navActive
		labelStyle = navLabelActive
		iconColor = colorAccent
	}
	row := ui.Row().Style(rowStyle, s.Cursor(s.CursorPointer)).OnClick(onClick)
	row.Children(func() {
		ui.Icon(icon).Style(iconStyle(15, iconColor))
		ui.Text(label).Style(labelStyle).OnClick(onClick)
		ui.Spacer()
		if hint != "" {
			ui.Text(hint).Style(s.Of(s.FontSize(10), s.TextColor(colorFaint)))
		}
	})
}

func (a *App) projectNav(st state) {
	if len(st.projects) == 0 {
		ui.Text("Sin proyectos").Style(s.Of(s.FontSize(12), s.TextColor(colorFaint), s.PaddingX(8)))
		return
	}
	ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Grow(1))).Children(func() {
		ui.Column().Style(s.Of(s.Gap(3))).Children(func() {
			for _, project := range st.projects {
				project := project
				active := st.projectID == project.ID && (st.screen == screenProject || st.screen == screenPlan || st.screen == screenRun || st.screen == screenProjectTelegram || st.screen == screenAutomations || st.screen == screenPermissions)
				style := navIdle
				nameStyle := navLabelIdle
				if active {
					style = navActive
					nameStyle = navLabelActive
				}
				row := ui.Row().Style(style, s.Cursor(s.CursorPointer)).OnClick(func() { a.openProject(project.ID) })
				row.Children(func() {
					ui.Icon(iconFolder).Style(iconStyle(14, colorFaint))
					ui.Column().Style(s.Of(s.Gap(1), s.Grow(1), s.MinWidth(0))).Children(func() {
						ui.Text(project.Name).Style(nameStyle, s.SingleLine(true)).OnClick(func() { a.openProject(project.ID) })
						ui.Text(project.Path).Style(s.Of(s.FontSize(10), s.TextColor(colorFaint), s.SingleLine(true)))
					})
					if a.hasProjectChanges(st, project.ID) {
						ui.Box().Style(s.Of(s.Width(7), s.Height(7), s.Radius(4), s.Background(colorAccent)))
					}
				})
			}
		})
	})
}

func (a *App) sidebarStatus(st state) {
	on := st.connected && st.opencode.Running
	dot := colorDanger
	if on {
		dot = colorOK
	}
	ui.Row().Style(s.Of(s.Gap(9), s.Align(s.Start), s.PaddingX(6))).Children(func() {
		ui.Box().Style(s.Of(s.Width(8), s.Height(8), s.Radius(4), s.MarginTop(4), s.Background(dot)))
		ui.Column().Style(s.Of(s.Gap(3), s.Grow(1), s.MinWidth(0))).Children(func() {
			suite := "Nexus dev"
			if st.health.Version != "" {
				suite = "Nexus " + st.health.Version
			}
			ui.Text(suite).Style(s.Of(s.FontSize(9), s.FontWeight(s.Medium), s.TextColor(colorMuted), s.SingleLine(true)))
			name := "nexusd sin conexión"
			detail := "Sin conexión con nexusd"
			if st.connected {
				name, detail = "opencode no disponible", a.client.BaseURL()
				if st.opencode.Running {
					name, detail = "opencode en línea", st.opencode.URL
					if st.opencode.Version != "" {
						name += " " + st.opencode.Version
					}
				} else if st.opencode.Error != "" {
					detail = st.opencode.Error
				}
			}
			ui.Text(name).Style(s.Of(s.FontSize(11), s.FontWeight(s.Medium), s.SingleLine(true)))
			ui.Text(detail).Style(s.Of(s.FontSize(9), s.TextColor(colorFaint), s.Font("monospace"), s.SingleLine(true)))
		})
	})
}

// banners keeps global notices and errors in the main column, above the
// screen, instead of the old top bar.
func (a *App) banners(st state) {
	if st.err != "" && !st.loading {
		ui.Row().Style(s.Of(s.Padding(12), s.Gap(10), s.Radius(10), s.BorderWidth(1), s.BorderColor(colorDanger.Alpha(0.35)), s.Background(colorDanger.Alpha(0.08)), s.Align(s.Center))).Children(func() {
			ui.Text("Error: " + st.err).Style(s.Of(s.FontSize(13), s.TextColor(colorDanger), s.Grow(1)))
			ui.Button("Reintentar").Style(buttonSmall, buttonGhost).OnClick(func() { a.refresh() })
		})
	}
	if st.notice != "" {
		ui.Row().Style(s.Of(s.Padding(12), s.Gap(10), s.Radius(10), s.BorderWidth(1), s.BorderColor(colorAccent.Alpha(0.3)), s.Background(colorAccent.Alpha(0.07)), s.Align(s.Center))).Children(func() {
			ui.Icon(iconCheck).Style(iconStyle(14, colorAccent))
			ui.Text(st.notice).Style(s.Of(s.FontSize(13), s.Grow(1)))
		})
	}
}

// ---- page building blocks ----

func pageHeader(kicker, title, subtitle string, actions func()) {
	ui.Row().Style(s.Of(s.Align(s.Start), s.Gap(20))).Children(func() {
		ui.Column().Style(s.Of(s.Gap(7), s.Grow(1))).Children(func() {
			if kicker != "" {
				ui.Text(kicker).Style(eyebrowStyle, s.SingleLine(true))
			}
			ui.Text(title).Style(pageTitle)
			if subtitle != "" {
				ui.Text(subtitle).Style(pageSubtitle)
			}
		})
		if actions != nil {
			ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center))).Children(actions)
		}
	})
}

func sectionHeader(title, subtitle string, actions func()) {
	ui.Row().Style(s.Of(s.Align(s.Start), s.Gap(16))).Children(func() {
		ui.Column().Style(s.Of(s.Gap(3), s.Grow(1))).Children(func() {
			ui.Text(title).Style(sectionTitle)
			if subtitle != "" {
				ui.Text(subtitle).Style(sectionSub)
			}
		})
		if actions != nil {
			ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center))).Children(actions)
		}
	})
}

func panel(children func()) {
	ui.Column().Style(panelStyle).Children(children)
}

func hr() {
	ui.Box().Style(divider)
}

func primarySmall(label string, onClick func()) {
	ui.PrimaryButton(label).Style(buttonSmall).OnClick(onClick)
}

func ghostSmall(label string, onClick func()) {
	ui.Button(label).Style(buttonSmall, buttonGhost).OnClick(onClick)
}

func dangerSmall(label string, onClick func()) {
	ui.Button(label).Style(buttonSmall, buttonDangerStyle).OnClick(onClick)
}

func accentSmall(label string, onClick func()) {
	ui.Button(label).Style(buttonSmall, buttonAccentGhost).OnClick(onClick)
}

func chipSmall(label string, onClick func()) {
	ui.Button(label).Style(buttonChip).OnClick(onClick)
}

func iconAction(icon *ui.SVG, label string, onClick func()) {
	ui.ButtonBase().Style(iconButton).Tooltip(label).OnClick(onClick).Children(func() {
		ui.Icon(icon).Style(iconStyle(15, colorMuted))
	})
}

func statusColor(status string) s.Color {
	switch status {
	case "done", "completed", "skipped":
		return colorOK
	case "running", "doing":
		return colorAccent
	case "failed":
		return colorDanger
	case "canceled":
		return colorMuted
	case "waiting", "waiting_approval":
		return colorWarn
	case "queued":
		return colorViolet
	default:
		return colorMuted
	}
}

func badge(label string, color s.Color) {
	ui.Text(label).Style(s.Of(
		s.FontSize(11), s.FontWeight(s.Medium),
		s.TextColor(color), s.Background(color.Alpha(0.12)),
		s.PaddingX(8), s.PaddingY(3), s.Radius(9),
		s.BorderWidth(1), s.BorderColor(color.Alpha(0.3)),
	))
}

func statusBadge(status string) {
	badge(statusLabel(status), statusColor(status))
}

func emptyState(text string, actionLabel string, onClick func()) {
	ui.Column().Style(s.Of(s.Padding(22), s.Gap(10), s.Radius(12), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.Background(colorBGSoft), s.Align(s.Start))).Children(func() {
		ui.Text(text).Style(mutedText)
		if actionLabel != "" {
			primarySmall(actionLabel, onClick)
		}
	})
}

func kpi(label, value string) {
	ui.Column().Style(s.Of(s.Padding(12), s.Gap(4), s.Radius(10), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.Background(colorBGSoft), s.Grow(1))).Children(func() {
		ui.Text(strings.ToUpper(label)).Style(s.Of(s.FontSize(9), s.LetterSpacing(1.1), s.TextColor(colorFaint)))
		ui.Text(value).Style(s.Of(s.FontSize(15), s.FontWeight(s.Bold), s.SingleLine(true)))
	})
}
