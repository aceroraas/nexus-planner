# Nexus Desktop

Cliente nativo local de Nexus Planner. Usa Mygo y la API HTTP de `nexusd`;
no importa ni duplica el núcleo. El plan completo está en
[`docs/desktop/README.md`](../docs/desktop/README.md) (P0/P1/P2/P3).

## Estado

P0 completo en código: Inicio + Proyecto + Plan + Run (lectura y control),
Nuevo proyecto con folder picker nativo, editores de tarea y plan,
asistente global, bandeja y notificaciones, ajustes con keyring, arranque
de `nexusd` y empaquetado portable/instalador con el daemon incluido.
P1 completo en código: secretos globales y de proyecto, skills
global/proyecto y MCP global (entrega 1); Telegram global, alertas y
canales legacy por proyecto, automatizaciones de opencode y
disparadores de Nexus (entrega 2); permisos por proyecto, bandeja con
aprobaciones/permisos y ruteo `nexus://` (entrega 3). P2 completo en
código: command palette (Ctrl+K) sobre proyectos, tareas, planes, runs,
skills, MCP, secretos, Telegram y permisos, mini ventana always-on-top
para seguir un run y vigilancia de carpetas por proyecto. P3 publicado en
`v0.1.1`; `v0.2.0` lo convirtió en suite única con updater firmado;
`v0.2.1` alinea Windows al mismo perfil, con identidad visual de la UI
web (tema, sidebar, Home/Proyecto/Run); `v0.3.0` suma atajo global, logs sin
terminal e imágenes en asistente/tareas. Pendiente de verificación manual:
instalador Windows de suite en Windows real y ventana en Linux.

## Identidad visual

El desktop replica el lenguaje visual de la UI web oficial: fondo casi
negro, paneles con borde, acento lima, tipografía y densidad equivalentes.
La navegación pasa a una sidebar de 264 px con marca, **Nuevo proyecto**,
buscador, accesos P1 y lista de proyectos con su path.

Contrato y tokens: [`docs/desktop/native-ui.md`](../docs/desktop/native-ui.md).

[![Inicio](../docs/desktop/screenshots/home.png)](../docs/desktop/screenshots/home.png)

[Proyecto](../docs/desktop/screenshots/project.png) ·
[Run](../docs/desktop/screenshots/run.png)

- **Inicio:** estado de conexión con `nexusd` y de opencode, lista de
  proyectos seleccionable. Sin conexión se ve claro, con reintento, y la app
  no se cae.
- **Proyecto:** tareas (estado, modelo, skills; ejecutar tarea, ver su plan),
  planes (pasos, modelo/effort, último run; ver plan, ejecutar plan) y runs
  recientes. Toggle **Vigilar cambios** opt-in por proyecto: badge
  `cambios`, aviso, “Marcar como visto”, análisis de carpeta y preview del
  brief para aplicarlo. Nunca ejecuta runs solo.
- **Plan:** el carril de nodos en orden, con etapa, modelo/effort —incluido
  cuándo se hereda del plan—, skills, nombres de secretos y marca de
  aprobación humana. Botón **Ejecutar plan**.
- **Run:** el carril con estado por paso, modelo usado, tokens/costo cuando
  la API los trae, error y salida resumida. Acciones según estado: cancelar,
  reintentar (run completo o desde un paso fallido) y aprobar/rechazar un
  paso en espera. Los **permisos pendientes de opencode** del run se
  responden acá (Permitir una vez / Permitir siempre / Rechazar); sin
  opencode se dice que no se pudieron leer en vez de fingir que no hay.
  Mientras el run está activo la pantalla se actualiza sola cada pocos
  segundos, permisos incluidos.
- **Mini ventana de run** (botón en Run o command palette): ventana
  always-on-top de 380×280 con su propio poller, estado, paso actual,
  tokens/costo, aprobar/rechazar un paso pendiente, cancelar, reintentar,
  abrir el run completo, minimizar y cerrar. Sigue el run aunque la ventana
  principal cambie de pantalla.
