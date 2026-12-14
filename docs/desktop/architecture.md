# Arquitectura de Nexus Desktop

## Decisión

Cliente de escritorio **nativo** con Mygo, local, sobre la API HTTP del daemon
actual. El daemon y el núcleo no se reescriben.

```text
┌──────────────────────────────────────────────┐
│ Nexus Desktop                                │
│ Mygo + ui nativa                             │
│                                              │
│  vistas  ──  estado  ──  cliente HTTP        │
└──────────────────────┬───────────────────────┘
                       │ 127.0.0.1:8080
                       │ Basic Auth
┌──────────────────────▼───────────────────────┐
│ nexusd (binario actual)                      │
│ API, SQLite, runner, asistente, secrets,     │
│ MCP, skills, Telegram, scheduler             │
└──────────────────────┬───────────────────────┘
                       │ 127.0.0.1:4098
┌──────────────────────▼───────────────────────┐
│ opencode local                               │
└──────────────────────────────────────────────┘
```

No hay servidor remoto en el MVP. No hay WebView en la UI principal. La UI
nativa usa `ui` de Mygo; el web UI sigue existiendo para el navegador.

## Por qué no WebView

- La app nativa abre más rápido y usa menos memoria.
- Windows no necesita WebView2.
- Linux no necesita WebKitGTK; solo GTK4.
- La UI puede usar diálogos, bandeja, notificaciones, drag & drop y atajos
  nativos sin puentes.
- El web UI actual queda como referencia y como fallback.

El costo es reimplementar las pantallas. Por eso el MVP crece por pantallas y
no por reescritura big-bang.

## Proceso y ciclo de vida

### Caso 1: el daemon ya corre

El cliente llama `GET /api/health`.

- Si responde `200`, se conecta.
- Si responde `401`, pide/actualiza credenciales.
- Si no responde, pasa al caso 2.

### Caso 2: el daemon no corre

El cliente busca `nexusd` en este orden:

1. ruta configurada por el usuario;
2. `nexusd` junto al ejecutable (recurso del portable/instalador);
3. `nexusd` en `PATH`;
4. ruta estándar de la instalación anterior.

Si lo encuentra, lo inicia como proceso hijo con:

- `NEXUS_ADDR=127.0.0.1:8080` (o el puerto elegido);
- `NEXUS_DATA_DIR=<carpeta de datos>`;
- `NEXUS_OPENCODE_*` existentes;
- password generada o leída de la config.

Espera health con timeout y reintentos. Si falla, muestra diagnóstico y logs.

### Caso 3: el daemon está instalado como servicio

Si existe el servicio/Scheduled Task de Nexus, el cliente no arranca otro
daemon. Se conecta al servicio. Si el servicio está detenido, ofrece iniciarlo.
Nunca debe haber dos `nexusd` sobre la misma base SQLite.

### Cierre

- Si el cliente arrancó el daemon, puede detenerlo al salir (configurable).
- Si el daemon es un servicio, no lo detiene.
- Si hay runs activos, no cerrar el daemon sin avisar.

## Puerto y autenticación

- Default: `127.0.0.1:8080`.
- El cliente permite cambiarlo en Ajustes.
- Basic Auth con `NEXUS_AUTH_PASSWORD`.
- La password se guarda en el keyring del sistema con la API de secrets de
  Mygo, nunca en texto plano ni en la URL.
- El cliente usa `Authorization: Basic ...` en cada request.
- Si no hay password configurada, el cliente puede generarla en el primer
  arranque y pasarla al daemon.
- No se expone el puerto a la LAN.

## Capa de API

El cliente no importa `internal/planner` ni `internal/runner`.

```text
desktop/
  main.go                 arranque Mygo
  internal/app/           estado y primera pantalla
  internal/nexusapi/      cliente HTTP tipado
  views/                  pantallas nativas (siguiente paso)
  components/             botones, tablas, pickers, estados (siguiente paso)
  platform/               bandeja, notificaciones, diálogos, deep links (siguiente paso)
```

