# Nexus Desktop

Cliente nativo local de Nexus Planner. Usa Mygo y la API HTTP de `nexusd`;
no importa ni duplica el núcleo. El plan completo está en
[`docs/desktop/README.md`](../docs/desktop/README.md) (P0/P1/P2).

## Estado

P0 en curso: Inicio + Proyecto + Plan + Run (lectura y control), Nuevo
proyecto con folder picker nativo y editores de tarea y plan.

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
- **Editor de tarea** (Nueva/Editar desde Proyecto): objetivo, detalle /
  criterios, estado, prioridad, vencimiento (AAAA-MM-DD), tipo con plan o
  directa, repetición, plan asociado, instrucción directa, directorio,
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
- Cliente API tipado con Basic Auth y errores claros en español.
- Tests de cliente contra un `nexusd` falso y de navegación sin abrir
  ventana (Tester de Mygo).

Todavía no hay: asistente, bandeja, notificaciones, ajustes, arranque
automático de `nexusd`, keyring ni instalador. Son las siguientes
entregas del P0. En los editores, el selector de modelo es el select
nativo (scroll y teclado), todavía sin buscador, y reordenar pasos es
con botones subir/bajar, sin drag & drop.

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
