# Triage UI — Fix bugs UI

Fecha: 2026-12-11
Alcance: paso 1 de 4 del plan «Fix bugs UI» (triage, sin tocar código).
Entorno: repo `/home/raas/dev/nexus`, daemon real en `127.0.0.1:8080`
(`web/dist` del 2026-12-11 18:04, opencode 2.5.1), Chrome headless vía Playwright,
viewport 1440×900 y 375×812, locale `es-AR`, TZ `America/Argentina/Buenos_Aires`.

No se modificó código de producción, no se escribieron datos en `data/`, no se
borraron runs. Las mutaciones se probaron con intercepción de red (mocks 500/abort
y payloads falsos) para no alterar la base real. Las capturas están en
[`evidencia/`](evidencia/).

---

## Resumen ejecutivo

1. **Cambiar de proyecto puede mostrar y guardar datos del proyecto anterior.**
   El caso más grave es Alertas: el panel conserva el formulario del proyecto A y
   al guardar en B hace `PUT /api/projects/B/telegram` con el chat de A.
2. **Un error de API se muestra como «0 proyectos»** y redirige al onboarding,
   como si el usuario no tuviera datos.
3. **La UI miente en varios estados de carga**: Home, Asistente, MCP, Telegram y
   Secretos muestran mensajes de «vacío» mientras el request sigue en vuelo.
4. **Mobile 375px tiene overflow horizontal** en Plan (430px) y Run (386px).
5. **El vencimiento de tareas se muestra un día antes** en la tabla
   (`2026-12-12T00:00:00Z` → «11 dic» en TZ -03; el modal muestra 12/12/2026).

---

## Cobertura realizada

| Pantalla | Casos recorridos |
|---|---|
| Home `/` | cargado, loading lento, vacío simulado, API caída, mobile |
| Proyecto `/projects/:id` | 7 tabs (Tareas, Planes, Ejecuciones, Secretos, Autom., Triggers, Alertas), vacío, 500, cambio A→B, 40 tareas / 15 planes / 30 runs, 404, mobile |
| Plan `/plans/:id` | plan de 6 pasos, plan con run activo, plan vacío, loading lento, guardar, cambios sin guardar, 404, mobile |
| Run `/runs/:id` | run completado 6/6, run ejecutando 1/4, loading lento, 500, 404, mobile |
| Asistente `/assistant` | hilo real (23 mensajes), vacío, loading lento, API caída + recuperación, panel flotante, mobile |
| Telegram `/channels` | cargado, loading lento, vacío |
| Secretos `/secrets` | cargado, loading lento, vacío |
| MCP `/mcp` | cargado, loading lento, vacío, error 500 + refresco exitoso |
| Modales | Nueva carpeta, Nueva tarea; teclado, Escape, foco |
| 404 | proyecto, plan y run inexistentes |

Consola y red: se registraron `console.error`, `pageerror`, requests fallidos y
respuestas ≥400. Los mocks están marcados como tales en cada hallazgo. Los logs
crudos de Playwright quedaron en
[`evidencia/logs/`](evidencia/logs/) (`states.log`, `metrics.log`, `a11y.log`,
`cross-project.log`, `polling.log`, etc.).

---

## API real capturada

| Request | Status | Respuesta observada |
|---|---|---|
| `GET /api/projects` | 200 | 1 proyecto (`nexus`) |
| `GET /api/projects/:id` | 200 | proyecto + 2 tareas + 5 planes |
| `GET /api/projects/:id/runs` | 200 | 2 runs: 1 `running` (4 pasos) y 1 `completed` (6 pasos) |
| `GET /api/plans/:id` | 200 | 6 pasos, `last_run_status: completed` |
| `GET /api/runs/:id` | 200 | run completado, 6/6 pasos, sesiones y output |
| `GET /api/opencode/mcps` | 200 | clickup, engram y gitlab `connected` |
| `GET /api/projects/:id/secrets` | 200 | devuelve secretos globales + `project_loaded: true` |
| `GET /api/projects/:id/telegram` | 200 | `enabled: true`, `use_global_chat: true` |
| `GET /api/projects/no-existe` | 404 | `{"detail":"planner: not found","error":"Not Found"}` |
| `GET /api/plans/no-existe` | 404 | idem |
| `GET /api/runs/no-existe` | 404 | idem |

