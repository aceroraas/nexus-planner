// Package app holds the native client's state and screens: Inicio, Proyecto,
// Plan, Run, Nuevo proyecto, the task/plan editors, the global assistant,
// Ajustes (connection, daemon start, keyring) and the P1 configuration
// screens (secretos globales y de proyecto, skills, MCP global, Telegram
// global, alertas y canales legacy por proyecto, automatizaciones de
// opencode, disparadores de Nexus y permisos por proyecto), deep links
// nexus://, plus tray
// and notifications, over the nexusd API. The daemon stays the source of
// truth; this package only renders what the API returns and sends actions.
package app

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

type screen int

const (
	screenHome screen = iota
	screenProject
	screenPlan
	screenRun
	screenNewProject
	screenTaskEditor
	screenPlanEditor
	screenAssistant
	screenSettings
	screenSecrets // globales, o de proyecto si secretsProjectID != ""
	screenSkills
	screenMCP
	screenTelegram        // bots globales
	screenProjectTelegram // alertas del proyecto + canales legacy
	screenAutomations     // automatizaciones de opencode + disparadores
	screenPermissions     // permisos guardados de un proyecto
)

type state struct {
	screen  screen
	loading bool
	busy    bool // an action (run/cancel/retry/approve) is in flight
	err     string
	notice  string

	connected bool
	health    nexusapi.Health
	opencode  nexusapi.OpenCodeStatus
	projects  []nexusapi.Project

	projectID string
	detail    nexusapi.ProjectDetail
	runs      []nexusapi.Run

	plan nexusapi.Plan
	run  nexusapi.Run

	// Editores de tarea/plan: borrador en edición y catálogo compartido.
	catalog        catalog
	taskDraft      *taskDraft
	planDraft      *planDraft
	confirmDelete  bool
	confirmDiscard bool

	// Asistente global.
	assistantMessages []nexusapi.AssistantMessage
	assistantJob      nexusapi.AssistantJob
	assistantPerms    []nexusapi.PermissionRequest
	confirmClear      bool

	// Ajustes: diagnóstico de conexión/daemon/opencode/keyring.
	settingsDiag string
	daemonBusy   bool // starting nexusd from Ajustes/Inicio

	// P1 configuración: secretos, skills y MCP. configLoading es propio
	// (no st.loading) para que buscar/filtrar no desmonte la pantalla y
	// para mostrar resultados parciales, como en la web.
	configLoading      bool
	secrets            []nexusapi.SecretMeta
	secretsProjectID   string // "" = secretos globales
	secretsProjectName string
	confirmSecretID    string // secreto esperando confirmación de borrado
	confirmSecretName  string
	skills             []nexusapi.Skill
	skillsProjectID    string // "" = catálogo global
	skillsProjectPath  string // para el badge global/proyecto
	selectedSkillID    string
	mcpConfigs         []nexusapi.MCPConfig
	mcpStatuses        []nexusapi.MCPStatus
	mcpStatusErr       string // estado runtime caído, config igual visible
	mcpDraft           *mcpDraft
	confirmMCPName     string // MCP esperando confirmación de borrado

	// P1 entrega 2: Telegram global, alertas/legacy por proyecto,
	// automatizaciones y disparadores. Las secciones de una pantalla
	// cargan y fallan por separado (automatizaciones caídas no esconden
	// los disparadores, legacy caído no esconde las alertas).
	telegramChannels     []nexusapi.TelegramChannel
	telegramDraft        *telegramDraft
	confirmTelegramID    string
	confirmTelegramName  string
	alertsProjectID      string
	alertsProjectName    string
	alertsDraft          *alertsDraft
	alertsSaved          nexusapi.ProjectTelegram // último cargado/guardado, para el dirty
	alertsLoaded         bool
	alertsBotErr         string // no se pudo leer el bot global para el estado
	legacyChannels       []nexusapi.LegacyChannel
	legacyErr            string
	confirmLegacyID      string
	autoProjectID        string
	autoProjectName      string
	automations          []nexusapi.Automation
	automationsAvailable bool
	automationsDetail    string // detalle del daemon si available es false
	automationsErr       string
	automationsLoading   bool
	triggers             []nexusapi.Trigger
	triggersErr          string
	triggersLoading      bool
	confirmTriggerID     string
	confirmTriggerName   string

	// P1 entrega 3: permisos guardados del proyecto y pedidos pendientes
	// del run en pantalla.
	permProjectID       string
	permProjectName     string
	toolPolicies        []nexusapi.ToolPolicy
	confirmRevokeAction string
	runPerms            []nexusapi.PermissionRequest
	runPermsErr         string

	// Command palette: skills/MCP del proyecto actual, cargados al abrirla.
	commandSkills    []nexusapi.Skill
	commandMCPs      []nexusapi.MCPStatus
	commandProjectID string
	commandLoaded    bool
	commandLoading   bool
	commandErr       string

	// Vigilancia de carpetas por proyecto.
	watchedProjects    map[string]bool
	projectChanges     map[string]bool
	projectWatchErrors map[string]string
	projectBrief       *nexusapi.ProjectBrief
	projectBriefID     string
	projectBriefLoad   bool

	// Nuevo proyecto wizard.
	newPath      string
	analyzing    bool
	brief        nexusapi.ProjectBrief
	briefReady   bool
	existingID   string // set when the chosen folder already is a project
	existingName string
}

