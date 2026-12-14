# UI nativa de Nexus Desktop

Contrato de diseño para el cliente Mygo. No es una copia pixel a pixel del web
UI: es la misma identidad y el mismo modelo mental, con las ventajas de una app
de escritorio.

## Estado (P3/P5)

Implementado en el cliente con la identidad de la UI web:

- Tema de ventana con los tokens de este documento (`Context.SetTheme`), así
  botones, inputs, scrollbars y la command palette siguen la paleta.
- Shell con sidebar de 264 px (marca, Nuevo proyecto, Buscar/Ctrl+K, accesos
  P1, proyectos con path y estado, Ajustes y estado de nexusd/opencode).
- Inicio, Proyecto y Run rediseñados: headers, paneles, chips, badges, KPIs y
  track horizontal. Las pantallas P1 heredan tema y componentes.
- Los editores con borrador esconden la navegación lateral.
- P5: atajo global (`Ctrl+Shift+Space`), pantalla **Logs** sin terminal e
  imágenes en asistente/tareas con almacenamiento en el núcleo.

Capturas: [Inicio](screenshots/home.png), [Proyecto](screenshots/project.png),
[Run](screenshots/run.png).

Pendiente de esta iteración: inspector lateral, barra de estado inferior
completa, menú nativo y pulido fino de formularios/tablas P1.

## Dirección

**Control room para opencode.** Técnico, denso, tranquilo y legible. La persona
está operando runs, planes y permisos; no mirando una landing.

- Oscuro por defecto, con la identidad lima/cian de Nexus.
- Superficies en capas, bordes finos, sin glass excesivo.
- Mucha jerarquía tipográfica; poco adorno.
- Datos reales; nada de métricas inventadas.
- El color comunica estado, pero nunca es el único indicador.
- La acción principal de cada pantalla se ve sin buscar.
- Los estados vacíos, error y offline son parte del diseño, no un afterthought.

## Ventana

- Default: 1280×820.
- Mínimo: 1080×720.
- High-DPI y zoom del sistema.
- Título estándar del sistema en el MVP. Sin frameless ni title bar custom.
- Menú nativo: Archivo, Editar, Ver, Ir, Ayuda.
- Barra de estado inferior:
  - daemon: conectado/offline;
  - opencode: versión;
  - runs activos;
  - permisos pendientes;
  - red.
- Persistir tamaño, posición y splits.

## Layout

```text
┌──────────────────────────────────────────────────────────────┐
│ Título de ventana / menú                                     │
├───────────────┬───────────────────────────────┬──────────────┤
│ Sidebar       │ Contenido                     │ Inspector    │
│ 240–280 px    │ flexible                      │ 320–400 px   │
│               │                               │ (opcional)   │
│ Proyectos     │ Header                        │ Contexto     │
│ Asistente     │ Tabs / toolbar                │ Asistente    │
│ Telegram      │ Tabla / editor / run          │ Permisos     │
│ Secretos      │                               │ Detalle      │
│ Skills        │                               │              │
│ MCP           │                               │              │
│               │                               │              │
│ Estado        │                               │              │
└───────────────┴───────────────────────────────┴──────────────┘
```

- Sidebar de 264 px (implementada); colapsable a iconos en ventanas angostas
  (pendiente). En P3 la navegación lateral se oculta en editores con borrador.
- Inspector resizable (pendiente); se oculta si no hay contexto.
- Contenido máximo legible: 1100 px para texto, tablas full width.
- Navegación por teclado: `Ctrl+1..9`, `F6`, `Ctrl+K`.
- Breadcrumb en pantallas profundas: Proyecto / Plan / Run (header con path).
- Estado de nexusd/opencode al pie de la sidebar (implementado); la barra
  inferior con runs/permisos/red queda pendiente.

## Tokens

Mantener la identidad actual, con nombres semánticos.

### Color

