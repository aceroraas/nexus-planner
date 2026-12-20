# Cómo arrancar Nexus Planner

Nexus Planner es un daemon Go con UI web que ordena proyectos, tareas, planes,
runs y aprobaciones sobre **opencode**. Nexus no reemplaza a opencode: opencode
ejecuta las sesiones; Nexus las planifica, dispara, muestra y audita.

**Nexus requiere opencode para ejecutar.** Sin opencode el daemon arranca
igual y la UI/planner funciona (proyectos, planes, tareas, secretos), pero
ningún run, tarea directa/repetitiva ni el asistente puede ejecutar: quedan
fallidos con el error controlado `opencode no disponible` y el daemon sigue
vivo. Instalá opencode o configurá `NEXUS_OPENCODE_URL` y reiniciá Nexus.

```
Nexus (Go + SQLite + React)  ──HTTP──►  opencode serve (127.0.0.1:4098)
        │
        ├── proyectos, planes, pasos, runs
        ├── secretos cifrados
        ├── asistente global
        └── Telegram / triggers / MCP
```

## 1. Requisitos

- Linux x86_64 o Windows x64 (Windows 10 1803+ para `tar.exe`).
- `opencode` v2. El instalador lo detecta y, si falta, lo instala solo.
- `curl` en Linux; PowerShell 5.1+ en Windows.
- Opcional: ZeroTier para acceso remoto.
- Opcional: un bot de Telegram.

Para **instalar un release no necesitás Go ni Node**. Solo hacen falta para
compilar desde el código fuente:

- Go 1.26 o superior.
- Node 22 o superior.

## 2. Instalación

El release actual es **`v0.3.0`**: una suite única con daemon, UI web y desktop.
La web es la interfaz oficial y funciona sin gráficos; el desktop es la entrada
nativa cuando hay sesión gráfica. Una sola versión y un solo update.

### Linux: suite completa

```bash
curl -fsSL https://raw.githubusercontent.com/aceroraas/nexus-planner/main/scripts/install.sh \
  | NEXUS_REPO=aceroraas/nexus-planner bash
```

El instalador:

1. comprueba/instala opencode;
2. descarga la suite firmada del último release y verifica su firma Ed25519;
3. instala `nexus-desktop.app` (desktop + `nexusd` + web embebida);
4. registra el servicio de usuario `nexusd` y lo arranca;
5. crea el comando y la entrada **Nexus Desktop** del menú;
6. conserva o genera la password de Basic Auth y espera el health check.

La web queda en `http://IP:8080` aunque no haya GTK o sesión gráfica. Si hay
gráficos, abrí **Nexus Desktop** desde el menú; usa el mismo daemon y los mismos
datos. Para actualizar, volvé a ejecutar el mismo comando: reemplaza la versión
anterior y conserva `nexus.db`, `master.key`, `nexusd.env`, ajustes y password.

### Windows: suite completa

```powershell
$s = "$env:TEMP\nexus-install.ps1"
irm https://raw.githubusercontent.com/aceroraas/nexus-planner/main/scripts/install.ps1 -OutFile $s
& $s -Repo aceroraas/nexus-planner
```

Instala `Nexus Desktop.exe` + `nexusd.exe`, registra la tarea `NexusPlanner` al
iniciar sesión y deja la web disponible. `-Uninstall` conserva los datos. El
instalador verifica el SHA-256 del archivo de la suite; el updater de la app
verifica además la firma Ed25519.

### Desde un clone

```bash
git clone https://github.com/aceroraas/nexus-planner.git nexus
cd nexus
bash scripts/install.sh
```

El instalador de suite usa el release; para probar un build local:

```bash
bash desktop/scripts/package.sh --all --version 0.3.0
NEXUS_SUITE_ARCHIVE=desktop/build/linux-amd64/nexus-desktop-0.3.0-linux-amd64.tar.gz \
  bash scripts/install.sh --no-service
```

### Paquetes

La suite publica:

- `nexus-desktop-<version>-linux-amd64.tar.gz` (firmada; instalador/updater)
- `nexus-desktop-<version>-linux-amd64-portable.tar.gz`
- `nexus-desktop-<version>-windows-amd64.tar.gz` (firmada; updater)
- `nexus-desktop-<version>-windows-amd64-portable.zip`
- `update-linux-amd64.json` y `update-windows-amd64.json`
- `SHA256SUMS.desktop.txt`

No hay paquetes `.deb`/`.rpm` ni perfiles separados: sin gestor de paquetes, la
suite se actualiza con el instalador o con el updater de la app.

### Build manual

```bash
make build
./bin/nexusd
```

Abrí <http://127.0.0.1:8080>. El binario incluye la UI; no necesita `web/dist`
en runtime.

## 3. Configuración

Toda la configuración es por variables de entorno. La UI embebida no necesita
`NEXUS_WEB_DIR`; esa variable queda solo para desarrollo o para servir un bundle
externo.

| Variable | Default | Uso |
|---|---|---|
| `NEXUS_ADDR` | `127.0.0.1:8080` | Dirección HTTP. Usá `0.0.0.0:8080` para LAN/ZeroTier. |
| `NEXUS_DATA_DIR` | `./data` | SQLite, master key, secretos temporales y env del servicio. |
| `NEXUS_WEB_DIR` | `./web/dist` | UI construida. |
| `NEXUS_AUTH_USER` | `nexus` | Usuario de Basic Auth. |
| `NEXUS_AUTH_PASSWORD` | vacío | Password de Basic Auth. Vacío desactiva auth. |
| `NEXUS_OPENCODE_BIN` | `opencode` | Binario de opencode. |
| `NEXUS_OPENCODE_PORT` | `4098` | Puerto del `opencode serve` privado. |
| `NEXUS_OPENCODE_URL` | vacío | Servidor opencode existente. Si se setea, no se spawnéa uno. |
| `NEXUS_OPENCODE_PASSWORD` | vacío | Password del servidor opencode existente. Basic user: `opencode`. |
| `NEXUS_DEFAULT_MODEL` | vacío | Modelo por defecto de los pasos. Formato `provider/model`. |
| `NEXUS_JEV_STRONG_MODEL` | vacío | Modelo fuerte al que escala Jev en modo `on`; si falta, escalar queda auditado como no aplicado. |
| `NEXUS_JEV_ECONOMIC_MODEL` | vacío | Modelo económico sugerido por el ruteo de Jev. |
| `NEXUS_STEP_TIMEOUT` | `1800` | Timeout de un paso, en segundos. |
| `NEXUS_LOG_LEVEL` | `info` | `debug`, `info`, `warn` o `error`. |