Los 500 y los `net::ERR_FAILED` de los estados de error son **simulados** con
Playwright para no romper datos reales.

---

## Hallazgos priorizados

### Alta

#### UI-01 · Cambiar de proyecto muestra datos del proyecto anterior
**Categoría:** datos/estado (carrera).
**Pantalla:** Proyecto.

**Repro**
1. Abrir `/projects/project-a` con `GET /api/projects/project-a` demorado 3 s.
2. Navegar por el sidebar a `project-b`; B responde al instante.
3. Esperar 4 s.

**Esperado:** URL B, header «Proyecto B» y tareas de B.
**Real:** URL `project-b`, pero header y primera tarea son de A («Proyecto A
lento» / «TAREA DE A»). No hay abort ni verificación de que la respuesta
corresponda al `id` actual. El mismo patrón está en Plan y Run.

**Evidencia:** [01-cruce-proyecto.jpg](evidencia/01-cruce-proyecto.jpg)
**Causa:** `web/src/pages/ProjectPage.tsx:65-95` (`load` aplica la respuesta sin
comparar `id`); mismo patrón en `PlanPage.tsx:78-95` y `RunPage.tsx:44-65`.
Los métodos `api.project/plan/run` ya aceptan `AbortSignal`, pero no se usa.
**Fix/test:** crear `AbortController` en el efecto y pasar la señal; ignorar
`AbortError`. Test: respuesta A demorada + navegación a B ⇒ header/tareas B.

#### UI-02 · Alertas de Telegram conserva el formulario del proyecto anterior y guarda en el nuevo
**Categoría:** datos/estado.
**Pantalla:** Proyecto → Alertas.

**Repro**
1. Con dos proyectos A y B, abrir A → Alertas: chat `-111`.
2. Navegar a B manteniendo el tab Alertas.
3. El panel sigue mostrando `-111` (B tiene `-222`).
4. Tocar «Guardar alertas».

**Esperado:** B muestra `-222`; el `PUT` a B envía los valores de B.
**Real:** el panel sigue con `-111`; `PUT /api/projects/project-b/telegram`
envía `{"chat_id":"-111",...}`. Se pisa la configuración de B con la de A.

**Evidencia:** [02-cruce-alertas-telegram.jpg](evidencia/02-cruce-alertas-telegram.jpg).
Log del test: `PUT body {"enabled":true,"chat_id":"-111",...}`.
**Causa:** `ProjectPage.tsx:444-449` renderiza el panel sin `key` por proyecto;
`TelegramAlertsPanel` inicializa `draft` con `useState(settings)`
(`ProjectPage.tsx:551`) y nunca lo resincroniza cuando cambia la prop.
**Fix/test:** `key={project.id}` + `useEffect` que sincronice `draft` al cambiar
`settings`; deshabilitar Guardar hasta tener la respuesta de B. Test: PUT a B
debe contener los valores de B.

#### UI-03 · Error de API se interpreta como «0 proyectos» y redirige al onboarding
**Categoría:** datos/estado.
**Pantalla:** Home / bootstrap.

**Repro**
1. Abrir `/` con `GET /api/projects` y `GET /api/opencode/status` abortados
   (`net::ERR_FAILED`), simulando daemon/API caída con la UI ya cargada.
2. Esperar 1,5 s.

**Esperado:** pantalla de error con reintento; no navegar; no decir que hay 0
proyectos.
**Real:** `projects` queda `[]`, `loaded` pasa a `true` y el efecto de bootstrap
navega a `/assistant`. Se ve «0 proyectos», el tour «Primeros pasos», «Todavía
no hay proyectos» en el sidebar y dos errores (`No pude conectar…` y
`Failed to fetch`). El botón «Crear proyecto» invita a duplicar datos.

