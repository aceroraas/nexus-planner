package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/nexusapi"
)

// configDaemon is a stateful fake nexusd for the P1 screens: secrets
// (global + project), skills (global + project) and MCP config/status with
// the real JSON shapes. It records mutations so tests can prove what the
// clicks actually sent — and that secret values never come back.
type configDaemon struct {
	mu       sync.Mutex
	globals  []map[string]any
	project  []map[string]any
	mcps     []map[string]any
	requests []string
	bodies   map[string]map[string]any
}

func newConfigDaemon(t *testing.T) (*httptest.Server, *configDaemon) {
	t.Helper()
	d := &configDaemon{
		globals: []map[string]any{
			{"id": "sec1", "project_id": "", "name": "NEXUS_GLOBAL_DEPLOY_TOKEN", "scope": "global", "updated_at": "2026-12-13T10:00:00Z"},
		},
		project: []map[string]any{
			{"id": "sec2", "project_id": "p1", "name": "NEXUS_API_KEY", "scope": "project", "updated_at": "2026-12-13T10:00:00Z"},
		},
		mcps: []map[string]any{
			{
				"name": "engram", "type": "local",
				"command":     []string{"/home/raas/.local/bin/engram", "mcp", "--tools=agent"},
				"environment": map[string]string{"ENGRAM_API_KEY": "••••"},
				"enabled":     true,
			},
		},
		bodies: map[string]map[string]any{},
	}
	server := httptest.NewServer(http.HandlerFunc(d.handle))
	t.Cleanup(server.Close)
	return server, d
}

func (d *configDaemon) handle(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requests = append(d.requests, r.Method+" "+r.URL.RequestURI())
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	if body != nil {
		d.bodies[r.Method+" "+r.URL.Path] = body
	}
	encode := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch r.Method + " " + r.URL.Path {
	case "GET /api/health":
		encode(map[string]any{"status": "ok", "service": "nexusd"})
	case "GET /api/opencode/status":
		encode(map[string]any{"running": true, "version": "1.2.3"})
	case "GET /api/projects":
		encode(map[string]any{"data": []map[string]any{
			{"id": "p1", "name": "Nexus Planner", "path": "/home/raas/nexus-planner"},
		}})
	case "GET /api/projects/p1":
		encode(map[string]any{
			"project": map[string]any{"id": "p1", "name": "Nexus Planner", "path": "/home/raas/nexus-planner"},
			"tasks":   []map[string]any{}, "plans": []map[string]any{},
		})
	case "GET /api/projects/p1/runs":
		encode(map[string]any{"data": []map[string]any{}})
	case "GET /api/secrets":
		encode(map[string]any{"data": d.globals})
	case "PUT /api/secrets":
		name, _ := body["name"].(string)
		meta := map[string]any{"id": "sec-" + name, "project_id": "", "name": name, "scope": "global"}
		d.globals = upsertMeta(d.globals, meta)
		encode(meta)
	case "GET /api/projects/p1/secrets":
		data := append(append([]map[string]any{}, d.globals...), d.project...)
		encode(map[string]any{"data": data, "project_loaded": true})
	case "PUT /api/projects/p1/secrets":
		name, _ := body["name"].(string)
		meta := map[string]any{"id": "sec-" + name, "project_id": "p1", "name": name, "scope": "project"}
		d.project = upsertMeta(d.project, meta)
		encode(meta)
	case "DELETE /api/projects/p1/secrets":
		name := r.URL.Query().Get("name")
		kept := d.project[:0]
		for _, meta := range d.project {
			if meta["name"] != name {
				kept = append(kept, meta)
			}
		}
		d.project = kept
		w.WriteHeader(http.StatusNoContent)
	case "GET /api/skills":
		data := []map[string]any{
			{"id": "find-skills", "name": "Find skills", "description": "Busca skills existentes", "path": "/home/raas/.config/opencode/skills/find-skills"},
		}
		if r.URL.Query().Get("project_id") == "p1" {
			data = append(data, map[string]any{
				"id": "go-review", "name": "Go review", "description": "Revisa código Go", "path": "/home/raas/nexus-planner/.opencode/skills/go-review",
			})
		}
		encode(map[string]any{"data": data})
	case "GET /api/opencode/mcp-config":
		encode(map[string]any{"data": d.mcps})
	case "GET /api/opencode/mcps":
		encode(map[string]any{"data": []map[string]any{
			{"name": "engram", "status": map[string]any{"status": "connected"}},
			{"name": "suelto", "status": map[string]any{"status": "disconnected", "detail": "sin proceso"}},
		}})
	case "GET /api/assistant/global/messages":
		encode(map[string]any{"data": []map[string]any{}})
	case "GET /api/assistant/global/job":
		encode(map[string]any{"job": map[string]any{"status": "idle"}})
	case "GET /api/assistant/global/permissions":
		encode(map[string]any{"data": []map[string]any{}})
	default:
		if strings.HasPrefix(r.URL.Path, "/api/secrets/") && r.Method == http.MethodDelete {
			id := strings.TrimPrefix(r.URL.Path, "/api/secrets/")
			kept := d.globals[:0]
			for _, meta := range d.globals {
				if meta["id"] != id {
					kept = append(kept, meta)
				}
			}
			d.globals = kept
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/opencode/mcp-config/") {
			name := strings.TrimPrefix(r.URL.Path, "/api/opencode/mcp-config/")
			switch r.Method {
			case http.MethodPut:
				cfg := map[string]any{"name": name, "type": body["type"], "enabled": body["enabled"]}
				for _, key := range []string{"command", "environment", "url", "headers"} {
					if value, ok := body[key]; ok {
						cfg[key] = value
					}
				}
				d.mcps = upsertMeta(d.mcps, cfg)
				encode(cfg)
				return
			case http.MethodDelete:
				kept := d.mcps[:0]
				for _, cfg := range d.mcps {
					if cfg["name"] != name {
						kept = append(kept, cfg)
					}
				}
				d.mcps = kept
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		http.NotFound(w, r)
	}
}

func upsertMeta(items []map[string]any, item map[string]any) []map[string]any {
	for i, existing := range items {
		if existing["name"] == item["name"] {
			items[i] = item
			return items
		}
	}
	return append(items, item)
}

func (d *configDaemon) saw(want string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, req := range d.requests {
		if req == want {
			return true
		}
	}
	return false
}

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v (textos: %q)", label, err, tt.Texts())
	}
}

