# Nexus Planner — plan v3

## Norte

Que el trabajo repetitivo y los proyectos sucedan aunque no esté mirando:
planes claros, pasos ejecutados por opencode, historial visible y conversación
por Telegram.

## Qué es

Un daemon local (Go + SQLite + API HTTP) que orquesta sesiones de opencode, con
UI web React y un cliente desktop nativo (Mygo) en progreso.

```
Proyecto (carpeta)
  Planner (tabla)
  Plan → Etapa → Paso
    Run → sesión opencode → tokens/costo/artefactos
  Trigger
  Inbox

Cliente desktop (Mygo) ── HTTP local ──> daemon ──> opencode
```

## Qué no es

- Otro runtime de agentes.
- Otro motor de prompts/evaluación.
- Un grafo libre de nodos.
- Una app desktop que reemplace al daemon: el cliente desktop es una interfaz
  nativa local sobre el mismo núcleo.
- Un reemplazo de ClickUp: es el planner de lo que no vive en ClickUp.

## Hecho

- [x] Proyectos por carpeta.
- [x] Planner CRUD con estado, prioridad, vencimiento y plan.
- [x] Planes con etapas/pasos y editor visual secuencial.
- [x] Catálogo real de modelos y esfuerzos (variants) de opencode, por plan y paso.
- [x] Skills de opencode por paso, con buscador.
- [x] Runner real: sesión de opencode por paso, contexto del paso anterior.
- [x] Run view con track animado, tokens, costo, modelo usado, salida y errores.
- [x] Sesión en vivo: mensajes, tool calls y estado dentro del run.
- [x] Aprobación humana antes de un paso (UI + Telegram).
- [x] Asistente IA por proyecto: crea/edita planes, tareas y skills.
- [x] Proyectos desde carpetas conocidas por opencode; subcarpetas validadas.
- [x] Bot de Telegram por proyecto (texto) + aprobaciones inline por comando.
- [x] Asistente global sin proyecto, con modelo/effort, adjuntos y Markdown.
- [x] Botón flotante global del asistente con contexto de página (ruta, proyecto, plan o run) y continuidad con `/assistant`.
- [x] Telegram global (varios bots) contra el asistente global.
- [x] Secretos globales `NEXUS_GLOBAL_*` y de proyecto `NEXUS_*`, con fallback.
- [x] Buscador/autocompletado de modelos en todos los selectores.
- [x] Puente de permisos tool-level de opencode (shell/edit/write) en UI.
- [x] Permisos tool-level con "Permitir siempre" persistido por proyecto y revocable desde la UI.
- [x] Aprobaciones y permisos tool-level por Telegram con botones inline; si se decide desde la UI, el mensaje original se edita.
- [x] MCP de opencode en página global, con estado, edición de la config global y acciones del asistente (`mcp_upsert` / `mcp_remove`).
- [x] Skills global/proyecto con buscador, `find-skills`, creación/actualización asistida y control de duplicados.
- [x] Alertas Telegram por proyecto (chat global o propio, éxito/fallo/aprobación).
- [x] Automatizaciones de opencode visibles/controlables si la versión las soporta.
- [x] Triggers Nexus intervalo + webhook.
- [x] Panel de opencode con versión, update, changelog, UI y CLI.
- [x] Borrado de runs (uno/varios/todos) con sus sesiones; borrar plan borra runs y sesiones.
- [x] Tareas repetitivas con retención de los últimos 3 runs.
- [x] Tareas directas sin plan.
- [x] Análisis por run bajo demanda + chat para mejorar el plan.
- [x] Secretos cifrados AES-256-GCM y archivos temporales por paso.
- [x] Recuperación de runs interrumpidos al reiniciar.
- [x] Sin opencode: el daemon y el planner funcionan; runs y asistente fallan con error controlado `opencode no disponible`, sin panic.
- [x] UI responsive y estado de opencode.
- [x] Objetivo y plan: la tarea es el objetivo; el plan es el carril con criterios de aceptación. `create_objective` crea ambos y `create_plan` puede vincular una tarea con `task_id`.
- [x] Acciones destructivas del asistente como handoff: no borra por chat; devuelve un link a la UI para confirmar.
- [x] Open source: licencia Apache-2.0, archivo `LICENSE`, README público y repo `aceroraas/nexus-planner`.
- [x] Cliente desktop: documentación de diseño, mapa de pantallas y esqueleto Mygo con cliente HTTP y tests.

## En progreso

- [ ] **Decisiones con Jev (Jev Ready)** — capacidad opcional de decisiones
  tipadas con Jev vía OpenRouter: umbral 0.90, sombra por proyecto. Entregas 1,
  2 y 3 en `development`; Entregas 4–5 (fallos/permisos/breaker + ruteo y
  optimización de planes) en PR. Ver
  [`docs/features/decisiones-con-jev/plan.md`](docs/features/decisiones-con-jev/plan.md).
- [ ] Cliente desktop nativo con Mygo. Estado actual: P0 completo en
  código — Inicio, Proyecto, Plan y Run con navegación y acciones de
  control, Nuevo proyecto con folder picker nativo, análisis de carpeta y
  brief editable, editores de tarea y plan (pasos reordenables, herencia
  de modelo/effort visible, skills y secretos por nombre, validación y
  borrado con confirmación) y asistente global con bandeja y
  notificaciones nativas (estado, aprobaciones pendientes, click al
  run/asistente exacto, sin duplicados), ajustes con diagnóstico,
  password en el keyring del sistema (fallback a entorno), arranque de
  `nexusd` sin duplicar daemon, toggles de bandeja/notificaciones/
  autostart y empaquetado portable/instalador con el daemon incluido
  (`desktop/scripts/package.sh|ps1`); cliente API tipado y tests sin
  ventana. Falta verificar el instalador en Windows real; después P1
  (paridad de configuración, deep links) y watcher de carpetas.
- [ ] Vigilancia de carpetas por proyecto (P2).
- [ ] Command palette, mini ventana de run always-on-top y terminal/logs (P2).

## Siguiente

1. **Triggers restantes** — cron, polling, llamada API y eventos.
2. **Apps propias de Nexus** — acciones directas sin pasar por opencode
   (observadores HTTP, ping, llamadas API).
3. **Audio real** — el camino ya descarga y adjunta la nota; falta probarlo con
   audios reales y modelos con capacidad de audio.
4. **Dokploy** — como app/conector cuando se retome.
5. **Engram explícito** — resumen por run y retro con aprobación.
6. **Gmail/WhatsApp** — conectores inbound/outbound.

## Reglas

- Un paso = una instrucción clara + carpeta + modelo + esfuerzo + skills +
  criterio de aceptación.
- El objetivo y el plan pesan igual: la tarea define el qué y el éxito; el plan
  define el carril, los pasos y sus criterios.
- Nada de pasos sin timeout, presupuesto y stop.
- El modelo no declara “hecho”: el paso deja salida y el humano o un check
  decide.
- Los runs son historia inmutable; editar un plan no reescribe el pasado.
- La UI muestra el trabajo, no la arquitectura.

## Verificación

```bash
go test -race ./...
(cd desktop && GOTOOLCHAIN=go1.27.3 go test ./...)
cd web && npm run build
```

Cliente desktop: build y tests de vista en Linux; la ventana GTK4 todavía no se
probó en este entorno. E2E manual del núcleo: crear proyecto → plan de 2 pasos →
ejecutar → ver track, sesiones y la sesión en vivo. Verificado el 2026-12-11:
dos pasos completados y `NOTE.md` creado por opencode.