**Evidencia:** [03-api-caida-onboarding.jpg](evidencia/03-api-caida-onboarding.jpg),
[04-api-caida-errores-duplicados.jpg](evidencia/04-api-caida-errores-duplicados.jpg).
**Causa:** `web/src/App.tsx:36-46` no distingue fallo de lista vacía;
`App.tsx:145-151` redirige con `projects.length === 0` sin mirar si hubo error.
**Fix/test:** guardar estado `loadError`; no redirigir si hubo error; mostrar
empty state solo con `loaded && !error`. Test: abort de `/api/projects` ⇒ sigue
en `/`, muestra reintento y no «0 proyectos».

#### UI-04 · Estados de carga falsos: la UI muestra «vacío» antes de la respuesta
**Categoría:** datos/estado.
**Pantallas:** Home, Asistente, MCP, Telegram global, Secretos y tabs del proyecto.

**Repro**
1. Retrasar 5 s con DevTools/Playwright: `/api/projects`, `/api/opencode/mcps`,
   `/api/telegram/channels`, `/api/secrets` o `/api/assistant/global/messages`.
2. Abrir cada pantalla y mirar el primer segundo.

**Esperado:** spinner/skeleton y recién después vacío o datos.
**Real:**
- Home: «No hay proyectos», «0 proyectos» y `opencode offline` mientras carga.
- Asistente: muestra el tour «Primeros pasos» (`loading` arranca en `false`) y
  luego lo reemplaza por el hilo real.
- MCP: «opencode no tiene MCP configurados» con el request pendiente.
- Telegram global: «No hay bots conectados».
- Secretos: «No hay secretos globales».
- Proyecto → Autom./Triggers: «No hay automatizaciones/disparadores» también
  cuando la API devuelve 500; Alertas queda en blanco (UI-11).

**Evidencia:** [05-home-loading-falso-vacio.jpg](evidencia/05-home-loading-falso-vacio.jpg),
[06-mcp-loading-falso-vacio.jpg](evidencia/06-mcp-loading-falso-vacio.jpg).
**Causa:** `HomePage.tsx:126-134` usa `projects.length` sin `loaded`;
`AssistantPage.tsx:18` inicia `loading` en `false`; `MCPPage.tsx:34`,
`ChannelsPage.tsx:65` y `SecretsPage.tsx:63` renderizan vacío con arrays
iniciales. En tabs, `ProjectPage.tsx:97-118` no tiene estado de carga/error.
**Fix/test:** `loading` inicial `true` + spinner hasta la primera respuesta;
renderizar vacío solo si el fetch terminó OK. Test con delays y 500.

#### UI-05 · Cambios sin guardar del plan se pierden sin aviso
**Categoría:** datos/estado.
**Pantalla:** Plan.

**Repro**
1. Abrir un plan, editar el título o un paso (aparece «sin guardar»).
2. Navegar a otra pantalla desde el sidebar.
3. Volver atrás.

**Esperado:** confirmación antes de salir o restauración del borrador.
**Real:** se vuelve al valor original sin diálogo ni aviso. No hay
`beforeunload` ni bloqueo de navegación.

**Evidencia:** log del test: `dirtyShown: 1`, `valueAfter === original`,
`dialogSeen: false`.
**Causa:** `PlanPage.tsx:75` mantiene `dirty` solo para el indicador; no hay
guarda de salida.
**Fix/test:** `useBlocker` de React Router + `beforeunload` cuando `dirty`.
Test: editar y navegar ⇒ aparece confirmación; cancelar mantiene la edición.

#### UI-06 · Overflow horizontal en mobile 375px: Plan y Run
**Categoría:** visual/responsive.
**Pantallas:** Plan, Run.

**Repro**
1. Abrir un plan a 375×812; medir `document.documentElement.scrollWidth`.
2. Abrir un run completado a 375×812; repetir.

