# Nexus Desktop

Cliente nativo local de Nexus Planner. Usa Mygo y la API HTTP de `nexusd`;
no importa ni duplica el núcleo. El plan completo está en
[`docs/desktop/README.md`](../docs/desktop/README.md) (P0/P1/P2).

## Estado

P0 en curso: Inicio + Proyecto + Plan + Run (lectura y control) y Nuevo
proyecto con folder picker nativo.

- **Inicio:** estado de conexión con `nexusd` y de opencode, lista de
  proyectos seleccionable. Sin conexión se ve claro, con reintento, y la app
  no se cae.
- **Proyecto:** tareas (estado, modelo, skills; ejecutar tarea, ver su plan),
  planes (pasos, modelo/effort, último run; ver plan, ejecutar plan) y runs
  recientes.
- **Plan:** el carril de nodos en orden, con etapa, modelo/effort —incluido
  cuándo se hereda del plan—, skills, nombres de secretos y marca de
  aprobación humana. Botón **Ejecutar plan**.
- **Run:** el carril con estado por paso, modelo usado, tokens/costo cuando
  la API los trae, error y salida resumida. Acciones según estado: cancelar,
  reintentar (run completo o desde un paso fallido) y aprobar/rechazar un
  paso en espera. Mientras el run está activo la pantalla se actualiza sola
  cada pocos segundos.
- **Nuevo proyecto:** botón en Inicio, diálogo nativo de carpeta
  (`mygo.Dialog.Open` con `Directory: true`), nombre detectado desde la
  carpeta, análisis vía API con preview de stack/carpetas clave/comandos,
  brief editable hasta 2.000 caracteres y creación con navegación al
  proyecto. Si la carpeta ya es un proyecto, avisa y ofrece abrirlo.
- Cliente API tipado con Basic Auth y errores claros en español.
- Tests de cliente contra un `nexusd` falso y de navegación sin abrir
  ventana (Tester de Mygo).

Todavía no hay: editor de tarea o plan, asistente, bandeja,
notificaciones, ajustes, arranque automático de `nexusd`, keyring ni
instalador. Son las siguientes entregas del P0.

## Requisitos

- Go 1.27.3+ (`GOTOOLCHAIN=go1.27.3`).
- Mygo `v1.0.0-beta.13`.
- Para ejecutar la ventana en Linux: GTK 4.14+ y sesión gráfica.
- En Windows no hace falta WebView2: es UI nativa.
- Un `nexusd` corriendo y alcanzable (ver variables abajo).

## Desarrollo

```sh
cd desktop
GOTOOLCHAIN=go1.27.3 go test ./...
GOTOOLCHAIN=go1.27.3 go vet ./...
GOTOOLCHAIN=go1.27.3 go tool mygo dev
```

`mygo dev` necesita una sesión gráfica y GTK 4 en Linux. Sin eso, el cliente
se valida con `go test` y `go build` (incluido cross-compile a Windows).

## Build

```sh
cd desktop
GOTOOLCHAIN=go1.27.3 go tool mygo build -platform windows/amd64
```

El instalador y los recursos se generan en `desktop/build/windows-amd64/`.
El daemon se empaqueta como recurso en un paso posterior del P0.

## Variables

- `NEXUS_URL`: default `http://127.0.0.1:8080`.
- `NEXUS_AUTH_USER`: default `nexus`.
- `NEXUS_AUTH_PASSWORD`: password de Basic Auth.

La password se guardará en el keyring del sistema en una entrega posterior;
por ahora se lee del entorno.
