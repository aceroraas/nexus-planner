# Nexus Desktop

- **Estado:** P0 y P1 completos en código (P1 entrega 1: secretos,
  skills y MCP; entrega 2: Telegram/alertas, automatizaciones y
  disparadores; entrega 3: permisos por proyecto, bandeja con
  aprobaciones/permisos y ruteo `nexus://`). Hecho: Inicio + Proyecto +
  Plan + Run (lectura y control, con permisos pendientes del run),
  Nuevo proyecto con folder picker nativo, editores de tarea y plan,
  asistente global, bandeja y notificaciones, ajustes con keyring del
  sistema, arranque de `nexusd` (detección sin duplicar daemon),
  portable/instalador con el daemon empaquetado y las pantallas de
  secretos globales/de proyecto, skills global/proyecto, MCP global,
  Telegram global, alertas y canales legacy por proyecto,
  automatizaciones de opencode, disparadores de Nexus y permisos
  guardados por proyecto, sobre la API HTTP, con tests sin ventana.
  P2 implementado en el cliente: command palette, mini ventana de run y
  vigilancia opt-in de carpetas. P3 publicado en `v0.1.1`; P4 (suite única y
  updater firmado) en `v0.2.0`, ampliado en `v0.2.1` con el instalador Windows
  de suite; P5 (atajo global, logs e imágenes) en `v0.3.0`. Contrato en
  [UI nativa](native-ui.md): un solo perfil, versión única y actualizaciones
  firmadas. Pendiente: verificación manual del instalador Windows de suite en
  Windows real y de la ventana en Linux.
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
- Todo queda en la máquina del usuario. No hay un modo servidor remoto ni
  multiusuario; la suite expone la web local.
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
- ~~Permisos por proyecto.~~ (entrega 3: políticas «Permitir siempre»
  guardadas con revocado confirmado; la API solo permite listar y
  revocar —crear/editar a mano y la fecha no existen— y la pantalla lo
  dice. Los pedidos pendientes se responden en el run: una vez, siempre
  o rechazar.)
- ~~Bandeja con estados y aprobaciones pendientes.~~ (entrega 3:
  aprobaciones y permisos contados por separado —incluidos los pedidos
  dentro de runs activos—, icono ámbar cuando algo espera decisión,
  menú con cada decisión pendiente abriendo el run exacto o el
  asistente, notificaciones sin duplicar y sin suprimir cuando la
  ventana está oculta o sin foco, presencia reportada al daemon.)