### Cliente HTTP

- Un cliente por sesión, con base URL y Basic Auth.
- Timeouts y cancelación.
- Reintentos solo para GET idempotentes.
- Errores normalizados: `offline`, `unauthorized`, `not_found`,
  `validation`, `server`, `timeout`.
- No duplicar validaciones del backend; mostrar el error del servidor.

### Refresco

- Polling para runs activos y permisos, igual que el web UI.
- SSE o WebSocket queda para P2. No es necesario para el MVP.
- El cliente puede agrupar requests de bootstrap para reducir latencia, pero
  sin cambiar la API existente. Si se agrega un endpoint, es aditivo.

## Recursos y empaquetado

Mygo copia `resources/` dentro de la app. En Windows queda junto al ejecutable;
en macOS, en `Contents/Resources`.

```text
desktop/resources/
  icon.png                   todas las plataformas
  linux-amd64/nexusd         staged solo durante el build
  windows-amd64/nexusd.exe   staged solo durante el build
```

Verificado con MyGo beta.13: el contenido de `resources/<plataforma>/`
viaja solo con esa plataforma y queda **junto al ejecutable** (en macOS,
en `Contents/Resources`), sin subcarpeta. Los scripts de empaquetado
(`desktop/scripts/package.sh` y `package.ps1`) compilan el `nexusd` del
núcleo, lo dejan staged ahí durante `mygo build` y lo borran al terminar:
el binario nunca se commitea (`.gitignore`). El desktop lo encuentra en el
orden de descubrimiento ya implementado: ruta configurada, junto a la
app/recursos (`mygo.App.Path(mygo.PathResources)`), `PATH`, instalación
estándar.

No se empaqueta opencode: se detecta la instalación existente. Si falta, el
primer arranque muestra cómo instalarlo y permite elegir el binario.

## Instalación y actualización

### Portable

`desktop/scripts/package.sh` (Linux, ambas plataformas) y
`desktop/scripts/package.ps1` (Windows) dejan en `desktop/dist/`:

```text
Nexus Desktop/                 (zip Windows)    nexus-desktop/  (tar Linux)
  Nexus Desktop.exe                               nexus-desktop
  nexusd.exe                                      nexusd
  icon.png                                        icon.png
  README.md                                       nexus-desktop.desktop
  LICENSE                                         README.md, LICENSE
```

Se puede probar sin instalar. No escribe en Program Files ni requiere
admin. Los datos no van en esa carpeta (ver abajo): desinstalar es
borrarla.

### Instalador Windows

El release usa `scripts/install.ps1` como instalador de suite: descarga el
archivo firmado `nexus-desktop-<version>-windows-amd64.tar.gz`, verifica su
SHA-256 contra `SHA256SUMS.desktop.txt`, instala desktop + `nexusd.exe` en
`%LOCALAPPDATA%\Programs\Nexus Desktop`, registra la tarea `NexusPlanner` y el
handler `nexus://`. Los datos quedan en `%LOCALAPPDATA%\NexusPlanner\data`.

MyGo también puede generar `nexus-desktop-setup-<version>-amd64.exe` con NSIS
para uso local (requiere `makensis` en Linux; en Windows MyGo lo descarga). Ese
NSIS ya no se publica en el release. Verificado en el script NSIS de MyGo
beta.13:

- instala por usuario en `%LOCALAPPDATA%\Programs\Nexus Desktop`
  (`RequestExecutionLevel user`), sin admin, con página para elegir
  carpeta;
- acceso directo en el menú Inicio y de escritorio opcional al final;
- entrada en Configuración > Aplicaciones y desinstalador
  (`Uninstall.exe`) que borra solo la carpeta de la app, accesos y claves
  de registro propias (incluida la entrada de arranque al iniciar sesión);
- registra `nexus://` en `HKCU\Software\Classes\nexus` (el ruteo a
  proyecto/plan/tarea/run/asistente/ajustes es del desktop, P1 entrega
  3, con instancia única; la app además re-registra el handler en cada
  arranque, así el portable también queda registrado);