| Rol | Token | Valor base |
|---|---|---|
| Fondo | `bg` | `#0a0c0f` |
| Fondo suave | `bg-soft` | `#0e1116` |
| Panel | `surface` | `#11151b` |
| Panel elevado | `surface-2` | `#151a21` |
| Línea | `border` | `#232a34` |
| Línea suave | `border-soft` | `#1a2028` |
| Texto | `text` | `#e9eef5` |
| Texto secundario | `muted` | `#8b97a8` |
| Texto terciario | `faint` | `#7e8a9a` |
| Acento | `accent` | `#c6f36b` |
| Info | `info` | `#79e6ff` |
| Éxito | `success` | `#68d391` |
| Alerta | `warning` | `#ffc857` |
| Peligro | `danger` | `#ff6e6e` |
| Asistente | `assistant` | `#b69cff` |

Reglas:

- Texto normal ≥ 4.5:1; texto grande ≥ 3:1.
- No usar el acento como fondo de bloques largos.
- Estados siempre con texto además de color.
- Modo claro: P2. Si se agrega, mismos roles, no invertir a ciegas.

### Tipografía

- UI: fuente del sistema (`Segoe UI Variable`, SF Pro, Inter/system en Linux).
- Técnico: mono (`JetBrains Mono` o Cascadia Code) para paths, IDs, tokens,
  comandos y logs.
- No usar mono para párrafos.
- Escala:
  - 11 px: metadata;
  - 12 px: labels, tablas densas;
  - 13 px: cuerpo compacto;
  - 14 px: cuerpo;
  - 16 px: subtítulos;
  - 20 px: títulos de panel;
  - 32–38 px: título de pantalla.
- Peso: 400 cuerpo, 500 énfasis, 600 títulos.
- Interlineado 1.45–1.55.

### Espaciado y radios

- Base 4/8 px.
- Padding de panel: 16–20 px.
- Gap de listas: 8–12 px.
- Radio: 10 px controles, 14 px cards, 16 px modales.
- Sombra solo para overlays; no para cards.

## Componentes

### Botones

- Primario: fondo acento, texto oscuro, una sola acción principal por pantalla.
- Secundario: superficie, borde, texto normal.
- Ghost: sin fondo, hover suave.
- Danger: borde/texto peligro; nunca acento.
- Icon button: 32×32 visual, área de click 40×40.
- Focus ring: 2 px acento con offset 2.
- Estados: hover, pressed, disabled, loading.

### Campos

- Altura 36 px.
- Label arriba, hint abajo, error inline.
- Focus visible.
- Password: enmascarado, sin autofill del sistema cuando es secreto.
- Selects con búsqueda cuando hay más de 8 opciones.
- Model picker: buscador, filtros free/audio/imagen, path del provider.

### Tablas

- Header 32 px, fila 40 px.
- Sort indicado con icono + `aria-sort` equivalente nativo.
- Selección con checkbox y teclado.
- Acciones inline solo para las 2 principales; el resto en context menu.
- Paths largos con ellipsis y copiar.

### Cards

- Una card = una entidad.
- Título, metadata, estado, acciones.
- Sin imágenes decorativas.
- Hover solo si toda la card es clickeable.

### Status pills

- Texto + color.
- `queued`, `running`, `waiting_approval`, `completed`, `failed`,
  `canceled`, `offline`, `connected`.
- No usar solo un punto.

### Track

- Pasos en orden, con etapa.
- Estado por paso.
- Paso actual con animación sutil; reduced motion la apaga.
- Click selecciona paso.
- En desktop, horizontal si entra; vertical si hay muchos.

### Chat y asistente

- Burbujas alineadas, avatar solo en asistente.
- Markdown renderizado con `ui/markdown` o renderer propio.
- Acciones como cards con “Abrir” / “Ir a decidir”.
- Permisos del asistente en banner sticky.
- Autoscroll con pausa si el usuario scrollea.
- Historial y limpiar chat con confirmación.

### Overlays

- Diálogos modales para confirmaciones destructivas.
- Paneles laterales para editar tarea/plan.
- Command palette para búsqueda/acciones.
- Toasts para éxito/error no bloqueante.
- Nunca tapar el foco de teclado.

## Pantallas

