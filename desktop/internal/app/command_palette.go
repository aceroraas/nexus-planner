package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui/command"
)

// newCommandPalette returns the palette state with Spanish labels. The
// palette itself is rendered in View so Ctrl+K works on every screen.
func newCommandPalette() *command.State {
	s := command.NewState()
	s.Label = "Buscar en Nexus"
	s.Placeholder = "Proyectos, planes, tareas, runs, skills, MCP o una acción…"
	s.EmptyText = "Sin resultados. Probá con otro nombre o acción."
	return s
}

func (a *App) openCommandPalette() {
	a.palette.Open.Set(true)
	st := a.snapshot()
	if st.commandLoading || (st.commandLoaded && st.commandProjectID == st.projectID) {
		return
	}
	a.loadCommandCatalog(st.projectID)
}

// loadCommandCatalog fills the palette's skills/MCP results with the current
// project (or global skills/MCP when there is no project). It is a best-effort
// fetch: the palette always has projects, tasks, plans, runs and actions.
func (a *App) loadCommandCatalog(projectID string) {
	if a.snapshot().commandLoading {
		return
	}
	a.post(func(st *state) {
		st.commandLoading, st.commandErr = true, ""
		st.commandLoaded, st.commandProjectID = false, projectID
		st.commandSkills, st.commandMCPs = nil, nil
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		skills, skillsErr := a.client.Skills(ctx, projectID)
		mcps, mcpsErr := a.client.MCPStatuses(ctx, projectID)
		errText := ""
		if skillsErr != nil {
			errText = skillsErr.Error()
		} else if mcpsErr != nil {
			errText = mcpsErr.Error()
		}
		a.post(func(st *state) {
			st.commandLoading, st.commandLoaded = false, true
			if skillsErr == nil {
				st.commandSkills = skills
			}
			if mcpsErr == nil {
				st.commandMCPs = mcps
			}
			st.commandErr = errText
		})
	}()
}

// commandItems is read inside the palette's effect, so reading a.state.Get()
// makes skills/MCP appear as soon as their fetch finishes, without reopening.
func (a *App) commandItems() []command.Item {
	st := a.state.Get()
	items := make([]command.Item, 0, 12+len(st.projects)+len(st.detail.Tasks)+len(st.detail.Plans)+len(st.runs)+len(st.commandSkills)+len(st.commandMCPs))
	add := func(id, title, detail, keywords string, disabled bool) {
		items = append(items, command.Item{ID: id, Title: title, Detail: detail, Keywords: keywords, Disabled: disabled})
	}

	add("nuevo-proyecto", "Nuevo proyecto", "Elegir una carpeta, analizarla y crear el proyecto", "crear agregar carpeta folder alta", false)
	add("nueva-tarea", "Nueva tarea", "Crear un objetivo en el proyecto actual", "crear objetivo tarea", st.projectID == "")
	add("nuevo-plan", "Nuevo plan", "Crear un carril de pasos en el proyecto actual", "crear carril guía plan", st.projectID == "")
	add("asistente", "Abrir asistente", "Chat global de Nexus + opencode", "chat ia ayuda preguntar", false)
	add("secretos", "Abrir Secretos globales", "Variables cifradas compartidas por proyectos", "secretos variables global", false)
	add("skills", "Abrir Skills", "Catálogo global y de proyectos", "skills find-skills opencode", false)
	add("mcp", "Abrir MCP", "Servidores y config global de opencode", "mcp servidores opencode", false)
	add("telegram", "Abrir Telegram", "Bots globales y alertas por proyecto", "telegram bot alertas", false)
	add("jev", "Abrir Decisiones con Jev", "Jev Ready: OpenRouter, detección y prueba de conexión", "jev ready decisiones openrouter", false)
	add("logs", "Abrir logs", "Diagnóstico de nexusd y opencode", "logs diagnóstico errores journal", false)
	add("ajustes", "Abrir ajustes", "Conexión, daemon, keyring, bandeja y notificaciones", "configuración settings", false)
	add("inicio", "Ir a Inicio", "Proyectos y estado de opencode", "home proyectos", false)
	add("actualizar", "Actualizar datos", "Refrescar la pantalla actual", "refresh recargar", false)
	if st.projectID != "" {
		projectName := st.detail.Project.Name
		if projectName == "" {
			projectName = "proyecto"
		}
		add("permisos-proyecto", "Permisos del proyecto: "+projectName, "Políticas Permitir siempre y revocación", "permisos policies tools proyecto", false)
		add("secretos-proyecto", "Secretos del proyecto: "+projectName, "Variables cifradas de este proyecto", "secretos variables proyecto", false)
		add("skills-proyecto", "Skills del proyecto: "+projectName, "Catálogo global + skills del proyecto", "skills proyecto", false)
		add("alertas-proyecto", "Alertas de Telegram: "+projectName, "Chat, eventos y estado del bot", "telegram alertas proyecto", false)
		add("automatizaciones-proyecto", "Automatizaciones y disparadores: "+projectName, "Rutinas de opencode y triggers de Nexus", "automatizaciones disparadores triggers webhook intervalo", false)
	}

	for _, project := range st.projects {
		add("project:"+project.ID, "Abrir proyecto: "+project.Name, project.Path, "proyecto abrir "+project.Name, false)
	}
	for _, task := range st.detail.Tasks {
		detail := "Tarea · " + task.Status
		if task.PlanID != nil && *task.PlanID != "" {
			detail += " · con plan"
		}
		add("task:"+task.ID, "Tarea: "+task.Title, detail, "tarea objetivo abrir "+task.Title, false)
	}
	for _, plan := range st.detail.Plans {
		add("plan:"+plan.ID, "Plan: "+plan.Name, fmt.Sprintf("%d pasos · ver carril", len(plan.Steps)), "plan carril abrir "+plan.Name, false)
		add("run-plan:"+plan.ID, "Ejecutar plan: "+plan.Name, "Lanzar el carril ahora", "ejecutar correr plan "+plan.Name, len(plan.Steps) == 0)
	}
	for _, run := range st.runs {
		add("run:"+run.ID, "Run: "+run.Title, "Estado: "+run.Status, "run ejecución abrir "+run.Title, false)
	}
	if st.run.ID != "" {
		add("mini-run", "Mini ventana del run", "Seguir "+runTitle(st.run)+" siempre arriba", "mini always on top flotante run", false)
	}
	for _, skill := range st.commandSkills {
		key := skill.Path
		if key == "" {
			key = skill.Name
		}
		detail := "Skill · " + skill.Name
		if skill.Description != "" {
			detail += " · " + truncate(skill.Description, 100)
		}
		add("skill:"+key, "Usar skill: "+skill.Name, detail, "skill opencode "+skill.Name, false)
	}
	for _, mcp := range st.commandMCPs {
		detail := "MCP · " + mcp.Status.Status
		if mcp.Status.Detail != "" {
			detail += " · " + truncate(mcp.Status.Detail, 100)
		}
		add("mcp:"+mcp.Name, "Consultar MCP: "+mcp.Name, detail, "mcp servidor "+mcp.Name, false)
	}
	if st.commandLoading {
		add("command-loading", "Buscando skills y MCP…", "Se agregan a los resultados en cuanto responden", "", true)
	} else if st.commandErr != "" {
		add("command-error", "No pude cargar skills/MCP", st.commandErr, "", true)
	}
	return items
}

func (a *App) runCommand(id string) {
	st := a.snapshot()
	switch {
	case id == "nuevo-proyecto":
		a.openNewProject()
	case id == "nueva-tarea" && st.projectID != "":
		a.openTaskEditor(nil)
	case id == "nuevo-plan" && st.projectID != "":
		a.openPlanEditor(nil)
	case id == "asistente":
		a.openAssistant()
	case id == "secretos":
		a.openGlobalSecrets()
	case id == "skills":
		a.openSkills()
	case id == "mcp":
		a.openMCP()
	case id == "telegram":
		a.openTelegram()
	case id == "jev":
		a.openJev()
	case id == "logs":
		a.openLogs()
	case id == "ajustes":
		a.openSettings()
	case id == "inicio":
		a.loadHome()
	case id == "actualizar":
		a.refresh()
	case id == "permisos-proyecto" && st.projectID != "":
		a.openProjectPermissions(st.projectID, st.detail.Project.Name)
	case id == "secretos-proyecto" && st.projectID != "":
		a.openProjectSecrets(st.projectID, st.detail.Project.Name)
	case id == "skills-proyecto" && st.projectID != "":
		a.openProjectSkills(st.projectID)
	case id == "alertas-proyecto" && st.projectID != "":
		a.openProjectTelegram(st.projectID, st.detail.Project.Name)
	case id == "automatizaciones-proyecto" && st.projectID != "":
		a.openAutomations(st.projectID, st.detail.Project.Name)
	case strings.HasPrefix(id, "project:"):
		a.openProject(strings.TrimPrefix(id, "project:"))
	case strings.HasPrefix(id, "task:"):
		taskID := strings.TrimPrefix(id, "task:")
		for _, task := range st.detail.Tasks {
			if task.ID == taskID {
				task := task
				a.openTaskEditor(&task)
				return
			}
		}
	case strings.HasPrefix(id, "plan:"):
		a.openPlan(strings.TrimPrefix(id, "plan:"))
	case strings.HasPrefix(id, "run-plan:"):
		a.runPlan(strings.TrimPrefix(id, "run-plan:"), "")
	case id == "mini-run" && st.run.ID != "":
		a.openMiniRun(st.run.ID)
	case strings.HasPrefix(id, "run:"):
		a.openRun(strings.TrimPrefix(id, "run:"))
	case strings.HasPrefix(id, "skill:"):
		key := strings.TrimPrefix(id, "skill:")
		for _, skill := range st.commandSkills {
			if skill.Path == key || skill.Name == key {
				a.assistantDraft.Set(fmt.Sprintf("Quiero usar la skill %q. Revisá si sirve para este proyecto y decime cómo aplicarla en el trabajo actual.", skill.Name))
				a.openAssistant()
				return
			}
		}
	case strings.HasPrefix(id, "mcp:"):
		name := strings.TrimPrefix(id, "mcp:")
		a.assistantDraft.Set(fmt.Sprintf("Revisá el MCP %q: estado, para qué sirve y si conviene usarlo en este proyecto.", name))
		a.openAssistant()
	}
}
