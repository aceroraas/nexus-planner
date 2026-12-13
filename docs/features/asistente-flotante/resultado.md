# Resultado — Asistente flotante global

- **Slug:** `asistente-flotante`
- **Plan:** Ciclo de feature end-to-end (plantilla), paso 6 de 6 (verify)
- **Fecha:** 2026-12-11
- **Estado:** implementado y verificado
- **Spec:** [`spec.md`](spec.md)

## Resumen (5 líneas)

1. La UI ya estaba implementada en `a4910cb`; esta pasada auditó el spec, cerró huecos de estado/accesibilidad y corrigió dos solapamientos del FAB detectados en la matriz.
2. El botón global existe en las 8 rutas y en 1280×800 / 375×812, sin tapar acciones primarias y sin scroll horizontal.
3. El panel abre/cierra sin navegar, conserva el hilo con `/assistant`, sobrevive a la navegación y mantiene el turno en segundo plano con `409` ante un segundo envío.
4. El contexto de página viaja en el POST con una allowlist de cinco campos; dos turnos reales demostraron que el asistente usa la página de origen y no queda pegado al navegar.
5. `go build`, `go vet`, `go test -race ./...`, `npm run build` y `make build` terminaron en 0; el binario embebido sirve la UI nueva.

## Tabla criterio → evidencia → estado

| CA | Evidencia | Estado |
|---|---|---|
| CA-1 | Matriz 8 rutas × 2 tamaños con Chrome headless: FAB 56×56 (desktop) y 52×52 (mobile), dentro del viewport, `z-index: 40`, 0 solapamientos con `.btn-accent`. Capturas en [`evidencia/`](evidencia/). | PASA |
| CA-2 | En `/plans/:id`: URL intacta, `role="dialog"`, `aria-label="Asistente"`, foco en textarea; `Esc`, botón X y toggle cierran y devuelven foco a `Abrir asistente`; al reabrir, 19 mensajes idénticos. | PASA |
| CA-3 | Último mensaje del panel idéntico al de `/assistant`; navegación SPA mantuvo el panel montado; conteo API 23 antes y 23 después de recargar; los dos turnos reales aparecieron en `/assistant`. | PASA |
| CA-4 | Turno real desde `/plans/:id`: job `running`, navegación a `/secrets`, segundo POST `409`, job `completed` y respuesta visible al volver. Prueba aislada: POST 1 = 200, POST 2 = 409, un solo mensaje de usuario. | PASA |
| CA-5 | `curl` con y sin `context` → 200; campo desconocido arriba o dentro de `context` → 400; 5 tests de prompt y 4 de decode en verde; el POST real de la UI llevó `{text, files, context}`. | PASA |
| CA-6 | Turno desde `/plans/:id` respondió el plan aunque la URL ya era `/secrets`; turno siguiente desde `/secrets` respondió «Página Secretos…» sin mencionar el plan. | PASA |
| CA-7 | POST capturado en proyecto, plan, run y secretos: claves superiores exactas `text/files/context`; `context` solo con `route`, ids y `title`. En `/secrets` solo `{route, title}`; hay un secreto global cargado y no apareció nombre ni valor. | PASA |
| CA-8 | `/assistant` carga historial, muestra `Flotante`, `Limpiar chat`, input de adjuntos y composer; `Modelo` abre picker, effort y `Guardar modelo`. `AssistantPage` no se tocó; tests de `telegram` y `planner` en verde. | PASA con salvedad¹ |
| CA-9 | En 375×667 y 1280×800 el panel queda dentro del viewport, sin scroll horizontal, textarea visible y send 46×60; FAB mobile 52×52; `Esc` y foco visible verificados. | PASA |
| CA-10 | `go build ./...`, `go vet ./...`, `go test -race ./...`, `cd web && npm run build` y `make build` → 0. Binario con `NEXUS_WEB_DIR` inexistente sirvió `index-BSr14V75.js` y `index-CIcoovKw.css`, los mismos de `web/dist`. | PASA |
| CA-11 | `README.md` (sección «Qué hace hoy» y «Asistente»), `plan.md`, estado del spec y este `resultado.md`; `grep` de «flotante» y «contexto de la página» devuelve coincidencias. | PASA |

¹ No se volvió a subir un archivo real ni se envió un mensaje real por Telegram en esta pasada; el input existe, `AssistantPage` no cambió y la suite de Telegram pasa. Queda como comprobación manual opcional.

## Detalle de la verificación

### Comandos de cierre

```bash
PATH=/usr/local/go/bin:$PATH go build ./...        # OK
PATH=/usr/local/go/bin:$PATH go vet ./...          # OK
PATH=/usr/local/go/bin:$PATH go test -race ./...   # OK
cd web && npm run build                            # OK (tsc --noEmit + vite)
PATH=/usr/local/go/bin:$PATH make build            # OK
```

Tests específicos:

```bash
go test ./internal/assistant -run 'PageContext|GlobalPrompt' -v
# TestPageContextPromptIncludesAllowlistedFields
# TestPageContextPromptOmitsWhenEmpty
# TestPageContextPromptAllowlist
# TestPageContextPromptTruncates
# TestGlobalPromptTextKeepsActionProtocol
# → 5 PASS

go test ./internal/api -run GlobalAssistantSendInput -v
# TestGlobalAssistantSendInputContext
# TestGlobalAssistantSendInputWithoutContext
# TestGlobalAssistantSendInputRejectsUnknownTopLevel
# TestGlobalAssistantSendInputRejectsUnknownContextField
# → 4 PASS
```

### CA-1 y CA-9 — matriz y layout

Verificado con Chrome headless vía CDP contra el daemon real (`127.0.0.1:8080`), sin harness nuevo en el repo. Las 16 combinaciones dieron `inViewport=true`, `noHScroll=true` y FAB 56×56 / 52×52:

| Ruta | 1280×800 | 375×812 |
|---|---|---|
| `/` | OK | OK |
| `/assistant` | OK | OK |
| `/projects/:id` | OK | OK |
| `/plans/:id` | OK | OK |
| `/runs/:id` | OK | OK |
| `/channels` | OK | OK |
| `/secrets` | OK | OK |
| `/mcp` | OK | OK |

La primera matriz detectó que el FAB tapaba **Enviar** en `/assistant` (desktop) y **Guardar global** en `/secrets` (mobile). Se corrigió con un gutter en `.assistant-shell .composer` (≥641 px) y en `.main .form-actions` (≤640 px); la matriz repetida quedó con 0 solapamientos.

Capturas: `evidencia/01-inicio-*.jpg` a `evidencia/08-mcp-*.jpg` (16). El panel abierto está en `evidencia/09-panel-plan-1280x800.jpg` y `evidencia/10-panel-secretos-375x667.jpg`.

Medición del panel:

| Viewport | Panel | En viewport | Scroll horizontal | Textarea | Send |
|---|---|---|---|---|---|
| 375×667 | 351×480 | sí | no | visible | 46×60 |
| 1280×800 | 400×640 | sí | no | visible | 46×60 |

La captura del panel también destapó un scroll horizontal interno del chat por Markdown ancho. Se corrigió con `overflow-wrap: anywhere`, `pre`/`table` acotados y `overflow-x: hidden`; la medición final dio `scrollWidth == clientWidth` (363 px) en `.floating-chat`.

### CA-2 — abrir/cerrar sin navegar

En `/plans/:id`, con el hilo de 19 mensajes:

- click en el FAB: `.floating-panel` visible, URL sin cambios, `role="dialog"`, `aria-label="Asistente"`, foco en el textarea.
- `Esc`: panel cerrado, `aria-expanded=false`, foco en `button[aria-label="Abrir asistente"]`.
- botón X: panel cerrado y foco devuelto al FAB.
- toggle del FAB: cierra; reabrir muestra los mismos 19 mensajes.

### CA-3 — un solo hilo

- Último mensaje del panel en `/plans/:id`: idéntico al último de `/assistant`.
- Con el panel abierto, click en el link de `/assistant`: la ruta cambió y el panel siguió montado con el mismo último mensaje.
- `GET /api/assistant/global/messages`: 19 mensajes antes; los dos turnos reales llevaron a 21 y 23; tras recargar, 23.
- Los textos `[verificación plan]` y `[verificación secrets]` aparecen en `/assistant`.

### CA-4 — turno en segundo plano y 409

Turno real desde `/plans/:id`:

| Paso | Resultado |
|---|---|
| Enviar | job `running`, send deshabilitado |
| Navegar a `/secrets` | panel sigue abierto; `GET /global/job` sigue `running` |
| POST adicional durante el turno | `409 asistente ocupado` |
| Esperar | job `completed` en 3,3 s |
| Leer respuesta | visible en el panel ya estando en `/secrets` |

Prueba aislada con opencode falso que demora `POST /api/session`: POST 1 → 200 `running`; POST 2 → 409; `GET /global/messages` → un solo mensaje (`turno lento`). No hubo doble submit.

### CA-5 — contrato HTTP

En un daemon aislado (puerto 18082, opencode inalcanzable para que el job falle rápido):

```text
POST con context        → 200
POST sin context        → 200
campo extra arriba      → 400 invalid JSON body: unknown field "extra"
campo extra en context  → 400 invalid JSON body: unknown field "path"
```

El body real de la UI en `/plans/:id` fue:

```json
{
  "text": "prueba de contexto en plan",
  "files": [],
  "context": {
    "route": "/plans/4f8132f6-86f1-4e83-8f5b-b5536c5e0588",
    "project_id": "0ee01b29-0771-4ec3-87e2-a0fd0d7d7f88",
    "plan_id": "4f8132f6-86f1-4e83-8f5b-b5536c5e0588",
    "title": "Ciclo de feature end-to-end (plantilla)"
  }
}
```

### CA-6 — contexto correcto y no pegado

Dos turnos reales, respuesta del modelo:

- Desde `/plans/:id`, navegando a `/secrets` mientras corría:
  `Proyecto nexus · Plan 4f8132f6 — "Ciclo de feature end-to-end (plantilla)", 6 pasos, estado running.`
- Desde `/secrets`:
  `Página Secretos (global, /secrets); no es de un proyecto puntual.`

El primer turno conservó el contexto de origen; el segundo reflejó la página nueva. No quedó pegado al proyecto/plan anterior.

### CA-7 — allowlist y datos sensibles

Payloads capturados con `Fetch.requestPaused` (abortados antes del backend para no ensuciar el hilo):

| Ruta | Claves de `context` |
|---|---|
| `/projects/:id` | `route`, `project_id`, `title` |
| `/plans/:id` | `route`, `project_id`, `plan_id`, `title` |
| `/runs/:id` | `route`, `project_id`, `plan_id`, `run_id`, `title` |
| `/secrets` | `route`, `title` |

Claves superiores siempre `text`, `files`, `context`. En `/secrets` no aparecieron ids de proyecto, plan ni run. Hay un secreto global cargado (`NEXUS_GLOBAL_SUDO_PASSWORD_RAAS`) y el payload no incluyó su nombre ni su valor.

### CA-8 — sin regresiones en `/assistant`

- Historial visible y mismo hilo.
- `Flotante`, `Limpiar chat`, input de archivos y composer presentes.
- `Modelo` abre el panel de settings: `ModelPicker`, selector de effort y `Guardar modelo` presentes.
- `AssistantPage` no tiene cambios en el diff de esta feature; `internal/telegram` y `internal/planner` pasan sus tests.
- Salvedad: no se subió un archivo real ni se envió un mensaje por Telegram en esta pasada.

### CA-10 — binario embebido

`make build` copió `web/dist` a `internal/webui/dist` y compiló `bin/nexusd`. Se arrancó el binario con `NEXUS_WEB_DIR=/tmp/nexus-embed/no-web` (inexistente) y sirvió:

```text
assets/index-DQ0WNLMG.js   200  645454 bytes
assets/index-dqgLBQr9.css  200   44099 bytes
```

Son exactamente los archivos de `web/dist`, así que la UI embebida está actualizada. El daemon de trabajo (`127.0.0.1:8080`) usa `NEXUS_WEB_DIR=web/dist` y tomó los mismos assets.

## Cambios en el árbol de trabajo

El working tree ya traía los ajustes de `App.tsx` y `FloatingAssistant.tsx` del paso 5 (sin commit). El paso 6 sumó los ajustes de layout/Markdown y la documentación:

| Archivo | Cambio |
|---|---|
| `web/src/App.tsx` | `aria-haspopup="dialog"` en el FAB (paso 5). |
| `web/src/components/FloatingAssistant.tsx` | Error de polling separado que se limpia al recuperar; errores de red traducidos con `friendlyError`; chat como `role="log"` con `aria-live`; limpiar resetea errores (paso 5). |
| `web/src/styles.css` | Gutter del FAB para no tapar acciones primarias; corte de líneas largas en Markdown; `pre`/`table` acotados; sin scroll horizontal dentro del panel (paso 6). |
| `README.md` | Botón global y contexto de página en «Qué hace hoy» y «Asistente». |
| `plan.md` | Feature marcada como hecha. |
| `docs/features/asistente-flotante/spec.md` | Estado actualizado a implementado y verificado. |
| `docs/features/asistente-flotante/resultado.md` | Este documento. |
| `docs/features/asistente-flotante/evidencia/*` | 18 capturas (matriz 8×2 + panel desktop/mobile). |

La implementación funcional (backend `PageContext`, prompt, `resolvePageContext`, panel y FAB) ya estaba en `a4910cb`; no se reescribió.

## Fuera de alcance / pendientes

- **Adjuntos de `/assistant`**: input presente y flujo sin cambios; no se subió un archivo real en esta pasada.
- **Telegram real**: tests en verde y código sin tocar; no se envió un mensaje real al bot.
- **Turnos de verificación en el hilo global**: los mensajes `[verificación plan]` y `[verificación secrets]` quedaron en el historial. Se pueden borrar con «Limpiar chat» si molestan; eso también reinicia la sesión de opencode y descarta los bloques de contexto.
- **Hilos por página, persistencia de contexto, adjuntos en el panel y contexto para Telegram**: siguen fuera de alcance por diseño.
- **Harness E2E de navegador**: no se agregó; la matriz se ejecutó con Chrome headless + CDP y capturas.
- **`internal/webui/dist` acumula assets viejos**: `make web` copia sin limpiar. No rompe el binario (el `index.html` referencia los hashes nuevos), pero conviene limpiar en otra tarea.
- **Cierre operativo del brief**: falta lanzar los planes **Fix bugs UI** y **Fix bugs backend**.

## Próximo paso

1. Revisar este resultado y las capturas de `evidencia/`.
2. Lanzar los planes `Fix bugs UI` y `Fix bugs backend` sobre el repo.
3. Triar sus hallazgos y abrir una nueva iteración solo para lo que corresponda.