func TestGlobalSecretsFlow(t *testing.T) {
	server, daemon := newConfigDaemon(t)
	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 900)

	waitText(t, tt, "Nexus Planner")
	click(t, tt, "Secretos")
	waitText(t, tt, "Secretos globales")
	waitText(t, tt, "NEXUS_GLOBAL_DEPLOY_TOKEN")
	waitText(t, tt, "valor oculto")

	// Crear: nombre libre con separadores, valor enmascarado.
	click(t, tt, "Nombre del secreto")
	tt.Type("mi token nuevo")
	waitText(t, tt, "Se guarda como NEXUS_GLOBAL_MI_TOKEN_NUEVO")
	click(t, tt, "Valor del secreto")
	tt.Type("valor-que-no-se-ve")
	click(t, tt, "Guardar secreto")
	waitText(t, tt, "Secreto guardado: NEXUS_GLOBAL_MI_TOKEN_NUEVO.")
	waitText(t, tt, "NEXUS_GLOBAL_MI_TOKEN_NUEVO")
	if tt.HasText("valor-que-no-se-ve") {
		t.Fatalf("el valor del secreto apareció en pantalla: %q", tt.Texts())
	}
	if got := a.secretValue.Peek(); got != "" {
		t.Fatalf("el campo de valor no se limpió tras guardar")
	}
	daemon.mu.Lock()
	body := daemon.bodies["PUT /api/secrets"]
	daemon.mu.Unlock()
	if body["name"] != "NEXUS_GLOBAL_MI_TOKEN_NUEVO" || body["value"] != "valor-que-no-se-ve" {
		t.Fatalf("body PUT /api/secrets = %v", body)
	}

	// Actualizar el mismo nombre avisa que reemplaza.
	click(t, tt, "Nombre del secreto")
	tt.Type("deploy token")
	waitText(t, tt, "Se guarda como NEXUS_GLOBAL_DEPLOY_TOKEN")
	click(t, tt, "Valor del secreto")
	tt.Type("otro-valor")
	click(t, tt, "Guardar secreto")
	waitText(t, tt, "Secreto actualizado: NEXUS_GLOBAL_DEPLOY_TOKEN")

	// Validación sin valor: error claro, sin request.
	click(t, tt, "Nombre del secreto")
	tt.Type("sin valor")
	click(t, tt, "Guardar secreto")
	waitText(t, tt, "El valor del secreto es obligatorio.")

	// Borrar con confirmación; cancelar primero no borra nada.
	click(t, tt, "Borrar NEXUS_GLOBAL_MI_TOKEN_NUEVO")
	waitText(t, tt, "¿Borrar el secreto NEXUS_GLOBAL_MI_TOKEN_NUEVO?")
	click(t, tt, "No borrar")
	if !tt.HasText("NEXUS_GLOBAL_MI_TOKEN_NUEVO") {
		t.Fatal("cancelar el borrado no debe borrar")
	}
	click(t, tt, "Borrar NEXUS_GLOBAL_MI_TOKEN_NUEVO")
	click(t, tt, "Sí, borrar secreto")
	waitText(t, tt, "Secreto borrado: NEXUS_GLOBAL_MI_TOKEN_NUEVO.")
	if !daemon.saw("DELETE /api/secrets/sec-NEXUS_GLOBAL_MI_TOKEN_NUEVO") {
		t.Fatalf("no se pidió el DELETE por id: %v", daemon.requests)
	}
}