type App struct {
	client *nexusapi.Client
	state  *ui.Signal[state]

	// Editable wizard fields live in their own signals so typing does not
	// rebuild the whole screen state.
	newName        *ui.Signal[string]
	newBrief       *ui.Signal[string]
	assistantDraft *ui.Signal[string]

	// P1 configuración: campos de formulario y búsqueda, señales propias
	// como el resto. secretValue vive solo acá hasta guardar; nunca se
	// renderiza, se loguea ni queda en el estado de pantalla.
	secretName    *ui.Signal[string]
	secretValue   *ui.Signal[string]
	secretsSearch *ui.Signal[string]
	skillsSearch  *ui.Signal[string]
	skillsScope   *ui.Signal[string] // projectID, "" = global

	// P1 entrega 2: formulario de disparador nuevo. El token del bot vive
	// en telegramDraft (señal enmascarada), nunca en el estado de pantalla.
	triggerName   *ui.Signal[string]
	triggerKind   *ui.Signal[string] // "interval" | "webhook"
	triggerTarget *ui.Signal[string] // "plan:<id>" | "task:<id>" | ""
	triggerEvery  *ui.Signal[string] // segundos, como texto para el select

	// palette is the command palette (Ctrl+K): pure UI over state + HTTP.
	palette *command.State
	// Mini ventana always-on-top para seguir un run mientras se trabaja en
	// otra app. Tiene su propio poller y su propia señal.
	miniMu     sync.Mutex
	miniWindow *mygo.Window
	miniCancel context.CancelFunc
	miniRunID  string
	miniState  *ui.Signal[miniRunState]
	showMain   func()
	// Folder watchers: one per opted-in project, keyed by project ID.
	watchMu sync.Mutex
	watches map[string]*projectWatch
	// pickFolder shows the native directory dialog; tests replace it.
	pickFolder func() (string, error)
	// pickFile shows the native file dialog (nexusd binary); tests replace it.
	pickFile func() (string, error)
	// copyText copies to the system clipboard (webhook URLs); tests replace it.
	copyText func(string) error

	// Ajustes/arranque: persisted non-secret settings, keyring, daemon
	// manager. settingsMu guards settings/password/source across goroutines;
	// the password value itself is never rendered or persisted to disk.
	settingsMu     sync.Mutex
	settings       Settings
	password       string
	passwordSource passwordSource
	firstRun       bool
	bootDiagnostic string
	store          settingsStore
	keyring        keyring
	daemon         *daemonManager
	resourcesDir   string // mygo PathResources when main provides it
	autoStartTried bool

	// Settings form fields, own signals like the wizard's.
	setURL         *ui.Signal[string]
	setUser        *ui.Signal[string]
	setPassword    *ui.Signal[string]
	setNexusdPath  *ui.Signal[string]
	setDataDir     *ui.Signal[string]
	setTray        *ui.Signal[bool]
	setNotify      *ui.Signal[bool]
	setAutoDaemon  *ui.Signal[bool]
	setOpenAtLogin *ui.Signal[bool]

	mu          sync.Mutex
	stateMu     sync.Mutex // guards state signal Peek/Set across goroutines
	ctx         *ui.Context
	polling     bool
	startOnce   sync.Once
	started     bool      // View/Start ya corrió: los nexus:// navegan directo
	pendingLink *deepLink // enlace de lanzamiento esperando la ventana

	// Bandeja/notificaciones: hooks nativos, detector de eventos y estado
	// de bandeja. detector solo lo toca la goroutine del watcher.
	hooks         platformHooks
	detector      *eventDetector
	detectorMu    sync.Mutex // observe/reset across watcher and Ajustes
	tray          *mygo.Tray
	trayState     trayStatus
	traySig       string
	presenceID    string
	pollInterval  time.Duration // tests lo acortan; 0 = 3s
	watchInterval time.Duration // tests lo acortan; 0 = 10s
}

var (
	page    = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Gap(14))
	title   = s.Of(s.FontSize(26), s.FontWeight(s.Bold))
	head    = s.Of(s.FontSize(17), s.FontWeight(s.Bold))
	body    = s.Of(s.FontSize(14))
	muted   = s.Of(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
	small   = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	card    = s.Of(s.Padding(14), s.Gap(6), s.Radius(12), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Surface))
	rowGap  = s.Of(s.Gap(10), s.Align(s.Center))
	section = s.Of(s.Gap(8))
)

// New builds the app with in-memory settings derived from the client: no
// disk, no keyring. Tests use it; main uses NewRealBootstrap.
func New(client *nexusapi.Client) *App {
	st := defaultSettings()
	if client.BaseURL() != "" {
		st.URL = client.BaseURL()
	}
	if client.Username() != "" {
		st.Username = client.Username()
	}
	return newConfiguredApp(client, &memorySettingsStore{st: st}, nil, Bootstrap{
		Settings: st, PasswordSource: passwordNone,
	})
}

func newConfiguredApp(client *nexusapi.Client, store settingsStore, kr keyring, boot Bootstrap) *App {
	a := &App{
		client:         client,
		settings:       boot.Settings,
		password:       boot.Password,
		passwordSource: boot.PasswordSource,
		firstRun:       boot.FirstRun,
		bootDiagnostic: boot.Diagnostic,
		store:          store,
		keyring:        kr,
		newName:        ui.NewSignal(""),
		newBrief:       ui.NewSignal(""),
		assistantDraft: ui.NewSignal(""),
		secretName:     ui.NewSignal(""),
		secretValue:    ui.NewSignal(""),
		secretsSearch:  ui.NewSignal(""),
		skillsSearch:   ui.NewSignal(""),
		skillsScope:    ui.NewSignal(""),
		triggerName:    ui.NewSignal(""),
		triggerKind:    ui.NewSignal("interval"),
		triggerTarget:  ui.NewSignal(""),
		triggerEvery:   ui.NewSignal("3600"),

		palette:        newCommandPalette(),
		miniState:      ui.NewSignalFunc(miniRunState{}, miniRunStateEqual),
		setURL:         ui.NewSignal(boot.Settings.URL),
		setUser:        ui.NewSignal(boot.Settings.Username),
		setPassword:    ui.NewSignal(""),
		setNexusdPath:  ui.NewSignal(boot.Settings.NexusdPath),
		setDataDir:     ui.NewSignal(boot.Settings.DataDir),
		setTray:        ui.NewSignal(boot.Settings.TrayEnabled),
		setNotify:      ui.NewSignal(boot.Settings.NotificationsEnabled),
		setAutoDaemon:  ui.NewSignal(boot.Settings.AutoStartDaemon),
		setOpenAtLogin: ui.NewSignal(false),
		detector:       newEventDetector(),
		presenceID:     fmt.Sprintf("nexus-desktop-%d", time.Now().UnixNano()),
		state: ui.NewSignalFunc(state{screen: screenHome, loading: true, watchedProjects: cloneWatchedProjects(boot.Settings.WatchedProjects)},
			func(a, b state) bool { return false }),
		pickFolder: func() (string, error) {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:       "Elegir carpeta",
				ButtonLabel: "Elegir carpeta",
				Directory:   true,
			})
			if err != nil || len(paths) == 0 {
				return "", err // empty path with nil error means canceled
			}
			return paths[0], nil
		},
		pickFile: func() (string, error) {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:       "Elegir el binario nexusd",
				ButtonLabel: "Elegir nexusd",
			})
			if err != nil || len(paths) == 0 {
				return "", err
			}
			return paths[0], nil
		},
		copyText: func(text string) error {
			// Concealed: una URL de webhook lleva un token secreto y no
			// debe quedar en el historial del portapapeles.
			return mygo.Clipboard.Write(transfer.TextData(text),
				mygo.ClipboardOptions{Concealed: true})
		},
	}
	a.daemon = newDaemonManager(probeClient(client))
	return a
}