- **Nuevo proyecto:** botón en Inicio, diálogo nativo de carpeta
  (`mygo.Dialog.Open` con `Directory: true`), nombre detectado desde la
  carpeta, análisis vía API con preview de stack/carpetas clave/comandos,
  brief editable hasta 2.000 caracteres y creación con navegación al
  proyecto. Si la carpeta ya es un proyecto, avisa y ofrece abrirlo.
- **Editor de tarea** (Nueva/Editar desde Proyecto): imágenes adjuntas
  (hasta 6, 8 MB, `image/*`) que el runner pasa a cada paso como
  `PromptFile`; se guardan en `data/attachments` y se comparten con la web.
  Objetivo, detalle / criterios, estado, prioridad, vencimiento
  (AAAA-MM-DD), tipo con plan o directa, repetición, plan asociado,
  instrucción directa, directorio,
  modelo/effort desde el catálogo de opencode, skills y secretos por
  nombre (nunca valores). Validación con todos los problemas a la vez,
  aviso al descartar cambios y borrado con confirmación (también borra
  sus runs). Límite de la API: un vencimiento existente no se puede
  quitar, solo cambiar; el editor lo dice en vez de fingir que guardó.
- **Editor de plan** (Nuevo/Editar desde Proyecto o desde el plan):
  nombre, descripción/estrategia, modelo/effort por defecto y el carril
  completo editable — agregar, quitar y reordenar pasos (subir/bajar),
  etapa, instrucción, directorio, modelo/effort por paso con la herencia
  del plan visible, skills, secretos por nombre y aprobación humana.
  Un paso sin título es error de validación, porque nexusd lo descartaría
  en silencio al guardar. Borrado con confirmación (también borra runs y
  sesiones; las tareas quedan sin plan).
- Sin opencode, el catálogo de modelos/skills responde 503: el editor lo
  avisa y deja escribir modelo/effort y agregar skills/secretos por
  nombre. Guardar no depende del catálogo.
- **Asistente global** (botón en Inicio): historial, enviar mensaje con
  el job en segundo plano, estado del turno, permisos pendientes con
  Permitir una vez / Permitir siempre / Rechazar, y limpiar historial
  con confirmación. La pantalla se refresca sola mientras el turno
  corre; sin conexión se ve claro y el texto y las imágenes no se pierden
  si el envío falla. Adjuntos de imágenes con selector nativo (hasta 6,
  8 MB cada una); se guardan en el núcleo y se muestran como nombre. El
  contenido va como texto y las acciones del asistente se listan.
- **Atajo global** (Mygo `GlobalShortcut`): `Ctrl+Shift+Space`
  (`Cmd+Shift+Space` en macOS) trae la ventana y abre el asistente desde
  cualquier app. En Wayland lo bindea el desktop vía XDG portal; necesita
  la suite instalada. En editores con borrador solo trae la ventana, sin
  descartar cambios.
- **Logs** (sidebar): últimas 250 líneas de `nexusd.log` o de
  `journalctl --user -u nexusd`, con la salida de opencode cuando lo
  arranca el daemon. Copiar con secretos enmascarados, refrescar y ver la
  fuente. Sin terminal integrada.
- **Bandeja** (Mygo `NewTray`): icono con color por estado (reposo,
  run activo, decisión pendiente en ámbar, sin conexión), tooltip con
  el estado —aprobaciones y permisos contados por separado, incluidos
  los pedidos dentro de runs activos— y menú Abrir Nexus / Asistente /
  cada decisión pendiente como ítem («Aprobación: …», «Permiso shell:
  …») / Ajustes / Salir. Cada ítem abre el run exacto que espera (o el
  asistente si el permiso es suyo); no decide desde el menú. En Linux
  es StatusNotifierItem: necesita un panel que lo muestre (KDE, waybar,
  quickshell o la extensión AppIndicator en GNOME); si no hay host, la
  app sigue sin bandeja y lo registra. En Windows es el área de
  notificación. Cerrar la ventana sigue saliendo de la app: cerrar a
  bandeja queda para Ajustes.