### Inicio

- Estado de opencode como tarjeta operativa, no hero.
- Proyectos en grid/lista.
- Acciones: Nuevo proyecto, Abrir carpeta, Asistente, Último run.
- Sin métricas decorativas.

### Proyecto

- Header con nombre + path + brief.
- Tabs: Tareas, Planes, Runs, Secretos, Automatizaciones, Disparadores,
  Permisos, Alertas.
- Tabla/lista con filtros.
- Inspector de detalle.

### Plan

- Tres columnas: pasos, inspector, recorrido.
- Drag & drop para reordenar.
- Editor de instrucción amplio.
- Guardar/Ejecutar siempre visibles.
- Dirty state claro.

### Run

- Split: track + detalle + sesión.
- Permisos sticky arriba.
- Métricas compactas.
- Logs/sesión con autoscroll y pausa.
- Notificación nativa al terminar.

### Asistente

- Chat amplio.
- Contexto de la ventana actual.
- Modelo y esfuerzo.
- Adjuntos con drag & drop.
- Notificación si no está activa.

### Ajustes

- Conexión.
- Daemon.
- opencode.
- Apariencia.
- Bandeja/notificaciones.
- Atajos.
- Actualizaciones: versión de suite y daemon, buscar, instalar y reiniciar.
  El update reemplaza desktop + daemon + web y conserva los datos.
- Datos y logs de diagnóstico (sin terminal).

## Interacciones nativas

| Capacidad | Uso |
|---|---|
| Folder picker | Nuevo proyecto, abrir carpeta |
| Drag & drop | Carpetas, archivos al asistente |
| Tray | Estado, runs, permisos, abrir asistente |
| Notificaciones | Run terminado/fallido, permiso, respuesta |
| Deep links | `nexus://projects/:id`, `nexus://projects/:id/permisos`, `nexus://plans/:id`, `nexus://tasks/:id`, `nexus://runs/:id`, `nexus://assistant`, `nexus://settings`, `nexus://home` (ver docs/desktop/README.md) |
| Global shortcut | Abrir asistente (`Ctrl+Shift+Space`; Wayland vía portal) |
| Watch | Cambios de proyecto, refrescar brief |
| Keychain | Password de Nexus, tokens |
| Menús | Archivo, Editar, Ver, Ir, Ayuda |
| Context menu | Tablas y cards |
| Always-on-top | Asistente y mini run |

## Movimiento

- 120–180 ms para hover/press.
- 180–240 ms para paneles.
- Sin animaciones de scroll largas.
- Reduced motion respetado.
- Nada de glitch, scanlines ni neón excesivo.

## Accesibilidad

- Foco visible en todo control.
- Orden de tabulación lógico.
- `Esc` cierra overlay; `Enter` confirma; `Ctrl+S` guarda.
- Labels y hints en formularios.
- Errores inline y resumen si hay varios.
- Contraste 4.5:1.
- Targets de 32–40 px en desktop, 44 px en touch.
- No depender del color.
- Texto escalable sin romper layout.
- Diálogos con foco atrapado y retorno al control previo.

## Anti-slop

- No emojis como iconos.
- No ilustraciones genéricas.
- No “hero” de marketing.
- No métricas falsas.
- No cards de relleno.
- No gradientes por moda.
- No glass en toda la UI.
- No animaciones porque sí.
- No copiar el web UI sin pensar en desktop.
- Cada pantalla tiene una acción primaria y estados reales.

## Checklist de entrega

- [ ] La pantalla se entiende sin explicación.
- [ ] La acción principal está clara.
- [ ] Loading, empty, error, offline y disabled existen.
- [ ] Teclado completo y foco visible.
- [ ] Contraste correcto en dark.
- [ ] Textos largos y paths no rompen.
- [ ] High-DPI sin borrosidad.
- [ ] Reduced motion.
- [ ] Confirmación en acciones destructivas.
- [ ] Notificación/deep link si la acción termina en background.
- [ ] Sin datos inventados.
- [ ] Sin lógica de negocio duplicada.
