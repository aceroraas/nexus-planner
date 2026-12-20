package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"nexus/desktop/internal/nexusapi"
)

// Enlaces nexus:// (P1 entrega 3). El registro del handler ya lo hacen el
// instalador de Windows, la entrada .desktop de Linux y, en cada arranque,
// mygo RegisterURLScheme desde main (así el portable también queda
// registrado para el usuario). MyGo entrega el enlace por OnOpenURL: el de
// lanzamiento y, con RequestSingleInstanceLock, los de instancias
// posteriores a la instancia que ya está abierta. Acá vive el parseo y la
// navegación; nada de esto toca ui.Current: se navega con post()/loaders
// como el resto.
//
// Formas canónicas (docs/desktop/README.md#enlaces-nexus):
//
//	nexus://projects/<id>            proyecto
//	nexus://projects/<id>/permisos   permisos guardados del proyecto
//	nexus://plans/<id>               plan (carril)
//	nexus://tasks/<id>               tarea (su editor, en su proyecto)
//	nexus://runs/<id>                run (aprobaciones y permisos ahí)
//	nexus://assistant                asistente global
//	nexus://settings                 ajustes
//	nexus://home  (o nexus://)       inicio
//
// Se aceptan alias en español (proyectos/planes/tareas/asistente/ajustes/
// inicio) porque la UI habla español; lo que la app genera y copia es
// siempre la forma canónica. Un enlace inválido o que apunta a algo que
// no existe muestra un error claro y no navega ni rompe nada.

type linkKind int

const (
	linkHome linkKind = iota
	linkProject
	linkPlan
	linkTask
	linkRun
	linkAssistant
	linkSettings
)

type deepLink struct {
	Kind linkKind
	ID   string // vacío en home/asistente/ajustes
	Sub  string // "permisos" en proyectos; vacío en el resto
}

// String renders the canonical nexus:// form (la que se copia y documenta).
func (l deepLink) String() string {
	switch l.Kind {
	case linkProject:
		if l.Sub != "" {
			return "nexus://projects/" + l.ID + "/" + l.Sub
		}
		return "nexus://projects/" + l.ID
	case linkPlan:
		return "nexus://plans/" + l.ID
	case linkTask:
		return "nexus://tasks/" + l.ID
	case linkRun:
		return "nexus://runs/" + l.ID
	case linkAssistant:
		return "nexus://assistant"
	case linkSettings:
		return "nexus://settings"
	default:
		return "nexus://home"
	}
}

func (l deepLink) label() string {
	switch l.Kind {
	case linkProject:
		if l.Sub == "permisos" {
			return "los permisos del proyecto"
		}
		return "el proyecto"
	case linkPlan:
		return "el plan"
	case linkTask:
		return "la tarea"
	case linkRun:
		return "el run"
	case linkAssistant:
		return "el asistente"
	case linkSettings:
		return "los ajustes"
	default:
		return "el inicio"
	}
}

const deepLinkForms = "nexus://projects/<id>, nexus://projects/<id>/permisos, " +
	"nexus://plans/<id>, nexus://tasks/<id>, nexus://runs/<id>, " +
	"nexus://assistant, nexus://settings o nexus://home"

