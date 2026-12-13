# Nexus Planner — plan v3

## Norte

Que el trabajo repetitivo y los proyectos sucedan aunque no esté mirando:
planes claros, pasos ejecutados por opencode, historial visible y conversación
por Telegram.

## Qué es

Un daemon web (Go + SQLite + React) que orquesta sesiones de opencode.

```
Proyecto (carpeta)
  Planner (tabla)
  Plan → Etapa → Paso
    Run → sesión opencode → tokens/costo/artefactos
  Trigger
  Inbox
```

## Qué no es

- Otro runtime de agentes.
- Otro motor de prompts/evaluación.
- Un grafo libre de nodos.
- Una app desktop.
- Un reemplazo de ClickUp: es el planner de lo que no vive en ClickUp.

## Hecho (primer slice)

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
- [x] MCP de opencode en página global; Engram detectado.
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
- [x] UI responsive y estado de opencode.

## Siguiente

1. **Triggers restantes** — cron, polling, llamada API y eventos.
2. **Apps propias de Nexus** — acciones directas sin pasar por opencode
   (observadores HTTP, ping, llamadas API).
3. **Permisos en Telegram** — hoy el puente tool-level vive en la UI; falta
   notificar y responder desde el bot.
4. **Audio real** — el camino ya descarga y adjunta la nota; falta probarlo con
   audios reales y modelos con capacidad de audio.
5. **Dokploy** — como app/conector cuando se retome.
6. **Engram explícito** — resumen por run y retro con aprobación.
7. **Gmail/WhatsApp** — conectores inbound/outbound.

## Reglas

- Un paso = una instrucción clara + carpeta + modelo.
- Nada de pasos sin timeout, presupuesto y stop.
- El modelo no declara “hecho”: el paso deja salida y el humano o un check
  decide.
- Los runs son historia inmutable; editar un plan no reescribe el pasado.
- La UI muestra el trabajo, no la arquitectura.

## Verificación

```bash
go test -race ./...
cd web && npm run build
```

E2E manual: crear proyecto → plan de 2 pasos → ejecutar → ver track, sesiones y
la sesión en vivo. Verificado el 2026-12-11: dos pasos completados y `NOTE.md`
creado por opencode.