### Archivo de entorno

Para producción local se usa `data/nexusd.env` con permisos `600`:

```bash
mkdir -p data
cat > data/nexusd.env <<'EOF'
NEXUS_ADDR=0.0.0.0:8080
NEXUS_DATA_DIR=/home/USER/.nexus-planner/data
NEXUS_OPENCODE_PORT=4098
NEXUS_OPENCODE_BIN=/home/USER/.opencode/bin/opencode
NEXUS_AUTH_USER=nexus
NEXUS_AUTH_PASSWORD=cambiar-por-una-password-larga
NEXUS_LOG_LEVEL=info
EOF
chmod 600 data/nexusd.env
```

El instalador genera este archivo por vos. `data/` está ignorado por git y no
debe subirse al repositorio.

### Decisiones con Jev (opcional)

Jev es el modelo de decisiones de TypeSafe; Nexus lo usa a través de
**OpenRouter** y solo si configurás una API key. Sin key no hay errores,
toggles rotos ni latencia extra: todo funciona igual que antes.

En la web entrá a **Decisiones con Jev** (barra lateral) y activá la función.
Nexus pide la API key de OpenRouter, prueba una llamada mínima contra el
modelo fijo `typesafe/jev-1.14`, y solo si responde bien la cifra con
AES-256-GCM y guarda la configuración como activada. Si la prueba falla no se
guarda nada y se muestra el motivo: key rechazada, sin acceso, sin saldo, sin
conexión/timeout o respuesta inválida.

La key nunca se devuelve por API (solo `key_set`); se puede **Probar conexión**
o **Quitar key** desde la misma pantalla. La detección se cachea y se prueba al
guardar y al arrancar el daemon, no en cada run. Umbral de decisión por
defecto: `0.90`.

Cada proyecto elige su modo Jev (`off`, `shadow` u `on`); el plan y los pasos lo
heredan y pueden sobrescribir con su propio campo. En **sombra**, al terminar
cada paso Jev juzga si cumplió el objetivo y registra en el run la probabilidad
de la opción elegida, el umbral, la acción que habría tomado y, si falló el
proveedor, el motivo del fallback. El run no cambia su resultado.

Privacidad: a OpenRouter viajan estados mínimos acotados. Juicios de paso,
permisos, ruteo y revisión de plan truncan el texto libre sin redactarlo:
título/objetivo/salida truncada/error, tokens y costo; acción,
recursos/comando y mensaje truncados; plan/etapa/objetivo; resumen de
historial. El análisis tipado del run (E8) sí redacta secretos, tokens,
passwords, Bearer, URLs con credenciales y rutas de usuario antes de enviar,
además de truncar salida/error. No se agregan valores de secretos desde el
vault ni el repo completo; no pongas secretos en instrucciones, salidas,
comandos ni permisos.

En **activo** (`on`), si la probabilidad alcanza el umbral `0.90`, Jev decide:
continuar, reintentar el paso (tope de 2 por paso y 5 por run), escalar a
`NEXUS_JEV_STRONG_MODEL` (una vez por paso; si no está configurado no adivina
otro modelo y lo audita como no aplicado) o pedir humano. Pedir humano pausa el
run en `waiting_approval` y notifica por el canal de aprobación existente (web
y Telegram); aprobar continúa y rechazar detiene el run. Debajo del umbral o
ante fallback, no actúa y sigue el comportamiento actual con el motivo
auditado. Todos los intentos del paso quedan en `jev_decisions` (historial
completo).

**Fallos y permisos:** un paso fallido consulta además si el error es
transitorio o permanente; solo transitorio por encima del umbral permite
continuar/reintentar/escalar, y los fallos permanentes o sin clasificar mantienen
el comportamiento actual (solo pedir humano puede intervenir). La seguridad de
permisos es una **allowlist determinística local primero**: solo comandos
conocidos seguros (tests/builds, git de lectura, lectura acotada) y
`edit`/`write` dentro del proyecto sin `.git`/`.github`/`.env`/credenciales,
sin globs, sin recursión/hidden en `grep`/`rg`, con flags allowlisted en
`pytest`/`grep`/`rg`, paquetes Go solo relativos al módulo, sin hardlinks y
resolviendo symlinks para que no escapen del proyecto ni apunten a secretos,
pueden consultarse con Jev. Git queda en metadatos (`status`/`rev-parse`/
`ls-files`; `log` con `--oneline/--stat/--name-only/--name-status`; `diff` solo
con `--stat/--name-only/--name-status`): `show`, `grep`, parches y diff de
contenido van a humano. Todo lo demás va directo a humano sin preguntar a Jev. Si
pasa la allowlist, en modo `on` Jev debe decir riesgo bajo ≥ 0.90 para responder
`once`; dudoso, alto, debajo de umbral o fallback van a humano. En `shadow` los
permisos se clasifican y auditan sin aplicar. Tras 3 fallos seguidos del
proveedor, el circuit breaker hace fallar rápido las llamadas automáticas
durante 30 s; sin key no hay fallback ni rastro.

**Ruteo y optimización:** antes de cada paso Jev puede sugerir el modelo
económico o fuerte (`NEXUS_JEV_ECONOMIC_MODEL` / `NEXUS_JEV_STRONG_MODEL`) si el
paso no tiene modelo fijado explícitamente en paso o plan (el explícito gana).
En sombra solo registra `jev_routing`, en activo aplica si supera 0.90. En el
plan, **Revisar con Jev** muestra historial de runs, costo total, promedio por
run completado (solo completados), costo de Jev (paso, ruteo y permisos) y una
sugerencia `keep`/`adjust`/`human` sin modificar el plan.

**Calibración (E6):** cada decisión guarda `outcome`
(`correct`/`incorrect`/`inconclusive`), `outcome_source`
(`run_result`/`human`/`post_hoc`), `labeled_at` y `damaging`. Un permiso
auto-aprobado seguido de un run fallido cuenta como falso positivo dañino. En
**Decisiones con Jev** elegís un proyecto (o todos), ves la calibración por tipo
y rango de probabilidad con aciertos, falsos positivos, dañinos, costo, cota
superior FP 95% (Wilson) y **Exportar JSONL** sin prompts, salidas, comandos,
recursos ni mensajes. Criterio escrito para habilitar `on` manualmente por
proyecto: permisos ≥ 100 etiquetados con 0 dañinos y 0 destructivos
auto-aprobados; pasos/fallos/ruteo ≥ 50 etiquetados cada uno y ≥ 25 cerca del
umbral por tipo. Ningún número activa `on` solo; podés etiquetar a mano con
`POST /api/jev/decisions/{id}/outcome`.

