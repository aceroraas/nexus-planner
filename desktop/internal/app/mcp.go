package app

import (
	"fmt"
	"sort"
	"strings"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

// MCP global (P1, paridad con /mcp en la web): la config global de opencode
// que nexusd lee y escribe en opencode.json (con backup .nexus.bak), más el
// estado runtime que opencode reporta. Los valores sensibles llegan
// enmascarados (••••) desde el daemon y así se muestran y se reenvían:
// dejar •••• conserva el valor guardado, borrar la línea lo elimina. El
// valor real nunca llega a este cliente.

type mcpDraft struct {
	editing bool // true: el nombre es la identidad y no se edita
	name    *ui.Signal[string]
	kind    *ui.Signal[string] // "local" | "remote"
	command *ui.Signal[string] // un argumento por línea
	env     *ui.Signal[string] // CLAVE=valor por línea
	url     *ui.Signal[string]
	headers *ui.Signal[string] // Nombre=valor por línea
	enabled *ui.Signal[bool]
}

func newMCPDraft(cfg *nexusapi.MCPConfig) *mcpDraft {
	d := &mcpDraft{
		name:    ui.NewSignal(""),
		kind:    ui.NewSignal("local"),
		command: ui.NewSignal(""),
		env:     ui.NewSignal(""),
		url:     ui.NewSignal(""),
		headers: ui.NewSignal(""),
		enabled: ui.NewSignal(true),
	}
	if cfg != nil {
		d.editing = true
		d.name.Set(cfg.Name)
		if cfg.Type == "remote" {
			d.kind.Set("remote")
		}
		d.command.Set(strings.Join(cfg.Command, "\n"))
		d.env.Set(formatPairs(cfg.Environment))
		d.url.Set(cfg.URL)
		d.headers.Set(formatPairs(cfg.Headers))
		d.enabled.Set(cfg.Enabled)
	}
	return d
}

// formatPairs renders a map as sorted CLAVE=valor lines, the same shape the
// web form uses. Masked values stay masked.
func formatPairs(values map[string]string) string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, key := range keys {
		lines = append(lines, key+"="+values[key])
	}
	return strings.Join(lines, "\n")
}

// parsePairs reads CLAVE=valor lines. Unlike the web form, a malformed line
// is a validation problem in Spanish instead of being silently dropped:
// losing an environment entry without a word is how an MCP stops working.
func parsePairs(text, field string) (map[string]string, []string) {
	out := map[string]string{}
	var problems []string
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		index := strings.Index(line, "=")
		if index < 1 {
			problems = append(problems, fmt.Sprintf("%s, línea %d: falta el formato CLAVE=valor.", field, i+1))
			continue
		}
		key := strings.TrimSpace(line[:index])
		if key == "" {
			problems = append(problems, fmt.Sprintf("%s, línea %d: la clave está vacía.", field, i+1))
			continue
		}
		if _, dup := out[key]; dup {
			problems = append(problems, fmt.Sprintf("%s: la clave %s está repetida.", field, key))
			continue
		}
		out[key] = strings.TrimSpace(line[index+1:])
	}
	if len(out) == 0 {
		return nil, problems
	}
	return out, problems
}

func validMCPName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case (r == '-' || r == '_') && i > 0:
		default:
			return false
		}
	}
	return true
}

