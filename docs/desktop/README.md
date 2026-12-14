# Nexus Desktop

- **Estado:** P0 completo en código y P1 en curso (entrega 1: secretos,
  skills y MCP; entrega 2: Telegram/alertas, automatizaciones y
  disparadores). Hecho: Inicio + Proyecto + Plan + Run (lectura y
  control), Nuevo proyecto con folder picker nativo, editores de tarea y
  plan, asistente global, bandeja y notificaciones, ajustes con keyring
  del sistema, arranque de `nexusd` (detección sin duplicar daemon),
  portable/instalador con el daemon empaquetado y las pantallas de
  secretos globales/de proyecto, skills global/proyecto, MCP global,
  Telegram global, alertas y canales legacy por proyecto,
  automatizaciones de opencode y disparadores de Nexus, sobre la API
  HTTP, con tests sin ventana. Pendiente: el resto del P1 (permisos,
  bandeja con aprobaciones, ruteo `nexus://`) y la verificación manual del
  instalador en Windows real y de la ventana en Linux.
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

- ~~Secretos globales y de proyecto.~~ (entrega 1: nombres con badge y
  búsqueda, alta/actualización con prefijo automático y valor
  enmascarado, borrado con confirmación; los globales se editan solo
  desde Secretos globales.)
- ~~Skills global/proyecto.~~ (entrega 1: catálogo con selector de
  alcance, búsqueda y detalle; la API es de solo lectura, crear/editar
  sigue en el asistente con el pedido armado.)
- ~~MCP global.~~ (entrega 1: config + estado runtime, formulario
  local/remoto con validación, valores sensibles enmascarados, borrado
  con confirmación; sin opencode la config igual se edita.)
- ~~Telegram global y Alertas por proyecto.~~ (entrega 2: bots globales
  con token enmascarado que nunca se muestra —solo `token_set`—,
  activar/pausar/borrar con confirmación y estado honesto de chat
  vinculado; alertas por proyecto con los defaults del daemon y línea
  de estado que dice si saldrían y a qué chat; canales legacy por
  proyecto rotulados sin uso —el bot solo pollea los globales— con
  borrado para limpiarlos. Cambiar token/chat de un bot activo avisa
  que hay que pausarlo y activarlo o reiniciar `nexusd`.)
- ~~Automatizaciones y Disparadores.~~ (entrega 2: automatizaciones de
  opencode con pausar/activar/ejecutar y estado claro en español si el
  opencode es viejo —`available:false`— o está caído, sin esconder los
  disparadores; disparadores de Nexus por intervalo o webhook con
  crear, activar/pausar, borrar con confirmación y copiar la URL
  secreta del webhook. Editar un disparador no existe en la API: se
  borra y se crea otro, y la pantalla lo dice.)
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

`desktop/scripts/package.sh` (Linux) y `desktop/scripts/package.ps1`
(Windows) compilan el web UI, el `nexusd` del núcleo y el desktop, y dejan
los artefactos en `desktop/dist/` con `SHA256SUMS`. El daemon viaja como
recurso de MyGo y queda junto al ejecutable, donde el desktop lo busca.

1. **Portable Windows**: `nexus-desktop-<version>-windows-amd64-portable.zip`
   con `Nexus Desktop.exe`, `nexusd.exe`, icono, README y LICENSE. Sirve
   para probar sin instalar; desinstalar es borrar la carpeta.
2. **Instalador Windows**: `nexus-desktop-setup-<version>-amd64.exe`
   (NSIS de MyGo), por usuario en
   `%LOCALAPPDATA%\Programs\Nexus Desktop`, sin admin, con acceso directo,
   entrada en Configuración > Aplicaciones, registro de `nexus://` y
   desinstalador que conserva los datos. En Windows MyGo descarga NSIS
   solo; en Linux hace falta `makensis` instalado o el script avisa y
   entrega solo el portable.
3. **Linux**: portable `.tar.gz` equivalente, archive + `install.sh` por
   usuario en `~/.local/nexus-desktop.app` (con `--uninstall` que conserva
   datos), y `.deb`/`.rpm`/`PKGBUILD` de MyGo.

Datos y config viven fuera de la carpeta de la app (datos en
`~/.nexus-planner/data` o `%LOCALAPPDATA%\NexusPlanner\data`, ajustes en
la config del usuario, password en el keyring), así instalar, actualizar
y desinstalar no pisa datos ni la config de opencode.

Antes de publicar:

- ~~probar el portable en una carpeta limpia~~ (Linux: contenido,
  arranque y health del `nexusd` empaquetado verificados);
- probar el instalador en Windows Sandbox o VM;
- verificar en Windows que no pisa `data/` ni la config de opencode;
- verificar en Windows la desinstalación conservando datos;
- verificar que el web UI sigue funcionando;
- verificar que el daemon arranca desde el portable/instalado.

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
5. ~~Portable e instalador (daemon como recurso).~~ Scripts de
   empaquetado para Linux y Windows, portable verificado en carpeta
   limpia; falta la prueba manual del instalador en Windows.
6. P1 en curso: secretos, skills y MCP hechos (entrega 1) y
   Telegram/alertas, automatizaciones y disparadores hechos
   (entrega 2). Falta el resto de la paridad de configuración
   (permisos por proyecto, bandeja con aprobaciones) y `nexus://`
   completo (el registro ya lo hacen el
   instalador y la entrada `.desktop`; falta el ruteo).