// SetResourcesDir lets main pass mygo.App.Path(mygo.PathResources) so the
// daemon search finds a nexusd shipped beside the app.
func (a *App) SetResourcesDir(dir string) {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	a.resourcesDir = dir
}

func (a *App) currentSettings() Settings {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	return a.settings
}

func (a *App) currentPassword() (string, passwordSource) {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	return a.password, a.passwordSource
}

// Start loads Inicio and begins the run poller. It must run while the window
// context exists, so View calls it; sync.Once keeps it safe if View runs again.
func (a *App) Start() {
	a.startOnce.Do(func() {
		a.captureContext()
		a.mu.Lock()
		a.started = true
		a.mu.Unlock()
		a.loadHome()
		if link := a.takePendingLink(); link != nil {
			// Lanzada desde un nexus://: aterriza en la pantalla exacta,
			// no en Inicio.
			a.openDeepLink(*link)
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if !a.polling {
			a.polling = true
			go a.pollLoop()
			go a.watchLoop()
		}
	})
}

func (a *App) captureContext() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx == nil {
		a.ctx = ui.Current()
	}
}

// post applies a state change on the UI thread, as MyGo requires.
func (a *App) post(fn func(*state)) {
	apply := func() {
		a.stateMu.Lock()
		defer a.stateMu.Unlock()
		st := a.state.Peek()
		fn(&st)
		a.state.Set(st)
	}
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()
	if ctx == nil {
		apply()
		return
	}
	ctx.Post(apply)
}

func (a *App) snapshot() state {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	return a.state.Peek()
}

// pollLoop refreshes an active run every few seconds while it is on screen.
// It never hammers the API: one request per tick, only for a live run.
func (a *App) pollLoop() {
	interval := a.pollInterval
	if interval <= 0 {
		interval = 3 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		st := a.snapshot()
		if st.screen == screenAssistant {
			a.refreshAssistant()
			continue
		}
		if st.screen != screenRun || st.busy || st.loading || !runActive(st.run.Status) {
			continue
		}
		runID := st.run.ID
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		run, err := a.client.Run(ctx, runID)
		cancel()
		if err != nil {
			continue // transient: keep the last good state on screen
		}
		a.loadRunPermissions(runID)
		a.post(func(st *state) {
			if st.screen == screenRun && st.run.ID == runID {
				st.run = run
			}
		})
	}
}

func runActive(status string) bool {
	return status == "queued" || status == "running" || status == "waiting_approval"
}

func apiCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 12*time.Second)
}

func (a *App) loadHome() {
	a.post(func(st *state) { st.screen, st.loading, st.err = screenHome, true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		health, err := a.client.Health(ctx)
		if err != nil {
			a.post(func(st *state) {
				st.loading, st.connected, st.err = false, false, err.Error()
			})
			a.maybeAutoStartDaemon()
			return
		}
		oc, _ := a.client.OpenCodeStatus(ctx) // shown as-is; absence is not fatal
		projects, err := a.client.Projects(ctx)
		a.post(func(st *state) {
			st.loading = false
			st.connected = true
			st.health, st.opencode = health, oc
			if err != nil {
				st.err = err.Error()
				return
			}
			st.projects, st.err = projects, ""
		})
		if err == nil {
			a.startEnabledProjectWatches(projects)
		}
	}()
}

func (a *App) openProject(id string) {
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenProject, true, "", ""
		st.projectID = id
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		detail, err := a.client.Project(ctx, id)
		if err != nil {
			a.post(func(st *state) { st.loading, st.err = false, err.Error() })
			return
		}
		runs, err := a.client.ProjectRuns(ctx, id)
		a.post(func(st *state) {
			st.loading, st.detail = false, detail
			if err != nil {
				st.err = err.Error()
				return
			}
			st.runs, st.err = runs, ""
		})
	}()
}

func (a *App) openPlan(id string) {
	a.post(func(st *state) { st.screen, st.loading, st.err, st.notice = screenPlan, true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		plan, err := a.client.Plan(ctx, id)
		a.post(func(st *state) {
			st.loading = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.plan, st.err = plan, ""
			if st.projectID == "" {
				st.projectID = plan.ProjectID
			}
		})
	}()
}

func (a *App) openRun(id string) {
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenRun, true, "", ""
		st.runPerms, st.runPermsErr = nil, ""
		st.run = nexusapi.Run{ID: id} // para que los permisos carguen en paralelo
	})
	a.loadRunPermissions(id)
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		run, err := a.client.Run(ctx, id)
		a.post(func(st *state) {
			st.loading = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.run, st.err = run, ""
		})
	}()
}

