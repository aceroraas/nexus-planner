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
2. `nexusd` junto a `Nexus.exe` (recurso del instalador);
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
resources/
  nexusd.exe                 Windows amd64
  windows-arm64/nexusd.exe   Windows arm64
  linux-amd64/nexusd         Linux amd64
  linux-arm64/nexusd         Linux arm64
  darwin-arm64/nexusd        macOS arm64
  darwin-amd64/nexusd        macOS amd64
  icon.png
```

El daemon se ejecuta desde `mygo.App.Path(mygo.PathResources)`.

No se empaqueta opencode: se detecta la instalación existente. Si falta, el
primer arranque muestra cómo instalarlo y permite elegir el binario.

## Instalación y actualización

### Portable

Build con `-skip-installer` o copia de `build/windows-amd64/`:

```text
Nexus/
  Nexus.exe
  nexusd.exe
  resources/
```

Se puede probar sin instalar. No escribe en Program Files ni requiere admin.

### Instalador Windows

Mygo genera `nexus-desktop-setup-<version>-amd64.exe` con NSIS:

- instala por usuario en `%LOCALAPPDATA%\Programs\Nexus Desktop`;
- no pide admin;
- crea acceso directo y entrada en Settings > Apps;
- registra `nexus://`;
- incluye desinstalador;
- permite elegir carpeta;
- no borra `data/` al desinstalar.

### Verificación antes de publicar

1. Build portable.
2. Ejecutar en una carpeta limpia.
3. Crear proyecto, plan, run y asistente.
4. Build installer.
5. Instalar en Windows Sandbox o VM.
6. Verificar accesos, `nexus://`, desinstalación y datos.
7. Verificar que el web UI sigue funcionando.
8. Verificar que no hay dos daemons.

### Updates

- Mygo updater con manifiesto firmado Ed25519.
- GitHub Releases como origen.
- Firma del instalador con certificado de código.
- Actualización del cliente y del `nexusd` embebido juntos.
- Versionado: cliente y daemon declaran compatibilidad. Si la API cambia, el
  cliente muestra “actualizá el daemon” en lugar de fallar raro.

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
- Go 1.27.3+ (el repo hoy usa 1.26.0; hay que subir el toolchain).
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