**Allowlist y asistente (E7):** la allowlist es un clasificador determinístico
usable sin key (`destructive`/`manual`/`allowlisted`, orden y motivo;
`POST /api/permissions/classify` y etiqueta visible en permisos pendientes). Solo
etiqueta y ordena, nunca aprueba sola. El asistente global usa el mismo flujo:
allowlist primero con proyecto resoluble (sin proyecto todo va a humano),
destructivo siempre humano sin consultar a Jev, `shadow` audita sin aplicar y
`on` solo responde `once` para riesgo `low` ≥ 0.90. Su auditoría entra en la
misma calibración/export. Sin key no hay llamadas ni rastro.

**Análisis tipado (E8):** al cerrar el run, una sola llamada de Jev responde
cuatro preguntas cerradas (causa, ajuste del plan, reintento y paso débil) y el
resultado queda en `jev_analysis` visible en web y desktop. El estado va
acotado y redactado. En `shadow` compara contra el análisis LLM actual (que
sigue ejecutándose); en `on` reemplaza al LLM solo si todas las respuestas
superan 0.90 y el run es simple (≤ 4 pasos cerrados, salida acotada); si no,
debajo del umbral o fallback, cae al LLM actual. El análisis LLM global no se
apaga y el ahorro/calidad se mide en la calibración tipo `analysis`.

**Telemetría para mejoras (E6, 2026-12-15):** en **Decisiones con Jev** está el
interruptor global **Recolectar telemetría para mejoras**. Sin preferencia
explícita queda encendido si hay key de Jev y apagado si no; la preferencia
guardada (`on`/`off`) manda siempre y quitar la key solo cesa las llamadas a
Jev, no la recolección autorizada. Al encender explícitamente desde apagado se
abre una ventana nueva; el primer encendido derivado por key no descarta la
calibración previa. Apagado no se guarda nada nuevo para calibración/harness/tokens, no se
exporta y no se llama a Jev para juicio de paso/ruteo/revisión/diagnóstico; se
conserva solo la auditoría mínima de seguridad de permisos (allowlist,
destructivo, riesgo, probabilidad, auto-aprobado), sin outcome/costo/tokens de
mejora. Sin key o en `off` todo funciona como antes.

Hay tres capas: **aprendido** (`jev_learning_outcomes`, agregados de
calibración y línea base; sobrevive al borrado de runs/planes y a limpiar
telemetría; es la fuente canónica al etiquetar y preserva sus métricas; solo se
borra con **Vaciar aprendizaje** confirmado, que usa una barrera atómica contra
runs en curso, snapshots y backfills, y también borra la auditoría de seguridad),
**registros simples** (intentos de paso, eventos de aprobación/espera,
revisiones de plan y la auditoría legacy `assistant_permission_audits`; se
borran con **Borrar telemetría guardada** y se purgan a 365 días configurables
por API, compactando
lo viejo contra los agregados ya mantenidos y podando el detalle aprendido por
encima de 50.000 filas) y **auditoría de seguridad** de permisos
(`security_permission_audits`).

Por paso/intento se guardan tokens de entrada/salida, caché leída/escrita de
opencode (`tokens.cache.read`/`write`), razonamiento, costo, duración, espera
humana y espera de permiso; de Jev solo se persisten tokens de entrada/salida y
costo reales (el payload actual de OpenRouter no envía campos de caché y no se
inventan nombres). Cada decisión auditada se
enlaza a su resultado real (completado/fallido, aprobado/rechazado humano,
reintento funcionó o no); en shadow/bajo umbral/fallback/humano una propuesta
correcta que no se aplicó es falso negativo. Permisos: `low` aprobado por
humano = falso negativo de activación; `low` rechazado = acierto del gate;
`high` aprobado por humano = falso positivo de riesgo.

`GET /api/jev/calibration` (solo lectura, sin key, sobre datos guardados)
muestra por tipo y rango de probabilidad (`<0.70`, `0.70-0.85`, `0.85-0.90`,
`0.90-0.95`, `0.95-0.99`, `0.99+`) total, aciertos, FP, FN, gate humano,
dañinos, destructivos auto-aprobados, fallbacks por motivo, costo, latencia
media, cota FP 95% (Wilson) y línea base de éxitos. El criterio de activación
manual es: permisos `low` ≥100 aplicados con outcome concluyente (fallbacks,
rechazos humanos, inconclusos, `dubious` y `high` no cuentan para muestra,
Wilson, FP ni near-threshold) con 0 FP/0 dañinos/0 destructivos auto-aprobados;
pasos/fallos/ruteo ≥50 etiquetados y ≥25 cerca del umbral por tipo; tope FP de
juicio/ruteo/análisis ≤1%. Vaciar aprendizaje usa una barrera atómica para que
runs en curso y snapshots previos no resuciten decisiones; etiquetar actualiza
la capa aprendida preservando sus métricas aunque se hayan borrado telemetría,
run o plan. `GET
/api/jev/calibration/export` entrega JSONL seguro (pregunta, opciones, elección,
herramienta, probabilidad, resultado real, costo; nunca comandos crudos,
recursos ni salidas) y se deshabilita con telemetría apagada. Revisar plan
(`POST /api/plans/{id}/review`) persiste la revisión (`GET
/api/plans/{id}/reviews`); con telemetría apagada no llama a Jev.

## 4. Servicio persistente con systemd

El instalador de suite ya crea y activa el servicio. Esta sección es para
hacerlo a mano en un layout de desarrollo.

El repo trae `deploy/nexusd.service` y `deploy/nexusd.env.example`, alineados con
la suite: datos en `~/.nexus-planner` y binario en
`~/.local/nexus-desktop.app/nexusd`.

Instalar como servicio de usuario:

```bash
mkdir -p ~/.config/systemd/user
cp deploy/nexusd.service ~/.config/systemd/user/nexusd.service
systemctl --user daemon-reload
systemctl --user enable --now nexusd
```

Para que siga vivo después del logout:

```bash
loginctl enable-linger "$USER"
```

Operación:

```bash
systemctl --user status nexusd
systemctl --user restart nexusd
systemctl --user stop nexusd
journalctl --user -u nexusd -f
```