func (a *App) refresh() {
	st := a.snapshot()
	switch st.screen {
	case screenHome:
		a.loadHome()
	case screenProject:
		a.openProject(st.projectID)
	case screenPlan:
		a.openPlan(st.plan.ID)
	case screenRun:
		a.openRun(st.run.ID)
	case screenAssistant:
		a.openAssistant()
	case screenSettings:
		a.refreshSettingsDiag()
	case screenSecrets:
		a.loadSecrets()
	case screenSkills:
		a.loadSkills()
	case screenMCP:
		// Con el formulario abierto no se recarga: Actualizar no debe
		// tirar una edición MCP sin guardar.
		if st.mcpDraft == nil {
			a.loadMCP()
		}
	case screenTelegram:
		if st.telegramDraft == nil {
			a.loadTelegram()
		}
	case screenProjectTelegram:
		// Con cambios de alertas sin guardar no se recarga el formulario;
		// los canales legacy sí se pueden refrescar igual.
		if !a.alertsDirty(st) {
			a.loadProjectTelegram()
		} else {
			a.loadLegacyChannels()
		}
	case screenAutomations:
		a.loadAutomationsScreen()
	case screenPermissions:
		a.loadToolPolicies()
	case screenNewProject, screenTaskEditor, screenPlanEditor:
		// Nothing to reload: editor drafts are local until saved. Refreshing
		// must never throw away unsaved edits.
	}
}

// action runs a mutating call off the UI thread and applies its result.
func (a *App) action(fn func(ctx context.Context) error, done func(*state)) {
	if a.snapshot().busy {
		return
	}
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := fn(ctx)
		a.post(func(st *state) {
			st.busy = false
			if err != nil {
				st.err = err.Error()
				return
			}
			if done != nil {
				done(st)
			}
		})
		if err == nil && done == nil {
			a.refresh()
		}
	}()
}

func (a *App) runPlan(planID, taskID string) {
	var run nexusapi.Run
	a.action(func(ctx context.Context) error {
		var err error
		run, err = a.client.RunPlan(ctx, planID, taskID)
		return err
	}, func(st *state) {
		st.screen, st.run, st.notice = screenRun, run, "Run iniciado."
	})
}

func (a *App) runTask(taskID string) {
	var run nexusapi.Run
	a.action(func(ctx context.Context) error {
		var err error
		run, err = a.client.RunTask(ctx, taskID)
		return err
	}, func(st *state) {
		st.screen, st.run, st.notice = screenRun, run, "Run iniciado."
	})
}

func (a *App) cancelRun(runID string) {
	a.action(func(ctx context.Context) error {
		return a.client.CancelRun(ctx, runID)
	}, func(st *state) { st.notice = "Cancelación pedida." })
	// The run settles asynchronously; poll/refresh shows the final state.
}

func (a *App) retryRun(runID, stepID string) {
	var run nexusapi.Run
	a.action(func(ctx context.Context) error {
		var err error
		run, err = a.client.RetryRun(ctx, runID, stepID)
		return err
	}, func(st *state) {
		st.screen, st.run, st.notice = screenRun, run, "Reintento iniciado."
	})
}

func (a *App) approveStep(runID, stepID string, approved bool) {
	a.action(func(ctx context.Context) error {
		return a.client.ApproveStep(ctx, runID, stepID, approved)
	}, func(st *state) {
		if approved {
			st.notice = "Paso aprobado."
		} else {
			st.notice = "Paso rechazado."
		}
	})
}

// ---- nuevo proyecto ----

const maxBriefRunes = 2000

func (a *App) openNewProject() {
	a.newName.Set("")
	a.newBrief.Set("")
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenNewProject, false, "", ""
		st.newPath, st.analyzing, st.briefReady = "", false, false
		st.brief = nexusapi.ProjectBrief{}
		st.existingID, st.existingName = "", ""
	})
}

// chooseFolder opens the native picker off the UI thread (Dialog.Open blocks
// until dismissed) and, on a choice, detects the name and analyzes.
func (a *App) chooseFolder() {
	if a.snapshot().busy || a.snapshot().analyzing {
		return
	}
	go func() {
		path, err := a.pickFolder()
		if err != nil {
			a.post(func(st *state) { st.err = "No pude abrir el selector de carpetas: " + err.Error() })
			return
		}
		if path == "" {
			return // canceled: stay in the wizard, create nothing
		}
		a.folderChosen(path)
	}()
}

func (a *App) folderChosen(path string) {
	if strings.TrimSpace(a.newName.Peek()) == "" {
		base := filepath.Base(path)
		a.post(func(*state) { a.newName.Set(base) })
	}
	a.post(func(st *state) {
		st.newPath, st.err, st.briefReady = path, "", false
		st.existingID, st.existingName = "", ""
		for _, project := range st.projects {
			if samePath(project.Path, path) {
				st.existingID, st.existingName = project.ID, project.Name
			}
		}
	})
	a.analyzeFolder(path)
}

func samePath(a, b string) bool {
	clean := func(p string) string {
		p = filepath.Clean(strings.TrimSpace(p))
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		return p
	}
	return clean(a) == clean(b)
}