func TestProjectSecretsFlow(t *testing.T) {
	server, daemon := newConfigDaemon(t)
	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 900)

	waitText(t, tt, "Abrir proyecto")
	click(t, tt, "Abrir proyecto")
	waitText(t, tt, "Secretos del proyecto")
	click(t, tt, "Secretos del proyecto")
	waitText(t, tt, "NEXUS_API_KEY")
	// El global se ve con badge y se expone como NEXUS_DEPLOY_TOKEN,
	// pero no se borra desde acá.
	waitText(t, tt, "NEXUS_GLOBAL_DEPLOY_TOKEN")
	waitText(t, tt, "en este proyecto se usa como NEXUS_DEPLOY_TOKEN")
	waitText(t, tt, "Editar en Secretos globales")
	if tt.HasText("Borrar NEXUS_GLOBAL_DEPLOY_TOKEN") {
		t.Fatal("un global no debe poder borrarse desde el proyecto")
	}

	click(t, tt, "Nombre del secreto")
	tt.Type("clave nueva")
	waitText(t, tt, "Se guarda como NEXUS_CLAVE_NUEVA")
	click(t, tt, "Valor del secreto")
	tt.Type("valor-proyecto")
	click(t, tt, "Guardar secreto")
	waitText(t, tt, "Secreto guardado: NEXUS_CLAVE_NUEVA.")
	daemon.mu.Lock()
	body := daemon.bodies["PUT /api/projects/p1/secrets"]
	daemon.mu.Unlock()
	if body["scope"] != "project" || body["name"] != "NEXUS_CLAVE_NUEVA" {
		t.Fatalf("body PUT proyecto = %v", body)
	}
	if tt.HasText("valor-proyecto") {
		t.Fatalf("el valor apareció en pantalla: %q", tt.Texts())
	}

	click(t, tt, "Borrar NEXUS_API_KEY")
	waitText(t, tt, "¿Borrar el secreto NEXUS_API_KEY?")
	click(t, tt, "Sí, borrar secreto")
	waitText(t, tt, "Secreto borrado: NEXUS_API_KEY.")
	if !daemon.saw("DELETE /api/projects/p1/secrets?name=NEXUS_API_KEY&scope=project") {
		t.Fatalf("no se pidió el DELETE de proyecto con scope: %v", daemon.requests)
	}

	click(t, tt, "← Proyecto")
	waitText(t, tt, "Tareas")
}

func TestSkillsFlow(t *testing.T) {
	server, _ := newConfigDaemon(t)
	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 900)

	waitText(t, tt, "Nexus Planner")
	click(t, tt, "Skills")
	waitText(t, tt, "Find skills")
	waitText(t, tt, "1 skill")
	if tt.HasText("Go review") {
		t.Fatal("el catálogo global no debe mostrar skills de proyecto")
	}

	// Detalle: id, path y descripción completa.
	click(t, tt, "Ver detalle de Find skills")
	waitText(t, tt, "ID: find-skills")
	waitText(t, tt, "Path: /home/raas/.config/opencode/skills/find-skills")

	// Alcance proyecto: suma la local con badge proyecto.
	click(t, tt, "Global")
	click(t, tt, "Nexus Planner")
	waitText(t, tt, "Go review")
	waitText(t, tt, "2 skills")

	// Búsqueda filtra; sin resultados lo dice.
	click(t, tt, "Buscar skill")
	tt.Type("go rev")
	waitText(t, tt, "1 de 2 skills")
	if tt.HasText("Find skills") {
		t.Fatal("la búsqueda debe filtrar")
	}

	// Agregar con el asistente: salta con el pedido armado, sin enviar.
	click(t, tt, "Agregar skill con el asistente")
	waitText(t, tt, "Asistente global")
	if draft := a.assistantDraft.Peek(); !strings.Contains(draft, "find-skills") || !strings.Contains(draft, "Nexus Planner") {
		t.Fatalf("borrador del asistente = %q", draft)
	}
}