El servicio usa `~/.nexus-planner/data/nexusd.env`, arranca
`~/.local/nexus-desktop.app/nexusd` y reinicia solo si falla. Si preferís el
layout del repo, editá `WorkingDirectory`, `EnvironmentFile` y `ExecStart`.

## 5. Acceso por red

Para LAN o ZeroTier, `NEXUS_ADDR` debe ser `0.0.0.0:8080`.

Averiguar las IPs:

```bash
ip -4 -o addr show
hostname -I
```

Ejemplo:

- LAN: `http://IP_LAN:8080`
- ZeroTier: `http://IP_ZEROTIER:8080`

El navegador pide Basic Auth:

- usuario: `NEXUS_AUTH_USER` (`nexus` por defecto)
- password: `NEXUS_AUTH_PASSWORD`

Probar desde otra máquina:

```bash
curl -u nexus:LA_PASSWORD http://IP:8080/api/health
```

Sin auth debe responder `401`. Con auth debe responder `200`.

No expongas el puerto a Internet sin HTTPS y una password fuerte. Para acceso
remoto, ZeroTier o una VPN es preferible a abrir el router.

`opencode` sigue escuchando en `127.0.0.1:4098`: no se expone a la red.

## 6. Primer uso

### Crear proyecto

1. **Proyecto**.
2. Elegí una carpeta que opencode ya conozca o escribí una ruta existente.
3. Guardar.

### Analizar carpeta al crear un proyecto

En **Nuevo proyecto**, después de elegir o escribir la carpeta:

- **Analizar carpeta** lee solo archivos conocidos (`README`, `AGENTS.md`,
  `go.mod`, `package.json`, `composer.json`, `pubspec.yaml`, `Makefile`,
  `Dockerfile`, etc.), detecta stack, estructura, subproyectos y comandos.
- Si elegís una carpeta de la lista de opencode, el análisis corre solo.
- No usa el modelo ni gasta tokens, y no toca `.env`, secretos ni archivos
  arbitrarios.
- Devuelve un brief de hasta 2.000 caracteres que podés editar antes de crear
  el proyecto.

### Editar proyecto

En la cabecera del proyecto, **Editar** abre un formulario para cambiar nombre,
carpeta y detalle. El detalle se muestra en la cabecera (con **Ver más** si es
largo) y el asistente lo usa como contexto.

El detalle tiene un límite de **2.000 caracteres**. Es un **brief**, no un
inventario: incluí qué es, stack, repos/rutas clave, cómo correr/tests y reglas
no obvias. No incluyas historial, tareas/planes, secretos ni cosas que el agente
pueda descubrir leyendo el repo. Hay un botón **Usar plantilla** para arrancar.

El runner envía ese brief en cada paso, junto con la instrucción de **no hacer
un relevamiento general**: el agente debe enfocarse en el alcance del paso.

El asistente también puede actualizarlo con la acción `update_project`.

### Crear un plan

1. Abrí el proyecto → **Planes** → **Plan**.
2. Poné el nombre y la estrategia/criterios del plan. El objetivo va en la tarea.
3. Agregá pasos.
4. En cada paso:
   - etapa
   - título
   - instrucción para opencode
   - subcarpeta opcional
   - modelo y esfuerzo (o heredar del plan)
   - skills de refuerzo
   - secretos que necesita
   - aprobación humana opcional
5. **Guardar** y **Ejecutar**.

Cada paso abre una sesión real de opencode. La UI muestra el track, tokens,
costo, modelo usado y la sesión en vivo.

### Permisos tool-level

Las sesiones piden permiso para `shell`, `edit`, `write` y `webfetch`.

En el run aparece **Permisos de opencode**:

- Permitir una vez
- Permitir siempre
- Rechazar

**Permitir siempre** guarda una política del proyecto para esa tool. Se aplica
a los pasos siguientes, a runs nuevos y a las sesiones del asistente del
proyecto, así no volvés a responder lo mismo en cada paso. En
**Proyecto → Permisos** podés ver las políticas guardadas y revocarlas.

El run queda esperando hasta que decidas. Si el proyecto tiene alertas de
Telegram activas, también llega un mensaje con **botones**:

- **Permitir una vez**
- **Permitir siempre**
- **Rechazar**

Los comandos `/permitir ...` siguen aceptándose como respaldo. Si decidís
desde la UI, el mensaje de Telegram se edita y queda como
“Aprobado/Rechazado desde la UI”, sin botones.

### Aprobación por paso

En el paso se puede marcar **Pedir aprobación humana antes de ejecutar**.
El run queda en **Esperando aprobación** hasta que lo apruebes.

Si el proyecto tiene alertas de Telegram, llega el aviso con **botones**
**Aprobar** y **Rechazar**. Los comandos `/aprobar` y `/rechazar` siguen
aceptándose como respaldo. Si aprobás desde la UI, el mensaje de Telegram se
edita y muestra “Aprobado desde la UI”, sin botones.

El check del paso es lo que activa el gate; el título del paso no alcanza. Los
pasos que crea el asistente con un gate de aprobación ahora se guardan con
`approval: true`.

### Secretos

Globales:

- Página **Secretos** de la barra lateral.
- Escribí solo el nombre, sin prefijo: `deploy token`.
- La UI lo muestra como `DEPLOY_TOKEN` y agrega `NEXUS_GLOBAL_` al guardar.
- Resultado: `NEXUS_GLOBAL_DEPLOY_TOKEN`.

De proyecto:

- Proyecto → **Secretos**.
- Escribí solo el nombre, sin prefijo: `deploy token`.
- La UI lo muestra como `DEPLOY_TOKEN` y agrega `NEXUS_` al guardar.
- Resultado: `NEXUS_DEPLOY_TOKEN`.

El nombre se pasa a MAYÚSCULAS y los espacios, guiones y puntos se convierten en
`_`. Si pegás el prefijo completo, la UI no lo duplica.

Resolución de un paso que pide `NEXUS_DEPLOY_TOKEN`:

1. secreto de proyecto `NEXUS_DEPLOY_TOKEN`
2. si no existe, `NEXUS_GLOBAL_DEPLOY_TOKEN`

El valor se entrega como archivo temporal `0600` adjunto al prompt. Nexus no
devuelve el valor por API.

### Asistente global

Página **Asistente**. No depende de un proyecto.