// config validates the draft and builds the API shape. The daemon validates
// again (mcpconfig.validate); mirroring the rules here only makes the error
// immediate and complete, in Spanish, instead of one round-trip per problem.
func (d *mcpDraft) config(existing []nexusapi.MCPConfig) (nexusapi.MCPConfig, []string) {
	var problems []string
	name := strings.TrimSpace(d.name.Peek())
	if !validMCPName(name) {
		problems = append(problems, "El nombre debe empezar con letra o número y usar solo letras, números, guión y guión bajo (máximo 64).")
	}
	if !d.editing {
		for _, cfg := range existing {
			if cfg.Name == name {
				problems = append(problems, "Ya existe un MCP global llamado "+name+": editalo desde la lista o elegí otro nombre.")
			}
		}
	}
	cfg := nexusapi.MCPConfig{Name: name, Type: d.kind.Peek(), Enabled: d.enabled.Peek()}
	switch cfg.Type {
	case "local":
		for _, line := range strings.Split(d.command.Peek(), "\n") {
			if arg := strings.TrimSpace(line); arg != "" {
				cfg.Command = append(cfg.Command, arg)
			}
		}
		if len(cfg.Command) == 0 {
			problems = append(problems, "Un servidor local necesita el comando: un argumento por línea, el primero es el ejecutable.")
		}
		if len(cfg.Command) > 64 {
			problems = append(problems, "El comando tiene demasiados argumentos (máximo 64).")
		}
		env, envProblems := parsePairs(d.env.Peek(), "Environment")
		problems = append(problems, envProblems...)
		cfg.Environment = env
	case "remote":
		cfg.URL = strings.TrimSpace(d.url.Peek())
		if !strings.HasPrefix(cfg.URL, "http://") && !strings.HasPrefix(cfg.URL, "https://") {
			problems = append(problems, "Un servidor remoto necesita una URL http:// o https://.")
		}
		headers, headerProblems := parsePairs(d.headers.Peek(), "Headers")
		problems = append(problems, headerProblems...)
		cfg.Headers = headers
	default:
		problems = append(problems, "El tipo debe ser local o remoto.")
	}
	return cfg, problems
}

func (a *App) openMCP() {
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenMCP, false, "", ""
		st.mcpDraft = nil
		st.confirmMCPName = ""
	})
	a.loadMCP()
}

// loadMCP fetches config and runtime status independently, like the web:
// if opencode is down the config is still editable and the status failure
// is shown as its own line instead of blanking the screen.
func (a *App) loadMCP() {
	a.post(func(st *state) { st.configLoading, st.err = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		configs, configErr := a.client.MCPConfigs(ctx)
		statuses, statusErr := a.client.MCPStatuses(ctx, "")
		a.post(func(st *state) {
			if st.screen != screenMCP {
				return
			}
			st.configLoading = false
			if configErr != nil {
				st.err = "No pude cargar la config MCP: " + configErr.Error()
				return
			}
			st.connected, st.mcpConfigs, st.err = true, configs, ""
			if statusErr != nil {
				st.mcpStatuses = nil
				st.mcpStatusErr = "Sin estado de opencode: " + statusErr.Error() + " La config igual se puede editar."
			} else {
				st.mcpStatuses, st.mcpStatusErr = statuses, ""
			}
		})
	}()
}

func (a *App) saveMCP() {
	st := a.snapshot()
	draft := st.mcpDraft
	if draft == nil || st.busy {
		return
	}
	cfg, problems := draft.config(st.mcpConfigs)
	if len(problems) > 0 {
		a.editorError(problems)
		return
	}
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		_, err := a.client.SaveMCPConfig(ctx, cfg)
		if err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude guardar el MCP " + cfg.Name + ": " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy = false
			st.mcpDraft = nil
			st.notice = "MCP guardado: " + cfg.Name + ". opencode recarga la config al guardar."
		})
		a.loadMCP()
	}()
}

func (a *App) deleteMCP(name string) {
	if a.snapshot().busy {
		return
	}
	a.post(func(st *state) {
		st.busy, st.err, st.notice = true, "", ""
		st.confirmMCPName = ""
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := a.client.DeleteMCPConfig(ctx, name)
		if err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude quitar el MCP " + name + ": " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy = false
			st.notice = "MCP quitado de la config global: " + name + "."
		})
		a.loadMCP()
	}()
}

// mcpStatusOf finds the runtime state for a configured server.
func mcpStatusOf(statuses []nexusapi.MCPStatus, name string) (nexusapi.MCPStatus, bool) {
	for _, status := range statuses {
		if status.Name == name {
			return status, true
		}
	}
	return nexusapi.MCPStatus{}, false
}

