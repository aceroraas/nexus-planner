# Asistente flotante global

- **Slug:** `asistente-flotante`
- **Estado:** implementado y verificado — paso 6 de 6 (ver `resultado.md`)
- **Fuente:** tarea `Asistente FLotante` (`df5256ba-cd21-451c-a3e3-0e5ec3d967b3`), plan `Ciclo de feature end-to-end (plantilla)` (`4f8132f6-86f1-4e83-8f5b-b5536c5e0588`).
- **Fecha:** 2026-12-11

## Brief

> haz que el asistente tanto en pantalla desktop o mobile, aparte de su seccion individual como ya esta ahora, tenga un boton flotante global que se pueda ver desde cualquier pagina, y tenga contexto de la pagina en la que estoy, para ayudame, los cambios seran en forma de boton y ventana flotante, que pueda abrir cuando le de click, para continuar conversaciones mientras me muevo por toda la interfaz.
>
> al finalizar este proceso, con el plan. vas a lanzar el plan fix bugs UI y fix bugs backend para revisar que lo desarrollador no tenga fallos

## Problema

El asistente global ya existe, pero su entrada principal es la pantalla `/assistant`. Para consultarlo hay que salir de la página que se está mirando. La ventana flotante actual (Document Picture-in-Picture o popup) también se abre solo desde esa pantalla y no sabe qué página está viendo la persona. Eso corta el flujo: se pierde el lugar y hay que explicar a mano un contexto que la UI ya conoce.

## Usuarios

- Persona que opera Nexus en desktop o mobile, detrás de Basic Auth.
- No hay roles ni permisos nuevos.
- El asistente sigue siendo global (no pertenece a un proyecto), pero debe poder razonar sobre el proyecto, plan o run de la página actual.

## Estado actual (solo lectura)

- `internal/assistant/assistant.go`: sesión global persistente, turnos en segundo plano (`StartGlobalReply`), historial en SQLite y prompt global con proyectos, planes y tareas.
- `POST /api/assistant/global/messages` acepta `text` y `files`; no acepta contexto de página.
- `web/src/components/FloatingAssistant.tsx` y `web/src/floating.tsx`: panel/ventana flotante que reutiliza el chat global.
- `web/src/pages/AssistantPage.tsx`: botón `Flotante` (PiP en Chrome/Edge; popup en el resto).
- `web/src/App.tsx`: no hay disparador global; la ventana no se puede abrir desde otras rutas.
- `web/src/main.tsx`: `/floating` renderiza solo el panel, fuera del shell.

## Alcance

Entra:

1. Disparador flotante global en el shell de la app, visible en todas las rutas.
2. Panel flotante dentro de la app, abrible y cerrable sin navegar, usable en desktop y mobile.
3. La misma conversación global de `/assistant`, con continuidad al navegar, cerrar/reabrir y recargar.
4. Contexto de la página actual enviado en cada turno y usado por el asistente.
5. Estados de UI: vacío, cargando, enviando, ocupado y error.
6. Tests y documentación.