// parseDeepLink validates one nexus:// URL. IDs are opaque daemon IDs:
// se acepta el juego seguro de un segmento de URL y se rechaza todo lo
// demás (espacios, barras, credenciales, puerto, query) en vez de
// adivinar qué quiso decir el enlace.
func parseDeepLink(raw string) (deepLink, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return deepLink{}, errors.New("enlace vacío")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return deepLink{}, fmt.Errorf("enlace ilegible: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "nexus") {
		return deepLink{}, fmt.Errorf("esquema %q no es nexus://", u.Scheme)
	}
	if u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return deepLink{}, errors.New("el enlace trae credenciales, puerto, query o fragmento, y nexus:// no usa eso")
	}
	// Host es la primera palabra (projects, runs, …); el path trae el ID
	// y, en proyectos, la subpantalla. nexus:///projects/<id> (sin host)
	// también vale: algunos lanzadores lo normalizan así.
	segments := []string{}
	if u.Host != "" {
		segments = append(segments, strings.ToLower(u.Host))
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "" {
			continue // barra final o doble barra no cambian el destino
		}
		decoded, err := url.PathUnescape(seg)
		if err != nil {
			return deepLink{}, fmt.Errorf("segmento ilegible en el enlace: %q", seg)
		}
		segments = append(segments, decoded)
	}
	if len(segments) == 0 {
		return deepLink{Kind: linkHome}, nil
	}
	head := strings.ToLower(segments[0])
	rest := segments[1:]
	switch head {
	case "home", "inicio":
		if len(rest) != 0 {
			return deepLink{}, fmt.Errorf("nexus://home no lleva ID ni subruta")
		}
		return deepLink{Kind: linkHome}, nil
	case "assistant", "asistente":
		if len(rest) != 0 {
			return deepLink{}, fmt.Errorf("nexus://assistant no lleva ID ni subruta")
		}
		return deepLink{Kind: linkAssistant}, nil
	case "settings", "ajustes":
		if len(rest) != 0 {
			return deepLink{}, fmt.Errorf("nexus://settings no lleva ID ni subruta")
		}
		return deepLink{Kind: linkSettings}, nil
	case "projects", "proyectos":
		if len(rest) == 1 {
			if err := validLinkID(rest[0]); err != nil {
				return deepLink{}, err
			}
			return deepLink{Kind: linkProject, ID: rest[0]}, nil
		}
		if len(rest) == 2 {
			if err := validLinkID(rest[0]); err != nil {
				return deepLink{}, err
			}
			sub := strings.ToLower(rest[1])
			if sub != "permisos" && sub != "permissions" {
				return deepLink{}, fmt.Errorf("subruta de proyecto %q no existe (vale /permisos)", rest[1])
			}
			return deepLink{Kind: linkProject, ID: rest[0], Sub: "permisos"}, nil
		}
		return deepLink{}, errors.New("falta el ID del proyecto")
	case "plans", "planes":
		return singleIDLink(linkPlan, "plan", rest)
	case "tasks", "tareas":
		return singleIDLink(linkTask, "tarea", rest)
	case "runs":
		return singleIDLink(linkRun, "run", rest)
	default:
		return deepLink{}, fmt.Errorf("destino %q no existe en nexus://", segments[0])
	}
}

func singleIDLink(kind linkKind, what string, rest []string) (deepLink, error) {
	if len(rest) == 0 {
		return deepLink{}, fmt.Errorf("falta el ID del %s", what)
	}
	if len(rest) > 1 {
		return deepLink{}, fmt.Errorf("el enlace de %s lleva solo el ID, sin subruta", what)
	}
	if err := validLinkID(rest[0]); err != nil {
		return deepLink{}, err
	}
	return deepLink{Kind: kind, ID: rest[0]}, nil
}

func validLinkID(id string) error {
	if id == "" {
		return errors.New("falta el ID en el enlace")
	}
	if len(id) > 128 {
		return errors.New("el ID del enlace es demasiado largo")
	}
	for _, r := range id {
		safe := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '-' || r == '_' || r == '.' || r == '~'
		if !safe {
			return fmt.Errorf("el ID %q trae caracteres que un ID de Nexus no tiene", id)
		}
	}
	if id == "." || id == ".." {
		return fmt.Errorf("el ID %q no es válido", id)
	}
	return nil
}

// HandleOpenURL is the entry point main wires to mygo OnOpenURL. It shows
// the window and navigates; before the window exists (enlace de
// lanzamiento) the link waits and Start applies it, so opening the app
// from a link lands on the exact screen instead of Inicio.
func (a *App) HandleOpenURL(raw string) {
	link, err := parseDeepLink(raw)
	a.mu.Lock()
	started := a.started
	show := a.hooks.showWindow
	if err == nil && !started {
		a.pendingLink = &link
	}
	a.mu.Unlock()
	if show != nil {
		show()
	}
	if err != nil {
		a.post(func(st *state) {
			st.err = "Enlace nexus:// inválido: " + err.Error() + ". Formas válidas: " + deepLinkForms + "."
			st.notice = ""
		})
		return
	}
	if !started {
		return // Start lo aplica apenas la ventana existe
	}
	a.openDeepLink(link)
}

// HandleSecondInstance forwards nexus:// args from a later launch. MyGo's
// OnSecondInstance gives the command line; OnOpenURL alone only sees the
// first launch.
func (a *App) HandleSecondInstance(args []string) {
	for _, arg := range args {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(arg)), "nexus://") {
			a.HandleOpenURL(arg)
		}
	}
}

// takePendingLink returns and clears the launch link, if any (Start).
func (a *App) takePendingLink() *deepLink {
	a.mu.Lock()
	defer a.mu.Unlock()
	link := a.pendingLink
	a.pendingLink = nil
	return link
}

