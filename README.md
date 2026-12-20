# Nexus Planner

[![Release](https://img.shields.io/github/v/release/aceroraas/nexus-planner?color=c6f36b&label=release)](https://github.com/aceroraas/nexus-planner/releases)
[![CI](https://github.com/aceroraas/nexus-planner/actions/workflows/ci.yml/badge.svg)](https://github.com/aceroraas/nexus-planner/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/aceroraas/nexus-planner?color=c6f36b)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26+-79e6ff)](go.mod)
[![React](https://img.shields.io/badge/React-19-79e6ff)](web/package.json)

**Nexus Planner is a local control plane for opencode.** The task is the goal; the plan is the rail. Each step runs in its own opencode session, with its own model, effort, skills and acceptance criteria, inheriting defaults from the plan unless you override them. opencode executes; Nexus orders, triggers and shows. Agentic, heuristic, quasi-deterministic.

Un plano de control mínimo sobre **opencode**: proyectos, planner tipo tickets o treas,
planes por pasos y runs con sesiones reales del agente.

Nexus no reimplementa el agente. opencode ejecuta; Nexus ordena, dispara y
muestra.

**La UI web oficial, incluida en el binario:**

[![UI web de Nexus Planner: proyecto con tareas, planes y runs](docs/screenshots/web-project.png)](docs/screenshots/web-project.png)

## Qué hace hoy

- Proyectos por carpeta, con edición de nombre, ruta y brief desde la UI
  (máximo 2.000 caracteres; se envía como contexto acotado en cada paso).
- Al crear un proyecto, análisis local de la carpeta para autocompletar el
  brief (stack, subproyectos y comandos; sin modelo ni secretos).
- Planner con estado, prioridad, vencimiento y plan asociado.
- Planes con etapas y pasos: la tarea es el objetivo; el plan es el carril con criterios de aceptación.
- Modelo y esfuerzo (variants de opencode) por plan y por paso, elegidos del
  catálogo real del servidor de opencode.
- Skills de opencode por paso, con buscador sobre el catálogo.
- Runner: cada paso abre una sesión de opencode, espera el resultado y deja
  tokens, costo, modelo usado y salida en la UI.
- Aprobación humana opcional antes de un paso y puente de permisos tool-level de opencode (shell/edit/write) con permitir una vez, siempre o rechazar.
- Tareas repetitivas con intervalo; conservan los últimos 3 runs.
- Tareas directas: una instrucción sin plan, ejecutada en una sesión.
- Runs borrables (uno, varios o todos) junto con sus sesiones de opencode.
- Reintento de un run desde el paso fallido o desde cualquier paso pendiente,
  conservando tokens/costo de intentos anteriores.
- Las tareas con plan envían su título y detalle como contexto a cada paso.
- Cada paso recibe el brief del proyecto, el objetivo de la tarea y la estrategia/criterios del plan.
- Avisos de avance y permisos tool-level por Telegram con botones.
- Asistente global (sin proyecto): conoce todos los proyectos, avisa de cuál habla y exige `project_id` en acciones.
- Botón flotante global del asistente en todas las pantallas, con el mismo hilo que `/assistant` y contexto de la página actual (ruta, proyecto, plan o run).
- Imágenes adjuntas en el asistente y en las tareas, gateadas por la capacidad
  `image` del modelo cuando se conoce. Se guardan en el núcleo y se envían a
  opencode como archivos; web y desktop comparten el mismo API.
- Atajo global del desktop (`Ctrl+Shift+Space`; `Cmd+Shift+Space` en macOS) que
  trae la ventana y abre el asistente desde cualquier app. No funciona en web.
- Panel **Logs** en el desktop: últimas líneas de `nexusd`/opencode desde el
  archivo del daemon o `journalctl`, con copia y redacción de secretos. Sin
  terminal integrada.
- Bot de Telegram global, uno o varios, contra el mismo asistente.
- Análisis por run bajo demanda + chat con el asistente para mejorar el plan.
- Panel de opencode con versión, última release, changelog, actualización, UI, CLI y pairing.
- MCP de opencode en una página global, con estado, edición de la config
  global y acciones del asistente (`mcp_upsert` / `mcp_remove`).
- Skills en una página global con buscador, alcance global/proyecto y creación
  o actualización asistida, usando `find-skills` para evitar duplicados.
- Alertas Telegram por proyecto: activar/desactivar, chat propio o chat global, éxito/fallo/aprobación.
- Automatizaciones de opencode visibles/controlables cuando la versión las expone.
- Disparadores Nexus: intervalo y webhook por plan o tarea directa.
- Secretos cifrados AES-256-GCM; el paso los recibe como archivo temporal 0600.
- Vista de run con track animado, sesión en vivo, tool calls y detalle.
- Asistente global: crea/edita proyectos, tareas completas, planes, disparadores y skills desde chat.
- Carpetas existentes de opencode para crear proyectos.
- Daemon único en Go + SQLite + UI React embebida en el binario.

## UI web

La UI web es la interfaz oficial de esta release. El daemon la sirve desde el
mismo binario: no necesita Node en runtime.

- Proyectos con brief y análisis local de la carpeta.
- Tareas, planes por pasos y runs con track, sesión en vivo y métricas.
- Secretos, skills, MCP, Telegram, automatizaciones, disparadores y permisos.
- Asistente global con contexto de la página, botón flotante e imágenes
  adjuntas (hasta 6, 8 MB) en tareas y chat.

![Run de Nexus Planner con track de pasos, métricas y sesión de opencode](docs/screenshots/web-run.png)

## Ejemplo de plan

**Tarea:** Corregir el bug de login y dejarlo probado.

1. **Diagnosticar** — modelo barato, esfuerzo bajo. Entrega: causa raíz con archivo y línea. Criterio: reproduce el fallo.
2. **Corregir** — modelo fuerte, esfuerzo alto, skill de testing inyectada. Entrega: cambio mínimo. Criterio: el test que fallaba ahora pasa.
3. **Verificar** — modelo barato. Entrega: suite completa y resumen. Criterio: sin regresiones; si falla, vuelve al paso 2.

La tarea es el objetivo; el plan es el carril. Cada paso tiene su propio modelo,
esfuerzo, skills y criterio de aceptación.

## Instalación

El release actual es **`v0.3.0`**: una sola suite con daemon, UI web y desktop.
La web es la interfaz oficial y siempre la sirve `nexusd`; el desktop es la
entrada nativa cuando hay sesión gráfica. Linux x86_64 y Windows x64.

El primer release público fue `v0.1.0` (daemon + UI web). `v0.1.1` fue el
parche visual del desktop.

### Linux: suite completa

```bash
curl -fsSL https://raw.githubusercontent.com/aceroraas/nexus-planner/main/scripts/install.sh \
  | NEXUS_REPO=aceroraas/nexus-planner bash
```

Instala en un solo perfil:

- `nexusd` + UI web embebida, como servicio de usuario (o en segundo plano);
- el desktop nativo y su entrada en el menú de aplicaciones;
- los datos, la password de Basic Auth y el keyring existentes.

La web responde siempre, aunque no haya gráficos. Con sesión gráfica también
podés abrir **Nexus Desktop** desde el menú. El instalador es idempotente y
actualizar es volver a ejecutarlo: reemplaza la versión anterior y conserva
`nexus.db`, `master.key`, `nexusd.env`, ajustes y password.

### Windows: suite completa

```powershell
$s = "$env:TEMP\nexus-install.ps1"
irm https://raw.githubusercontent.com/aceroraas/nexus-planner/main/scripts/install.ps1 -OutFile $s
& $s -Repo aceroraas/nexus-planner
```

Instala `Nexus Desktop.exe` + `nexusd.exe` en `%LOCALAPPDATA%\Programs\Nexus Desktop`,
registra la tarea `NexusPlanner` al iniciar sesión, crea el acceso del menú Inicio
y deja la web disponible sin abrir el desktop. `-Uninstall` conserva los datos.
También existe el portable de la suite para probar sin instalar.

### Desde un clone

```bash
git clone https://github.com/aceroraas/nexus-planner.git nexus
cd nexus
bash scripts/install.sh
```

Para empaquetar el desktop:

```bash
bash desktop/scripts/package.sh --all
```

### Assets del release

La suite publica:

- `nexus-desktop-<version>-linux-amd64.tar.gz` (firmada; instalador y updater)
- `nexus-desktop-<version>-linux-amd64-portable.tar.gz`
- `nexus-desktop-<version>-windows-amd64.tar.gz` (firmada; updater)
- `nexus-desktop-<version>-windows-amd64-portable.zip`
- `update-linux-amd64.json`, `update-windows-amd64.json` (manifests firmados)
- `SHA256SUMS.desktop.txt`

No se publican paquetes `.deb`/`.rpm` ni un perfil de daemon separado: la suite
es el único perfil y el updater reemplaza daemon + web + desktop juntos, sin
gestor de paquetes. Ver [`docs/releases/v0.3.0.md`](docs/releases/v0.3.0.md) y
[`desktop/README.md`](desktop/README.md).

### Build manual

```bash
make build
./bin/nexusd
```

Abrí <http://127.0.0.1:8080>. El binario incluye la UI; no necesita `web/dist`
en runtime.

Nexus arranca un `opencode serve` privado en `127.0.0.1:4098` con una password
aleatoria y lo apaga al salir. Si ya tenés un servidor:

```bash
NEXUS_OPENCODE_URL=http://127.0.0.1:49374 \
NEXUS_OPENCODE_PASSWORD=... \
./bin/nexusd
```

## Versionado y actualizaciones

Hay **una sola suite y una sola versión**. `VERSION` en la raíz manda; el daemon
la inyecta con `-ldflags` y expone `GET /api/version`, y la web/el desktop la
muestran.

- `VERSION` se sube una sola vez cuando `development` se promueve a `main`;
  el guard de CI compara contra `main` en la PR de promoción. Las PR internas a
  `development` pueden cambiar `cmd/`, `internal/`, `web/src/` o `desktop/`
  sin bump.
- El tag debe coincidir con `VERSION`; `release.yml` lo comprueba y publica la
  suite completa (Linux y Windows), los portables y los manifests firmados.
- **Actualizar:** Ajustes → Actualizaciones (o volver a ejecutar el instalador
  de suite). Se detiene el daemon, se respalda la DB y se reemplaza
  desktop + daemon + web; datos, ajustes y password quedan fuera.
- La firma es **Ed25519**. La clave pública está en `desktop/mygo.json`; la
  privada vive en el secreto de CI `MYGO_UPDATER_PRIVATE_KEY` y en copias
  locales **fuera del repositorio**, con permisos restringidos. Sin esa
  privada no se pueden firmar releases actualizables.

## Primer arranque

La primera vez que abrís la UI sin proyectos, Nexus entra al **Asistente** y
muestra el tour: proyecto, plan, modelo, ejecución, permisos, secretos y
Telegram. Desde ahí podés crear el primer proyecto o pedirle al asistente que te
guíe paso a paso.

## Acceso por red

El instalador deja el daemon escuchando en `0.0.0.0:8080` con Basic Auth:

- LAN: `http://IP_LAN:8080`
- ZeroTier: `http://IP_ZEROTIER:8080`
- Usuario: `nexus`
- Password: la de `~/.nexus-planner/data/nexusd.env` (`NEXUS_AUTH_PASSWORD`).

Servicio systemd de usuario (lo instala el instalador):

```bash
systemctl --user status nexusd
systemctl --user restart nexusd
journalctl --user -u nexusd -f
```

En Windows:

```powershell
Get-ScheduledTask NexusPlanner
Start-ScheduledTask NexusPlanner
```

`data/`, `bin/`, `dist/` y `web/dist/` no se versionan.

## Requisitos

- Linux x86_64 o Windows x64 (Windows 10 1803+ para `tar.exe`).
- `opencode` v2; el instalador lo instala si falta. **Nexus lo requiere para
  ejecutar**: sin opencode la UI/planner funciona, pero los runs y el
  asistente fallan con el error controlado `opencode no disponible` (el
  daemon no se cae). Instalalo o configurá `NEXUS_OPENCODE_URL` y reiniciá.
- `curl` en Linux; PowerShell 5.1+ en Windows.
- Go 1.26+ y Node 22+ solo para compilar desde fuente.

## Desarrollo

```bash
make dev        # backend + Vite en 5173
make test       # Go -race + build de la UI
(cd desktop && GOTOOLCHAIN=go1.27.3 go test -race ./...)
(cd desktop && GOTOOLCHAIN=go1.27.3 go vet ./...)
```

## Variables

| Variable | Default | Qué hace |
|---|---|---|
| `NEXUS_ADDR` | `127.0.0.1:8080` | HTTP del daemon |
| `NEXUS_DATA_DIR` | `./data` | SQLite y estado |
| `NEXUS_WEB_DIR` | `./web/dist` | UI externa opcional; el binario ya trae la UI |
| `NEXUS_OPENCODE_URL` | — | Servidor opencode existente |
| `NEXUS_OPENCODE_PASSWORD` | — | Password Basic del servidor |
| `NEXUS_OPENCODE_PORT` | `4098` | Puerto del servidor privado |
| `NEXUS_OPENCODE_BIN` | `opencode` | Binario de opencode a lanzar |
| `NEXUS_LOG_LEVEL` | `info` | `debug`, `info`, `warn` o `error` |
| `NEXUS_DEFAULT_MODEL` | — | Modelo por defecto de los pasos |
| `NEXUS_JEV_STRONG_MODEL` | — | Modelo fuerte al que escala Jev en modo `on`; si falta, escalar queda auditado como no aplicado |
| `NEXUS_JEV_ECONOMIC_MODEL` | — | Modelo económico que sugiere el ruteo de Jev cuando el paso no necesita el fuerte |
| `NEXUS_STEP_TIMEOUT` | `1800` | Timeout por paso, en segundos |
| `NEXUS_AUTH_USER` | `nexus` | Usuario de Basic Auth |
| `NEXUS_AUTH_PASSWORD` | — | Password de Basic Auth; vacío desactiva auth |

## Telegram

En **Telegram** (global, barra lateral): pegá el token del bot de @BotFather. El
primer `/start` vincula el chat. El bot usa el asistente global, puede consultar
todos los proyectos, crear planes/tareas/skills y avisa aprobaciones con
botones **Aprobar** / **Rechazar** (los comandos `/aprobar` y `/rechazar`
siguen como respaldo).

Cada proyecto tiene **Alertas**: activa/desactiva avisos, elige un chat/grupo
propio o el chat global, y qué eventos avisar (éxito, fallo, aprobación, avance
de cada paso). Los permisos tool-level de opencode se responden con
botones **Permitir una vez**, **Permitir siempre** y **Rechazar**. **Permitir
siempre** queda guardado por proyecto y se aplica a los próximos pasos, runs y
sesiones del asistente; se ve y se revoca en **Proyecto → Permisos**. Los
comandos `/permitir ...` quedan como respaldo. Si decidís desde la UI, el
mensaje de Telegram se edita y muestra la decisión, sin botones.

Los tokens se guardan en la SQLite local. Es un daemon de confianza; no expongas
la base ni el puerto a Internet sin auth.

## Decisiones con Jev

Capacidad opcional para decisiones tipadas con **Jev** (TypeSafe) a través de
**OpenRouter**. No es una dependencia: sin API key no se llama a ningún
proveedor y Nexus funciona exactamente igual que hoy.

En **Decisiones con Jev** (barra lateral):

- Al activar se pide una **API key de OpenRouter**, único proveedor por ahora.
- Nexus prueba la conexión con una llamada mínima de juicio al modelo fijo
  `typesafe/jev-1.14` (`POST https://openrouter.ai/api/v1/decisions`). Si
  responde bien, cifra la key con AES-256-GCM en la base local y guarda todo
  como Jev activado; si falla, no guarda nada.
- La API nunca devuelve el valor de la key: solo `key_set`. Se muestra
  enmascarada.
- Estados visibles: `Jev no configurado`, `La key fue rechazada`, sin acceso a
  la cuenta, sin saldo, sin red/timeout y respuesta inválida. Si hay conexión,
  muestra la latencia de la última prueba.
- **Probar conexión** vuelve a probar la key guardada una sola vez (timeout de
  2 s, sin reintentos). **Quitar key** borra la configuración y vuelve al
  comportamiento sin Jev.
- La detección se cachea: se prueba al guardar la key y al arrancar el daemon;
  no en cada run.
- **Privacidad**: a OpenRouter viajan estados mínimos acotados. Los juicios de
  paso, permisos, ruteo y revisión de plan truncan el texto libre sin redactarlo:
  título/objetivo/salida truncada/error/tokens/costo; acción/recursos/comando y
  mensaje truncados; plan/etapa/objetivo; resumen de historial. El **análisis
  tipado del run** (E8) sí redacta secretos, tokens, passwords, credenciales,
  URLs con usuario y rutas locales de usuario antes de enviar, además de
  truncar salida/error por paso. No se agregan valores de secretos desde el
  vault ni el repo completo; no pongas secretos en instrucciones, salidas,
  comandos ni permisos.
- **Modo por capas**: proyecto (`off` / `shadow` / `on`), plan y paso heredan y
  pueden sobrescribir con el mismo patrón que modelo/effort. El primer modo
  activado es `shadow`.
- **Modo sombra**: al terminar cada paso (completado o fallido), Jev juzga si
  cumplió el objetivo y elige entre continuar, reintentar, escalar a modelo
  fuerte o pedir humano. El juicio queda auditado en el run con pregunta,
  opciones, probabilidad, umbral **0.90** (`probabilities[choice]`), acción que
  habría tomado, modelo usado, latencia y costo del juicio; no cambia el
  resultado del run. Si Jev falla o no responde (timeout 2 s, sin reintentos),
  se registra el fallback y el run sigue normal; sin key no se registra nada.
- **Actuación sobre el run** (`on`): si la probabilidad de la opción elegida
  alcanza el umbral **0.90**, aplica la acción de Jev:
  - **continuar**: acepta el resultado del paso y sigue con el siguiente. Si
    opencode marcó error, solo puede sobrescribirlo cuando Jev clasificó el
    fallo como transitorio ≥ 0.90; un fallo permanente o sin clasificar mantiene
    el fallo actual (solo `pedir humano` puede intervenir).
  - **reintentar**: vuelve a ejecutar el mismo paso con tope duro de **2
    reintentos por paso** y **5 por run** (`MaxJevRetriesPerStep`,
    `MaxJevRetriesPerRun`); al tocar el tope sigue el comportamiento actual y lo
    audita con el motivo.
  - **escalar**: reintenta el paso con el modelo fuerte configurado en
    `NEXUS_JEV_STRONG_MODEL`, una vez por paso y respetando los topes. Si no
    está configurado, no adivina ni cae a un modelo más débil: queda auditado
    como no aplicado.
  - **pedir humano**: pausa el run en `waiting_approval`, notifica por el canal
    de aprobación existente (Telegram/web) y espera; aprobar continúa, rechazar
    detiene el run.
  - Si Jev falla o queda debajo del umbral, no actúa: fallback al comportamiento
    actual con el motivo auditado. Cada intento queda en `jev_decisions` con la
    acción aplicada o salteada, manteniendo la historia completa del paso.
- **Clasificación de fallos**: cuando un paso falla en modo `on`, Jev clasifica
  el error como transitorio o permanente en la misma llamada de juicio. Solo un
  fallo transitorio por encima del umbral habilita reintentar/escalar (y los
  topes siguen aplicando); un fallo permanente o sin clasificación no se
  reintenta y el run sigue el comportamiento actual, con el motivo auditado.
- **Permisos (allowlist determinística primero)**: auto-aprobar solo puede
  considerar operaciones conocidas seguras: tests/builds (`go test/build/vet`,
  `npm test/run build|lint|typecheck`, `pytest`, `cargo test/build/check`,
  `make test/build/lint/check`), git de lectura
  (`status/diff/log/rev-parse/ls-files`), lectura acotada
  (`ls/cat/head/tail/grep/rg/wc/file/stat/diff/...`) y `edit`/`write` dentro
  del proyecto sin `.git`, `.github`, `.env` ni credenciales. No se permiten
  globs (`*`, `?`, `[]`), recursión/hidden en `grep`/`rg`, flags fuera de
  allowlist (por ejemplo `pytest -p` o `rg --search-zip`), paquetes Go externos
  (`go build example.com/...`), hardlinks ni rutas que vía symlink escapen del
  proyecto o apunten a secretos. En git solo quedan metadatos: `status`,
  `rev-parse`, `ls-files`, `log` con `--oneline/--stat/--name-only/--name-status`
  y `diff` únicamente con `--stat/--name-only/--name-status`; `show`, `grep`,
  parches (`-p/-u/--patch`) y diff de contenido se rechazan. Todo lo demás —comandos
  desconocidos, flags no permitidas, redirecciones, encadenados, `mv`, `sed -i`,
  `find -delete`, `curl`, `npm publish`, `git push`, `kubectl`, `terraform`,
  escritura fuera del proyecto o en `.git`/`.env`/`.ssh`— va directo a humano
  **sin preguntar a Jev**. Recién si pasa la allowlist, en modo `on`, Jev debe
  clasificar riesgo **bajo** ≥ 0.90 para responder `once`; dudoso, alto, debajo
  de umbral o fallback van a humano. En `shadow` los permisos no destructivos se
  clasifican y auditan sin aplicar; los destructivos se auditan con la etiqueta
  determinística sin llamar a Jev. Cada decisión queda en `jev_permissions`.
- **Circuit breaker**: tras 3 fallos consecutivos del proveedor, las llamadas
  automáticas a Jev fallan rápido durante 30 s (sin pagar el timeout por nodo),
  y se reintenta una sonda al enfriar. El chequeo va antes de la cola de
  llamadas; sin key configurada el resultado sigue siendo `Jev no configurado`
  sin registrar fallback.
- **Ruteo de modelo**: antes de ejecutar un paso, Jev sugiere modelo económico o
  fuerte según la dificultad (siempre que el paso no tenga un modelo fijado
  explícitamente en paso o plan; el explícito gana). En `shadow` registra la
  sugerencia sin cambiar el modelo; en `on`, si supera 0.90 y
  `NEXUS_JEV_ECONOMIC_MODEL` / `NEXUS_JEV_STRONG_MODEL` están configurados,
  aplica el modelo elegido. Queda auditado en `jev_routing`.
- **Optimización de planes**: **Revisar con Jev** en el plan (o
  `POST /api/plans/{id}/review`) calcula un resumen determinístico del historial
  —runs, costo total, promedio por run completado (solo costos de runs
  completados), costo de Jev (decisiones de paso, ruteo y permisos), fallos y
  decisiones por paso— y una sugerencia Jev `keep`/`adjust`/`human` sin editar
  el plan. Sin key devuelve igual el historial y señales, sin errores.
- **Calibración y resultado real (E6)**: cada decisión guarda al lado
  `outcome` (`correct`/`incorrect`/`inconclusive`), `outcome_source`
  (`run_result`/`human`/`post_hoc`), `labeled_at` y `damaging`. El resultado no
  sale de la acción que propuso Jev sino del run o de una etiqueta humana; un
  permiso auto-aprobado seguido de un run fallido cuenta como falso positivo
  dañino. **Decisiones con Jev** muestra calibración por tipo y rango de
  probabilidad (aciertos, falsos positivos, dañinos, costo, cota superior FP
  95% de Wilson) y permite **Exportar JSONL** sin prompts, salidas, comandos,
  recursos ni mensajes. Criterio escrito para habilitar `on` a mano por
  proyecto: permisos ≥ 100 etiquetados con 0 dañinos y 0 destructivos
  auto-aprobados; pasos/fallos/ruteo ≥ 50 etiquetados y ≥ 25 cerca del umbral
  por tipo. Ningún número activa el modo solo. Para un canary, dejá el proyecto
  en `shadow` y activá `on` solo en un plan o paso. La etiqueta humana/post-hoc
  se puede enviar por `POST /api/jev/decisions/{id}/outcome`.
- **Allowlist del sistema y asistente (E7)**: la allowlist se expone como
  clasificador determinístico sin key (`POST /api/permissions/classify` y
  etiqueta visible en permisos pendientes): `destructive`, `manual` o
  `allowlisted`, con orden y motivo; solo etiqueta y ordena, nunca aprueba sola.
  Los permisos del asistente global usan el mismo flujo: allowlist primero con
  proyecto resoluble (sin proyecto todo va a humano), destructivo siempre
  humano sin consultar a Jev, `shadow` audita sin aplicar y `on` solo responde
  `once` para riesgo `low` ≥ 0.90. La auditoría del asistente entra en la misma
  calibración/export. Sin key no hay llamadas ni rastro.
- **Análisis tipado del run (E8)**: al cerrar el run, una sola llamada a Jev
  responde cuatro preguntas cerradas: causa, ajuste del plan, reintento y paso
  débil. El resultado queda en `jev_analysis` visible en web y desktop. El
  estado que viaja está acotado y redactado (tokens, passwords, Bearer, URLs con
  credenciales, rutas de usuario). En `shadow` se guarda junto al análisis LLM
  actual para comparar; en `on` reemplaza al análisis LLM solo si todas las
  respuestas superan 0.90 y el run es simple (≤ 4 pasos, todos cerrados, salida
  acotada); si no o ante fallback, cae al análisis LLM actual. El análisis LLM
  global no se apaga y el ahorro/calidad se mide en la calibración tipo
  `analysis`.
- **Telemetría y calibración ampliada (E6, 2026-12-15)**: interruptor global
  **Recolectar telemetría para mejoras** (`GET/PUT /api/telemetry`) visible en
  web y desktop. Sin preferencia explícita queda encendida si hay key Jev y
  apagada sin key; una preferencia guardada manda siempre y quitar la key solo
  detiene las llamadas a Jev, no la recolección autorizada. Encender
  explícitamente desde apagado abre una ventana nueva; el primer encendido
  derivado por key preserva la calibración previa. Apagada no se
  guarda nada nuevo para calibración/harness/tokens ni se exporta ni se llama a
  Jev para juicio/ruteo/revisión/diagnóstico, pero se conserva la auditoría
  mínima de seguridad de permisos (allowlist, destructivo, riesgo,
  probabilidad, auto-aprobado), sin outcome/costo/tokens de mejora.
  - **Capas**: lo aprendido (`jev_learning_outcomes`, agregados y baseline)
    sobrevive al borrado de runs/planes y a limpiar telemetría; es la fuente
    canónica al etiquetar y preserva sus métricas. Solo se borra manualmente con
    **Vaciar aprendizaje** (confirmación), que usa una barrera atómica contra
    runs en curso, snapshots y backfills, y también borra la auditoría de
    seguridad. **Borrar telemetría guardada** borra solo registros simples
    (intentos de paso, eventos de espera/aprobación, revisiones de plan y la
    auditoría legacy del asistente), sin tocar lo aprendido. Retención de simples: 365 días (configurable
    por API entre 1 y 3650); al purgar se compactan detalles viejos contra
    agregados ya mantenidos y se poda el detalle aprendido por encima de
    50.000 filas sin perder agregados.
  - **Métricas**: por paso/intento se guardan tokens entrada/salida, caché
    leída/escrita de opencode 2.5.1, razonamiento, costo, duración, espera
    humana y espera de permiso; Jev solo persiste tokens/costo reales del
    payload (no inventa campos de caché). Outcomes enlazados al intento real,
    reintento (`worked`/`failed`), decisiones humanas y aprobaciones.
  - **Calibración**: `GET /api/jev/calibration` (solo lectura, funciona sin key
    sobre agregados guardados) con buckets `<0.70`, `0.70-0.85`, `0.85-0.90`,
    `0.90-0.95`, `0.95-0.99`, `0.99+`; total, aciertos, falsos positivos,
    falsos negativos (propuesta correcta no aplicada en shadow/bajo umbral/
    fallback/humano), aciertos del gate humano, dañinos, destructivos
    auto-aprobados, fallbacks por motivo, costo, latencia media, cota Wilson
    95% y línea base de éxitos. `GET /api/jev/calibration/export` exporta JSONL
    seguro (pregunta, opciones, elección, herramienta, probabilidad, outcome,
    costo; nunca comandos crudos, recursos ni salidas) y se deshabilita con
    telemetría apagada. Criterio de activación manual: permisos `low` ≥100
    aplicados con outcome concluyente (fallbacks, rechazos humanos, inconclusos,
    `dubious` y `high` no cuentan para muestra/Wilson/FP/near) con 0 FP/0 dañinos/0
    destructivos auto; pasos/fallos/ruteo ≥50
    y ≥25 cerca del umbral por tipo; tope de FP de juicio/ruteo/análisis ≤1%.
    Reglas humanas: `low` aprobado = falso negativo de activación; `low`
    rechazado = acierto del gate; `high` aprobado = falso positivo de riesgo.
  - **Revisión de plan**: `POST /api/plans/{id}/review` persiste la decisión
    (`GET /api/plans/{id}/reviews`); con telemetría apagada no llama a Jev y
    responde “Telemetría apagada” con el historial determinístico.

## Seguridad

- Basic Auth protege todo el daemon cuando `NEXUS_AUTH_PASSWORD` está definido,
  incluido el webhook `POST /api/hooks/{token}`: el llamador externo necesita
  las credenciales Basic además del token del trigger.
- Las sesiones piden permiso para `shell`, `edit`, `write` y `webfetch`, salvo
  que el proyecto tenga una política de **Permitir siempre** para esa tool.
- `opencode` queda en loopback.
- Los secretos se cifran con AES-256-GCM.
- Los nombres se validan como `NEXUS_GLOBAL_X` o `NEXUS_X` (solo A-Z, 0-9 y
  `_`) y se usan como nombre de archivo temporal; no admiten `/`, `..`,
  espacios ni metacaracteres.
- No expongas 8080 a Internet sin HTTPS/VPN.

## Estado

Funcionando y verificado: proyecto → plan → run real con modelo/effort, skills,
aprobación, sesión en vivo, asistente y Telegram.

Pendiente: triggers cron/polling/API/evento, verificación manual del instalador
Windows de suite (`v0.3.0`), Dokploy y Gmail/WhatsApp. El puente de permisos
tool-level, MCP global, alertas por proyecto, triggers intervalo/webhook,
atajo global, logs e imágenes ya están implementados.

Documentación completa: [`docs/como-arrancar.md`](docs/como-arrancar.md).

## Asistente

- El asistente es **Nexus + opencode a la vez**: contexto de Nexus y tools de
  opencode (bajo permisos), además de las acciones de Nexus.
- Un solo modelo global para el asistente y Telegram.
- Filtros por capacidad: audio e imagen.
- Adjuntos desde el chat (data URL) y Markdown renderizado.
- Conoce Nexus, opencode, la versión actual, la última publicada, la máquina,
  los últimos runs y el paso que falló.
- Puede reintentar un run desde el paso fallido, cancelarlo, aprobar/rechazar
  pasos, ejecutar tareas y actualizarlas, además de crear planes y skills.
- Al crear un plan, separa objetivo (tarea) de carril (plan), pide criterios de
  éxito, propone pasos verificables y un cierre de aceptación.
- Conoce el mapa de la UI: qué hace cada pestaña y botón, y cómo se relacionan
  proyecto, tarea, plan, run, paso y sesión de opencode.
- Puede crear proyectos, tareas completas y disparadores; también pausarlos.
  Para borrar no ejecuta: devuelve un botón **Ir a decidir** a la pestaña
  correcta y confirmás vos. Los secretos y tokens de Telegram quedan como alta
  humana.
- Si opencode pide permiso durante un turno, el chat muestra Permitir una vez,
  Permitir siempre o Rechazar; el "siempre" queda para el asistente global.
- El último turno del chat ofrece **Reenviar** y **Deshacer**, con confirmación
  que indica cuántos mensajes se descartan y el alcance: reenviar rewindea el
  turno en opencode y reenvía el texto e imágenes descartando lo posterior;
  deshacer quita el último turno del chat y del contexto de opencode con su
  revert nativo y devuelve el texto al composer si está vacío, sin tocar archivos
  del proyecto ni acciones ya aplicadas. Limpiar el historial es condicional al
  último mensaje visto al confirmar: si llegó un turno nuevo, no se borra nada y
  el conflicto se muestra.
- Los turnos corren en segundo plano: navegar o recargar no los corta.
- Aviso en la app al terminar y mensaje por Telegram si la ventana no está
  visible/enfocada.
- Botón flotante global (abajo a la derecha) en todas las páginas: abre el
  mismo hilo que `/assistant` sin cambiar de ruta. Cada turno envía el contexto
  de la página actual (ruta y, si aplica, proyecto, plan o run) como snapshot
  acotado; no incluye secretos, formularios ni historial.
- Ventana **Flotante** con Document Picture-in-Picture (Chrome/Edge en
  localhost o HTTPS) o popup en LAN HTTP.

## Tareas repetitivas y directas

- **Repetir** en una tarea: cada intervalo lanza el plan (o la instrucción
  directa). Se conservan los últimos 3 runs de esa tarea y se borran las
  sesiones de los anteriores.
- **Directa**: una tarea sin plan con instrucciones, modelo, esfuerzo, skills y
  secretos. Abre una sesión normal de opencode.
- Borrar una tarea borra sus runs y sesiones, pero **no** borra el plan.
- Borrar un plan borra todos sus runs, sesiones y análisis.

## Secretos

- **Globales**: página **Secretos**. Escribís el nombre sin prefijo; la UI
  agrega `NEXUS_GLOBAL_` y guarda `NEXUS_GLOBAL_X`.
- **De proyecto**: pestaña Secretos del proyecto. La UI agrega `NEXUS_` y
  guarda `NEXUS_X`. Pisan al global.
- Los nombres se normalizan a MAYÚSCULAS; espacios, guiones y puntos pasan a
  `_`. Si pegás el prefijo, no se duplica.
- Un paso o tarea directa declara `NEXUS_X`; el runner resuelve proyecto → global
  (`NEXUS_GLOBAL_X`) y lo entrega como archivo temporal `0600`.
- Nexus nunca devuelve el valor por API. Sirve para tokens, claves SSH, sudo y
  `.env`.

## Licencia

Nexus Planner se publica bajo la licencia **Apache-2.0**. Nació de que existen
IA gratis y opencode: úsalo, mejóralo y comparte lo que aprendas.

Ver [`LICENSE`](LICENSE).