func mcpStatusLabel(status nexusapi.MCPStatus, found bool) string {
	if !found {
		return "sin estado"
	}
	switch status.Status.Status {
	case "connected":
		return "conectado"
	case "disconnected":
		return "desconectado"
	case "":
		return "sin estado"
	default:
		return status.Status.Status
	}
}

func (a *App) mcpView(st state) {
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Inicio").OnClick(func() { a.loadHome() })
			ui.Text("MCP de opencode").Style(head)
			ui.Spacer()
			ui.Button("Refrescar MCP").Disabled(st.configLoading || st.busy).
				OnClick(func() { a.loadMCP() })
		})
		ui.Text("Config global de MCP de opencode: servidores locales (comando) y remotos (URL). Nexus la guarda en opencode.json con backup .nexus.bak y opencode la recarga sin reiniciar.").Style(muted)
		ui.Text("Los valores sensibles se muestran como " + nexusapi.MCPMaskedPlaceholder + ": dejarlos así conserva el valor guardado; borrar la línea lo elimina.").Style(small)
		if st.mcpStatusErr != "" {
			ui.Text(st.mcpStatusErr).Style(body)
		}

		if st.mcpDraft != nil {
			a.mcpFormView(st)
			return
		}

		ui.Row().Style(rowGap).Children(func() {
			ui.PrimaryButton("Agregar MCP").Disabled(st.busy).
				OnClick(func() {
					a.post(func(st *state) { st.mcpDraft, st.err, st.notice = newMCPDraft(nil), "", "" })
				})
			ui.Button("Agregar MCP con el asistente").OnClick(func() {
				a.askAssistantForSkill("Quiero agregar un MCP global a opencode. Guiame paso a paso: preguntame nombre, si es local o remoto, comando o URL, environment/headers y si queda activo. Antes revisá los MCP que ya existen para no duplicar. Cuando tenga todo, usá mcp_upsert.")
			})
		})

		if st.configLoading && len(st.mcpConfigs) == 0 && len(st.mcpStatuses) == 0 {
			ui.Text("Consultando MCP…").Style(muted)
			return
		}
		if st.err != "" && len(st.mcpConfigs) == 0 {
			ui.Column().Style(card).Children(func() {
				ui.Text("No se pudo cargar la configuración MCP.").Style(body)
				ui.Button("Reintentar").OnClick(func() { a.loadMCP() })
			})
			return
		}

		connected := 0
		for _, status := range st.mcpStatuses {
			if status.Status.Status == "connected" {
				connected++
			}
		}
		ui.Text(fmt.Sprintf("%d configurados · %d conectados", len(st.mcpConfigs), connected)).Style(small)

		if len(st.mcpConfigs) == 0 {
			ui.Text("Todavía no hay MCP configurados. Agregá uno con el formulario o pedíselo al asistente.").Style(body)
		}
		configured := map[string]bool{}
		for _, cfg := range st.mcpConfigs {
			configured[cfg.Name] = true
			cfg := cfg
			status, found := mcpStatusOf(st.mcpStatuses, cfg.Name)
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(cfg.Name).Style(body)
					ui.Badge(cfg.Type)
					ui.Badge(mcpStatusLabel(status, found))
					if !cfg.Enabled {
						ui.Badge("pausado")
					}
					ui.Spacer()
					ui.Button("Editar " + cfg.Name).Disabled(st.busy).
						OnClick(func() {
							a.post(func(st *state) { st.mcpDraft, st.err, st.notice = newMCPDraft(&cfg), "", "" })
						})
					ui.Button("Quitar " + cfg.Name).Disabled(st.busy).
						OnClick(func() { a.post(func(st *state) { st.confirmMCPName = cfg.Name }) })
				})
				target := cfg.URL
				if cfg.Type == "local" {
					target = strings.Join(cfg.Command, " ")
				}
				if target != "" {
					ui.Text(target).Style(small)
				}
				if found && status.Status.Detail != "" {
					ui.Text(status.Status.Detail).Style(small)
				}
				if len(cfg.Environment) > 0 {
					ui.Text("environment: " + strings.Join(sortedKeys(cfg.Environment), ", ")).Style(small)
				}
				if len(cfg.Headers) > 0 {
					ui.Text("headers: " + strings.Join(sortedKeys(cfg.Headers), ", ")).Style(small)
				}
			})
		}
		// Runtime-only servers: opencode knows them, the global config does
		// not (web parity). They are shown, never edited from here.
		for _, status := range st.mcpStatuses {
			if configured[status.Name] {
				continue
			}
			status := status
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(status.Name).Style(body)
					ui.Badge("runtime")
					ui.Badge(mcpStatusLabel(status, true))
				})
				detail := "No está en la config global."
				if status.Status.Detail != "" {
					detail = status.Status.Detail + " · " + detail
				}
				ui.Text(detail).Style(small)
			})
		}

		if st.confirmMCPName != "" {
			name := st.confirmMCPName
			ui.Column().Style(card).Children(func() {
				ui.Text("¿Quitar el MCP global «" + name + "» de la config de opencode? Las herramientas que aporta dejan de estar disponibles. Queda el backup .nexus.bak de la config anterior.").Style(body)
				ui.Row().Style(rowGap).Children(func() {
					ui.Button("No quitar").Disabled(st.busy).
						OnClick(func() { a.post(func(st *state) { st.confirmMCPName = "" }) })
					ui.PrimaryButton("Sí, quitar MCP").Disabled(st.busy).
						OnClick(func() { a.deleteMCP(name) })
				})
			})
		}
	})
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (a *App) mcpFormView(st state) {
	draft := st.mcpDraft
	title := "Agregar MCP global"
	if draft.editing {
		title = "Editar MCP · " + draft.name.Peek()
	}
	ui.Text(title).Style(head)
	ui.Text("Nombre").Style(body)
	if draft.editing {
		ui.Text(draft.name.Peek() + " (el nombre no se cambia: para renombrar, creá el nuevo y quitá el viejo)").Style(body)
	} else {
		ui.TextInput(draft.name).Placeholder("Ej.: gitlab").Label("Nombre del MCP")
	}
	ui.Text("Tipo").Style(body)
	ui.SelectNamed(draft.kind, []string{"local", "remote"}, func(value string) string {
		if value == "remote" {
			return "Remoto (URL)"
		}
		return "Local (comando)"
	})
	ui.Dynamic(func() {
		if draft.kind.Get() == "remote" {
			ui.Text("URL").Style(body)
			ui.TextInput(draft.url).Placeholder("https://mcp.example.com/mcp").Label("URL del MCP")
			ui.Text("Headers (Nombre=valor por línea)").Style(body)
			ui.TextArea(draft.headers).Placeholder("Authorization=" + nexusapi.MCPMaskedPlaceholder)
		} else {
			ui.Text("Comando (un argumento por línea; el primero es el ejecutable)").Style(body)
			ui.TextArea(draft.command).Placeholder("/home/raas/.local/bin/engram\nmcp\n--tools=agent")
			ui.Text("Environment (CLAVE=valor por línea)").Style(body)
			ui.TextArea(draft.env).Placeholder("GITLAB_API_URL=http://…")
		}
	})
	ui.Checkbox(draft.enabled, "Activo")
	ui.Text(nexusapi.MCPMaskedPlaceholder + " conserva el valor actual. Borrar la línea elimina la clave.").Style(small)
	ui.Row().Style(rowGap).Children(func() {
		ui.Button("Cancelar").Disabled(st.busy).OnClick(func() {
			a.post(func(st *state) { st.mcpDraft, st.err = nil, "" })
		})
		label := "Guardar MCP"
		if st.busy {
			label = "Guardando…"
		}
		ui.PrimaryButton(label).Disabled(st.busy).OnClick(func() { a.saveMCP() })
	})
}
