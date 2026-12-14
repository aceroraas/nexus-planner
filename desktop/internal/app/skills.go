package app

import (
	"sort"
	"strconv"
	"strings"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo/ui"
)

// Skills (P1, paridad con /skills en la web). La API es de solo lectura:
// GET /api/skills devuelve el catálogo global y, con project_id, suma las
// del proyecto. Crear/editar sigue siendo trabajo del asistente (que busca
// antes de crear para no duplicar, con find-skills si está), igual que en
// la web: acá se lista, se busca, se ve el detalle y se salta al asistente
// con el pedido armado, sin duplicar esa lógica.

func (a *App) openSkills() {
	a.skillsSearch.Set("")
	a.skillsScope.Set("")
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenSkills, false, "", ""
		st.skillsProjectID, st.skillsProjectPath = "", ""
		st.skills = nil
		st.selectedSkillID = ""
	})
	a.loadSkillsFor("")
}

func (a *App) openProjectSkills(projectID string) {
	a.skillsSearch.Set("")
	a.skillsScope.Set(projectID)
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenSkills, false, "", ""
		st.skillsProjectID = projectID
		st.skillsProjectPath = projectPathOf(st.projects, projectID)
		if st.detail.Project.ID == projectID {
			st.skillsProjectPath = st.detail.Project.Path
		}
		st.skills = nil
		st.selectedSkillID = ""
	})
	a.loadSkillsFor(projectID)
}

func projectPathOf(projects []nexusapi.Project, id string) string {
	for _, project := range projects {
		if project.ID == id {
			return project.Path
		}
	}
	return ""
}

func projectNameOf(projects []nexusapi.Project, id string) string {
	for _, project := range projects {
		if project.ID == id {
			return project.Name
		}
	}
	return ""
}

// loadSkills fetches the catalog for the chosen scope. Without opencode
// the daemon answers 503: the screen says so and offers retry, it does not
// pretend the catalog is empty.
func (a *App) loadSkills() { a.loadSkillsFor(a.snapshot().skillsProjectID) }

// loadSkillsFor takes the scope explicitly for the same reason as
// loadSecretsFor: the posted navigation may not be applied yet.
func (a *App) loadSkillsFor(projectID string) {
	a.post(func(st *state) { st.configLoading, st.err = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		items, err := a.client.Skills(ctx, projectID)
		// The scope select needs project names/paths; refresh them when
		// the screen was opened without going through Inicio.
		var projects []nexusapi.Project
		if err == nil && len(a.snapshot().projects) == 0 {
			projects, _ = a.client.Projects(ctx)
		}
		a.post(func(st *state) {
			if st.screen != screenSkills || st.skillsProjectID != projectID {
				return
			}
			st.configLoading = false
			if err != nil {
				st.err = "No pude cargar las skills: " + err.Error()
				return
			}
			sort.Slice(items, func(i, j int) bool {
				return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
			})
			st.connected, st.skills, st.err = true, items, ""
			if len(projects) > 0 {
				st.projects = projects
			}
			if st.skillsProjectPath == "" && projectID != "" {
				st.skillsProjectPath = projectPathOf(st.projects, projectID)
			}
		})
	}()
}

// skillScopeLabel is the global/proyecto badge, with the web rule: a skill
// whose path lives under the project folder is the project's; anything
// else is global. In the global catalog everything is global by definition.
func skillScopeLabel(skill nexusapi.Skill, projectPath string) string {
	if projectPath != "" && strings.HasPrefix(skill.Path, projectPath) {
		return "proyecto"
	}
	return "global"
}

func filterSkills(skills []nexusapi.Skill, query string) []nexusapi.Skill {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return skills
	}
	out := make([]nexusapi.Skill, 0, len(skills))
	for _, skill := range skills {
		haystack := strings.ToLower(skill.Name + " " + skill.ID + " " + skill.Description + " " + skill.Path)
		if strings.Contains(haystack, query) {
			out = append(out, skill)
		}
	}
	return out
}

// askAssistantForSkill jumps to the global assistant with the request
// already written, like the web's "Agregar con IA" / "Buscar con IA". It
// does not send anything: the person reviews and sends.
func (a *App) askAssistantForSkill(prompt string) {
	a.assistantDraft.Set(prompt)
	a.openAssistant()
	a.post(func(st *state) {
		st.notice = "Pedido listo en el asistente: revisalo y tocá Enviar mensaje."
	})
}