func TestMCPFlow(t *testing.T) {
	server, daemon := newConfigDaemon(t)
	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 900)

	waitText(t, tt, "Nexus Planner")
	click(t, tt, "MCP")
	waitText(t, tt, "engram")
	waitText(t, tt, "conectado")
	waitText(t, tt, "1 configurados · 1 conectados")
	waitText(t, tt, "/home/raas/.local/bin/engram mcp --tools=agent")
	// Runtime sin config: se muestra, no se edita.
	waitText(t, tt, "suelto")
	waitText(t, tt, "No está en la config global.")

	// Editar engram: el environment llega enmascarado y así vuelve.
	click(t, tt, "Editar engram")
	waitText(t, tt, "Editar MCP · engram")
	if env := a.snapshot().mcpDraft.env.Peek(); env != "ENGRAM_API_KEY=••••" {
		t.Fatalf("environment en el formulario = %q, debe venir enmascarado", env)
	}
	click(t, tt, "Guardar MCP")
	waitText(t, tt, "MCP guardado: engram.")
	daemon.mu.Lock()
	body := daemon.bodies["PUT /api/opencode/mcp-config/engram"]
	daemon.mu.Unlock()
	env, _ := body["environment"].(map[string]any)
	if env["ENGRAM_API_KEY"] != "••••" {
		t.Fatalf("el valor enmascarado debe reenviarse tal cual: %v", body)
	}

	// Crear remoto con validación: URL inválida primero.
	click(t, tt, "Agregar MCP")
	waitText(t, tt, "Agregar MCP global")
	click(t, tt, "Nombre del MCP")
	tt.Type("gitlab")
	click(t, tt, "Local (comando)")
	click(t, tt, "Remoto (URL)")
	click(t, tt, "URL del MCP")
	tt.Type("ftp://no-vale")
	click(t, tt, "Guardar MCP")
	waitText(t, tt, "Un servidor remoto necesita una URL http:// o https://.")

	// Corregir la URL: seleccionar todo no está en el Tester, así que se
	// cancela y se crea de nuevo limpio.
	click(t, tt, "Cancelar")
	click(t, tt, "Agregar MCP")
	click(t, tt, "Nombre del MCP")
	tt.Type("gitlab")
	click(t, tt, "Local (comando)")
	click(t, tt, "Remoto (URL)")
	click(t, tt, "URL del MCP")
	tt.Type("https://mcp.example.com/mcp")
	click(t, tt, "Authorization=••••")
	tt.Type("Authorization=Bearer token-de-prueba\nX-Roto-sin-igual")
	click(t, tt, "Guardar MCP")
	waitText(t, tt, "Headers, línea 2: falta el formato CLAVE=valor.")

	click(t, tt, "Cancelar")
	click(t, tt, "Agregar MCP")
	click(t, tt, "Nombre del MCP")
	tt.Type("gitlab")
	click(t, tt, "Local (comando)")
	click(t, tt, "Remoto (URL)")
	click(t, tt, "URL del MCP")
	tt.Type("https://mcp.example.com/mcp")
	click(t, tt, "Guardar MCP")
	waitText(t, tt, "MCP guardado: gitlab.")
	waitText(t, tt, "2 configurados")

	// Nombre duplicado al crear: error claro sin pisar.
	click(t, tt, "Agregar MCP")
	click(t, tt, "Nombre del MCP")
	tt.Type("gitlab")
	click(t, tt, "Guardar MCP")
	waitText(t, tt, "Ya existe un MCP global llamado gitlab")
	click(t, tt, "Cancelar")

	// Quitar con confirmación.
	click(t, tt, "Quitar gitlab")
	waitText(t, tt, "¿Quitar el MCP global «gitlab»")
	click(t, tt, "Sí, quitar MCP")
	waitText(t, tt, "MCP quitado de la config global: gitlab.")
	if !daemon.saw("DELETE /api/opencode/mcp-config/gitlab") {
		t.Fatalf("no se pidió el DELETE MCP: %v", daemon.requests)
	}
}

