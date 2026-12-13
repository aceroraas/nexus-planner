# Fix bugs UI — Paso 2: datos y estado del cliente

Fecha: 2026-12-11
Alcance: cierre de los hallazgos de datos/estado del
[triage](triage.md) (UI-01 a UI-15). Sin cambios de contrato en el backend,
sin dependencias nuevas y sin tocar los bugs visuales/responsive/a11y que
corresponden al paso 3.

Verificación: `tsc --noEmit` limpio, `vite build` correcto y 35/35 checks de
Playwright contra el daemon real (`127.0.0.1:8080`, UI de `web/dist`).

---

## Bugs cerrados

| ID | Bug | Fix aplicado |
|---|---|---|
| UI-01 | Cambiar de proyecto mostraba datos del anterior | `AbortController` en Project/Plan/Run + `idRef` que descarta respuestas viejas. Se resetean proyecto, tareas, planes, runs y catálogos antes de pedir el nuevo. |
| UI-02 | Alertas conservaba el formulario de A y guardaba en B | `key={project.id}` en `TelegramAlertsPanel`, `useEffect` que resincroniza `draft` cuando llegan settings nuevos y Guardar deshabilitado hasta que haya cambios. |
| UI-03 | Error de `/api/projects` se veía como «0 proyectos» y redirigía al onboarding | `projectsLoaded` / `projectsError` separados en `App`; el bootstrap no navega si falló la lista, el sidebar muestra error + Reintentar y Home muestra el error en vez del vacío. |
| UI-04 | «Vacío» falso mientras cargaba (Home, Asistente, MCP, Telegram, Secretos, tabs) | `loading` inicial `true` + spinner hasta la primera respuesta; el vacío solo se renderiza si el fetch terminó OK. Asistente arranca en `loading=true`; los tabs del proyecto tienen loading/error propios. |
| UI-05 | Cambios sin guardar del plan se perdían sin aviso | `useBlocker` + `beforeunload` con `dirtyRef` (el ref evita que el blocker dispare después de guardar y ejecutar). |
| UI-06 | (visual) | Fuera de alcance; paso 3. |
| UI-07 | «Vence» mostraba un día antes | `formatDate` parsea la parte `YYYY-MM-DD` como fecha calendario local; el modal ya usaba `slice(0,10)`. |
| UI-08 | Guardar plan volvía al paso 1 | Se conserva el paso por posición; Guardar se deshabilita con `!dirty`; Ejecutar guarda primero si hay cambios y evita doble submit con `startingRef`. |
| UI-09 | Ejecuciones mostraba la etapa del primer paso | La fila usa `run.title` con fallback al nombre del plan. |
| UI-10 | Errores de mutaciones silenciosos o viejos | `runAction` centraliza try/catch y deduplicación; todas las mutaciones (tareas, planes, triggers, automatizaciones, secretos, Telegram, MCP, asistente) muestran error. Los `load` limpian el error al empezar y al tener éxito. |
| UI-11 | Tab Alertas en blanco al cargar o fallar | `telegramLoading` / `telegramError` con spinner, error y Reintentar. |
| UI-12 | opencode quedaba «online» si fallaba el polling | `statusError` en `App`; sidebar y Home muestran «opencode sin conexión» y el punto pasa a offline. |
| UI-13 | 404 con mensaje crudo | `errorFromResponse` genera mensajes legibles; las páginas traducen 404 a «no existe o fue borrado» y ofrecen Volver (Proyecto/Plan/Run). |
| UI-14 | Polling re-descargaba modelos/skills/secretos cada 2 s | `loadProject` separado de `loadCatalog`; el intervalo solo refresca proyecto. Los catálogos se piden al entrar y en Refrescar. |
| UI-15 | Se podía borrar un secreto global desde el proyecto | El tacho solo se renderiza para `scope !== 'global'` y `remove()` corta si es global. |

### Extras del mismo alcance

- **Errores de acción del asistente ya no desaparecen:** se separó el error de
  carga del chat (`loadError`) del error de una mutación (`actionError`); el
  polling de 2 s limpia solo el primero. Un envío fallido sigue visible.