**Esperado:** `scrollWidth <= 375`; nada fuera de pantalla.
**Real:**
- Plan: `scrollWidth = 430` (55px de overflow). Los labels del `form-row` y el
  `ModelPicker` miden 395px dentro de un contenedor de ~305px por el texto
  «Heredar del plan (deepseek/deepseek-v4.1-flash-1017)». El título del plan se
  ve cortado.
- Run: `scrollWidth = 386` (11px). `.track-title` sigue `white-space: nowrap`
  y mide 311px; la vista mobile oculta el max-width.

**Evidencia:** [07-plan-movil-overflow.jpg](evidencia/07-plan-movil-overflow.jpg),
[08-run-movil-overflow.jpg](evidencia/08-run-movil-overflow.jpg).
**Causa:** `styles.css:375` (grid sin `min-width: 0` en hijos) y
`styles.css:337/467` (`.track-title` con `nowrap` y sin límite en mobile).
**Fix/test:** `min-width: 0` en hijos del grid/model-picker; permitir wrap o
`max-width: 100%` en track-title. Test: en 375, `scrollWidth <= innerWidth` en
todas las rutas.

#### UI-07 · «Vence» muestra un día menos que el date picker
**Categoría:** datos/fecha.
**Pantalla:** Proyecto → Tareas / Editar tarea.

**Repro**
1. Tarea con `due_at = 2026-12-12T00:00:00Z` desde la API.
2. Mirar la columna «Vence» y abrir Editar tarea en TZ
   `America/Argentina/Buenos_Aires`.

**Esperado:** 12 dic en tabla y 12/12/2026 en el modal.
**Real:** tabla «11 dic»; modal `12/12/2026`. `formatDate` convierte la
medianoche UTC a local (21:00 del día anterior) y muestra el día anterior.

**Evidencia:** [09-vence-off-by-one.jpg](evidencia/09-vence-off-by-one.jpg).
**Causa:** `ProjectPage.tsx:288` usa `formatDate(task.due_at)` y
`ProjectPage.tsx:1199-1201` hace `new Date(value).toLocaleDateString`;
`TaskModal` en cambio usa `due_at.slice(0,10)` (`ProjectPage.tsx:960`).
**Fix/test:** tratar `due_at` como fecha sin hora (`slice(0,10)` + formateo sin
zona) o guardar mediodía local. Test con TZ -03 y -08.

---

### Media

#### UI-08 · Guardar un plan vuelve la selección al paso 1
**Categoría:** estado/UX.
**Pantalla:** Plan.

**Repro**
1. Abrir un plan de 6 pasos, seleccionar el paso 3.
2. Tocar «Guardar».

**Esperado:** seguir en el paso 3.
**Real:** el editor muestra «Paso 1» y selecciona el primer paso. Además
«Guardar» está habilitado aunque no haya cambios y hace PATCH igual.

**Evidencia:** [13-plan-save-vuelve-al-paso-1.jpg](evidencia/13-plan-save-vuelve-al-paso-1.jpg).
**Causa:** `PlanPage.tsx:153` hace `setSelected(updated.steps[0]?.id ?? '')`.
**Fix/test:** conservar el `id` seleccionado si sigue existiendo; deshabilitar
Guardar con `!dirty`. Test: guardar desde paso 3 ⇒ sigue paso 3.

#### UI-09 · La lista de ejecuciones usa la etapa del primer paso como título
**Categoría:** datos/UX.
**Pantalla:** Proyecto → Ejecuciones.

**Repro**
1. Abrir Proyecto → Ejecuciones con dos runs.
2. Leer el título de cada fila.

**Esperado:** «Fix bugs UI» / «Ciclo de feature end-to-end (plantilla)».
**Real:** «triage» y «spec» (primer `stage`). Los runs con la misma primera
etapa quedan indistinguibles aunque la API ya devuelve `run.title`.

**Evidencia:** [10-run-list-usa-stage.jpg](evidencia/10-run-list-usa-stage.jpg).
**Causa:** `ProjectPage.tsx:430` usa `run.steps[0]?.stage`.
**Fix/test:** usar `run.title` (fallback plan.name) y mostrar plan/fecha. Test:
dos runs con mismo stage y títulos distintos.