No entra: ver [No-goals](#no-goals).

## Supuestos de alcance

Se explicitan para no inventar comportamiento; el gate de diseño puede corregirlos antes de implementar.

- **Contexto de página** = ruta actual + entidad visible (id y nombre de proyecto, plan o run). No incluye el DOM completo, el historial ni contenido de formularios.
- **Ventana flotante** = panel dentro de la app. La ventana PiP existente puede conservarse como atajo de desktop, pero no es requisito del botón global.
- **Un solo hilo global**, compartido con `/assistant`; Telegram comparte el mismo backend pero no recibe contexto de página.
- El botón también aparece en `/assistant`, por consistencia con "desde cualquier página".
- El panel flotante no agrega adjuntos en esta iteración; los adjuntos siguen en `/assistant`.

## Criterios de aceptación

### CA-1 — Botón global en todas las rutas

En desktop (1280×800) y mobile (375×812) existe un botón flotante con nombre accesible `Abrir asistente` en `/`, `/assistant`, `/projects/:id`, `/plans/:id`, `/runs/:id`, `/channels`, `/secrets` y `/mcp`. Es visible sin hacer scroll, queda por encima del contenido y no tapa la acción primaria de la página.

**Verificación:** matriz manual de 8 rutas × 2 tamaños, con captura. En la consola del navegador, `document.querySelector('button[aria-label="Abrir asistente"]')` devuelve un elemento y su `getBoundingClientRect()` queda dentro del viewport. `cd web && npm run build` compila sin errores.

### CA-2 — Abrir y cerrar sin navegar

Un click abre el panel flotante sin cambiar la URL ni desmontar la página. El mismo botón o `Esc` lo cierra; al cerrar, el foco vuelve al botón. Al abrirlo de nuevo, la conversación sigue visible.

**Verificación:** manual en `/plans/:id`: click, comprobar que la URL no cambió, cerrar con `Esc`, reabrir y ver los mismos mensajes. Repetir con el botón de cerrar y con el toggle.

### CA-3 — Un solo hilo, persistente

El panel y `/assistant` muestran el mismo hilo global. Un mensaje enviado desde el panel en cualquier ruta aparece en `/assistant` y viceversa. Navegar, cerrar el panel o recargar la página no borra ni duplica mensajes.

**Verificación:** enviar un mensaje desde `/projects/:id`, abrir `/assistant` y verlo; enviar desde `/assistant`, abrir el panel en `/runs/:id` y verlo. Contar mensajes con `curl -s -u "$NEXUS_AUTH_USER:$NEXUS_AUTH_PASSWORD" http://127.0.0.1:8080/api/assistant/global/messages` antes y después de recargar: el total se mantiene.

### CA-4 — El turno sigue en segundo plano

Si se envía un mensaje y se navega o se cierra el panel antes de la respuesta, el turno sigue. Al reabrir, la respuesta está. No se puede enviar dos veces el mismo turno: mientras el job está `running`, el composer queda deshabilitado y un segundo POST devuelve `409`.

**Verificación:** enviar, navegar a otra ruta, esperar y reabrir el panel. Consultar `GET /api/assistant/global/job`: pasa de `running` a `completed` o `failed`. Hacer doble click en enviar y comprobar que solo hay un mensaje de usuario. Con el job corriendo, un POST adicional a `/api/assistant/global/messages` responde `409 asistente ocupado`.

### CA-5 — Contexto de página en el request

Cada turno enviado desde la web incluye un objeto `context` con `route` y, cuando corresponde, `project_id`, `plan_id`, `run_id` y `title`. El backend lo acepta como campo opcional: sin `context`, el endpoint sigue funcionando para Telegram y clientes viejos. El prompt lo marca como contexto de la página actual y aclara que aplica solo a ese mensaje.

**Verificación:** en DevTools → Network, el POST hecho desde `/plans/:id` incluye los campos esperados. `curl` con `context` y sin `context` devuelve `200`. `go test ./internal/assistant -run PageContext` pasa y afirma que el prompt contiene la ruta, el nombre de la entidad y la aclaración de que el contexto es solo para ese turno.

### CA-6 — El asistente usa el contexto correcto y no queda pegado

Preguntar «¿Qué página estoy viendo?» en `/projects/:id` responde con el proyecto; en `/plans/:id`, con el plan y su proyecto; en `/runs/:id`, con el run; en `/secrets` responde «Secretos» sin mencionar el proyecto anterior. Si se navega a otra página y se vuelve a preguntar, la respuesta refleja la página nueva. Si se navega mientras un turno está en curso, ese turno conserva el contexto de origen.

**Verificación:** guion manual de 4 turnos, uno por ruta, comprobando que aparecen los nombres correctos. Repetir después de navegar para demostrar que el contexto se actualiza. Enviar desde un plan y navegar a otro mientras responde: la respuesta debe seguir hablando del plan de origen.

### CA-7 — Contexto acotado y sin datos sensibles

El `context` enviado solo contiene ruta, ids y nombres visibles. No incluye valores de secretos, tokens de Telegram, contraseñas, contenido de campos de formulario ni historial de mensajes.

**Verificación:** con al menos un secreto cargado, abrir `/secrets`, enviar un mensaje e inspeccionar el payload en Network: no aparece el valor del secreto ni el token. Revisar el builder de contexto y confirmar que usa una allowlist de campos.

### CA-8 — Sin regresiones en el asistente existente

`/assistant` sigue funcionando: carga historial, envía, adjunta archivos, limpia el chat, guarda modelo/effort y muestra el aviso de respuesta. El asistente por proyecto y el chat de runs no cambian. Telegram sigue usando el asistente global sin contexto de página.

**Verificación:** recorrido manual de las acciones de `/assistant`. `go test ./...` incluye `internal/telegram` y `internal/planner`. Si hay un canal de Telegram configurado, enviar un mensaje y comprobar que responde igual que antes.

### CA-9 — Responsive y accesible

En 375×667 y 1280×800 el botón mide al menos 44×44 px en mobile, el panel queda dentro del viewport, el composer es usable y no hay scroll horizontal. El botón tiene `aria-label`, el panel se cierra con `Esc` y con un botón, y el foco es visible.

**Verificación:** DevTools en modo dispositivo; en consola, `document.documentElement.scrollWidth <= window.innerWidth`. Recorrido con Tab y `Esc`, comprobando el foco.

### CA-10 — Build y tests verdes

El cambio no rompe el binario ni la UI embebida.

**Verificación:** `go build ./...`, `go vet ./...`, `go test -race ./...`, `cd web && npm run build` y `make build` terminan con código 0. Abrir el binario real y comprobar que sirve la UI nueva (hard reload).

### CA-11 — Documentación actualizada

La sección `Asistente` de `README.md` menciona el botón global y el contexto de página. Al cerrar el plan existe `docs/features/asistente-flotante/resultado.md` con la evidencia de cada criterio y los pendientes.

**Verificación:** `grep -n "flotante\|contexto de la página" README.md` muestra la actualización y `test -f docs/features/asistente-flotante/resultado.md` pasa al final del plan.

## No-goals

- No crear una conversación por página ni múltiples hilos; sigue habiendo un único hilo global.
- No cambiar el asistente por proyecto (`/api/assistant/{projectID}/messages`) ni el chat de runs.
- No persistir el contexto de página en SQLite ni agregar una migración de esquema.
- No tocar `runs` ni `run_steps`: la historia de runs sigue siendo inmutable.
- No agregar adjuntos, audio o imágenes al panel flotante; eso sigue en `/assistant`.
- No enviar contexto de página a Telegram ni agregar comandos nuevos al bot.
- No crear una extensión de navegador ni una app nativa.
- No reemplazar la ventana PiP existente; puede quedar como atajo de desktop.
- No ejecutar los planes `Fix bugs UI` ni `Fix bugs backend` dentro de este plan; se lanzan después, como cierre operativo.

## Riesgos y dependencias

### Riesgos

- **Compatibilidad de la ventana:** Document Picture-in-Picture no existe en mobile, Safari ni Firefox. Mitigación: el panel in-app es obligatorio; PiP queda opcional.
- **Contexto pegado:** usar solo `window.location` puede no re-renderizar en navegación SPA. Mitigación: tomar la ruta del router y capturar el contexto al enviar, no al recibir la respuesta.
- **Sesión compartida con Telegram:** el contexto de una página web queda en el historial de la sesión global. Mitigación: etiquetarlo como contexto del turno actual y pedir al modelo ignorarlo cuando no venga; si aparece contaminación, el diseño debe evaluar una sesión separada (perdería continuidad con `/assistant`).
- **Turno único global:** el asistente responde un turno a la vez y devuelve `409` si está ocupado. Mitigación: el panel muestra el estado ocupado, conserva el texto y no hace doble submit.
- **Layout:** el botón o el panel pueden tapar acciones, el toast o el composer en mobile. Mitigación: z-index definido, `env(safe-area-inset-bottom)`, 44 px de tap target y matriz visual.
- **Privacidad:** serializar el estado de la página puede filtrar secretos o tokens. Mitigación: allowlist de campos y revisión explícita del payload.
- **Build embebido:** los cambios de UI no se ven hasta compilar `web/dist` y reconstruir el binario. Mitigación: `make build` y hard reload en la verificación.
- **Nondeterminismo del LLM:** la respuesta a «¿qué página estoy viendo?» puede variar. Mitigación: test determinista del prompt y verificación por presencia de nombres, no por frase exacta.

### Dependencias

- Endpoints existentes: `GET/POST/DELETE /api/assistant/global/messages`, `GET /api/assistant/global/job`, `GET/PUT /api/assistant/settings`.
- Componentes existentes: `FloatingAssistant`, `ChatMessage`, `AssistantPage` y el shell de `App`.
- Basic Auth, SQLite y el job en segundo plano del asistente global.
- Go 1.26, React 19 y Vite 8.
- No se espera migración de esquema. Si el contexto necesitara persistirse, sería otro diseño con migración y quedaría fuera de este alcance.
- Los planes `Fix bugs UI` y `Fix bugs backend` ya existen; se lanzan al terminar este plan.

## Plan de cambio (paso 2 — recon)

### Cómo funciona hoy (confirmado en código)

- `internal/assistant/assistant.go` mantiene una sola sesión global (`assistant_global_session` en `app_settings`) y un solo job (`busy atomic.Bool` + `GlobalJob`). `StartGlobalReply` guarda el mensaje de usuario, crea el job y lanza `runGlobalJob` en un goroutine que no depende del request HTTP.
- `globalTurn` arma el prompt con `globalPrompt`, que hoy recibe solo `text`. El prompt incluye `systemContext` (máquina, opencode, modelo) y `globalContext` (proyectos, planes y tareas, recortados a 30/20/20 por proyecto).
- `POST /api/assistant/global/messages` decodifica `{text, files}` con `decode`, que aplica `DisallowUnknownFields`. `GET /global/job` devuelve el estado y `GET /global/messages` el historial. No hay campo de contexto.
- `web/src/components/FloatingAssistant.tsx` ya resuelve el chat global, el polling y el estado ocupado; está pensado como pantalla completa (`height: 100vh`) y se monta en `/floating` (`web/src/main.tsx`) o dentro de la ventana Document PiP (`web/src/floating.tsx`). No recibe ruta ni contexto.
- `web/src/App.tsx` es el shell con el router, el sidebar, el aviso `app-toast` y el polling del job global. No tiene disparador ni panel flotante.
- `web/src/pages/AssistantPage.tsx` usa el mismo hilo global, adjuntos, modelo/effort y el botón `Flotante` (PiP/popup). Envía `{text, files}` sin contexto.
- `web/src/pages/ProjectPage.tsx`, `PlanPage.tsx` y `RunPage.tsx` cargan la entidad por `useParams` y ya tienen su nombre/id en estado, pero no lo publican a ningún lado.
- `internal/planner/store.go`: `global_assistant_messages` no tiene columna de contexto y no hay FK; `assistant_messages` cae en cascada con el proyecto. `runs` y `run_steps` no se tocan.
- La UI embebida sale de `internal/webui/dist` (copia de `web/dist` que hace `make web`). `cmd/nexusd/main.go` solo cablea los servicios; no requiere cambios.

### Diseño del cambio

**Backend (mínimo y opcional)**

1. Agregar a `internal/assistant` un tipo cerrado:

```go
type PageContext struct {
    Route     string `json:"route,omitempty"`
    ProjectID string `json:"project_id,omitempty"`
    PlanID    string `json:"plan_id,omitempty"`
    RunID     string `json:"run_id,omitempty"`
    Title     string `json:"title,omitempty"`
}
```

Es una allowlist de cinco campos. No se aceptan `path`, `description`, `steps`, `secrets`, `output`, `files` ni ningún objeto completo de proyecto/plan/run.

2. `StartGlobalReply(ctx, text, files, page *PageContext)`: el contexto se captura en el request y se pasa por valor al goroutine (`runGlobalJob` → `globalTurn` → `globalPrompt`). No se guarda en el job, no se persiste y no se devuelve en `GET /global/job`. Así el turno conserva el contexto de origen aunque la persona navegue.

3. `GlobalReplyWithFiles` (Telegram) conserva su firma actual y llama a `globalTurn(..., nil)`. No se toca `internal/telegram`.

4. Separar el prompt en una función pura testeable:

```go
func (s *Service) globalPrompt(ctx context.Context, text string, page *PageContext) string
func globalPromptText(system, global string, page *PageContext, text string) string
func pageContextPrompt(page *PageContext) string
```

`pageContextPrompt` devuelve `""` si no hay contexto. Si hay, agrega después de `globalContext`:

```text
Contexto de la página actual (solo para este mensaje; ignorá cualquier bloque de contexto de página anterior y no lo arrastres a turnos siguientes):
{"route":"...","project_id":"...","plan_id":"...","run_id":"...","title":"..."}
Si la persona pregunta qué página está viendo, respondé con este contexto. Si no alcanza, decilo.
```

Se recortan longitudes (ruta/título ≤ 300, ids ≤ 100) y se hace `TrimSpace`. El contexto es dato, no instrucción.

5. `POST /api/assistant/global/messages` suma al struct de entrada:

```go
Context *assistant.PageContext `json:"context"`
```

y lo pasa a `StartGlobalReply`. Sin `context` el endpoint sigue aceptando el body actual. No hay rutas nuevas ni cambios en `GET /global/messages` o `/global/job`.

**Frontend**

1. `web/src/types.ts`: `PageContext` con los mismos cinco campos opcionales.
2. `web/src/api.ts`: `globalAssistantSend(text, files = [], context?: PageContext)`. Si no hay contexto, el body queda exactamente como hoy (`{text, files}`).
3. `web/src/pageContext.ts` (nuevo): `resolvePageContext(pathname): Promise<PageContext>`.
   - `/projects/:id` → `project_id` + `title` (nombre del proyecto).
   - `/plans/:id` → `plan_id` + `project_id` + `title` (nombre del plan); el proyecto sale de `plan.project_id`.
   - `/runs/:id` → `run_id` + `plan_id` + `project_id` + `title` (`run.title` o nombre del plan).
   - Rutas fijas → solo `route` + `title`: `/` Inicio, `/assistant` Asistente, `/channels` Telegram, `/secrets` Secretos, `/mcp` MCP, `/floating` Asistente flotante.
   - Cada fetch tiene fallback: si falla, devuelve `{route, title}` y nunca bloquea el envío. Solo se copian los campos de la allowlist; no se hace spread de la respuesta de la API. `route` es `pathname`, nunca `location.href`, `search` ni `hash`. El título es el persistido: no lee formularios ni cambios sin guardar.
4. `web/src/components/FloatingAssistant.tsx`: props opcionales `embedded`, `onClose`, `getPageContext`. En `send`, resuelve el contexto con la ruta capturada al hacer click y lo manda en el POST. Agrega `role="dialog"`, `aria-label="Asistente"`, foco inicial en el textarea y botón de cerrar cuando es panel in-app; `App` es quien escucha `Esc` y llama a `onClose`. En PiP y `/floating` usa el mismo callback con la ruta del opener o `/floating`, sin cambiar el layout de pantalla completa.
5. `web/src/App.tsx`: botón fijo `<button aria-label="Abrir asistente" aria-expanded=... aria-controls="floating-assistant-panel">`, panel montado fuera de `<Routes>` (no se desmonta al navegar), cierre con `Esc`/botón y devolución de foco al botón. El toast de respuesta se oculta con el panel abierto y se corre hacia arriba para no tapar el botón. No se toca el router ni las rutas.
6. `web/src/pages/AssistantPage.tsx`: el envío de `/assistant` también incluye `{route:'/assistant', title:'Asistente'}`. Conserva adjuntos, modelo/effort, limpiar chat y el botón PiP.
7. `web/src/styles.css`: `.assistant-fab` (56 px desktop, ≥ 44 px mobile, `env(safe-area-inset-bottom)`), `.floating-panel` (fixed, `min(400px, calc(100vw - 24px))`, `min(640px, calc(100dvh - 120px))`, z-index 45), variante mobile, y ajuste de `.app-toast` (`bottom: calc(92px + env(safe-area-inset-bottom))`). Sin scroll horizontal.
8. `web/src/main.tsx` y `web/src/floating.tsx`: solo pasan `getPageContext` al componente (`/floating` con ruta estática; PiP con la ruta del opener). El layout de pantalla completa y el resto del comportamiento no cambian.

### Archivos a tocar

| Archivo | Cambio |
|---|---|
| `internal/assistant/assistant.go` | `PageContext`, plumbing de `StartGlobalReply`, prompt de contexto |
| `internal/assistant/assistant_test.go` | **nuevo**: tests de `PageContextPrompt` (con/sin contexto, allowlist, solo-este-turno) |
| `internal/api/server.go` | campo opcional `context` en el POST global y paso a `StartGlobalReply` |
| `web/src/types.ts` | tipo `PageContext` |
| `web/src/api.ts` | parámetro `context` en `globalAssistantSend` |
| `web/src/pageContext.ts` | **nuevo**: resolución por ruta con allowlist y fallback |
| `web/src/components/FloatingAssistant.tsx` | modo panel, cierre, foco y contexto por turno |
| `web/src/App.tsx` | botón global, panel, Esc/foco, toast |
| `web/src/pages/AssistantPage.tsx` | contexto de `/assistant` en el envío |
| `web/src/main.tsx` | `getPageContext` para `/floating` |
| `web/src/floating.tsx` | `getPageContext` con la ruta del opener en la PiP |
| `web/src/styles.css` | FAB, panel, mobile, toast |
| `README.md` | sección Asistente (al cierre del plan) |
| `docs/features/asistente-flotante/resultado.md` | evidencia y pendientes (al cierre) |

No se tocan `internal/planner`, `internal/runner`, `internal/opencode`, `internal/telegram` ni `cmd/nexusd`.

### Tipos, rutas y migración

- **Tipos nuevos:** `assistant.PageContext` (Go) y `PageContext` (TS). No cambia `planner.AssistantMessage`, `GlobalJob` ni `AssistantJob`.
- **Firmas que cambian:** `Service.StartGlobalReply` (un parámetro extra), `globalTurn`, `runGlobalJob`, `globalPrompt`, `api.globalAssistantSend` (parámetro opcional) y las props de `FloatingAssistant`. `GlobalReplyWithFiles` no cambia.
- **Rutas:** ninguna nueva. Se extiende el contrato de `POST /api/assistant/global/messages` de forma retrocompatible.
- **Esquema:** sin migración. No se agregan columnas ni tablas; el contexto vive solo en memoria durante el turno y en el texto del prompt de esa sesión.
- **Persistencia:** el historial global sigue igual. El contexto no aparece en `GET /global/messages`.

### Cómo se verifica cada criterio

| CA | Implementación | Verificación |
|---|---|---|
| CA-1 | FAB en `App`, fuera de `<Routes>` | matriz 8 rutas × 2 tamaños; `button[aria-label="Abrir asistente"]` |
| CA-2 | panel fixed + estado `assistantOpen`; Esc/cierre | click, URL intacta, Esc, reapertura y foco |
| CA-3 | mismo `globalAssistantMessages`/`globalAssistantSend` | mensaje cruzado panel ↔ `/assistant`; recarga sin duplicar |
| CA-4 | job global existente; el turno vive en el backend | navegar/cerrar durante el turno; `GET /global/job`; doble submit y 409 |
| CA-5 | `context` opcional en POST y prompt | Network + `curl` con/sin `context` + `go test -run PageContext` |
| CA-6 | `resolvePageContext` al enviar; snapshot en el goroutine | guion de 4 rutas + navegación durante el turno |
| CA-7 | allowlist de cinco campos, sin spreads | inspección de payload en `/secrets`; test del bloque de prompt |
| CA-8 | firmas viejas y flujo de `/assistant` conservado | recorrido de adjuntos/modelo/limpiar; `go test ./...` |
| CA-9 | CSS responsive, `aria-label`, Esc, foco visible | 375×667 y 1280×800; Tab/Esc; `scrollWidth <= innerWidth` |
| CA-10 | sin dependencias nuevas | `go build`, `go vet`, `go test -race`, `npm run build`, `make build` |
| CA-11 | README + `resultado.md` | `grep` y `test -f` al cierre |

### Riesgos y trampas (ordenados por impacto)

1. **`DisallowUnknownFields` en `decode`.** Si el handler no declara `context`, el POST de la UI falla con `400 invalid JSON body: unknown field "context"`. El decodificador es estricto también en structs anidados: cualquier campo extra dentro de `context` rompe el request. Hay que mantener alineados el struct Go, el tipo TS y el builder.
2. **Contexto viejo o capturado tarde.** No usar `window.location` en render ni resolver el contexto al recibir la respuesta. Se captura la ruta del router al hacer click, se resuelve ahí y se pasa por valor al goroutine; navegar después no cambia el turno en curso.
3. **Fuga de secretos o datos internos.** No hacer `...project`, `...plan` ni `...run`: esos objetos traen `path`, `description`, `steps`, `secrets`, `output` y errores. Solo los cinco campos de la allowlist. Revisar el payload en `/secrets` con un secreto cargado.
4. **Contaminación del hilo global.** El prompt queda en la transcripción de la sesión opencode y el modelo lo ve en turnos siguientes. El texto debe decir explícitamente que el contexto es solo de ese mensaje; si aun así se pega, la alternativa (sesión separada) rompe la continuidad con `/assistant` y queda fuera de alcance.
5. **`FloatingAssistant` fuera del Router.** En `/floating` y en la PiP no hay `BrowserRouter`; llamar `useLocation` ahí revienta. La ruta se pasa como prop desde `App` o se resuelve en el callback, nunca dentro del componente compartido.
6. **Layout y solapamientos.** El toast actual vive en `bottom: 18px`, justo donde iría el FAB. Hay que correrlo o ocultarlo con el panel abierto; el panel debe usar `dvh`, `env(safe-area-inset-bottom)`, z-index 45 (debajo del modal 50) y un tap target ≥ 44 px.
7. **`validateStepDirs` y el flujo de planes.** No se agrega contexto a `planInput`, `cleanSteps` ni `planner.Step`. Si se reutiliza `PageContext` por error en el payload de planes, `validateStepDirs` rechaza carpetas y `cleanSteps` descarta pasos sin título; este cambio no debe tocar ese camino.
8. **Campos opcionales y compatibilidad.** `context` debe ser puntero/opcional en Go y opcional en TS. Telegram y clientes viejos siguen mandando `{text, files}`. Un `context: null` o `{}` no debe cambiar el prompt.
9. **Borrados en cascada y entidades efímeras.** El contexto guarda ids que pueden dejar de existir (proyecto/plan/run borrado) entre abrir la página y enviar. No validar contra la DB ni agregar FK: es un snapshot de UI. No tocar `assistant_messages` ni `global_assistant_messages`.
10. **Regresión de runs y sesiones.** No cambiar `runs`, `run_steps`, `runner`, `opencode.Client` ni `deleteSessions`. El chat de runs y el asistente por proyecto no reciben contexto. `GET /global/job` debe conservar su forma para no romper el polling de `App`, `AssistantPage` y `FloatingAssistant`.
11. **Presencia duplicada.** El panel monta su propio heartbeat de presencia. `WebActive` usa OR entre clientes, así que el heartbeat de `App` mantiene la visibilidad; no reutilizar el mismo `client_id` ni mandar `visible:false` global al cerrar el panel.
12. **Doble submit.** El guard actual es `posting` local + `sending` del job + `409` del backend. El panel y `/assistant` pueden competir por el mismo turno: no quitar el 409 ni agregar reintentos automáticos; conservar el texto si falla.
13. **Build embebido.** `npm run build` solo actualiza `web/dist`; el binario usa `internal/webui/dist`. Hay que ejecutar `make build` (o `make web` + copia) y hacer hard reload. El binario con `webDir` en disco prioriza `web/dist` sobre el embed.
14. **Accesibilidad/foco.** El `aria-label` del FAB debe ser siempre `Abrir asistente` (CA-1 lo consulta), con `aria-expanded` para el estado. Al cerrar, devolver el foco al FAB. `Esc` no debe competir con un modal abierto: si el modal ya consumió el evento, no cerrar el panel.

### Lo que no se debe romper

- `/assistant`: historial, envío, adjuntos, limpiar chat, modelo/effort, aviso de respuesta y botón PiP/popup.
- Asistente por proyecto (`/api/assistant/{projectID}/messages`) y chat de runs (`/api/runs/{id}/chat`): no reciben contexto ni cambian de firma.
- Telegram: usa `GlobalReplyWithFiles` sin contexto; el bot y sus tests no se tocan.
- Runs históricos y sesiones: `runs`, `run_steps`, `run_sessions` y `assistant_sessions` quedan intactos; no se borran sesiones al cerrar el panel.
- Job global: un solo turno, `409 asistente ocupado`, `GET /global/job` con la misma forma y el mismo `ResetGlobalJob` al limpiar.
- Basic Auth, polling cada 1,8–2 s, tema oscuro y layout mobile existente.

### Fuera de alcance de este plan

- Persistir el contexto o agregar columnas/tablas/migración.
- Hilos por página, múltiples conversaciones o memoria de contexto entre turnos.
- Adjuntos, audio o imágenes en el panel flotante.
- Contexto de página para Telegram, asistente por proyecto o chat de runs.
- Streaming/SSE/WebSocket; se mantiene el polling actual.
- Cambios en `internal/planner`, `internal/runner`, `internal/opencode` o `cmd/nexusd`.
- Reemplazar o eliminar la ventana PiP; queda como atajo de desktop.
- Rediseñar `/assistant` o el shell más allá del FAB y el panel.
- Tests E2E de navegador automatizados (no hay harness en el repo); la matriz es manual.
- Ejecutar los planes `Fix bugs UI` y `Fix bugs backend`; se lanzan después del cierre.

## Diseño (paso 3 — gate de aprobación)

> **Estado: propuesto. No se escribe código hasta que este diseño se apruebe.**
> Si se rechaza, se itera este spec y se vuelve a presentar; no se toca código.

### 1. Contrato HTTP

No hay rutas nuevas. Se extiende un único endpoint de forma retrocompatible.

| Método y ruta | Cambio | Request | Response OK | Errores |
|---|---|---|---|---|
| `POST /api/assistant/global/messages` | **extendido** con `context` opcional | `{text, files?, context?}` | `200 {user, job}` | `400` JSON inválido o campo desconocido; `400` texto vacío; `401` Basic Auth; `409` asistente ocupado; `503` asistente no disponible; `500` error inesperado |
| `GET /api/assistant/global/messages` | sin cambios | — | `200 {data: AssistantMessage[]}` (últimos 100, orden ascendente) | `401`; `500` |
| `GET /api/assistant/global/job` | sin cambios | — | `200 {job: AssistantJob}` | `401` |
| `DELETE /api/assistant/global/messages` | sin cambios | — | `204` | `401`; `409` si hay un turno corriendo; `500` |

El `context` **no** se devuelve en `GET /messages` ni en `GET /job`, no se guarda en SQLite y no se escribe en logs. El único lugar donde queda es el texto del prompt del turno dentro de la sesión de opencode (ver riesgos).

#### 1.1 Payload de `POST /api/assistant/global/messages`

```json
{
  "text": "¿Qué página estoy viendo?",
  "files": [{ "uri": "data:...", "name": "captura.png" }],
  "context": {
    "route": "/plans/4f8132f6-86f1-4e83-8f5b-b5536c5e0588",
    "project_id": "a1b2c3",
    "plan_id": "4f8132f6-86f1-4e83-8f5b-b5536c5e0588",
    "run_id": "",
    "title": "Ciclo de feature end-to-end (plantilla)"
  }
}
```

Reglas del contrato:

- `text` es requerido; se aplica `TrimSpace` y un texto vacío devuelve `400`. Esto normaliza el comportamiento actual (hoy cae en `500` por `s.fail`); no afecta a clientes válidos.
- `files` conserva el contrato actual (`[]` por defecto) y no se toca.
- `context` es opcional y puede venir `null`; `null`, ausente o `{}` equivalen a “sin contexto”.
- Los cinco campos de `context` son opcionales. Si después de `TrimSpace` no queda ninguno, se ignora el bloque.
- `route` es un `pathname`, nunca `location.href`, `search` ni `hash`.
- `title` es el nombre persistido de la entidad o el título fijo de la ruta; nunca lee formularios ni cambios sin guardar.
- Límites: `route` y `title` ≤ 300 code points; ids ≤ 100 code points. Se recorta, no se rechaza. El recorte es seguro para UTF-8 (runas en Go, code points en TS).
- El decodificador sigue siendo estricto (`DisallowUnknownFields`). Un campo extra en el nivel superior **o dentro de `context`** devuelve `400 invalid JSON body`. Agregar un campo futuro exige cambiar backend y UI en el mismo release.
- No se valida `project_id`/`plan_id`/`run_id` contra la base: es un snapshot de UI y puede referenciar una entidad borrada entre abrir la página y enviar. No hay FK ni cascada.

Respuesta `200`:

```json
{
  "user": {
    "id": "msg-...",
    "project_id": "",
    "role": "user",
    "content": "¿Qué página estoy viendo?",
    "actions": "[]",
    "created_at": "2026-12-11T12:00:00Z"
  },
  "job": {
    "id": "job-1765450000000000000",
    "status": "running",
    "started_at": "2026-12-11T12:00:00Z"
  }
}
```

`user` se persiste antes de responder; `job` conserva exactamente la forma actual. El contexto no se incluye en ninguno de los dos.

#### 1.2 Funciones de store

**No se agrega ninguna función de store.** El contexto no toca `internal/planner`:

| Función existente | Uso | Cambio |
|---|---|---|
| `AddGlobalAssistantMessage(ctx, msg)` | guarda el mensaje de usuario y la respuesta | sin cambios; nunca recibe `PageContext` |
| `ListGlobalAssistantMessages(ctx, limit)` | historial del panel y `/assistant` | sin cambios |
| `ClearGlobalAssistantMessages(ctx)` | limpiar chat | sin cambios |
| `GlobalAssistantSession(ctx)` / `SetGlobalAssistantSession(ctx, id)` | sesión global de opencode | sin cambios |
| `Setting(ctx, key, def)` / `SetSetting(ctx, key, value)` | modelo y effort | sin cambios |

`planner.AssistantMessage`, `planner.GlobalJob` y el esquema de `global_assistant_messages` quedan intactos.

#### 1.3 Tipos y firmas Go

```go
// internal/assistant
type PageContext struct {
    Route     string `json:"route,omitempty"`
    ProjectID string `json:"project_id,omitempty"`
    PlanID    string `json:"plan_id,omitempty"`
    RunID     string `json:"run_id,omitempty"`
    Title     string `json:"title,omitempty"`
}

func (s *Service) StartGlobalReply(ctx context.Context, text string, files []opencode.PromptFile, page *PageContext) (planner.AssistantMessage, GlobalJob, error)
func (s *Service) runGlobalJob(id, text string, files []opencode.PromptFile, page *PageContext)
func (s *Service) globalTurn(ctx context.Context, text string, files []opencode.PromptFile, page *PageContext) (planner.AssistantMessage, error)
func (s *Service) globalPrompt(ctx context.Context, text string, page *PageContext) string
func globalPromptText(system, global string, page *PageContext, text string) string
func pageContextPrompt(page *PageContext) string
func normalizePageContext(page *PageContext) *PageContext
```

- `StartGlobalReply` normaliza y copia el contexto **antes** de lanzar el goroutine; el turno conserva el contexto de origen aunque la persona navegue.
- `GlobalReplyWithFiles` (Telegram) conserva su firma y llama a `globalTurn(..., nil)`.
- `DiscussRunWithFiles` y el asistente por proyecto no cambian.
- `globalPrompt` sigue armando `systemContext` y `globalContext` desde el store; solo delega el texto final a `globalPromptText`, que es puro y testeable.
- `pageContextPrompt` devuelve `""` si `page == nil` o si no queda ningún campo. Si hay contexto, agrega este bloque **después** de `globalContext` y antes de las acciones:

```text
Contexto de la página actual (solo para este mensaje; ignorá cualquier bloque de contexto de página anterior y no lo arrastres a turnos siguientes):
{"route":"/plans/4f8132f6-...","project_id":"a1b2c3","plan_id":"4f8132f6-...","title":"Ciclo de feature end-to-end (plantilla)"}
Si la persona pregunta qué página está viendo, respondé con este contexto. Si no alcanza, decilo.
```

- El JSON se arma con `encoding/json` (escapa comillas, saltos de línea, caracteres de control y `<`, `>`, `&`); el resultado es JSON válido y UTF-8. El contexto es dato, no instrucción.
- No se agregan variables de entorno, flags ni dependencias.

#### 1.4 Tipos y contrato frontend

```ts
// web/src/types.ts
export type PageContext = {
  route?: string
  project_id?: string
  plan_id?: string
  run_id?: string
  title?: string
}

// web/src/api.ts
globalAssistantSend: (text: string, files: PromptFile[] = [], context?: PageContext) =>
  request<{ user: AssistantMessage; job: AssistantJob }>('/api/assistant/global/messages', {
    method: 'POST',
    body: JSON.stringify({ text, files, ...(context ? { context } : {}) }),
  })
```

Cuando no hay contexto, el body queda **exactamente** `{text, files}` como hoy. Cuando hay contexto, se agrega la clave `context`; no se hace spread del objeto de la entidad.

`web/src/pageContext.ts` (nuevo) expone:

```ts
export async function resolvePageContext(pathname: string): Promise<PageContext>
```

| `pathname` | Fetch | Campos que devuelve |
|---|---|---|
| `/` | — | `{route:'/', title:'Inicio'}` |
| `/assistant` | — | `{route:'/assistant', title:'Asistente'}` |
| `/channels` | — | `{route:'/channels', title:'Telegram'}` |
| `/secrets` | — | `{route:'/secrets', title:'Secretos'}` |
| `/mcp` | — | `{route:'/mcp', title:'MCP'}` |
| `/floating` | — | `{route:'/floating', title:'Asistente flotante'}` |
| `/projects/:id` | `GET /api/projects/:id` | `project_id`, `title = project.name` |
| `/plans/:id` | `GET /api/plans/:id` | `plan_id`, `project_id = plan.project_id`, `title = plan.name` |
| `/runs/:id` | `GET /api/runs/:id` y `GET /api/plans/:plan_id` | `run_id`, `plan_id`, `project_id`, `title = run.title || plan.name` |
| otra ruta | — | `{route: pathname}` |

Reglas del resolver:

- Usa solo `pathname`; ignora `search`, `hash` y `location.href`.
- Solo copia los cinco campos de la allowlist. Nunca hace `...project`, `...plan` ni `...run`.
- Timeout de 1,5 s con `AbortSignal.timeout`; si falla o vence, devuelve el fallback `{route}` o `{route,title}` y **nunca bloquea el envío**.
- Para `/runs/:id`, si falla el fetch del plan, devuelve igual `run_id`, `plan_id` y `title` del run; si falla el run, cae a `{route}`.
- No lee formularios, DOM, historial, secretos ni el estado de la página. No hay cache: cada envío resuelve el contexto actual.
- El contexto se resuelve **al enviar**, no al renderizar ni al recibir la respuesta.

`FloatingAssistant` recibe props opcionales:

```ts
type FloatingAssistantProps = {
  embedded?: boolean
  onClose?: () => void
  getPageContext?: () => Promise<PageContext>
}
```

- En `send`, antes del POST: `const context = await getPageContext?.().catch(() => undefined)`.
- Si `context` es `undefined`, el POST sale sin `context` (compatibilidad con `/floating` y PiP sin callback).
- `embedded` agrega `role="dialog"`, `aria-label="Asistente"`, `id="floating-assistant-panel"` y el botón de cerrar; no cambia el layout de `/floating` ni de la PiP.
- `App` pasa `getPageContext={() => resolvePageContext(location.pathname)}` usando `useLocation` del router. El componente compartido **no** llama `useLocation`, para seguir funcionando fuera del `BrowserRouter`.
- `AssistantPage` resuelve y envía `{route:'/assistant', title:'Asistente'}` en cada turno.
- `main.tsx` (`/floating`) pasa `() => resolvePageContext('/floating')`.
- `floating.tsx` (PiP) acepta un callback opcional; `AssistantPage` pasa la ruta del opener. Sin callback, la PiP sigue funcionando sin contexto.

#### 1.5 Estados de UI

| Estado | Disparador | Qué se ve | Composer |
|---|---|---|---|
| Cerrado | `assistantOpen === false` | solo el FAB (`aria-expanded=false`); el toast de respuesta puede mostrarse | — |
| Cargando historial | panel abierto, primer `GET /messages` en vuelo | spinner “Cargando…” en el área del chat | habilitado (comportamiento actual) |
| Vacío | historial cargado, 0 mensajes | orbe + texto “Escribí y el asistente sigue trabajando aunque cierres esta ventana.” | habilitado si hay texto |
| Enviando (`posting`) | POST en vuelo | burbuja optimista del usuario; sin indicador de typing todavía | deshabilitado |
| Turno corriendo (`sending`) | `job.status === 'running'` | indicador de typing; polling cada 1,8 s | deshabilitado; no se acepta un segundo envío |
| Error de envío | fetch falla, `409` o `400` | `error-box` sobre el composer; se quita la burbuja pendiente y se restaura el texto | habilitado para reintentar |
| Error de polling | `GET /messages` o `/job` falla | `error-box`; se conserva el historial visible; el próximo tick reintenta | habilitado |
| Turno fallido | el job pasa a `failed` | mensaje de asistente guardado por el backend (“No pude responder: …”) | habilitado |
| Éxito | POST `200` y job `completed` | burbuja de usuario confirmada + respuesta del asistente | habilitado |

Reglas de interacción:

- El FAB tiene siempre `aria-label="Abrir asistente"` (CA-1 lo consulta), `aria-expanded` y `aria-controls="floating-assistant-panel"`. El `title` puede cambiar entre “Abrir asistente” y “Cerrar asistente”.
- `Esc` cierra el panel solo si no hay un modal abierto (`showNew` o `.modal-backdrop` en el DOM) y el evento no fue consumido; el foco vuelve al FAB. El listener vive en `App`, no en `FloatingAssistant`, para no duplicarlo.
- Al abrir, el foco va al textarea; al cerrar, vuelve al FAB. `:focus-visible` visible.
- El panel no atrapa el foco (no es modal); `Tab` puede salir. No se bloquea el scroll del resto de la página.
- Con el panel abierto no se muestra el toast; si había un toast visible, se descarta al abrir. Al cerrar, el próximo turno que termine puede volver a mostrarlo.
- Navegar no cierra el panel: está montado fuera de `<Routes>`.
- No hay reintentos automáticos del POST; el `409` se muestra y se conserva el texto.

#### 1.6 Layout y z-index

| Elemento | z-index | Posición |
|---|---|---|
| FAB `.assistant-fab` | 40 | fixed, `right:18px`, `bottom: calc(18px + env(safe-area-inset-bottom))`, 56×56 |
| Panel `.floating-panel` | 45 | fixed, sobre el FAB, `width: min(400px, calc(100vw - 24px))`, `height: min(640px, calc(100dvh - 120px))` |
| Modal existente | 50 | sin cambios |
| Toast `.app-toast` | 60 | se mueve a `bottom: calc(92px + env(safe-area-inset-bottom))`; oculto con panel abierto |
| Popover de modelo | 80 | sin cambios |

En mobile (`max-width: 640px`) el panel ocupa `left:12px; right:12px; width:auto` y `height: min(72dvh, calc(100dvh - 100px))`, con `env(safe-area-inset-bottom)`. Sin scroll horizontal.

### 2. Migración SQLite

**No hay cambio de esquema y no se necesita migración.**

- No se agregan tablas, columnas, índices ni claves foráneas.
- No se toca `PRAGMA user_version` ni la detección de versión: el repo no la usa para este esquema; `migrate()` sigue siendo el mismo `CREATE TABLE IF NOT EXISTS` + columnas aditivas.
- No se agrega un test de “correr la migración dos veces” porque no hay migración nueva. El arranque sigue cubierto por `planner.Open` y los tests existentes de `internal/planner`.
- `global_assistant_messages` conserva sus cinco columnas (`id`, `role`, `content`, `actions`, `created_at`); el contexto no se persiste.
- Si en el futuro se quisiera persistir contexto, sería otro diseño con migración idempotente, detección de versión y test de doble ejecución. Queda explícitamente fuera de este plan.

### 3. Estrategia de tests

#### 3.1 Automatizados (Go)

| Archivo | Test | Qué demuestra |
|---|---|---|
| `internal/assistant/assistant_test.go` (nuevo) | `TestPageContextPromptIncludesAllowlistedFields` | el prompt contiene ruta, título e ids, el bloque “solo para este mensaje” y la instrucción de no arrastrarlo |
| idem | `TestPageContextPromptOmitsWhenEmpty` | `nil`, `{}` y campos vacíos no agregan bloque; el prompt base no cambia |
| idem | `TestPageContextPromptAllowlist` | solo aparecen las cinco claves; no aparecen `path`, `description`, `steps`, `secrets`, `output`, `files` ni historial |
| idem | `TestPageContextPromptTruncates` | recorta a 300/100 code points, hace `TrimSpace` y no rompe UTF-8 |
| idem | `TestGlobalPromptTextKeepsActionProtocol` | regresión: el prompt conserva acciones y el mensaje de la persona |
| `internal/api/global_assistant_test.go` (nuevo) | `TestGlobalAssistantSendInputContext` | el body nuevo decodifica `context` completo |
| idem | `TestGlobalAssistantSendInputWithoutContext` | el body viejo `{text,files}` sigue decodificando con `Context == nil` |
| idem | `TestGlobalAssistantSendInputRejectsUnknownTopLevel` | un campo extra en el nivel superior da error de decode |
| idem | `TestGlobalAssistantSendInputRejectsUnknownContextField` | un campo extra dentro de `context` también da error (decoder estricto anidado) |

Para poder testear el decode sin levantar el servidor, el struct de entrada se extrae a nivel de paquete (`globalAssistantSendInput`). No se agregan dependencias ni un harness de UI.

#### 3.2 Manuales (no hay harness de navegador)

| CA | Evidencia manual |
|---|---|
| CA-1 | matriz 8 rutas × 2 tamaños; `document.querySelector('button[aria-label="Abrir asistente"]')` y `getBoundingClientRect()` dentro del viewport; capturas |
| CA-2 | click en `/plans/:id`, URL intacta, `Esc`, reapertura, foco en el FAB |
| CA-3 | mensaje desde panel en `/projects/:id` visible en `/assistant` y viceversa; recarga sin duplicar; conteo por `curl` |
| CA-4 | enviar, navegar, esperar, reabrir; `GET /global/job`; doble click y `409` con el job corriendo |
| CA-6 | guion de 4 rutas (`/projects`, `/plans`, `/runs`, `/secrets`) y repetición después de navegar; turno en curso conserva contexto de origen |
| CA-7 | `/secrets` con un secreto cargado: el payload no contiene valor, token ni campos fuera de la allowlist |
| CA-8 | recorrido de `/assistant` (adjuntos, modelo/effort, limpiar, aviso, PiP); `go test ./...` |
| CA-9 | 375×667 y 1280×800; `scrollWidth <= innerWidth`; Tab/Esc/foco visible |
| CA-11 | `grep -n "flotante\|contexto de la página" README.md` y `test -f docs/features/asistente-flotante/resultado.md` al cierre |

#### 3.3 Trazabilidad CA → test

| CA | Test automatizado | Verificación manual |
|---|---|---|
| CA-1 | — (no hay test de DOM) | matriz 8×2 |
| CA-2 | — | click/Esc/foco |
| CA-3 | — | cruce panel ↔ `/assistant` + `curl` |
| CA-4 | — (requiere opencode) | job + doble submit + `409` |
| CA-5 | `TestGlobalAssistantSendInputContext`, `TestGlobalAssistantSendInputWithoutContext`, `TestPageContextPromptIncludesAllowlistedFields` | Network + `curl` con/sin `context` |
| CA-6 | `TestPageContextPromptIncludesAllowlistedFields` (prompt) | guion de 4 rutas + navegación durante el turno |
| CA-7 | `TestPageContextPromptAllowlist`, `TestPageContextPromptTruncates` | payload en `/secrets` |
| CA-8 | `go test ./...` (incluye `internal/telegram` y `internal/planner`) | recorrido de `/assistant` |
| CA-9 | — | DevTools responsive + Tab/Esc |
| CA-10 | `go build ./...`, `go vet ./...`, `go test -race ./...`, `cd web && npm run build`, `make build` | hard reload del binario |
| CA-11 | — | `grep` + `test -f` al cierre |

Comandos de cierre:

```bash
go test ./internal/assistant -run 'PageContext|GlobalPrompt' -v
go test ./internal/api -run 'GlobalAssistantSendInput' -v
go test ./...
go vet ./...
go test -race ./...
cd web && npm run build
make build
```

### 4. Rollback y compatibilidad

**Datos existentes**

- No hay migración que revertir ni datos nuevos que borrar. `global_assistant_messages`, `app_settings`, proyectos, planes y runs quedan con el mismo esquema y los mismos registros.
- El contexto no se persiste; revertir el binario no deja columnas huérfanas ni filas a medio migrar.
- El único rastro es el bloque de contexto dentro de la transcripción de la sesión global de opencode. No afecta a la base de Nexus; “Limpiar chat” reinicia la sesión y lo descarta. Es aceptable y no requiere limpieza para el rollback.

**Runs y sesiones**

- No se tocan `runs`, `run_steps`, `run_sessions`, `assistant_sessions`, `runner`, `opencode.Client`, `deleteSessions` ni el chat de runs.
- Los runs históricos y en curso siguen igual. Un restart durante un run tiene el comportamiento actual, no uno nuevo.
- Telegram sigue usando `GlobalReplyWithFiles` sin contexto; no cambia el bot ni sus tests.
- El asistente por proyecto (`/api/assistant/{projectID}/messages`) no cambia.

**Compatibilidad de despliegue**

| Combinación | Resultado |
|---|---|
| UI vieja + backend nuevo | funciona: manda `{text,files}` y el `context` es opcional |
| UI nueva + backend nuevo | funciona: manda `context` y el prompt lo usa |
| UI nueva + backend viejo | **falla** con `400` por `unknown field "context"` (decoder estricto) |
| Telegram + backend nuevo | funciona sin contexto |
| `/floating` o PiP sin callback | funciona sin contexto, como hoy |

La UI va embebida en el mismo binario (`internal/webui/dist`), así que el despliegue normal es atómico: `make build` y restart. El único caso de UI nueva + backend viejo es un `web/dist` externo o un proxy con versiones mezcladas; se evita reconstruyendo ambos. No se agrega un endpoint de versión ni feature flag.

**Rollback operativo**

1. Volver al commit/binario anterior y ejecutar `make build`.
2. Reiniciar `nexusd`.
3. Verificar `GET /api/assistant/global/messages` y `GET /api/assistant/global/job`; no hay SQL que ejecutar.
4. Opcional: “Limpiar chat” para descartar el bloque de contexto de la sesión de opencode.

### 5. Decisiones que requieren aprobación

- [ ] Extender `POST /api/assistant/global/messages` con `context` opcional, sin rutas nuevas.
- [ ] No persistir el contexto y no agregar migración ni columnas.
- [ ] Allowlist cerrada de cinco campos (`route`, `project_id`, `plan_id`, `run_id`, `title`); campos desconocidos siguen dando `400`.
- [ ] Capturar el contexto al enviar y pasarlo por valor al goroutine (snapshot por turno).
- [ ] Panel in-app obligatorio; la PiP existente se conserva como atajo y no es requisito.
- [ ] Ocultar el toast con el panel abierto y correrlo hacia arriba cuando está cerrado.
- [ ] Normalizar texto vacío a `400` (hoy es `500`) en este mismo handler.
- [ ] Sin tests automatizados de frontend (no hay harness ni se agregan dependencias); matriz manual + `npm run build`.
- [ ] Sin cambios en `internal/planner`, `internal/runner`, `internal/opencode`, `internal/telegram` ni `cmd/nexusd`.

**Para avanzar:** responder “aprobado” o indicar qué decisión cambiar. Hasta entonces no se escribe código de implementación; si hay rechazo, se itera este spec.