func (a *App) analyzeFolder(path string) {
	if path == "" {
		path = a.snapshot().newPath
	}
	if path == "" || a.snapshot().analyzing {
		return
	}
	a.post(func(st *state) { st.analyzing, st.err = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		brief, err := a.client.AnalyzeProject(ctx, path)
		if err == nil {
			name, description := brief.Name, brief.Description
			a.post(func(*state) {
				if name != "" && strings.TrimSpace(a.newName.Peek()) == filepath.Base(path) {
					a.newName.Set(name)
				}
				a.newBrief.Set(description)
			})
		}
		a.post(func(st *state) {
			st.analyzing = false
			if st.screen != screenNewProject || st.newPath != path {
				return // user moved on; drop the stale result
			}
			if err != nil {
				st.err = "No pude analizar la carpeta: " + err.Error()
				return
			}
			st.brief, st.briefReady, st.err = brief, true, ""
		})
	}()
}

func (a *App) createProject() {
	st := a.snapshot()
	name := strings.TrimSpace(a.newName.Peek())
	brief := strings.TrimSpace(a.newBrief.Peek())
	switch {
	case st.newPath == "":
		a.post(func(st *state) { st.err = "Elegí primero la carpeta del proyecto." })
		return
	case name == "":
		a.post(func(st *state) { st.err = "El proyecto necesita un nombre." })
		return
	case len([]rune(brief)) > maxBriefRunes:
		a.post(func(st *state) { st.err = "El brief supera los 2.000 caracteres. Resumilo antes de crear." })
		return
	case st.existingID != "":
		a.post(func(st *state) { st.err = "Esa carpeta ya es el proyecto " + st.existingName + "." })
		return
	}
	if st.busy {
		return
	}
	a.post(func(st *state) { st.busy, st.err = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		created, err := a.client.CreateProject(ctx, name, st.newPath, brief)
		a.post(func(st *state) { st.busy = false })
		if err != nil {
			a.post(func(st *state) { st.err = "No pude crear el proyecto: " + err.Error() })
			return
		}
		a.openProject(created.ID)
		a.post(func(st *state) { st.notice = "Proyecto creado: " + created.Name })
	}()
}

// ---- view ----

func (a *App) View() {
	a.captureContext()
	ui.Shortcut(ui.Cmd, ui.KeyK, func() { a.openCommandPalette() })
	ui.Column().Style(page).Children(func() {
		a.header()
		ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
			ui.Dynamic(func() {
				st := a.state.Get()
				a.content(st)
			})
		})
	})
	command.Palette(a.palette, func() []command.Item { return a.commandItems() }, a.runCommand)
	a.Start()
}

func (a *App) header() {
	ui.Row().Style(rowGap).Children(func() {
		ui.Text("Nexus Desktop").Style(title)
		ui.Spacer()
		ui.Dynamic(func() {
			st := a.state.Get()
			if st.screen != screenHome && st.screen != screenTaskEditor && st.screen != screenPlanEditor {
				ui.Button("Inicio").OnClick(func() { a.loadHome() })
			}
			ui.Button("Buscar…").OnClick(func() { a.openCommandPalette() })
			// Como Inicio, la navegación de configuración se esconde en
			// los editores: salir de un borrador sin guardar es decisión
			// del editor (con su confirmación), no de un click al pasar.
			if st.screen != screenTaskEditor && st.screen != screenPlanEditor {
				if st.screen != screenSecrets || st.secretsProjectID != "" {
					ui.Button("Secretos").OnClick(func() { a.openGlobalSecrets() })
				}
				if st.screen != screenSkills {
					ui.Button("Skills").OnClick(func() { a.openSkills() })
				}
				if st.screen != screenMCP {
					ui.Button("MCP").OnClick(func() { a.openMCP() })
				}
				if st.screen != screenTelegram {
					ui.Button("Telegram").OnClick(func() { a.openTelegram() })
				}
			}
			if st.screen != screenSettings {
				ui.Button("Ajustes").OnClick(func() { a.openSettings() })
			}
			ui.Button("Actualizar").Disabled(st.loading || st.busy).
				OnClick(func() { a.refresh() })
		})
	})
	ui.Dynamic(func() {
		st := a.state.Get()
		ui.Text(connectionLine(a.client.BaseURL(), st)).Style(muted)
		if st.notice != "" {
			ui.Text(st.notice).Style(body)
		}
		if st.err != "" && !st.loading {
			ui.Row().Style(rowGap).Children(func() {
				ui.Text("Error: " + st.err).Style(body)
				ui.Button("Reintentar").OnClick(func() { a.refresh() })
			})
		}
	})
}

func connectionLine(baseURL string, st state) string {
	if st.loading && !st.connected {
		return "Conectando con nexusd en " + baseURL + "…"
	}
	if !st.connected {
		return "Sin conexión con nexusd en " + baseURL
	}
	line := "Conectado a nexusd en " + baseURL
	if st.opencode.Running {
		line += " · opencode en línea"
		if st.opencode.Version != "" {
			line += " " + st.opencode.Version
		}
	} else {
		line += " · opencode no disponible"
		if st.opencode.Error != "" {
			line += ": " + st.opencode.Error
		}
	}
	return line
}

func (a *App) content(st state) {
	if st.loading {
		ui.Text("Cargando…").Style(muted)
		return
	}
	switch st.screen {
	case screenHome:
		a.homeView(st)
	case screenProject:
		a.projectView(st)
	case screenPlan:
		a.planView(st)
	case screenRun:
		a.runView(st)
	case screenNewProject:
		a.newProjectView(st)
	case screenTaskEditor:
		a.taskEditorView(st)
	case screenPlanEditor:
		a.planEditorView(st)
	case screenAssistant:
		a.assistantView(st)
	case screenSettings:
		a.settingsView(st)
	case screenSecrets:
		a.secretsView(st)
	case screenSkills:
		a.skillsView(st)
	case screenMCP:
		a.mcpView(st)
	case screenTelegram:
		a.telegramView(st)
	case screenProjectTelegram:
		a.projectTelegramView(st)
	case screenAutomations:
		a.automationsView(st)
	case screenPermissions:
		a.permissionsView(st)
	}
}