// openDeepLink resolves the target against the API first: if it does not
// exist (404) the person stays where they were with a clear message,
// instead of landing on a broken screen. Connection errors say so too.
func (a *App) openDeepLink(link deepLink) {
	switch link.Kind {
	case linkHome:
		a.loadHome()
		return
	case linkAssistant:
		a.openAssistant()
		return
	case linkSettings:
		a.openSettings()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		fail := func(err error) {
			a.post(func(st *state) {
				st.err = deepLinkError(link, err)
				st.notice = ""
			})
		}
		switch link.Kind {
		case linkProject:
			detail, err := a.client.Project(ctx, link.ID)
			if err != nil {
				fail(err)
				return
			}
			if link.Sub == "permisos" {
				a.post(func(st *state) { st.projectID = link.ID })
				a.openProjectPermissions(link.ID, detail.Project.Name)
			} else {
				a.openProject(link.ID)
			}
		case linkPlan:
			plan, err := a.client.Plan(ctx, link.ID)
			if err != nil {
				fail(err)
				return
			}
			a.post(func(st *state) { st.projectID = plan.ProjectID })
			a.openPlan(link.ID)
		case linkRun:
			run, err := a.client.Run(ctx, link.ID)
			if err != nil {
				fail(err)
				return
			}
			// El run no trae project_id: se resuelve por su plan para
			// que «← Proyecto» vuelva al proyecto correcto.
			if run.PlanID != "" {
				if plan, err := a.client.Plan(ctx, run.PlanID); err == nil {
					a.post(func(st *state) { st.projectID = plan.ProjectID })
				}
			}
			a.openRun(link.ID)
		case linkTask:
			detail, task, err := a.findTask(ctx, link.ID)
			if err != nil {
				fail(err)
				return
			}
			// La única pantalla de tarea es su editor: se abre ahí, en
			// su proyecto, sin guardar nada hasta que la persona guarde.
			// El draft crea señales; se construye en el hilo de UI para no
			// competir con otros Signal.Set fuera del post.
			a.post(func(st *state) {
				draft := newTaskDraft(detail.Project.ID, &task)
				st.projectID = detail.Project.ID
				st.detail = detail
				st.screen, st.loading, st.err = screenTaskEditor, false, ""
				st.taskDraft, st.planDraft = draft, nil
				st.confirmDelete, st.confirmDiscard = false, false
				st.notice = "Tarea «" + task.Title + "» del proyecto " + detail.Project.Name + " (desde un enlace nexus://)."
			})
			a.loadCatalog(detail.Project.ID)
		}
	}()
}

// findTask locates a task across projects: the API has no GET /tasks/{id},
// so it walks projects and their detail (bounded, local, solo al abrir un
// enlace de tarea).
func (a *App) findTask(ctx context.Context, taskID string) (nexusapi.ProjectDetail, nexusapi.Task, error) {
	projects, err := a.client.Projects(ctx)
	if err != nil {
		return nexusapi.ProjectDetail{}, nexusapi.Task{}, err
	}
	for _, project := range projects {
		detail, err := a.client.Project(ctx, project.ID)
		if err != nil {
			continue // un proyecto roto no esconde la tarea de otro
		}
		for _, task := range detail.Tasks {
			if task.ID == taskID {
				return detail, task, nil
			}
		}
	}
	return nexusapi.ProjectDetail{}, nexusapi.Task{},
		&nexusapi.APIError{Status: 404, Detail: "tarea " + taskID}
}

func deepLinkError(link deepLink, err error) string {
	var apiErr *nexusapi.APIError
	if errors.As(err, &apiErr) && apiErr.Status == 404 {
		return "El enlace " + link.String() + " apunta a " + link.label() +
			" «" + link.ID + "», que no existe en nexusd (pudo haberse borrado). No navegué a ningún lado."
	}
	return "No pude abrir el enlace " + link.String() + ": " + err.Error()
}

// copyDeepLink copies the canonical link of the current screen so it can
// be pasted in Telegram, notas o un script (xdg-open nexus://…).
func (a *App) copyDeepLink(link deepLink) {
	text := link.String()
	go func() {
		if err := a.copyText(text); err != nil {
			a.post(func(st *state) { st.err = "No pude copiar el enlace: " + err.Error() })
			return
		}
		a.post(func(st *state) { st.notice, st.err = "Enlace copiado: "+text, "" })
	}()
}