func TestConfigScreensErrorAndRetry(t *testing.T) {
	// Daemon caído: cada pantalla dice qué falló y ofrece reintentar,
	// sin fingir listas vacías.
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()

	a := New(nexusapi.New(url, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 900)
	waitText(t, tt, "Sin conexión con nexusd")

	click(t, tt, "Secretos")
	waitText(t, tt, "No se pudieron cargar los secretos.")
	waitText(t, tt, "Reintentar")

	click(t, tt, "Skills")
	waitText(t, tt, "No se pudo consultar el catálogo de skills.")

	click(t, tt, "MCP")
	waitText(t, tt, "No se pudo cargar la configuración MCP.")
}

func TestSecretSuffixAndMCPValidation(t *testing.T) {
	for raw, want := range map[string]string{
		"deploy token":             "DEPLOY_TOKEN",
		"NEXUS_GLOBAL_DEPLOY":      "DEPLOY",
		"nexus-api.key":            "API_KEY",
		"  a/b_c  ":                "A_B_C",
		"":                         "",
		"NEXUS_":                   "",
		"token!!con@@simbolos":     "TOKEN_CON_SIMBOLOS",
		"ya_tiene_guiones__dobles": "YA_TIENE_GUIONES_DOBLES",
	} {
		if got := secretSuffix(raw); got != want {
			t.Errorf("secretSuffix(%q) = %q, quiero %q", raw, got, want)
		}
	}
	if got := secretFullName("", "deploy"); got != "NEXUS_GLOBAL_DEPLOY" {
		t.Errorf("global = %q", got)
	}
	if got := secretFullName("p1", "deploy"); got != "NEXUS_DEPLOY" {
		t.Errorf("proyecto = %q", got)
	}

	pairs, problems := parsePairs("A=1\n# comentario\nB=dos=con=igual\nsin igual\nA=2", "Environment")
	if pairs["A"] != "1" || pairs["B"] != "dos=con=igual" {
		t.Fatalf("pairs = %v", pairs)
	}
	if len(problems) != 2 {
		t.Fatalf("problems = %v", problems)
	}
	if got := formatPairs(map[string]string{"B": "2", "A": "1"}); got != "A=1\nB=2" {
		t.Fatalf("formatPairs = %q", got)
	}
	for _, name := range []string{"gitlab", "engram-2", "a_b", "9lives"} {
		if !validMCPName(name) {
			t.Errorf("nombre válido rechazado: %q", name)
		}
	}
	for _, name := range []string{"", "-mal", "con espacio", "con/punto.", strings.Repeat("a", 65)} {
		if validMCPName(name) {
			t.Errorf("nombre inválido aceptado: %q", name)
		}
	}
}

func TestConfigEmptyStatesAndMCPStatusDown(t *testing.T) {
	// Sin secretos, sin skills, y MCP con config pero opencode caído:
	// cada pantalla lo dice y la config MCP sigue editable.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		encode := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.Method + " " + r.URL.Path {
		case "GET /api/health":
			encode(map[string]any{"status": "ok", "service": "nexusd"})
		case "GET /api/opencode/status":
			encode(map[string]any{"running": false, "error": "opencode no disponible"})
		case "GET /api/projects":
			encode(map[string]any{"data": []map[string]any{}})
		case "GET /api/secrets":
			encode(map[string]any{"data": []map[string]any{}})
		case "GET /api/skills":
			encode(map[string]any{"data": []map[string]any{}})
		case "GET /api/opencode/mcp-config":
			encode(map[string]any{"data": []map[string]any{
				{"name": "engram", "type": "local", "command": []string{"engram", "mcp"}, "enabled": true},
			}})
		case "GET /api/opencode/mcps":
			w.WriteHeader(http.StatusServiceUnavailable)
			encode(map[string]any{"error": "opencode no disponible", "detail": "sin opencode"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	a := New(nexusapi.New(server.URL, "nexus", ""))
	tt := ui.NewTester(a.View, 1280, 900)
	waitText(t, tt, "Todavía no hay proyectos.")

	click(t, tt, "Secretos")
	waitText(t, tt, "Todavía no hay secretos globales.")

	click(t, tt, "Skills")
	waitText(t, tt, "No hay skills en este alcance todavía.")

	click(t, tt, "MCP")
	waitText(t, tt, "engram")
	waitText(t, tt, "Sin estado de opencode:")
	waitText(t, tt, "sin estado")
	click(t, tt, "Editar engram")
	waitText(t, tt, "Editar MCP · engram")
}