func (a *App) homeView(st state) {
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Text("Proyectos").Style(head)
			ui.Spacer()
			ui.Button("Asistente").OnClick(func() { a.openAssistant() })
			if st.connected {
				ui.PrimaryButton("Nuevo proyecto").OnClick(func() { a.openNewProject() })
			}
		})
		if !st.connected {
			a.offlineView(st)
			return
		}
		if len(st.projects) == 0 {
			ui.Text("Todavía no hay proyectos. Creá el primero con el botón Nuevo proyecto: elegís la carpeta y Nexus arma el brief.").Style(body)
			return
		}
		for _, project := range st.projects {
			project := project
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(project.Name).Style(head)
					if a.hasProjectChanges(st, project.ID) {
						ui.Badge("cambios")
					}
					ui.Spacer()
					ui.PrimaryButton("Abrir proyecto").OnClick(func() { a.openProject(project.ID) })
				})
				if project.Path != "" {
					ui.Text(project.Path).Style(small)
				}
				if project.Description != "" {
					ui.Text(truncate(project.Description, 220)).Style(muted)
				}
			})
		}
	})
}

func (a *App) newProjectView(st state) {
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Inicio").OnClick(func() { a.loadHome() })
			ui.Text("Nuevo proyecto").Style(head)
		})
		ui.Text("1. Elegí la carpeta del proyecto. Nexus la analiza y arma un brief; después lo editás antes de crear.").Style(muted)
		ui.Row().Style(rowGap).Children(func() {
			ui.PrimaryButton("Elegir carpeta").Disabled(st.busy || st.analyzing).
				OnClick(func() { a.chooseFolder() })
			if st.newPath != "" {
				ui.Text(st.newPath).Style(body)
			} else {
				ui.Text("Todavía no elegiste carpeta.").Style(muted)
			}
		})
		if st.existingID != "" {
			ui.Row().Style(rowGap).Children(func() {
				ui.Text("Esa carpeta ya es el proyecto " + st.existingName + ".").Style(body)
				existingID := st.existingID
				ui.Button("Abrir proyecto existente").OnClick(func() { a.openProject(existingID) })
			})
		}
		if st.analyzing {
			ui.Text("Analizando carpeta…").Style(muted)
		} else if st.newPath != "" {
			ui.Row().Style(rowGap).Children(func() {
				label := "Analizar carpeta"
				if st.briefReady {
					label = "Volver a analizar"
				}
				ui.Button(label).Disabled(st.busy).OnClick(func() { a.analyzeFolder("") })
				if st.briefReady {
					ui.Text(briefPreview(st.brief)).Style(small)
				}
			})
		}
		ui.Text("2. Nombre").Style(head)
		ui.TextInput(a.newName).Placeholder("Nombre del proyecto")
		ui.Text("3. Objetivo / brief").Style(head)
		ui.TextArea(a.newBrief).Placeholder("Qué es, stack, rutas clave, cómo correr y reglas no obvias")
		ui.Dynamic(func() {
			count := len([]rune(a.newBrief.Get()))
			label := fmt.Sprintf("%d/%d caracteres", count, maxBriefRunes)
			if count > maxBriefRunes {
				label += " — supera el máximo, resumilo"
			}
			ui.Text(label).Style(small)
		})
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("Cancelar").Disabled(st.busy).OnClick(func() { a.loadHome() })
			ui.PrimaryButton("Crear proyecto").
				Disabled(st.busy || st.analyzing || st.newPath == "" || st.existingID != "").
				OnClick(func() { a.createProject() })
			if st.busy {
				ui.Text("Creando…").Style(muted)
			}
		})
	})
}

func briefPreview(brief nexusapi.ProjectBrief) string {
	parts := []string{}
	if len(brief.Stack) > 0 {
		parts = append(parts, "stack: "+strings.Join(brief.Stack, ", "))
	}
	if len(brief.KeyDirs) > 0 {
		parts = append(parts, "carpetas clave: "+strings.Join(brief.KeyDirs, ", "))
	}
	if len(brief.Commands) > 0 {
		parts = append(parts, "comandos: "+strings.Join(brief.Commands, ", "))
	}
	if len(parts) == 0 {
		return "Análisis listo."
	}
	return "Detectado: " + strings.Join(parts, " · ")
}