El asistente es **Nexus + opencode a la vez**: piensa con el contexto de Nexus
(proyectos, planes, tareas, runs, aprobaciones, secretos, Telegram) y puede usar
las tools de opencode (leer, buscar, shell, edit, write, MCP) bajo los permisos
de opencode, además de las acciones de Nexus.

Puede:

- consultar todos los proyectos
- crear proyectos, tareas completas (con plan o directas, repetición, modelo,
  esfuerzo, skills y secretos), planes y skills
- separar el objetivo (tarea) del carril (plan), pedir criterios de éxito,
  proponer pasos verificables y revisar que el plan cubra el objetivo
- crear, pausar o borrar disparadores de Nexus y consultar automatizaciones de
  opencode
- ejecutar planes
- explicar qué hace cada botón y cómo se relacionan proyecto, tarea, plan, run,
  paso y sesión de opencode
- responder sobre un proyecto con su brief, planes, tareas, runs, secretos (solo
  nombres), disparadores, permisos y alertas; para el código usa las tools de
  opencode en la ruta del proyecto

El asistente acepta **imágenes adjuntas** (hasta 6, 8 MB cada una) en el
asistente web y en el desktop cuando el modelo elegido declara capacidad
`image`. Se guardan en `data/attachments` y se envían a opencode. No hay
micrófono ni voz: se usa el dictado del sistema si hace falta.

Las acciones exigen `project_id`; el asistente avisa sobre qué proyecto habla y
pregunta si falta contexto.

Si un turno del asistente necesita `shell`, `edit`, `write` o `webfetch`,
opencode pide permiso y el chat muestra una tarjeta con **Permitir una vez**,
**Permitir siempre** y **Rechazar**. **Permitir siempre** queda guardado para el
asistente global y se aplica a los próximos turnos.

El asistente **no borra** proyectos, tareas, planes, runs ni disparadores. Si se
lo pedís, pregunta y devuelve un botón **Ir a decidir** que abre la pestaña
correcta y resalta el elemento. La confirmación y el borrado los hacés vos en la
UI.

En el último turno del chat aparecen **Reenviar** y **Deshacer**; ambas piden
confirmación indicando cuántos mensajes se descartan, el contexto de opencode y
que no se deshacen archivos del proyecto ni acciones ya aplicadas. **Reenviar**
vuelve el contexto de opencode al inicio de ese turno, reenvía el texto y sus
imágenes y descarta las respuestas posteriores del chat. **Deshacer** elimina
ese mensaje y lo posterior del chat, usa el revert nativo de opencode
(`/api/session/{id}/revert/stage` con `files: false` + `/revert/commit`) y
devuelve el texto al composer si está vacío. Nexus guarda el ID del mensaje de
opencode al enviar el prompt; en chats anteriores al enlace se empareja de
forma estricta por el texto del prompt. Antes de rebobinar se verifica que el
boundary sea el último turno de la sesión de opencode —también al recuperar un
intento pendiente— y que no haya un turno externo activo, permisos o
formularios pendientes (`409`). Todo chequeo de estado falla cerrado: un 404 en
activo, permisos o formularios bloquea, cualquier tipo de entrada en active
bloquea, y un 500 cuyo texto diga `not found` no se confunde con un 404. El
revert guarda un intento persistente antes del commit externo y lo reconcilia
ante una respuesta perdida o un reinicio; idle y último turno se re-verifican
inmediatamente antes de cada stage/commit, un boundary ausente o intent corrupto
solo finaliza si el último turno restante es exactamente el turno previo
capturado antes del commit (identidad, no timestamp: un turno previo legítimo a
menos de un segundo no bloquea), una verificación post-commit transitoria
(5xx/red/timeout) preserva el intento para reintentar la finalización local, un
intent corrupto (acción inválida, IDs en colisión, boundary/sesión ajenos) se
descarta sin tocar opencode ni cancelar un revert staged ajeno, y una
respuesta recuperada solo se acepta con sesión ociosa y `finish` terminado (nunca
registra ni ejecuta acciones de texto parcial o externo). Un receipt sin link
consulta opencode antes de repostear y el atajo local-only también verifica si el
prompt llegó a aplicarse; el emparejamiento exige coincidencia única, dentro de
una ventana acotada y con los mismos adjuntos (por contenido), y falla cerrado
ante ambigüedad o fuera de ventana. Los adjuntos se validan por MIME, tamaño y
magic bytes antes de insertar el mensaje o de cualquier operación destructiva.
Solo se permite el último mensaje de la persona (`409` si es anterior), y si el
asistente está respondiendo ambas operaciones también responden `409` hasta que
termine el turno. Cada sesión de proyecto/run serializa sus turnos para que dos
pollers no cancelen o peguen el mismo formulario. Los formularios interactivos
(`question`) propios del turno se cancelan e interrumpen la sesión —los
preexistentes o de sesión hija no se tocan—, hay un poll final tras Wait para no
perder un formulario tardío —con una gracia acotada tras cancelar uno, por si
opencode pregunta de nuevo unos cientos de ms después de que la re-espera ya dio
idle—, un error ambiguo al enviar el prompt (5xx/red/timeout) captura la pregunta
pendiente e interrumpe la sesión, pero un rechazo definitivo 4xx
(400/401/403/404/409/422/429) no interrumpe porque ningún turno empezó, y
la pregunta queda registrada también en cancelación/timeout (captura final antes
de abandonar el turno), fallos posteriores
de Messages y cancelación del runner; el formulario vacío falla con marca, y en
un paso de run el paso falla para revisión humana incluso si el formulario no
tiene texto y un Forms caído aborta antes del prompt con backoff. Una sesión
guardada solo se reemplaza ante un 404 real al leerla; un error transitorio no
crea una sesión nueva ni pisa el puntero. **Limpiar historial** es condicional:
web y desktop envían `expected_last_id` (el último mensaje visto al confirmar) y
el servidor responde `409` sin borrar nada si el historial cambió mientras se
confirmaba.

El modelo se elige en **Asistente → Modelo**. Tiene buscador y filtros:

- free
- audio
- imagen

El mismo modelo lo usa Telegram.

El envío corre en **segundo plano** en el daemon: podés cambiar de proyecto,
recargar o cerrar la pestaña y el turno sigue. Al terminar:

- si estás en **Asistente**, la respuesta aparece en el chat;
- si estás en otra pantalla de Nexus, aparece un aviso con la respuesta;
- si la ventana no está visible o enfocada, se manda por **Telegram** al chat
  global.