#### UI-10 · Errores de mutaciones silenciosos o viejos
**Categoría:** datos/estado.
**Pantallas:** Proyecto, Telegram, Secretos, MCP, Asistente.

**Repro A — status de tarea**
1. Interceptar `PATCH /api/tasks/:id` con 500.
2. Cambiar el estado de una tarea.

**Real:** no aparece error visible; solo `pageerror` en consola («no se pudo
guardar»). El select vuelve al valor anterior, pero el usuario no sabe por qué.

**Repro B — error viejo**
1. Hacer fallar `GET /api/opencode/mcps` (500).
2. Tocar «Refrescar» con la API ya sana.

**Real:** la lista se carga, pero el `error-box` «boom: mcp caido» queda para
siempre. Mismo patrón en Channels/Secrets/Asistente: el `catch` setea error y
el `then` exitoso no lo limpia.

**Evidencia:** [12-error-viejo-tras-refresh.jpg](evidencia/12-error-viejo-tras-refresh.jpg).
**Causa:** `ProjectPage.tsx:139-142` (sin catch), `MCPPage.tsx:9-10` y
`ProjectPage.tsx:552-564` (Telegram save sin catch); `MCPPage.tsx:32-34`,
`ChannelsPage.tsx:14-16`, `SecretsPage.tsx:15-17`, `AssistantPage.tsx:57-58`
no limpian error al éxito.
**Fix/test:** try/catch con `setError` en toda mutación; `setError(null)` al
inicio/éxito de cada load. Test: 500 ⇒ error visible; luego 200 ⇒ error
desaparece.

#### UI-11 · El tab Alertas queda en blanco mientras carga o si falla
**Categoría:** datos/estado.
**Pantalla:** Proyecto → Alertas.

**Repro**
1. Retrasar o abortar `GET /api/projects/:id/telegram`.
2. Abrir el tab Alertas.

**Esperado:** spinner/error con reintento.
**Real:** no hay panel, spinner ni error; solo tabs y header. Si falla, queda en
blanco para siempre. El `catch` de `ProjectPage.tsx:115` es `() => undefined`.

**Evidencia:** [11-alertas-tab-en-blanco.jpg](evidencia/11-alertas-tab-en-blanco.jpg).
**Causa:** `ProjectPage.tsx:444` solo renderiza si `telegramSettings` no es null
y el efecto no expone loading/error.
**Fix/test:** estado `telegramLoading/telegramError`; renderizar panel con
spinner/error. Test: delay ⇒ spinner; 500 ⇒ error + Reintentar.

#### UI-12 · El estado de opencode queda «online» para siempre si falla el polling
**Categoría:** datos/estado.
**Pantalla:** shell global.

**Repro**
1. Cargar Home.
2. Abortar solo `GET /api/opencode/status` y esperar 6,5 s.

**Esperado:** marcar opencode offline/estado desconocido tras fallos.
**Real:** sidebar sigue «opencode 2.5.1 / http://127.0.0.1:4098» sin aviso; el
`.catch(() => undefined)` se traga el fallo.

**Causa:** `App.tsx:50-52`.
**Fix/test:** estado `statusError`/contador de fallos y pintar «sin conexión»;
test abortando el endpoint.

#### UI-13 · 404 con mensaje crudo y sin salida
**Categoría:** texto/estado.
**Pantallas:** Proyecto, Plan, Run inexistentes.

**Repro:** abrir `/projects/no-existe`, `/plans/no-existe`, `/runs/no-existe`.

**Esperado:** «Proyecto no encontrado» con volver al inicio/proyecto.
**Real:** `Not Found: planner: not found`; Proyecto/Plan no ofrecen volver ni
reintentar. Run ofrece «Reintentar conexión», que no aplica a un 404. Si además
falla el bootstrap, se apilan dos `error-box` (amigable + `Failed to fetch`).