func (a *App) projectView(st state) {
	detail := st.detail
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Proyectos").OnClick(func() { a.loadHome() })
			ui.Text(detail.Project.Name).Style(head)
			if a.hasProjectChanges(st, detail.Project.ID) {
				ui.Badge("cambios")
			}
			ui.Spacer()
			watching := st.watchedProjects[detail.Project.ID]
			label := "Vigilar cambios"
			if watching {
				label = "Dejar de vigilar"
			}
			ui.Button(label).OnClick(func() { a.toggleProjectWatch(detail.Project) })
			projectID, projectName := detail.Project.ID, detail.Project.Name
			ui.Button("Secretos del proyecto").OnClick(func() { a.openProjectSecrets(projectID, projectName) })
			ui.Button("Skills del proyecto").OnClick(func() { a.openProjectSkills(projectID) })
		})
		ui.Row().Style(rowGap).Children(func() {
			projectID, projectName := detail.Project.ID, detail.Project.Name
			ui.Button("Alertas de Telegram").OnClick(func() { a.openProjectTelegram(projectID, projectName) })
			ui.Button("Automatizaciones y disparadores").OnClick(func() { a.openAutomations(projectID, projectName) })
			ui.Button("Permisos del proyecto").OnClick(func() { a.openProjectPermissions(projectID, projectName) })
			ui.Button("Copiar enlace nexus://").OnClick(func() {
				a.copyDeepLink(deepLink{Kind: linkProject, ID: projectID})
			})
		})
		if detail.Project.Path != "" {
			ui.Text(detail.Project.Path).Style(small)
		}
		if detail.Project.Description != "" {
			ui.Text(truncate(detail.Project.Description, 400)).Style(muted)
		}
		a.projectWatchPanel(detail.Project, st)

		ui.Row().Style(rowGap).Children(func() {
			ui.Text("Tareas").Style(head)
			ui.Spacer()
			ui.PrimaryButton("Nueva tarea").OnClick(func() { a.openTaskEditor(nil) })
		})
		if len(detail.Tasks) == 0 {
			ui.Text("Sin tareas todavía.").Style(muted)
		}
		for _, task := range detail.Tasks {
			task := task
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(task.Title).Style(body)
					ui.Badge(statusLabel(task.Status))
					ui.Spacer()
					if task.PlanID != nil && *task.PlanID != "" {
						planID := *task.PlanID
						ui.Button("Ver plan").OnClick(func() { a.openPlan(planID) })
					}
					ui.Button("Editar tarea").OnClick(func() { a.openTaskEditor(&task) })
					ui.Button("Ejecutar tarea").Disabled(st.busy).
						OnClick(func() { a.runTask(task.ID) })
				})
				if meta := taskMeta(task); meta != "" {
					ui.Text(meta).Style(small)
				}
			})
		}

		ui.Row().Style(rowGap).Children(func() {
			ui.Text("Planes").Style(head)
			ui.Spacer()
			ui.PrimaryButton("Nuevo plan").OnClick(func() { a.openPlanEditor(nil) })
		})
		if len(detail.Plans) == 0 {
			ui.Text("Sin planes todavía.").Style(muted)
		}
		for _, plan := range detail.Plans {
			plan := plan
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(plan.Name).Style(body)
					if plan.LastRunStatus != "" {
						ui.Badge(statusLabel(plan.LastRunStatus))
					}
					ui.Spacer()
					ui.Button("Ver plan").OnClick(func() { a.openPlan(plan.ID) })
					ui.Button("Editar plan").OnClick(func() { a.openPlanEditorByID(plan.ID) })
					ui.PrimaryButton("Ejecutar plan").Disabled(st.busy).
						OnClick(func() { a.runPlan(plan.ID, "") })
				})
				if meta := planMeta(plan); meta != "" {
					ui.Text(meta).Style(small)
				}
			})
		}

		ui.Text("Runs recientes").Style(head)
		if len(st.runs) == 0 {
			ui.Text("Sin runs todavía.").Style(muted)
		}
		for _, run := range st.runs {
			run := run
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(runTitle(run)).Style(body)
					ui.Badge(statusLabel(run.Status))
					ui.Spacer()
					ui.Button("Ver run").OnClick(func() { a.openRun(run.ID) })
				})
				ui.Text(runMeta(run)).Style(small)
			})
		}
	})
}

func (a *App) planView(st state) {
	plan := st.plan
	steps := append([]nexusapi.Step(nil), plan.Steps...)
	sort.Slice(steps, func(i, j int) bool { return steps[i].Position < steps[j].Position })
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Proyecto").OnClick(func() { a.openProject(st.projectID) })
			ui.Text(plan.Name).Style(head)
			ui.Spacer()
			ui.Button("Copiar enlace nexus://").OnClick(func() {
				a.copyDeepLink(deepLink{Kind: linkPlan, ID: plan.ID})
			})
			ui.Button("Editar plan").OnClick(func() { a.openPlanEditor(&plan) })
			ui.PrimaryButton("Ejecutar plan").Disabled(st.busy || len(steps) == 0).
				OnClick(func() { a.runPlan(plan.ID, "") })
		})
		if plan.Description != "" {
			ui.Text(truncate(plan.Description, 400)).Style(muted)
		}
		if meta := planMeta(plan); meta != "" {
			ui.Text(meta).Style(small)
		}
		ui.Text("Carril").Style(head)
		if len(steps) == 0 {
			ui.Text("Este plan no tiene pasos.").Style(muted)
		}
		for i, step := range steps {
			if i > 0 {
				ui.Text("↓").Style(muted)
			}
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(fmt.Sprintf("%d. %s", step.Position+1, stepTitle(step.Stage, step.Title))).Style(body)
					if step.Approval {
						ui.Badge("aprobación humana")
					}
				})
				ui.Text(stepMeta(step.Model, step.Effort, plan.Model, plan.Effort, step.Skills, step.Secrets)).Style(small)
				if step.Prompt != "" {
					ui.Text(truncate(step.Prompt, 300)).Style(muted)
				}
			})
		}
	})
}

func (a *App) runView(st state) {
	run := st.run
	steps := append([]nexusapi.RunStep(nil), run.Steps...)
	sort.Slice(steps, func(i, j int) bool { return steps[i].Position < steps[j].Position })
	ui.Column().Style(section).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("← Proyecto").OnClick(func() { a.openProject(st.projectID) })
			ui.Text(runTitle(run)).Style(head)
			ui.Badge(statusLabel(run.Status))
			ui.Spacer()
			if runActive(run.Status) {
				ui.Button("Cancelar run").Disabled(st.busy).
					OnClick(func() { a.cancelRun(run.ID) })
			}
			if run.Status == "failed" || run.Status == "canceled" {
				ui.PrimaryButton("Reintentar run").Disabled(st.busy).
					OnClick(func() { a.retryRun(run.ID, "") })
			}
			ui.Button("Mini ventana").OnClick(func() { a.openMiniRun(run.ID) })
		})
		ui.Text(runMeta(run)).Style(small)
		ui.Row().Style(rowGap).Children(func() {
			ui.Button("Copiar enlace nexus://").OnClick(func() {
				a.copyDeepLink(deepLink{Kind: linkRun, ID: run.ID})
			})
			if st.projectID != "" {
				projectID := st.projectID
				ui.Button("Permisos del proyecto").OnClick(func() {
					name := st.detail.Project.Name
					if st.detail.Project.ID != projectID {
						name = "proyecto"
					}
					a.openProjectPermissions(projectID, name)
				})
			}
		})
		a.runPermissionsView(st)
		if run.Error != "" {
			ui.Text("Error del run: " + run.Error).Style(body)
		}
		if runActive(run.Status) {
			ui.Text("Run activo: esta pantalla se actualiza sola cada pocos segundos.").Style(muted)
		}
		ui.Text("Carril").Style(head)
		if len(steps) == 0 {
			ui.Text("Este run no tiene pasos.").Style(muted)
		}
		for i, step := range steps {
			step := step
			if i > 0 {
				ui.Text("↓").Style(muted)
			}
			ui.Column().Style(card).Children(func() {
				ui.Row().Style(rowGap).Children(func() {
					ui.Text(fmt.Sprintf("%d. %s", step.Position+1, stepTitle(step.Stage, step.Title))).Style(body)
					ui.Badge(statusLabel(step.Status))
					if step.Approval {
						ui.Badge("aprobación humana")
					}
				})
				ui.Text(runStepMeta(step)).Style(small)
				if step.Error != "" {
					ui.Text("Error: " + truncate(step.Error, 300)).Style(body)
				}
				if step.Output != "" {
					ui.Text(truncate(step.Output, 400)).Style(muted)
				}
				if step.Status == "waiting_approval" {
					ui.Row().Style(rowGap).Children(func() {
						ui.PrimaryButton("Aprobar paso").Disabled(st.busy).
							OnClick(func() { a.approveStep(run.ID, step.ID, true) })
						ui.Button("Rechazar paso").Disabled(st.busy).
							OnClick(func() { a.approveStep(run.ID, step.ID, false) })
					})
				}
				if step.Status == "failed" {
					ui.Button("Reintentar desde este paso").Disabled(st.busy).
						OnClick(func() { a.retryRun(run.ID, step.ID) })
				}
			})
		}
	})
}