- no toca los datos (`%LOCALAPPDATA%\NexusPlanner\data`), los ajustes
  (`%AppData%\nexus-desktop\settings.json`), la password del Credential
  Manager ni la config de opencode, al instalar, actualizar ni
  desinstalar. Sin certificado de código, SmartScreen puede avisar.

### Linux

El mismo build de MyGo produce, además del portable:

- `nexus-desktop-<version>-linux-amd64.tar.gz` (firmada): es el archivo
  de la suite que usa el instalador y el updater; contiene desktop +
  `nexusd` + `.mygo-files`;
- `scripts/install.sh` (raíz): instala la suite en
  `~/.local/nexus-desktop.app`, registra el servicio `nexusd` con
  `ExecStart` en ese directorio, crea la entrada `.desktop` y el comando
  `~/.local/bin/nexus-desktop`; la web queda disponible sin gráficos y
  `--uninstall` conserva datos y ajustes;
- `.deb`, `.rpm` y `PKGBUILD` (locales, no se publican): instalan en
  `/opt/nexus-desktop`, dependen solo de GTK 4.14+ (`linux.webview: false`
  en `mygo.json`: la UI es nativa y no arrastra WebKitGTK), libsecret
  opcional para el keyring. El updater de la app no cubre estas
  instalaciones gestionadas por el sistema.

Datos en `~/.nexus-planner/data`, ajustes en
`~/.config/nexus-desktop/settings.json`, password en el Secret Service,
autostart opcional en `~/.config/autostart/`. Ninguna ruta de instalación
pisa eso ni la config de opencode.

### Verificación antes de publicar

1. ~~Build portable y ejecutarlo en una carpeta limpia~~ (Linux: contenido
   del portable, arranque y health del `nexusd` empaquetado con web UI y
   auth verificados; el desktop descubre el daemon junto al ejecutable).
2. Crear proyecto, plan, run y asistente desde el portable instalado.
3. Build installer en Windows (`package.ps1`).
4. Instalar en Windows Sandbox o VM.
5. Verificar accesos, `nexus://`, desinstalación y datos conservados.
6. Verificar que el web UI sigue funcionando.
7. Verificar que no hay dos daemons.

### Updates

Implementado en `v0.2.0`; Windows alineado en `v0.2.1`:

- Mygo updater con manifiesto firmado Ed25519 (`updates.github`), archivos
  `update-<target>.json` y archivos firmados en el release.
- GitHub Releases como origen por defecto; `updates.url`/S3 como alternativa.
- La suite se actualiza entera: desktop + `nexusd` embebido + web. Antes de
  instalar se respaldan `nexus.db`, `master.key` y `nexusd.env`; se detiene el
  servicio/tarea, se reemplaza el directorio y se vuelve a arrancar. Si falla,
  Mygo hace rollback.
- Una sola versión (`VERSION`) para todo el release; `/api/version` y la UI la
  muestran. Un cambio en daemon, web o desktop exige el próximo release de la
  suite.
- Windows ya usa `scripts/install.ps1` como suite: desktop + `nexusd.exe`,
  tarea al iniciar sesión, acceso en el menú, handler `nexus://` y datos fuera.
- Sin gestor de paquetes ni paquetes `.deb`/`.rpm` en el release; el instalador
  de suite y el updater son el único canal.
- La firma es Ed25519. La pública está en `desktop/mygo.json` y
  `scripts/install.sh`; la privada vive en el secreto de CI
  `MYGO_UPDATER_PRIVATE_KEY` y en copias offline fuera del repo
  (`~/.config/mygo/update-keys/` y `~/nexus-signing-keys/`, 600). Nunca se
  commitea. Si se pierde, los instalados no aceptan releases nuevos: hay que
  rotar la pública y publicar un release de reinstalación manual.
- Firmar el instalador con certificado de código queda pendiente.

## Atajo, logs e imágenes