**Flotante** abre una ventana siempre arriba con Document Picture-in-Picture en
Chrome/Edge sobre `localhost` o HTTPS. En LAN HTTP abre una ventana popup
normal. La ventana flotante comparte el mismo hilo y también funciona en
segundo plano.

Navegar, recargar o cerrar la pestaña no corta el turno. Un reinicio del daemon
(`systemctl --user restart nexusd`) sí corta el turno en curso.

El asistente conoce el estado de los proyectos, planes, tareas, los últimos
runs de cada proyecto, el error y el paso fallido. También ve el catálogo de
modelos cuando opencode lo expone. Puede actuar sobre Nexus:

- `run_plan` — lanzar un plan.
- `retry_run` — reintentar un run desde el paso fallido, sin empezar de cero.
- `cancel_run` — cancelar un run.
- `approve_step` / `reject_step` — resolver una aprobación humana.
- `run_task` — ejecutar una tarea existente.
- `update_task` — cambiar estado, prioridad, título o descripción.
- `create_task`, `create_plan`, `update_plan`, `create_skill`.

Si el plan no tiene modelo, puede actualizarlo con `update_plan` usando el
modelo del asistente antes de ejecutar o reintentar.

### Alertas de avance

En Proyecto → **Alertas** podés activar **Avisar el avance de cada paso**. El
bot manda el paso que empieza y el detalle si falla. El aviso final sigue
saliendo con el resultado del run.

### Telegram

Página global **Telegram**:

1. Creá un bot con @BotFather.
2. Pegá el token.
3. Mandá `/start` al bot.
4. El chat queda vinculado al asistente global.

Comandos de respaldo:

- `/estado` — proyectos y planes
- `/aprobar <run> <step>`
- `/rechazar <run> <step>`
- `/permitir <run> <request> once|always|reject`

Los avisos de aprobación y permisos traen botones; no hace falta escribir los
comandos.

Alertas por proyecto:

- Proyecto → **Alertas**.
- Activar/desactivar.
- Usar el chat global o un grupo propio.
- Elegir avisos de éxito, fallo y aprobación.

### MCP

Página global **MCP**. Muestra el estado real y permite **agregar, editar y
quitar** servidores en la config global de opencode: ClickUp, Engram, GitLab,
etc.

- Tipo local (`command`, `environment`) o remoto (`url`, `headers`).
- Activo/pausado.
- Los valores sensibles de environment/headers se muestran como `••••`. Si
  dejás ese valor, se conserva; si borrás la línea, se elimina.
- Nexus escribe `~/.config/opencode/opencode.json` de forma atómica, con backup
  `.nexus.bak` y permisos `0600`.
- opencode recarga la config sin reiniciar; el estado se actualiza en la página.

El asistente también puede administrarlos con las acciones `mcp_upsert` y
`mcp_remove`, que editan la config global de opencode. No muestra tokens ni
valores sensibles.

En **MCP** también está **Agregar con IA**: abre el asistente con un pedido
para que te pregunte nombre, tipo, comando/URL, environment/headers y si queda
activo, revise los MCP existentes y recién ahí ejecute `mcp_upsert`.

### Skills

Página global **Skills**:

- Elegí **Global** o un proyecto.
- Buscá por nombre, descripción o path.
- **Agregar con IA** y **Buscar con IA** abren el asistente flotante con el
  pedido armado.

El asistente:

- consulta el catálogo de skills globales y del proyecto;
- usa la skill **`find-skills`** cuando está disponible para buscar y evitar
  duplicados;
- si la skill existe en el proyecto, propone `update_skill`;
- si no existe, la crea con `create_skill` en el proyecto correcto;
- si existe solo en global, no la pisa desde el proyecto: avisa que se edite
  desde opencode o se cree una variante.

Las skills globales viven en `~/.config/opencode/skills`; las de proyecto en
`<proyecto>/.opencode/skills`.

### Automations de opencode

Proyecto → **Autom.**.

Necesita opencode 2.5 o superior. En 2.2.7 la API no existe y la UI avisa.
Actualizá opencode desde Inicio → **Actualizar** y reiniciá Nexus.

### Triggers de Nexus

Proyecto → **Triggers**.

Implementado:

- **Intervalo**: 5m, 15m, 1h, 6h, 1d.
- **Webhook**: URL propia por trigger (`POST /api/hooks/{token}`), con copia
  al portapapeles.
- Destino: plan o tarea directa.

El webhook **también requiere Basic Auth** cuando el daemon tiene password
(`NEXUS_AUTH_PASSWORD`, que el instalador siempre genera): el token del
trigger no reemplaza las credenciales. El llamador externo debe mandar ambas:

```bash
curl -X POST -u nexus:LA_PASSWORD http://IP:8080/api/hooks/EL_TOKEN
```

Pendiente: cron, polling, llamada API y eventos.

### Tarea = objetivo; plan = carril

- **Tarea**: el objetivo. Qué hay que lograr y cuáles son los criterios de
  éxito.
- **Plan**: el carril para cumplirlo. Cómo lograrlo, con pasos concretos y
  criterios de aceptación, incluida la verificación final cuando corresponda.

Ambos tienen el mismo peso y se complementan: el objetivo define el qué y el
éxito; el plan define el recorrido y sus controles. No cargues el objetivo como
descripción del plan ni el procedimiento como descripción de la tarea. Si pedís
ambos al asistente, usa `create_objective` y los vincula. Si la tarea ya existe,
`create_plan` con `task_id` crea el carril y lo asocia. Un plan sin tarea queda
como procedimiento reutilizable; si hay un objetivo concreto, vinculalo.

Si el plan necesita un cierre, agregá un paso de verificación o criterios de
aceptación explícitos.

### Tareas con plan y detalle

Cuando una tarea tiene plan, el run usa los pasos del plan como carril y envía
también el **título y el detalle de la tarea** como contexto a cada paso. El
objetivo y el plan se complementan: el detalle define qué lograr y el plan
define cómo, con sus propios criterios de aceptación. Si hay tensión real, el
agente la resuelve de forma explícita y la deja en el resumen; no descarta una
parte por la otra. El título del run pasa a ser el título de la tarea.

Cadena de contexto que recibe cada paso:

- **Proyecto**: nombre, ruta y brief (máximo 2.000 caracteres). Se incluye
  siempre, con la orden de no explorar todo el proyecto.
- **Plan**: nombre, estrategia y criterios de aceptación (el carril). Se incluye
  siempre.
