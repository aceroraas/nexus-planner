# Nexus Desktop

- **Estado:** P0 en curso. Hecho: Inicio + Proyecto + Plan + Run (lectura y
  control), Nuevo proyecto con folder picker nativo, editores de tarea y
  plan, asistente global, bandeja y notificaciones, ajustes con keyring
  del sistema y arranque de `nexusd` (detección sin duplicar daemon),
  sobre la API HTTP, con tests sin ventana. Falta del P0: instalador.
- **Decisión:** extender Nexus con un cliente de escritorio nativo, local.
- **Núcleo:** `nexusd`, SQLite, runner, asistente y API quedan como están.
- **Cliente:** app Mygo nativa para Windows primero; Linux y macOS después.
- **No es:** un servidor remoto, un reemplazo del daemon ni una reescritura del web UI.

## Por qué

Nexus ya es el plano de control de opencode. El cliente de escritorio agrega lo
que un navegador no puede dar con la misma comodidad:

- elegir carpetas reales con diálogo nativo;
- vigilar cambios de una carpeta;
- notificaciones nativas con click a la pantalla exacta;
- bandeja del sistema;
- asistente siempre arriba;
- atajo global;
- drag & drop con rutas reales;
- `nexus://` para abrir proyecto, plan, tarea o run;
- instalador y actualizaciones;
- una sola instancia y arranque con el sistema.

El web UI actual sigue existiendo. El cliente nativo es otra interfaz sobre la
misma API.

## Arquitectura

```text
Nexus Desktop (Mygo, UI nativa)
        |
        | HTTP localhost + Basic Auth
        v
nexusd (Go actual, sin cambios)
        |
        | HTTP localhost
        v
opencode local
```

- El cliente arranca `nexusd` si no está corriendo, o se conecta al servicio
  existente.
- El cliente no importa `internal/planner` ni reimplementa reglas. Habla por la
  API HTTP.
- `nexusd` sigue manejando SQLite, runs, sesiones, permisos, secrets, MCP,
  skills, Telegram y opencode.
- Todo queda en la máquina del usuario. No hay modo servidor en el MVP.
- El web UI y el cliente nativo pueden convivir.

Ver [arquitectura](architecture.md).

## Alcance del MVP

### P0 — usable y instalable

- Primer arranque: detectar/start `nexusd`, health, opencode y auth.
- Inicio: proyectos, estado de opencode, runs recientes.
- Nuevo proyecto: folder picker nativo, analizar carpeta, brief de 2.000.
- Proyecto: Tareas, Planes y Runs.
- Tarea: objetivo, detalle, plan/directa, repetición, modelo, skills, secrets.
- Plan: recorrido, pasos, modelo/effort, skills, secrets, aprobación.
- Run: track, permisos, aprobación, sesión, reintento, cancelar.
- Asistente: chat global, modelo, adjuntos, notificaciones.
- Ajustes: conexión, opencode, arranque, bandeja, notificaciones, updates.
- Instalador Windows + build portable para verificar antes de instalar.

### P1 — paridad de configuración

- Secretos globales y de proyecto.
- Skills global/proyecto.
- MCP global.
- Telegram global y Alertas por proyecto.
- Automatizaciones y Disparadores.
- Permisos por proyecto.
- Bandeja con estados y aprobaciones pendientes.
- `nexus://` completo.

### P2 — extras nativos

- Vigilancia de carpetas por proyecto.
- Ventana mini de run siempre arriba.
- Atajo global y command palette.
- Terminal/logs de opencode.
- Audio del sistema para el asistente.
- Auto-update firmado con deltas.

## Qué no se toca

- El esquema SQLite.
- El runner y sus sesiones.
- El asistente y sus acciones.
- La API HTTP existente.
- El web UI.
- La integración con Telegram.

Si hace falta un endpoint agregado para el cliente, se agrega de forma aditiva y
documentada. Nunca se duplica lógica.

## Instalación y verificación

El build de Windows debe producir dos artefactos:

1. **Portable**: carpeta con `Nexus.exe`, `nexusd.exe` y recursos. Sirve para
   probar sin instalar.
2. **Instalador**: `nexus-desktop-setup-<version>-amd64.exe`, por usuario, sin
   admin, con desinstalador, accesos directos y registro de `nexus://`.

Antes de publicar:

- probar el portable en una carpeta limpia;
- probar el instalador en Windows Sandbox o VM;
- verificar que no pisa `data/` ni la config de opencode;
- verificar desinstalación conservando datos;
- verificar que el web UI sigue funcionando;
- verificar que el daemon arranca y se detiene con el cliente.

El detalle está en [arquitectura](architecture.md#instalación-y-actualización).

## Documentos

- [Pantallas](screens.md): inventario completo del UI actual y su traducción
  nativa.
- [UI nativa](native-ui.md): contrato de diseño, layout, tokens, componentes y
  estados.
- [Arquitectura](architecture.md): proceso, auth, puertos, recursos, instalador,
  updates y compatibilidad.

## Próximo paso

1. ~~Aprobar el alcance P0/P1/P2.~~
2. ~~Crear el esqueleto con Mygo y la capa HTTP.~~ (`desktop/`)
3. ~~Inicio + Proyecto + Plan + Run~~ (lectura y control), ~~Nuevo
   proyecto con folder picker~~, ~~editores de tarea/plan~~ y
   ~~asistente global + bandeja/notificaciones~~.
4. ~~Ajustes y arranque de `nexusd` (con keyring).~~ La password vive en
   el keyring vía Mygo `Secrets` (Secret Service en Linux) con fallback
   honesto a `NEXUS_AUTH_PASSWORD`; el arranque sonda health primero y
   nunca duplica daemon ni mata procesos ajenos.
5. Cerrar con portable e instalador verificados (daemon como recurso).