- **Doble submit:** guardas por `busy`/`pending`/refs en formularios, borrados,
  reintentos, cancelación y ejecución de planes.
- **Listas que no se actualizaban:** crear/editar/borrar en Telegram global,
  Secretos globales y tareas del proyecto actualiza el estado local con la
  respuesta del backend; no depende de una recarga silenciosa.
- **Sin re-render innecesario:** `messagesEqual` + `memo` en `ChatMessage`
  evitan re-parsear Markdown en cada tick; `sameRun`, `sameTasks`, `samePlans` y
  `sameRuns` conservan las referencias cuando el polling devuelve lo mismo.
  Solo los estados dinámicos (run en curso, typing, spinners) se animan.
- **Animación de página sin salto:** `.page` pasó de `translateY` a fade; el
  contenido ya no se mueve bajo el cursor mientras monta.
- **Respuestas parciales:** el asistente usa `Promise.allSettled`; si falla el
  job pero no los mensajes (o al revés), se conserva la parte que sí llegó.

---

## Archivos tocados

| Archivo | Cambio |
|---|---|
| `web/src/api.ts` | `ApiError`, lectura robusta de cuerpos de error, mensajes por status, aborts re-lanzados, respuestas vacías/JSON inválido. |
| `web/src/errors.ts` | `ApiError`, `isAbortError`, `isNotFound`, `friendlyError`. |
| `web/src/types.ts` | `last_run_status` tipado como `RunStatus`; `RunStep.approval` y `Channel/TelegramChannel.updated_at` alineados con `internal/planner/types.go` y `internal/api/server.go`. |
| `web/src/App.tsx` | Estados de carga/error de proyectos y de opencode; bootstrap sin falso onboarding; reintentos. |
| `web/src/main.tsx` | `createBrowserRouter` para habilitar `useBlocker`. |
| `web/src/pages/ProjectPage.tsx` | Aborts, `idRef`, polling liviano, estados por tab, mutaciones con error, título de runs, fecha, secretos globales, actualización local de tareas y borrado de código muerto (`ChannelPanel`). |
| `web/src/pages/PlanPage.tsx` | Abort, 404, guard de salida, guardar conserva paso, catálogos con error, doble submit. |
| `web/src/pages/RunPage.tsx` | Abort, 404/plan faltante aislado, dedupe de cancelar/reintentar/borrar, comparación de runs para no re-renderizar. |
| `web/src/pages/AssistantPage.tsx` | Loading real, error de carga vs acción, reintento, `Promise.allSettled`, mensajes comparados. |
| `web/src/pages/ChannelsPage.tsx` | Loading/error, alta/edición/borrado optimistas desde la respuesta. |
| `web/src/pages/SecretsPage.tsx` | Loading/error, alta/borrado optimistas, tacho con `aria-label` pendiente para paso 3. |
| `web/src/pages/MCPPage.tsx` | Loading real y limpieza del error viejo tras refrescar. |
| `web/src/pages/HomePage.tsx` | Loading/error/vacío reales, plurales y reintento. |
| `web/src/components/Chat.tsx` | `memo` + comparación de mensajes para no re-renderizar contenido estático. |
| `web/src/components/FloatingAssistant.tsx` | Error de polling separado del error de envío, `Promise.allSettled`, comparación de mensajes. |
| `web/src/styles.css` | Fade de página sin desplazamiento; el resto visual queda para el paso 3. |

No se modificó el backend, `data/` ni los endpoints. `web/dist` se regeneró
localmente solo para verificar; el build embebido en el binario es el paso 4.

---

## Cómo verificarlo a mano

Con el daemon levantado (`NEXUS_WEB_DIR=web/dist`) y credenciales Basic:

1. **Cruce de proyecto:** abrir A con la API demorada 3 s (DevTools → Network →
   throttling o un proxy), navegar a B. El header y las tareas deben ser de B.
2. **Alertas:** abrir A → Alertas (chat `-111`), ir a B (chat `-222`). El input
   debe mostrar `-222`; Guardar debe estar deshabilitado; al cambiarlo, el `PUT`
   de B debe llevar el valor de B.