- **Notificaciones nativas** (Mygo `NewNotification`): run completado,
  fallido o cancelado, aprobación de paso pendiente, permiso pendiente
  (de un run o del asistente) y respuesta del asistente. El click abre
  el run o el asistente exactos. Sin duplicados (cada evento notifica
  una vez, la primera observación es línea base y no reproduce
  historia) y sin notificar lo que ya estás mirando **con la ventana
  visible y enfocada**: si está oculta en la bandeja, notifica igual.
  En Linux van al servicio del escritorio
  (`org.freedesktop.Notifications`, sesión D-Bus); en Windows,
  globos/toasts del área de notificación. El watcher lee la API
  existente cada 10 s (proyectos + runs por proyecto + permisos de los
  runs activos + job y permisos del asistente) y reporta presencia
  (`/api/presence`) para que el daemon no duplique la respuesta por
  Telegram.
- **Command palette** (Ctrl+K o **Buscar…** en la sidebar): busca por
  subsecuencia proyectos, tareas, planes, runs, skills, MCP, secretos,
  Telegram, permisos del proyecto y automatizaciones. Ejecuta acciones:
  Nuevo proyecto, Nueva tarea, Nuevo plan, Abrir asistente/Secretos/Skills/
  MCP/Telegram/Logs/Ajustes, Inicio, Actualizar, Ejecutar plan, Alertas y
  permisos del proyecto. Los skills/MCP se cargan al abrir la paleta y
  aparecen cuando responde la API. Flechas, Enter y Escape.
- **Ajustes** (sidebar y bandeja): URL y usuario de
  nexusd, password en campo enmascarado que se guarda en el **keyring
  del sistema** (Mygo `Secrets`: Secret Service en Linux —GNOME
  Keyring, KWallet, KeePassXC vía libsecret—, Credential Manager en
  Windows, Keychain en macOS), binario `nexusd` y carpeta de datos
  elegibles con diálogos nativos, toggles reales de bandeja,
  notificaciones, arranque automático del daemon y abrir al iniciar
  sesión (Mygo `SetOpenAtLogin`: XDG autostart en Linux, entrada Run en
  Windows), y diagnóstico en vivo: estado de nexusd (conectado / 401 /
  puerto ocupado por otro proceso / sin respuesta), opencode, binario
  detectado, carpeta de datos, fuente de la password y ruta del archivo
  de ajustes. Guardar aplica en caliente, sin reiniciar.
- **Primer arranque / sin conexión:** Inicio ofrece **Iniciar nexusd**.
  Primero sonda health: si el daemon ya corre —o responde 401, o el
  puerto lo ocupa otro proceso— no inicia otro ni mata nada. Solo si no
  responde busca el binario (ruta configurada → junto a la app/recursos
  → `PATH` → instalación estándar `~/.local/bin/nexusd` o
  `%LOCALAPPDATA%\NexusPlanner\bin\nexusd.exe`) y lo inicia como hijo
  desacoplado con `NEXUS_ADDR` de la URL (solo loopback),
  `NEXUS_DATA_DIR` (default: la carpeta de la instalación estándar,
  `~/.nexus-planner/data`, así abre la misma base que el servicio),
  auth de Ajustes y los `NEXUS_OPENCODE_*` del `nexusd.env` existente.
  Espera health con timeout de 20 s; si el hijo muere o no responde, lo
  detiene (solo al que inició) y el error incluye el final de
  `<datos>/nexusd.log` con secretos redactados. Si arranca, queda
  corriendo aunque cierres el desktop: los runs siguen.
- **Password:** precedencia `NEXUS_AUTH_PASSWORD` del entorno > keyring
  > `nexusd.env` de la carpeta de datos (adoptada solo para la sesión al
  iniciar el daemon; guardarla en el keyring es un botón explícito) >
  sin password. En una instalación nueva, al iniciar el daemon se
  genera una password y se guarda en el keyring antes de arrancar; sin
  keyring disponible no se inventa un archivo en texto plano: arranca
  sin password solo en loopback y el aviso lo dice. Nunca hay password
  en el archivo de ajustes, en logs ni en la URL.
- **Persistencia:** ajustes no secretos en
  `os.UserConfigDir()/nexus-desktop/settings.json` (`~/.config/...` en
  Linux, `%AppData%\...` en Windows), escritura atómica, `0600`.