func (a *App) skillsView(st state) {
	projectName := projectNameOf(st.projects, st.skillsProjectID)
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Inicio").OnClick(func() { a.loadHome() })
			ui.Text("Skills").Style(head)
			if st.skillsProjectID != "" && projectName != "" {
				ui.Badge(projectName)
			}
			ui.Spacer()
			ui.Button("Refrescar skills").Disabled(st.configLoading).
				OnClick(func() { a.loadSkills() })
		})
		ui.Text("Catálogo de opencode: skills globales y, si elegís un proyecto, también las suyas. La API es de solo lectura; agregar o actualizar lo hace el asistente buscando antes para no duplicar.").Style(muted)

		ui.Text("Alcance").Style(body)
		options := []string{""}
		names := map[string]string{"": "Global"}
		for _, project := range st.projects {
			options = append(options, project.ID)
			names[project.ID] = project.Name
		}
		if current := a.skillsScope.Peek(); current != "" {
			if _, ok := names[current]; !ok {
				options = append(options, current)
				names[current] = "Proyecto actual"
			}
		}
		ui.SelectNamed(a.skillsScope, options, func(value string) string {
			if label, ok := names[value]; ok {
				return label
			}
			return value
		}).OnChange(func() {
			projectID := a.skillsScope.Peek()
			a.post(func(st *state) {
				st.skillsProjectID = projectID
				st.skillsProjectPath = projectPathOf(st.projects, projectID)
				st.selectedSkillID = ""
			})
			a.loadSkillsFor(projectID)
		})

		ui.Text("Buscar").Style(body)
		ui.TextInput(a.skillsSearch).Placeholder("nombre, descripción o path").Label("Buscar skill")

		ui.Row().Style(rowGap).Children(func() {
			ui.Button("Agregar skill con el asistente").OnClick(func() {
				where := ""
				if projectName != "" {
					where = " en el proyecto " + projectName
				}
				a.askAssistantForSkill("Quiero agregar o actualizar una skill" + where + ". Antes de crearla, buscá en las skills existentes y usá la skill find-skills si está disponible para no duplicar. Preguntame nombre, descripción, instrucciones y en qué proyecto va; si ya existe, proponé update_skill.")
			})
			ui.Button("Buscar skill con el asistente").OnClick(func() {
				what := strings.TrimSpace(a.skillsSearch.Peek())
				if what == "" {
					what = "lo que necesito"
				}
				a.askAssistantForSkill("Buscá en las skills existentes (globales y de proyectos) una que sirva para: " + what + ". Usá find-skills si está disponible. Decime nombre, path y descripción; no dupliques.")
			})
		})

		if st.configLoading && len(st.skills) == 0 {
			ui.Text("Consultando skills…").Style(muted)
			return
		}
		if st.err != "" && len(st.skills) == 0 {
			ui.Column().Style(card).Children(func() {
				ui.Text("No se pudo consultar el catálogo de skills. Si opencode no está disponible, Nexus no puede listarlas.").Style(body)
				ui.Button("Reintentar").OnClick(func() { a.loadSkills() })
			})
			return
		}
		a.skillListView(st)
	})
}

func (a *App) skillListView(st state) {
	ui.Dynamic(func() {
		shown := filterSkills(st.skills, a.skillsSearch.Get())
		ui.Text(skillCountLine(len(shown), len(st.skills))).Style(small)
		if len(shown) == 0 {
			if len(st.skills) == 0 {
				ui.Text("No hay skills en este alcance todavía. Pedile al asistente que agregue una: busca antes de crear para no duplicar.").Style(body)
			} else {
				ui.Text("Ninguna skill coincide con la búsqueda. Probá otro término o pedile al asistente que busque con find-skills.").Style(body)
			}
			return
		}
		for _, skill := range shown {
			skill := skill
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					name := skill.Name
					if name == "" {
						name = skill.ID
					}
					ui.Text(name).Style(body)
					ui.Badge(skillScopeLabel(skill, st.skillsProjectPath))
					ui.Spacer()
					label := "Ver detalle de " + name
					if st.selectedSkillID == skill.ID {
						label = "Ocultar detalle de " + name
					}
					ui.Button(label).OnClick(func() {
						a.post(func(st *state) {
							if st.selectedSkillID == skill.ID {
								st.selectedSkillID = ""
							} else {
								st.selectedSkillID = skill.ID
							}
						})
					})
				})
				if skill.Description != "" {
					ui.Text(truncate(skill.Description, 300)).Style(muted)
				} else {
					ui.Text("Sin descripción.").Style(muted)
				}
				if st.selectedSkillID == skill.ID {
					ui.Text("ID: " + skill.ID).Style(small)
					if skill.Path != "" {
						ui.Text("Path: " + skill.Path).Style(small)
					}
					if skill.Description != "" {
						ui.Text(skill.Description).Style(body)
					}
					ui.Text("Para editarla, pedíselo al asistente: la API de skills es de solo lectura y el asistente actualiza sin duplicar.").Style(small)
				}
			})
		}
	})
}

func skillCountLine(shown, total int) string {
	if shown == total {
		if total == 1 {
			return "1 skill"
		}
		return strconv.Itoa(total) + " skills"
	}
	return strconv.Itoa(shown) + " de " + strconv.Itoa(total) + " skills"
}