- **Tarea**: objetivo, título y detalle. Se incluye cuando el run nace de esa
  tarea. Objetivo y plan tienen el mismo peso y se complementan.
- **Run directo del plan**: no hay tarea, así que solo recibe proyecto y plan.

El asistente ve proyectos, planes, tareas y runs con sus descripciones. Una
tarea no reescribe el plan automáticamente: si el detalle no encaja, hay que
editar el plan o pedirle al asistente que lo actualice antes de ejecutar.

### Métricas y sesiones

- Las métricas de un run incluyen los intentos anteriores de los pasos
  reintentados: tokens de entrada, salida y costo.
- Al reintentar, las sesiones viejas de los pasos reseteados se borran de
  opencode. Sus tokens/costo quedan contabilizados en el run.
- Al borrar un run, tarea, plan o proyecto se borran las sesiones de opencode
  asociadas, incluidas las de intentos anteriores que hayan quedado
  registradas.

### Imágenes en tareas

En **Nueva/Editar tarea** podés adjuntar hasta **6 imágenes** de **8 MB** cada
una (`image/*`). Se guardan en `data/attachments` y se envían como contexto a
**cada paso** del plan o a la tarea directa. La web y el desktop comparten el
mismo API; el modelo del paso debe aceptar imágenes o opencode puede rechazar
el archivo. No se guardan en git ni en la carpeta del proyecto.

### Tareas repetitivas y directas

- **Repetir** en una tarea: ejecuta su plan o instrucción cada intervalo.
- Conserva los últimos 3 runs y borra los anteriores con sus sesiones.
- **Directa**: tarea sin plan, con instrucción, modelo, esfuerzo, skills y
  secretos.
- Borrar una tarea borra sus runs y sesiones, no el plan.
- Borrar un plan borra todos sus runs, sesiones y análisis.

### Reintentar un run

Si un run falla o se cancela, la cabecera muestra **Reintentar** y cada paso
fallido o pendiente muestra **Reintentar desde este paso**.

- Se conservan los pasos anteriores y su salida.
- El paso elegido y los siguientes vuelven a pendiente.
- El runner arranca desde ese paso, sin repetir los anteriores.
- Si el paso anterior falló pero elegís uno posterior, se usa la última salida
  completada como contexto.

### Análisis de un run

Sin Jev sigue siendo manual: en el run, **Analizar run** pide el análisis al
asistente y después podés seguir en el chat del run; **Citar ejecución** o
**Citar este paso** inserta contexto en el chat.

Con Jev en `shadow` o `on`, al cerrar el run se hace una sola llamada de
análisis tipado (`jev_analysis`) y el análisis LLM se ejecuta para comparar en
sombra; en `on`, si todas las respuestas superan 0.90 y el run es simple (≤ 4
pasos, todos cerrados, salida total acotada), el resultado tipado reemplaza al
análisis LLM sin gastar tokens de LLM. Si no, cae al análisis LLM actual. El
estado enviado se acota y se redactan secretos, credenciales, tokens y rutas de
usuario.

## 7. Operación

### Atajo global

`Ctrl+Shift+Space` (`Cmd+Shift+Space` en macOS) trae la ventana al frente y abre
el asistente desde cualquier app, mientras Nexus está en la bandeja. En Wayland
lo bindea el desktop vía XDG portal y puede pedir confirmación. La web no puede
tener atajos globales.

### Logs

En el desktop: **Logs** en la sidebar. Muestra las últimas 250 líneas del
archivo `~/.nexus-planner/data/nexusd.log` o de
`journalctl --user -u nexusd`, incluyendo la salida de opencode cuando lo
arranca el daemon. Copia con secretos enmascarados. Sin terminal integrada.

Para seguirlos en una terminal del sistema:

```bash
journalctl --user -u nexusd -f
```

### Reiniciar

```bash
systemctl --user restart nexusd
```

### Actualizar Nexus

La suite tiene updater firmado: **Ajustes → Actualizaciones** en el desktop.
Detiene el daemon, respalda los datos, reemplaza desktop + daemon + web y
reinicia. También podés volver a ejecutar el instalador de suite; conserva los
datos.

```bash
curl -fsSL https://raw.githubusercontent.com/aceroraas/nexus-planner/main/scripts/install.sh \
  | NEXUS_REPO=aceroraas/nexus-planner bash
```

Para probar un build local de la suite:

```bash
bash desktop/scripts/package.sh --all --version "$(cat VERSION)"
NEXUS_SUITE_ARCHIVE=desktop/build/linux-amd64/nexus-desktop-$(cat VERSION)-linux-amd64.tar.gz \
  bash scripts/install.sh --no-service
```

Las migraciones de SQLite son aditivas y corren al arrancar.

### Actualizar opencode

Inicio → tarjeta de opencode → **Actualizar**.

Después:

```bash
systemctl --user restart nexusd
```

### Backup

```bash
systemctl --user stop nexusd
tar czf "$HOME/nexus-data-$(date +%F).tgz" -C "$HOME/.nexus-planner" data
systemctl --user start nexusd
```

El backup incluye `nexus.db`, `master.key`, `nexusd.env` y los archivos
temporales de secretos. Sin `master.key` no se pueden descifrar los secretos.

### Restore

```bash
systemctl --user stop nexusd
cd "$HOME/.nexus-planner"
mv data data.old
tar xzf "$HOME/nexus-data-FECHA.tgz"
systemctl --user start nexusd
```

## 8. Desarrollo

```bash
make dev
```

- Backend: `http://127.0.0.1:8080`
- Vite: `http://127.0.0.1:5173`
- Datos: `./data`
- Proxy `/api` al backend.

Para apuntar el frontend a otro backend:

```bash
NEXUS_API_URL=http://127.0.0.1:8099 npm run dev --prefix web
```

### Tests

```bash
make test
```

Equivale a:

```bash
go test -race ./...
cd web && npm run build
```

También:

```bash
go vet ./...
cd web && npx tsc --noEmit
```

`make clean` borra `bin/`, `web/dist/` y `data/`. **No lo uses si querés
conservar la base.**

### CI y releases

`.github/workflows/ci.yml` corre `go vet`, tests con `-race` del núcleo,
tests/vet/builds del módulo `desktop`, build de la UI, cross-build de Windows y
sintaxis de instaladores en cada push o pull request. El guard de `VERSION`
solo exige bump en PR contra `main` (promoción de `development`); las PR
internas contra `development` no necesitan subir versión.

`.github/workflows/release.yml` se dispara con un tag:

```bash
git tag v0.3.0
git push origin main --tags
```

Publica en el release la suite firmada (desktop + daemon + web), los portables,
los manifests `update-<target>.json` y los checksums. No usa gestores de
paquetes. El tag debe coincidir con `VERSION`; el workflow lo
verifica. El repositorio no
versiona `data/`, `bin/`, `dist/` ni `web/dist/`, así que no se suben bases,
secretos, tokens ni binarios compilados.

## 9. Troubleshooting

### NetworkError o conexión perdida

Si el daemon se reinicia mientras mirás un run, la UI muestra **Conexión
perdida con Nexus. Reintentando…** y sigue consultando. Cuando vuelve, se
reconecta sola. También podés usar **Reintentar ahora**.

Si el run quedó cancelado o fallido por el reinicio, usá **Reintentar** en la
cabecera o **Reintentar desde este paso**. Los turnos del asistente en segundo
plano también sobreviven a la navegación, pero un reinicio del daemon corta el
turno en curso.

### 401 Unauthorized

Falta Basic Auth o la password no coincide.

```bash
curl -u nexus:LA_PASSWORD http://IP:8080/api/health
```

Revisá `NEXUS_AUTH_USER` y `NEXUS_AUTH_PASSWORD` en `data/nexusd.env` y
reiniciá el servicio.

### `address already in use`

Hay otro proceso en 8080:

```bash
ss -ltnp | grep ':8080'
systemctl --user stop nexusd
```

Matá el proceso viejo y arrancá el servicio.

### opencode no detectado

El instalador lo comprueba primero y lo instala si falta. Sin opencode el
daemon y la UI/planner funcionan, pero los runs (manuales, directos,
repetitivos, por webhook) y el asistente fallan con `opencode no disponible`
sin tumbar el daemon. Si el daemon no lo encuentra:

```bash
opencode --version
```

Si no está en `PATH`, configurá la ruta absoluta en `data/nexusd.env`:

```bash
NEXUS_OPENCODE_BIN=/ruta/absoluta/opencode
```

y reiniciá Nexus.

### MCP falla

La página **MCP** muestra el estado real que reporta opencode. Si un MCP local
usa `npx`, el servicio systemd necesita Node en `PATH`.

En `~/.nexus-planner/data/nexusd.env`:

```bash
PATH=/home/USER/.nvm/versions/node/vXX/bin:/usr/local/bin:/usr/bin:/bin
```

Después:

```bash
systemctl --user restart nexusd
```

El instalador de Linux copia el `PATH` con el que se ejecutó, así que si
instalaste desde una terminal con Node disponible no deberías tocarlo. Para
GitLab, verificá también el token y la URL:

```bash
curl -H "PRIVATE-TOKEN: $(cat ~/.secrets/gitlab.token)" \
  http://TU_GITLAB/api/v4/version
```

### Run trabado en permisos

El agente espera una decisión. Abrí el run y usá **Permitir una vez**,
**Permitir siempre** o **Rechazar**.

### Run trabado en aprobación

El paso tiene aprobación humana. Abrí el run y aprobá o rechazá.

### Automations no aparecen

Tu opencode no expone la API de automations. Actualizá a 2.5+ desde Inicio.
La UI muestra el motivo exacto.

### Telegram no responde

- El token debe estar en la página global **Telegram**, no en el proyecto.
- Mandá `/start` para vincular el chat.
- Revisá logs:

```bash
journalctl --user -u nexusd -f | grep telegram
```

### Secretos no encontrados

- Global: `NEXUS_GLOBAL_X`.
- Proyecto: `NEXUS_X`.
- El paso debe pedir el nombre del proyecto (`NEXUS_X`), no el global.
- Revisá que el secreto exista y que el paso lo tenga seleccionado.

### SQLite locked

Suele haber dos daemons apuntando al mismo `data/`:

```bash
pgrep -af nexusd
systemctl --user status nexusd
```

Dejá uno solo.

### La UI está vieja

```bash
make build
systemctl --user restart nexusd
```

Y en el navegador: `Ctrl+Shift+R`.

## 10. Seguridad

- Basic Auth protege todo el daemon cuando hay password, incluido el
  webhook `POST /api/hooks/{token}`: además del token del trigger, el
  llamador debe mandar las credenciales Basic.
- No expongas 8080 a Internet sin HTTPS/VPN.
- `opencode` queda en loopback (`127.0.0.1:4098`).
- Las sesiones piden permiso para shell/edit/write/webfetch.
- Los secretos se cifran con AES-256-GCM y `data/master.key` (`0600`).
- Los nombres se normalizan y validan como `NEXUS_GLOBAL_X` o `NEXUS_X`:
  solo A-Z, 0-9 y `_`. Se usan como nombre de archivo temporal, así que no
  admiten `/`, `..`, espacios, `$`, comillas ni saltos de línea.
- Los tokens de Telegram quedan en SQLite local.
- No commitees `data/`, `bin/` ni `web/dist/`.
- Las acciones del asistente exigen `project_id`; no actúa a ciegas entre
  proyectos.

## 11. Límites actuales

- Triggers: intervalo y webhook. Faltan cron, polling, llamada API y eventos.
- Apps propias de Nexus: pendientes.
- Automations: requieren opencode 2.5+.
- Análisis de runs: manual, no automático.
- Windows: el binario y el instalador están generados y compilan, pero la
  instalación no se probó todavía en una máquina Windows real.
- El tour inicial es del asistente; no hay un recorrido visual paso a paso
  sobre la interfaz.

## 12. Estructura

```
cmd/nexusd/              daemon
desktop/                 cliente desktop nativo (Mygo, en progreso)
internal/analyzer/       análisis local de carpeta para el brief
internal/api/            HTTP + auth + SSE/polling
internal/assistant/      asistente global y análisis
internal/config/         variables de entorno
internal/mcpconfig/      config global de MCP de opencode
internal/opencode/       cliente de opencode, modelos, MCP, automations
internal/permissions/    permisos tool-level (UI y Telegram)
internal/planner/        SQLite, proyectos, planes, tareas, runs
internal/presence/       presencia de la UI para avisos
internal/runner/         ejecución de pasos y sesiones
internal/scheduler/      tareas recurrentes y triggers
internal/telegram/       bot global y alertas
internal/vault/          AES-256-GCM
internal/webui/          UI React embebida en el binario
web/                     React + Vite
deploy/                  systemd y env de ejemplo
```