**Causa:** `api.ts:8-16` concatena `error + detail`; `ProjectPage.tsx:175`,
`PlanPage.tsx:179`, `RunPage.tsx:219-225`.
**Fix/test:** mapear 404 a mensaje de dominio y CTA «Volver»; unificar
`friendlyError`. Test: ids inválidos ⇒ mensaje claro y CTA.

#### UI-14 · Polling del proyecto re-descarga modelos, skills y secretos cada 2 s
**Categoría:** rendimiento/estado.
**Pantalla:** Proyecto con un plan en ejecución.

**Repro:** abrir el proyecto con `Fix bugs UI` en `running`, medir requests 5 s.

**Real:** 3× `GET /api/projects/:id`, 3× `/api/models` (~81 KB por respuesta),
3× `/api/skills`, 3× `/api/secrets`; el intervalo llama a `load()` completo.
En redes lentas esto compite con el polling del run y puede producir parpadeos.

**Causa:** `ProjectPage.tsx:65-80` mezcla carga inicial con auxiliares;
`ProjectPage.tsx:120-128` llama `load()` cada 2 s.
**Fix/test:** separar `loadProject` de `loadAux`; en el intervalo refrescar solo
proyecto/planes o un endpoint liviano. Test: contar requests durante 5 s.

#### UI-15 · Un secreto global se puede borrar desde «Secretos del proyecto»
**Categoría:** riesgo de datos.
**Pantalla:** Proyecto → Secretos.

**Repro**
1. Abrir Proyecto → Secretos (la API devuelve el global junto a los del
   proyecto).
2. Tocar el tacho de una fila `NEXUS_GLOBAL_*` y confirmar.

**Esperado:** los globales se gestionan solo en `/secrets` o el borrado pide
confirmación explícita de alcance global.
**Real:** el botón llama `DELETE /api/secrets/{id}` sin chequear `scope`; el
diálogo dice «¿Borrar el secreto NEXUS_GLOBAL...?». La API
(`internal/api/server.go:898-904`) tampoco valida el scope.

**Causa:** `ProjectPage.tsx:785-788` + `listSecrets` devuelve globales
(`store.go:1319-1320`).
**Fix/test:** ocultar/deshabilitar el tacho para `scope === 'global'` y validar
scope en el handler. Test: global no se borra desde proyecto.

#### UI-16 · Modales sin semántica de diálogo, sin Escape y sin focus trap
**Categoría:** accesibilidad.
**Pantallas:** Nueva carpeta, Nueva tarea, Editar tarea, Nuevo plan.

**Repro**
1. Abrir «Nueva carpeta».
2. Inspeccionar el `.modal`: sin `role`, `aria-modal` ni `aria-labelledby`.
3. Tocar Escape: no cierra.
4. Tabbear 5 veces: el foco sale del modal al body/sidebar.
5. Cerrar con la X: el foco queda en `body`, no vuelve al botón que abrió.

**Evidencia:** log del test: `modalRole: null`, `escapeClosedModal: false`,
`focusTrail` sale a `BODY`/sidebar, `focusAfterClose: BODY`.
**Causa:** `web/src/components/Ui.tsx:15-29`.
**Fix/test:** `role="dialog"`, `aria-modal`, `aria-labelledby`, focus trap,
Escape y restauración del foco. Test de teclado.

#### UI-17 · Labels y ARIA faltantes en controles clave
**Categoría:** accesibilidad.

**Casos confirmados**
- Selects de estado del planner sin nombre accesible (`ProjectPage.tsx:270-278`).
- Input del título del plan sin label (`PlanPage.tsx:191-196`).
- Textarea del composer del Asistente solo con placeholder
  (`AssistantPage.tsx:318-325`).
- Tabs sin `role="tablist"`, `role="tab"` ni `aria-selected`
  (`ProjectPage.tsx:206-228`); los `track-item` tampoco exponen selección.
- Checkboxes de runs de 15×15 sin label (`ProjectPage.tsx:416-427`).
- Tachos de Telegram global y Secretos sin `aria-label` ni `title`
  (`ChannelsPage.tsx:76`, `SecretsPage.tsx:73`).