### Atajo global

`mygo.GlobalShortcut.RegisterWith("CmdOrCtrl+Shift+Space")` se registra en
`WhenReady`, después de crear la ventana y la bandeja. Trae la ventana al frente
y abre el asistente. En Wayland lo bindea el desktop vía XDG portal, con
`ID`/`Description`; requiere la entrada `.desktop` instalada. En X11, Windows y
macOS lo toma la app. En un editor con borrador solo enfoca la ventana, para no
perder cambios. La web no puede ofrecer atajos globales.

### Logs

El desktop lee las últimas 250 líneas de:

- `data/nexusd.log` cuando el desktop arrancó el daemon;
- `journalctl --user -u nexusd` cuando corre como servicio de usuario (Linux);
- el archivo con la salida redirigida de la tarea Windows.

`opencode` hereda stdout/stderr del daemon cuando lo arranca Nexus; si se usa un
`NEXUS_OPENCODE_URL` externo, sus logs quedan en ese servidor. La vista enmascara
tokens/passwords y no incluye una terminal integrada: opencode ya tiene la suya.

### Imágenes

El núcleo guarda las imágenes en `<data>/attachments/<id>` (`0600`) y la metadata
en SQLite (`attachments`, `task_attachments`, `assistant_attachments`). La API
las expone en `GET /api/attachments/{id}` detrás de Basic Auth.

- Asistente: `files` con data URLs de hasta 8 MB; el servicio guarda las
  imágenes y las vincula al mensaje de usuario. La historia devuelve metadata y
  la web renderiza thumbnails.
- Tareas: `attachments` en el alta/edición; hasta 6 imágenes por tarea y 8 MB
  cada una. El runner las pasa a cada paso como `PromptFile` con `file://`.
- Límites y MIME se validan en el daemon; solo `image/*`. Los archivos no se
  versionan y sobreviven a los updates porque viven en la carpeta de datos.
- No hay audio ni micrófono en esta entrega.

## Compatibilidad con el núcleo

- La API actual es el contrato.
- El cliente tolera campos nuevos y ausentes.
- El daemon sigue siendo la única fuente de verdad.
- El cliente no escribe SQLite.
- Las acciones destructivas siguen siendo handoff a la UI; en el cliente
  nativo, el usuario confirma en un diálogo nativo.
- El asistente sigue usando las mismas acciones y permisos.

## Toolchain

- Mygo `v1.0.0-beta.13` o superior, pineado.
- Go 1.27.3+ para el desktop (`desktop/go.mod`); el núcleo sigue en 1.26.0 y compila con el mismo toolchain.
- Windows: Direct3D 11, sin dependencias extra.
- Linux: GTK 4.14+ para UI nativa; sin WebKitGTK si no hay WebView.
- macOS 13+.

## Riesgos

- Mygo beta: API cambiante. Mitigación: versión pineada y capa de UI aislada.
- Doble daemon sobre la misma DB. Mitigación: health primero, lock y detección
  de servicio.
- Password y keyring en Windows/Linux/macOS. Mitigación: API de secrets de
  Mygo y fallback a variable de entorno.
- Instalador sin firma: SmartScreen. Mitigación: certificado y release firmado.
- Paridad de pantallas: es trabajo real. Mitigación: P0/P1/P2 y no big-bang.
- Diferencias de API entre cliente y daemon. Mitigación: versión mínima y
  mensaje claro.

## Criterios de aceptación del MVP

- El cliente abre en Windows sin WebView2.
- Detecta o inicia `nexusd`; health OK.
- Crea un proyecto con folder picker y analiza la carpeta.
- Lee tareas, planes y runs reales.
- Edita y guarda un plan; ejecuta y muestra el run en vivo.
- Responde permisos y aprobaciones.
- Chatea con el asistente y recibe notificación nativa.
- El instalador instala, abre, desinstala y conserva datos.
- El web UI sigue funcionando.
- No se modificó el núcleo salvo endpoints aditivos, si hicieron falta.