- ~~`nexus://` completo.~~ (entrega 3: ver
  [Enlaces `nexus://`](#enlaces-nexus); instancia única que recibe los
  enlaces de lanzamientos posteriores y registro del handler en cada
  arranque, además del instalador y la entrada `.desktop`.)

### P2 — extras nativos

- Vigilancia de carpetas por proyecto, opt-in, con badge de cambios y
  preview de brief. **Implementada en el cliente.**
- Ventana mini de run siempre arriba, con poller propio, aprobación,
  cancelar/reintentar y apertura del run completo. **Implementada en el
  cliente.**
- Command palette (Ctrl+K) sobre proyectos, tareas, planes, runs, skills,
  MCP, secretos, Telegram, permisos y automatizaciones, con acciones de
  navegación y ejecución, incluido **Logs**. **Implementado en el cliente.**
- Atajo global del sistema para abrir el asistente. **Implementado en
  `v0.3.0`.**
- Logs de `nexusd`/opencode en el desktop, sin terminal. **Implementado en
  `v0.3.0`.**
- Auto-update firmado con deltas. **Implementado en `v0.2.0`.**

### P4 — suite única y actualizaciones

- Una sola versión (`VERSION`) para daemon, web y desktop; `/api/version` y la
  versión visible en la UI.
- Instalador Linux de la suite: daemon + web + desktop, servicio de usuario y
  entrada de menú. La web funciona sin gráficos; el desktop es opcional.
- Instalador Windows de la suite: desktop + daemon, tarea al iniciar sesión,
  acceso en el menú y handler `nexus://`. Sin gestor de paquetes.
- Updater firmado de Mygo (Ed25519) con manifests `update-<target>.json`:
  reemplaza la suite completa, respalda datos y reinicia el daemon.
- Los datos quedan fuera de la versión: `~/.nexus-planner/data` y
  `~/.config/nexus-desktop` (Linux); `%LOCALAPPDATA%\NexusPlanner\data` y
  `%AppData%\nexus-desktop` (Windows).

### P5 — atajo, logs e imágenes

- Atajo global `Ctrl+Shift+Space` (`Cmd+Shift+Space` en macOS) que trae la
  ventana y abre el asistente desde cualquier app. En Wayland lo bindea el
  desktop vía XDG portal; requiere la suite instalada. **Implementado.**
- Pantalla **Logs** en el desktop: archivo `nexusd.log` o
  `journalctl --user -u nexusd`, con copia y redacción de secretos. Incluye la
  salida de opencode cuando lo arranca el daemon. Sin terminal. **Implementado.**
- Imágenes en el asistente global y en tareas, guardadas en el núcleo
  (`data/attachments`, metadata en SQLite). El runner las pasa a cada paso como
  `PromptFile`; web y desktop comparten el API y muestran los adjuntos.
  **Implementado.** Límites: 6 imágenes, 8 MB cada una, solo `image/*`.

### P3 — identidad visual

- Tema nativo con los tokens de la UI web (`web/src/styles.css`): fondo,
  paneles, bordes, acento lima, cian, estados y radios.
- Sidebar de 264 px con marca, Nuevo proyecto, Buscar/Ctrl+K, navegación P1,
  proyectos y estado de nexusd/opencode.
- Inicio, Proyecto y Run rediseñados: headers, paneles, chips, badges, KPIs y
  track de run.
- Capturas: [Inicio](screenshots/home.png), [Proyecto](screenshots/project.png),
  [Run](screenshots/run.png).
- Pendiente: inspector lateral, barra inferior completa, menú nativo y pulido
  fino de formularios/tablas P1.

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
2. **Instalador Windows (suite)**: `scripts/install.ps1` descarga la suite
   firmada, verifica SHA-256, instala `Nexus Desktop.exe` + `nexusd.exe` en
   `%LOCALAPPDATA%\Programs\Nexus Desktop`, registra la tarea `NexusPlanner` al
   iniciar sesión, crea el acceso del menú Inicio, registra `nexus://` y deja
   la web disponible. `-Uninstall` conserva los datos. El NSIS de MyGo queda
   como artefacto local opcional, fuera del release.
3. **Linux (suite)**: `scripts/install.sh` instala desktop + `nexusd` + web en
   `~/.local/nexus-desktop.app`, registra el servicio y crea el comando/entrada
   de menú. `.deb`/`.rpm`/`PKGBUILD` quedan como artefactos locales opcionales,
   fuera del release y sin updater.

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
6. ~~P1 completo~~: secretos, skills y MCP (entrega 1);
   Telegram/alertas, automatizaciones y disparadores (entrega 2);
   permisos por proyecto, bandeja con aprobaciones/permisos y ruteo
   `nexus://` (entrega 3). P2 (extras nativos) y P3 (identidad visual)
   implementados. Sigue la verificación manual en Windows/Linux.

## Enlaces `nexus://`

Formas canónicas (las que copia el botón **Copiar enlace nexus://** de
Proyecto, Plan, Run y Permisos):

| Enlace | Abre |
|---|---|
| `nexus://projects/<id>` | el proyecto |
| `nexus://projects/<id>/permisos` | permisos guardados del proyecto |
| `nexus://plans/<id>` | el plan (carril) |
| `nexus://tasks/<id>` | la tarea en su editor, dentro de su proyecto |
| `nexus://runs/<id>` | el run (aprobaciones y permisos ahí) |
| `nexus://assistant` | asistente global |
| `nexus://settings` | ajustes |
| `nexus://home` (o `nexus://`) | inicio |

Se aceptan alias en español (`proyectos`, `planes`, `tareas`,
`asistente`, `ajustes`, `inicio`). Un enlace inválido, o que apunta a
algo que ya no existe, muestra un error claro y no navega. Con la app ya
abierta, el enlace llega a esa instancia (instancia única) y trae la
ventana al frente; lanzada desde un enlace, aterriza directo en la
pantalla exacta. El handler lo registran el instalador de Windows, la
entrada `.desktop` de Linux y la propia app en cada arranque (así el
portable también queda registrado para el usuario).

Probar en Linux, con la app instalada o corriendo:
`xdg-open nexus://runs/<id-de-un-run>` o
`nexus-desktop nexus://projects/<id>`; el ID sale de copiar el enlace
desde la pantalla correspondiente.