3. **API caída:** bloquear `GET /api/projects` y recargar `/`. Debe quedar en
   Home con «No pude cargar las carpetas» + Reintentar, sin «0 proyectos» ni
   redirección al asistente.
4. **Carga:** demorar `/api/opencode/mcps`, `/api/secrets`, `/api/telegram/channels`
   o `/api/assistant/global/messages`. Debe verse un spinner, nunca el mensaje
   de «vacío» antes de la respuesta.
5. **Plan sin guardar:** editar el título o un paso y navegar por el sidebar.
   Debe pedir confirmación; Cancelar debe mantener la edición. Guardar y luego
   Ejecutar no debe mostrar ese cartel.
6. **Plan guardado:** seleccionar el paso 3, guardar. Debe seguir en el paso 3.
7. **Ejecuciones:** el título de cada fila debe ser el del run («Fix bugs UI»),
   no la etapa (`triage`).
8. **Vencimiento:** tarea con `due_at = 2026-12-12T00:00:00Z`. Tabla y modal
   deben mostrar 12 dic / 12/12/2026 en TZ `America/Argentina/Buenos_Aires`.
9. **Error de mutación:** interceptar `PATCH /api/tasks/:id` con 500. El select
   vuelve al estado anterior y aparece el error 500 en pantalla.
10. **Error viejo:** hacer fallar `GET /api/opencode/mcps`, luego Refrescar con
    la API sana. La lista carga y el `error-box` desaparece.
11. **Alertas sin respuesta:** demorar/abortar `/telegram`. Spinner primero,
    error con Reintentar después; nunca un tab vacío.
12. **opencode:** abortar solo `/api/opencode/status` y esperar 5 s. Sidebar y
    Home deben decir «opencode sin conexión».
13. **404:** `/projects/no-existe`, `/plans/no-existe`, `/runs/no-existe`.
    Mensaje de dominio y botón Volver al inicio.
14. **Polling:** con un plan `running`, contar requests 5 s. `/api/models`,
    `/api/skills` y `/api/secrets` deben pedirse una sola vez.
15. **Asistente:** interceptar el `POST` de mensajes con 500. El error debe
    seguir visible después de 2–3 s (no lo borra el polling).
16. **Secretos globales:** en Proyecto → Secretos, una fila global no debe
    tener tacho; en `/secrets` sí se puede borrar.

### Automatizado

- `/tmp/opencode/ui-triage/verify-step2.mjs` → **27/27** (cruce A/B, Alertas,
  Home caído, MCP lento y recuperado, PATCH 500, plan, runs, fecha, 404,
  guard de salida y polling).
- `/tmp/opencode/ui-triage/verify-step2-extra.mjs` → **8/8** (error del
  asistente persistente, alta optimista de Telegram/Secretos, guardar+ejecutar
  sin cartel y navegación sin `pageerror`).
- `cd web && npm run typecheck && npm run build`.

---

## Notas de backend (no se corrigieron)

- `DELETE /api/secrets/:id` no valida `scope` (`internal/api/server.go:898-904`).
  La UI ya oculta el borrado de globales desde un proyecto, pero la API sigue
  permitiéndolo si se llama directo.
- `GET /api/projects/:id/secrets` devuelve `project_loaded: true` siempre
  (`server.go:823`), así que el bloque «Todavía no hay secretos cargados» queda
  como código muerto. No rompe nada.
- `GET /api/projects/:id/runs` devuelve como máximo 30 runs
  (`server.go:1866`) sin indicarlo en la UI.
- `due_at` se sigue guardando como timestamp UTC medianoche; la UI lo trata
  como fecha calendario. Si en el futuro se admiten vencimientos con hora, hay
  que distinguir ambos casos.

## Pendiente

- Paso 3: mobile 375 px (Plan/Run), modales con Escape/foco, labels/ARIA,
  contraste `--faint`, plurales y backticks.
- Paso 4: build embebido en el binario y verificación final.