- **Suite, portable e instaladores:** `desktop/scripts/package.sh` (Linux) y
  `package.ps1` (Windows) compilan web UI + `nexusd` + desktop. El release
  publica la suite firmada (Linux y Windows), los portables y los manifests de
  update. Los `.deb`/`.rpm`/NSIS quedan como artefactos locales opcionales.
  Ver [Empaquetado](#empaquetado-portable-e-instalador).
- **Secretos** (sidebar; los de proyecto desde Proyecto):
  lista solo de nombres con badge global/proyecto y búsqueda, alta y
  actualización con el prefijo `NEXUS_GLOBAL_`/`NEXUS_` agregado solo y
  preview del nombre final, valor en campo enmascarado que nunca se
  muestra de vuelta ni queda en pantalla tras guardar, y borrado con
  confirmación. Los globales se ven dentro del proyecto (con el nombre
  `NEXUS_*` con el que se usan) pero se editan y borran solo desde
  Secretos globales. Guardar un nombre existente reemplaza su valor y lo
  avisa.
- **Skills** (sidebar; las del proyecto desde Proyecto):
  catálogo global o de un proyecto (selector de alcance), búsqueda por
  nombre/descripción/path, badge global/proyecto y detalle con ID, path y
  descripción. La API es de solo lectura: agregar o buscar con IA salta
  al asistente con el pedido armado (busca antes de crear, con
  `find-skills` si está), sin enviar nada solo. Sin opencode, el 503 se
  muestra con reintento en vez de fingir un catálogo vacío.
- **MCP** (sidebar): servidores de la config global de
  opencode con tipo, estado runtime (conectado/desconectado/sin estado,
  incluidos los que opencode conoce pero no están en la config), comando
  o URL y claves de environment/headers. Crear/editar con formulario
  local (comando un argumento por línea + environment) o remoto (URL +
  headers), activo/pausado, validación completa en español antes de
  guardar (nombre, duplicado, URL, líneas `CLAVE=valor`) y borrado con
  confirmación. Los valores sensibles llegan enmascarados (`••••`) y así
  se reenvían: dejarlos conserva el valor, borrar la línea lo elimina.
  Si opencode está caído, la config igual se ve y se edita, con el aviso
  de que falta el estado. El nombre no se renombra editando: crear el
  nuevo y quitar el viejo, como en la web.
- **Telegram** (sidebar): bots globales con estado honesto
  (activo/pausado, token configurado o falta, chat vinculado o esperando
  el primer mensaje que lo vincula), conectar/editar con token en campo
  enmascarado que nunca se muestra de vuelta —la API solo expone
  `token_set`; en edición, vacío conserva el guardado—, chat ID opcional,
  activar/pausar y borrado con confirmación. Si cambiás el token o el
  chat de un bot activo, avisa que hay que pausarlo y activarlo (o
  reiniciar `nexusd`) para que el bot que escucha mensajes tome el
  cambio.
- **Alertas de Telegram** (desde Proyecto): activar/desactivar, chat
  propio o global y avisos de completado/fallo/aprobación/avance, con
  los defaults del daemon (todo activado, chat global) y una línea de
  estado en vivo que dice si las alertas saldrían y a qué chat —o por
  qué no: sin bot global activo, sin chat vinculado, sin destino—.
  Debajo, los **canales legacy** del proyecto rotulados sin uso: el bot
  actual solo pollea los bots globales, así que esos canales no reciben
  ni envían nada; solo se pueden borrar para limpiarlos.
- **Automatizaciones y disparadores** (desde Proyecto), separados
  porque son cosas distintas. Automatizaciones de opencode: lista con
  horario, estado, ejecuciones, última/próxima y salida resumida, con
  pausar/activar/ejecutar ahora; crearlas o editarlas sigue en opencode.
  Si el opencode es viejo (`available:false`) o está caído, se muestra
  ese estado en español con reintento y los disparadores siguen
  visibles. Disparadores de Nexus: intervalo o webhook hacia un plan o
  una tarea directa, crear con validación, activar/pausar, borrado con
  confirmación y URL del webhook con botón para copiarla (marcada
  confidencial en el portapapeles donde la plataforma lo soporta).
  Editar un disparador no existe en la API —solo el PATCH de
  `enabled`—: para cambiarlo se borra y se crea otro, y la pantalla lo
  dice.
- **Permisos del proyecto** (desde Proyecto): políticas «Permitir
  siempre» guardadas (herramienta + efecto) con revocado confirmado y
  estados de carga/vacío/error con reintento. La API solo permite
  listar y revocar —no crear ni editar a mano, y no guarda la fecha— y
  la pantalla lo dice. Al revocar, la próxima vez se vuelve a
  preguntar.
- **Enlaces `nexus://`**: `projects/<id>`, `projects/<id>/permisos`,
  `plans/<id>`, `tasks/<id>` (su editor en su proyecto), `runs/<id>`,
  `assistant`, `settings` y `home`, con alias en español. Instancia
  única: con la app abierta el enlace llega a esa ventana y navega a la
  pantalla exacta; lanzada desde un enlace aterriza ahí directo. Un
  enlace inválido o a algo borrado muestra un error claro y no navega.
  El handler lo registran el instalador, la entrada `.desktop` y la
  propia app en cada arranque (el portable también). Proyecto, Plan,
  Run y Permisos tienen botón **Copiar enlace nexus://**. Probar en
  Linux: `xdg-open nexus://runs/<id>` o
  `nexus-desktop nexus://projects/<id>`.
- Cliente API tipado con Basic Auth y errores claros en español.
- Tests de cliente contra un `nexusd` falso y de navegación sin abrir
  ventana (Tester de Mygo).

Cerrar la ventana sigue saliendo de la app —no hay cerrar-a-bandeja
todavía— y el log del daemon iniciado desde acá (`<datos>/nexusd.log`)
solo se trunca al arrancar si supera 1 MiB. En los editores, el selector
de modelo es el select nativo (scroll y teclado), todavía sin buscador, y
reordenar pasos es con botones subir/bajar, sin drag & drop.

## Requisitos

- Go 1.27.3+ (`GOTOOLCHAIN=go1.27.3`).
- Mygo `v1.0.0-beta.13`.
- Para ejecutar la ventana en Linux: GTK 4.14+ y sesión gráfica.
- En Windows no hace falta WebView2: es UI nativa.
- Un `nexusd` corriendo, o el binario alcanzable para que el desktop lo
  inicie desde Inicio/Ajustes (ver variables abajo).

## Desarrollo

```sh
cd desktop
GOTOOLCHAIN=go1.27.3 go test ./...
GOTOOLCHAIN=go1.27.3 go vet ./...
GOTOOLCHAIN=go1.27.3 go tool mygo dev
```

`mygo dev` necesita una sesión gráfica y GTK 4 en Linux. Sin eso, el cliente
se valida con `go test` y `go build` (incluido cross-compile a Windows).

## Actualizaciones de la suite

`v0.2.0` introdujo el updater firmado de Mygo; `v0.2.1` sumó Windows:

- **Ajustes → Actualizaciones** consulta el manifest del último release.
- La pública está en `mygo.json` y `scripts/install.sh`; la privada en el
  secreto de CI `MYGO_UPDATER_PRIVATE_KEY` y en `~/.config/mygo/update-keys/`
  más la copia `~/nexus-signing-keys/README.txt` (600). No se commitea.
- El update reemplaza el directorio completo de la app (desktop + `nexusd` +
  web) y conserva datos, ajustes y keyring. Antes de instalar respalda
  `nexus.db`, `master.key` y `nexusd.env`.
- Detiene el servicio/tarea de `nexusd`, instala y lo arranca de nuevo.
- Si se pierde la privada, los instalados no aceptan releases nuevos: hay que
  rotar la pública y publicar un release de reinstalación manual.

## Empaquetado (portable e instalador)

Un solo comando compila el web UI, el `nexusd` del núcleo y el desktop, y
junta los artefactos en `desktop/dist/` con `SHA256SUMS`. El daemon viaja
como recurso de MyGo (`resources/<plataforma>/nexusd[.exe]`, staged solo
durante el build y borrado al terminar) y queda **junto al ejecutable**,
que es donde el desktop lo busca al iniciarlo. La versión sale de
`mygo.json` (o `--version`/`-Version`).

```sh
# Linux (genera también el portable Windows; el instalador Windows solo
# si makensis/NSIS está instalado, si no avisa y sigue):
bash desktop/scripts/package.sh            # --linux | --windows | --all
bash desktop/scripts/package.sh --linux    # solo Linux
```

```powershell
# Windows (MyGo descarga NSIS solo si no está):
powershell -ExecutionPolicy Bypass -File desktop\scripts\package.ps1
```

Artefactos (versión 0.3.0). El release publica la suite firmada y los portables;
los `.deb`/`.rpm`/NSIS se pueden generar localmente pero ya no se publican: el
único canal es el instalador de suite y el updater. Windows usa
`scripts/install.ps1` (desktop + daemon + tarea), no un gestor de paquetes:

- `nexus-desktop-0.3.0-windows-amd64-portable.zip`: carpeta
  `Nexus Desktop/` con `Nexus Desktop.exe`, `nexusd.exe`, icono, README y
  LICENSE. Sin instalar, sin admin; desinstalar es borrar la carpeta.
- `nexus-desktop-setup-0.3.0-amd64.exe`: instalador NSIS que genera MyGo.
  Por usuario en `%LOCALAPPDATA%\Programs\Nexus Desktop`, sin admin, con
  acceso directo en el menú Inicio (y de escritorio opcional al final),
  entrada en Configuración > Aplicaciones, registro de `nexus://` y
  desinstalador. Desinstalar borra solo la carpeta de la app: los datos
  (`%LOCALAPPDATA%\NexusPlanner\data`), los ajustes
  (`%AppData%\nexus-desktop\settings.json`), la password del Credential
  Manager y la config de opencode quedan intactos. Sin firma de código,
  SmartScreen puede avisar la primera vez.
- `nexus-desktop-0.3.0-linux-amd64-portable.tar.gz`: carpeta
  `nexus-desktop/` con `nexus-desktop`, `nexusd`, icono, `.desktop`,
  README y LICENSE. Desinstalar es borrar la carpeta.
- `nexus-desktop-0.3.0-linux-amd64.tar.gz`: suite firmada que consumen
  `scripts/install.sh` y el updater. El `install.sh` que genera MyGo en
  `desktop/dist/` queda como artefacto local: verifica GTK y no registra el
  servicio `nexusd`, así que no es el instalador de la suite.
- `nexus-desktop_0.3.0_amd64.deb`, `nexus-desktop-0.3.0-1.x86_64.rpm` y
  `PKGBUILD` (+ iconos PNG): paquetes de sistema que genera MyGo
  (`/opt/nexus-desktop`, depende solo de GTK 4; libsecret opcional para
  el keyring). Desinstalar cualquiera de esos paquetes tampoco toca datos.

En Linux los datos quedan en `~/.nexus-planner/data` (la misma carpeta de
la instalación clásica, así abre los proyectos existentes), los ajustes
en `~/.config/nexus-desktop/settings.json`, la password en el keyring
(Secret Service) y, si activás abrir al iniciar sesión, la entrada XDG en
`~/.config/autostart/`. Nada de eso se pisa al instalar, actualizar o
desinstalar el desktop, y la config de opencode no se toca nunca.

`nexus://` queda registrado por el instalador, la entrada `.desktop` y
la propia app en cada arranque; abrir un link navega a la pantalla
exacta (proyecto, permisos, plan, tarea, run, asistente, ajustes o
inicio), también con la app ya abierta.

Sin empaquetar, `go tool mygo build -platform windows/amd64` sigue
funcionando, pero sin el `nexusd` staged el resultado no lleva daemon.

## Variables

Mandan sobre lo guardado en Ajustes, solo para ese lanzamiento:

- `NEXUS_URL`: default `http://127.0.0.1:8080`.
- `NEXUS_AUTH_USER`: default `nexus`.
- `NEXUS_AUTH_PASSWORD`: password de Basic Auth; manda sobre el keyring.
  Es el fallback cuando el equipo no tiene keyring (en Linux: libsecret
  + un Secret Service en la sesión).
- `NEXUS_DATA_DIR`: carpeta de datos para un daemon iniciado desde acá.
- `NEXUS_DESKTOP_NEXUSD_PATH`: ruta del binario `nexusd` a iniciar.
