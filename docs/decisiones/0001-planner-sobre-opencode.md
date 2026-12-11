# ADR 0001 — Nexus Planner es un plano de control sobre opencode

> Estado: aprobado por el owner (2026-12-11).
> Reemplaza la arquitectura de Nexus v2.

## Contexto

Nexus v2 intentaba poseer el runtime del agente: motor de nodos, prompts,
evaluación tipada, closer, gateway de modelos, contabilidad. opencode ya hace
sesiones, herramientas, modelos, permisos, MCP, skills, worktrees, diffs, voz y
automatizaciones. Reimplementarlo produjo infraestructura sin producto.

## Decisión

Nexus es una capa de orden:

- **Planner:** proyectos, tareas, estados, prioridad, vencimiento.
- **Plan:** etapas y pasos; cada paso es una instrucción.
- **Runner:** ejecuta los pasos en orden; cada paso abre una sesión de opencode.
- **Runs:** historial, tokens, costo, salida, sesión y errores.
- **Canales/triggers:** evolución (Telegram, webhook, Gmail, ClickUp, Dokploy).
- **Memoria:** Engram como MCP, no como base propia.

opencode es dueño de la ejecución. Nexus es dueño del contexto durable, el
orden, la visualización y las aprobaciones.

## Consecuencias

- Menos código y menos acoplamiento.
- La UI muestra trabajo real, no internals del motor.
- Los pasos son texto y configuración, no un grafo arbitrario.
- El track visual es secuencial; las ramas se agregan después como carriles.
- La autonomía requiere presupuesto, timeout, stop y aprobaciones.

## Descartado

- Motor de nodos propio.
- Cascada de evaluación como núcleo.
- Closer automático con push.
- Gateway LLM propio.
- Desktop app: el daemon web + Telegram cubren el uso 24/7.