- El chat del Asistente no tiene `role="log"`/`aria-live` (el flotante sí).
- El popover de modelos no cierra con Escape ni expone `aria-expanded`
  (`ModelPicker.tsx:26-32/51`).

**Fix/test:** labels visibles o `aria-label`, roles de tabs, `aria-selected`,
`aria-expanded`; auditoría con axe o el DOM. Test: `getByRole`/nombres
accesibles.

#### UI-18 · Texto `--faint` no alcanza contraste AA
**Categoría:** accesibilidad visual.

**Dato:** `#5f6b7a` sobre `#11151b` = **3.37:1** (AA pide 4.5:1 para texto
normal). Se usa en paths, hints, metadatos y labels de 9-11px
(`styles.css:10`, `.hint`, `.track-stage`, `.step-facts`, `.eyebrow`, etc.).
`--muted` (#8b97a8) sí pasa (6.18:1).

**Fix/test:** subir `--faint` a ~#7b8797 o limitarlo a texto ≥16px; verificar
contraste con el token final.

#### UI-19 · Plurales y backticks literales
**Categoría:** texto.
**Casos**
- «1 proyectos» (`HomePage.tsx:126`); «1 pasos» en Plan/Proyecto/Run
  (`PlanPage.tsx:189`, `ProjectPage.tsx:342/431`, `RunPage.tsx:245`).
- «¿Borrar 3 ejecución(es)?» (`ProjectPage.tsx:391`) y «día(s)/hora(s)»
  (`ProjectPage.tsx:1130-1132`).
- Backticks literales en el hint de secretos del proyecto
  (`ProjectPage.tsx:796/837`): se ve `` `NEXUS_*` `` en vez de `<code>`.
- «Explicame» sin tilde (`AssistantPage.tsx:283`).

**Fix/test:** helper de pluralización (`1 proyecto/2 proyectos`, etc.) y
`<code>` en los hints; test de snapshots/texto.

---

### Baja / observaciones

- **Runs limitados a 30 sin aviso:** `GET /api/projects/:id/runs` devuelve
  `ListRuns(..., 30)` (`internal/api/server.go:1866`). La UI no indica
  «últimos 30» ni ofrece paginar; con muchos runs el historial viejo es
  inaccesible. No es un bug de UI puro, pero conviene anotarlo para el paso 2.
- **Tabla del planner en 375:** el `.table-wrap` scrollea horizontal
  (321px cliente vs 729px contenido con 40 tareas); es intencional, pero el
  usuario pierde el contexto de la tarea al desplazarse. Evaluar columnas
  sticky.
- **FAB tapa acciones en mobile:** a 375 el botón flotante se superpone a
  «Refrescar»/filas al hacer scroll; el `padding-bottom` del `.main` solo
  protege el final del documento, no cada posición intermedia.
- **Rutas con mayúsculas:** `.eyebrow` aplica `text-transform: uppercase` a
  paths sensibles a mayúsculas (`/HOME/RAAS/DEV/NEXUS` en el header). Es solo
  visual, pero puede confundir al copiar/verificar una ruta.
- **`project_loaded` siempre true:** el server responde `project_loaded: true`
  siempre (`server.go:823`), por lo que el bloque «Todavía no hay secretos
  cargados» (`ProjectPage.tsx:799-801`) es código muerto.

---

## Qué NO se tocó / pendiente

- No se cambió código de producción ni `web/dist`; el build embebido se valida
  en el paso 4.
- No se crearon proyectos, tareas, planes, runs ni secretos reales; los casos
  A/B y los 500 usan intercepción de red.
- No se probó autenticación Basic en un navegador real más allá de las
  credenciales del contexto de Playwright.
- No se probó la ventana Picture-in-Picture real (sí el panel flotante embebido).
- No se probó audio/imagen del asistente.
- Queda para el paso 2: decidir cuáles de estos hallazgos entran en el fix de
  datos/estado (UI-01 a UI-13) y para el paso 3 los visuales/a11y (UI-06,
  UI-14 a UI-19).