// ---- labels and metadata ----

func statusLabel(status string) string {
	switch status {
	case "inbox":
		return "inbox"
	case "todo":
		return "por hacer"
	case "doing":
		return "en curso"
	case "waiting", "waiting_approval":
		return "esperando aprobación"
	case "done", "completed":
		return "completado"
	case "canceled":
		return "cancelado"
	case "queued":
		return "en cola"
	case "running":
		return "ejecutando"
	case "failed":
		return "falló"
	case "pending":
		return "pendiente"
	case "skipped":
		return "omitido"
	case "":
		return "sin estado"
	default:
		return status
	}
}

func stepTitle(stage, title string) string {
	if stage != "" && title != "" {
		return stage + " · " + title
	}
	if title != "" {
		return title
	}
	if stage != "" {
		return stage
	}
	return "Paso"
}

func runTitle(run nexusapi.Run) string {
	if run.Title != "" {
		return run.Title
	}
	return "Run " + shortID(run.ID)
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func taskMeta(task nexusapi.Task) string {
	parts := []string{}
	if task.Mode == "direct" {
		parts = append(parts, "directa")
	} else if task.PlanID != nil && *task.PlanID != "" {
		parts = append(parts, "con plan")
	}
	if task.Model != "" {
		parts = append(parts, "modelo "+task.Model)
	}
	if task.Effort != "" {
		parts = append(parts, "effort "+task.Effort)
	}
	if len(task.Skills) > 0 {
		parts = append(parts, "skills: "+strings.Join(task.Skills, ", "))
	}
	if task.RepeatSeconds > 0 {
		parts = append(parts, fmt.Sprintf("se repite cada %ds", task.RepeatSeconds))
	}
	return strings.Join(parts, " · ")
}

func planMeta(plan nexusapi.Plan) string {
	parts := []string{fmt.Sprintf("%d pasos", len(plan.Steps))}
	if plan.Model != "" {
		parts = append(parts, "modelo "+plan.Model)
	}
	if plan.Effort != "" {
		parts = append(parts, "effort "+plan.Effort)
	}
	if plan.LastRunAt != nil {
		parts = append(parts, "último run "+plan.LastRunAt.Local().Format("2006-01-02 15:04"))
	}
	return strings.Join(parts, " · ")
}

func stepMeta(model, effort, planModel, planEffort string, skills, secrets []string) string {
	parts := []string{}
	switch {
	case model != "":
		parts = append(parts, "modelo "+model)
	case planModel != "":
		parts = append(parts, "modelo heredado del plan ("+planModel+")")
	default:
		parts = append(parts, "modelo heredado")
	}
	switch {
	case effort != "":
		parts = append(parts, "effort "+effort)
	case planEffort != "":
		parts = append(parts, "effort heredado del plan ("+planEffort+")")
	}
	if len(skills) > 0 {
		parts = append(parts, "skills: "+strings.Join(skills, ", "))
	}
	if len(secrets) > 0 {
		parts = append(parts, "secretos: "+strings.Join(secrets, ", "))
	}
	return strings.Join(parts, " · ")
}

func runStepMeta(step nexusapi.RunStep) string {
	parts := []string{}
	model := step.ModelUsed
	if model == "" {
		model = step.Model
	}
	if model != "" {
		parts = append(parts, "modelo "+model)
	} else {
		parts = append(parts, "modelo heredado")
	}
	if step.Effort != "" {
		parts = append(parts, "effort "+step.Effort)
	}
	if len(step.Skills) > 0 {
		parts = append(parts, "skills: "+strings.Join(step.Skills, ", "))
	}
	if step.InputTokens > 0 || step.OutputTokens > 0 {
		parts = append(parts, fmt.Sprintf("tokens %d→%d", step.InputTokens, step.OutputTokens))
	}
	if step.CostUSD > 0 {
		parts = append(parts, fmt.Sprintf("US$ %.4f", step.CostUSD))
	}
	return strings.Join(parts, " · ")
}

func runMeta(run nexusapi.Run) string {
	parts := []string{}
	if !run.StartedAt.IsZero() {
		parts = append(parts, "inicio "+run.StartedAt.Local().Format("2006-01-02 15:04"))
	}
	if run.Trigger != "" {
		parts = append(parts, "origen "+run.Trigger)
	}
	done := 0
	for _, step := range run.Steps {
		if step.Status == "completed" || step.Status == "skipped" {
			done++
		}
	}
	if len(run.Steps) > 0 {
		parts = append(parts, fmt.Sprintf("%d/%d pasos", done, len(run.Steps)))
	}
	return strings.Join(parts, " · ")
}

func truncate(text string, max int) string {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max]) + "…"
}
