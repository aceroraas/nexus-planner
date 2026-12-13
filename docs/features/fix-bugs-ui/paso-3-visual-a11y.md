# Fix bugs UI — Paso 3: visual, responsive y accesibilidad

Fecha: 2026-12-12
Alcance: cierre de los hallazgos visuales/responsive/a11y del
[triage](triage.md) (UI-06 y UI-16 a UI-19), más la consistencia de textos y
vocabulario. Sin cambios de backend, sin librerías de UI nuevas y sin cambiar
la identidad visual (mismos tokens, colores, tipografía y componentes).

Verificación: `tsc --noEmit` limpio, `vite build` correcto y **100/100** checks
de Playwright contra el daemon real (`127.0.0.1:8080`, `web/dist`), a 1440×900
y 375×812 con emulación táctil. Incluye una auditoría de contraste sobre texto
visible en 8 rutas (sin fallos AA), navegación por teclado de modales y tabs, y
un barrido de scroll que comprueba que la FAB no tape acciones ni campos.

---

## Resumen por bug

| ID | Antes | Después |
|---|---|---|
| UI-06 | Plan y Run desbordaban a 375 px (`scrollWidth` 430/386). El título del plan se cortaba y la tabla del planner obligaba a scrollear perdiendo la tarea de vista. | `scrollWidth = 375` en todas las rutas. La tabla se convierte en filas apiladas a ≤620 px (estado, prioridad, vence, plan inline y acciones), sin scroll horizontal. El editor de plan fuerza una columna y el track hace wrap. |
| UI-16 | Modales sin `role`, sin `aria-modal`, Escape no cerraba, el foco se escapaba al sidebar y al cerrar quedaba en `<body>`. | `role="dialog"`, `aria-modal="true"`, `aria-labelledby`, focus trap con Tab/Shift+Tab, Escape, bloqueo de scroll del body y restauración del foco al botón que abrió. |
| UI-17 | Selects de estado, título del plan, composer, tabs, track, checkboxes de runs y tachos sin nombre accesible; el popover de modelos no cerraba con Escape. | `aria-label`/labels en todos esos controles, `role="tablist"/"tab"` con `aria-selected` y flechas/Home/End, `aria-pressed` en track y filas de pasos, `role="log"` en chats/transcript, `aria-expanded` + Escape en el picker de modelos. |
| UI-18 | `--faint` `#5f6b7a` daba 3.37:1 sobre el panel. | `--faint` `#7e8a9a`: **5.22:1** sobre `--panel` y 4.61:1 sobre el fondo tintado del track seleccionado. Placeholders con `--muted` (6.18:1). |
| UI-19 | «1 proyectos», «1 pasos», «día(s)/hora(s)» y «Explicame» sin tilde; el vocabulario mezclaba «carpeta», «ejecución» y «default». | Helper `plural()`/`stepsLabel()`/`runsLabel()`. Vocabulario único: **Proyecto, Plan, Etapa, Paso, Run**; se quitó «carpeta» de la UI y «default» pasó a «predeterminado». Fechas y estados de paso en español. |

---

## 1. Overflow, tablas y textos largos

- **Tabla del planner:** a ≤620 px cada `<tr>` es una tarjeta con tres filas
  (tarea; estado + prioridad + vence; acciones). Se oculta la columna «Plan»
  porque el plan se muestra dentro de la tarea (`Plan · …`). No hay scroll
  horizontal y la tarea no se pierde al mirar las acciones.
- **Escritorio:** columnas alineadas, `scope="col"`, fecha con `nowrap` para
  que «12 dic» no se parta en dos líneas, descripciones truncadas con ellipsis
  y títulos con `overflow-wrap: anywhere`.
- **Regresión detectada y corregida durante la verificación:** un
  `max-width: 100%` en `.task-desc` anulaba el límite de 420 px y la tabla
  crecía a 3497 px. Se restauró el límite; la tabla queda contenida en el panel
  (1030/1030 px a 1440).
- **Títulos y rutas:** el input del título del plan usa ellipsis; la ruta del
  proyecto ya no se muestra en mayúsculas (se copiaba mal); los nombres de
  modelo largos se truncan con ellipsis.
- **Cards:** `minmax(min(100%, 330px), 1fr)` evita que plan/project grids
  desborden en viewports chicos.

**Evidencia antes:** [07-plan-movil-overflow.jpg](evidencia/07-plan-movil-overflow.jpg),
[08-run-movil-overflow.jpg](evidencia/08-run-movil-overflow.jpg).
**Después:** [proyecto-tareas-375.png](evidencia/paso-3/proyecto-tareas-375.png),
[proyecto-tareas-1440.png](evidencia/paso-3/proyecto-tareas-1440.png),
[plan-375.png](evidencia/paso-3/plan-375.png).

## 2. Mobile 375

- **Sidebar:** el logo pasó de `div` con `onClick` a `<button>` navegable;
  en mobile se compacta en dos filas, el botón «Nuevo proyecto» deja de ocupar
  todo el ancho y los links tienen 44 px de alto.
- **Tabs:** una sola línea con scroll horizontal suave y `overscroll-behavior`;
  antes se apilaban en dos filas y empujaban el contenido.
- **Editor de plan:** `form-row` y `form-row.two` a una columna, picker de
  modelo con `min-width: 0`, lista de pasos sin scroll horizontal y altura
  máxima de 300 px; las acciones de cada paso son visibles sin hover.
- **Run:** track con títulos que hacen wrap, métricas en dos columnas, lista de
  pasos con estado en español y checkbox/estado/progreso en la primera fila de
  cada run.
- **Secretos/Telegram/MCP:** filas con `flex-wrap`, nombres largos con
  `overflow-wrap: anywhere` y tachos con nombre accesible.
- **Modales:** caben en 375×812 (10 px de margen) y usan `100dvh`.
- **FAB:** se oculta en `/assistant` (la página ya es el asistente) y reserva un
  riel derecho para que no tape nada accionable: `.row-actions`,
  `.form-actions`, `.plan-actions`, formularios de página (`.panel .form`),
  filas de pasos (`.step-row`), tachos de canales/triggers y composer del run.
  La verificación recorre cada página y pestaña a tres posiciones de scroll y
  comprueba que ningún botón, input, select o textarea quede debajo.
- **Safe area:** padding inferior con `env(safe-area-inset-bottom)` en main,
  toast y panel flotante.
- **Targets táctiles:** brand, `.side-link` y `.project-link` tienen 44 px de
  alto en mobile; los iconos conservan 44×44.
- **Jerarquía:** el título del run es el `h1` (antes lo era el estado) y el
  estado queda como `StatusPill` al lado, con wrap en pantallas chicas. El plan
  editable conserva su input y suma un `h1` solo para lectores de pantalla.

**Evidencia:** [home-375.png](evidencia/paso-3/home-375.png),
[assistant-375.png](evidencia/paso-3/assistant-375.png),
[channels-375.png](evidencia/paso-3/channels-375.png),
[secrets-375.png](evidencia/paso-3/secrets-375.png),
[run-375.png](evidencia/paso-3/run-375.png),
[floating-375.png](evidencia/paso-3/floating-375.png).

## 3. Accesibilidad

### Modales

- Semántica `dialog` + `aria-modal` + `aria-labelledby` al `h2`.
- Foco inicial en el primer campo del body (no en la X).
- Tab/Shift+Tab atrapados; Escape cierra; el foco vuelve al disparador.
- Se guarda el elemento que abrió el modal **durante el render**, porque
  `autoFocus` mueve el foco antes de que corra el efecto.
- Detalle: un Escape dentro del `ModelPicker` cierra solo el picker
  (`stopImmediatePropagation` en fase de captura), no el modal que lo contiene.

### Controles con nombre

- Selects de estado: `aria-label="Estado de <tarea>"`.
- Título del plan: `aria-label="Título del plan"`.
- Composer del asistente, chat del run y flotante: `aria-label`.
- Tabs del proyecto: `role="tablist"`, `role="tab"`, `aria-selected`,
  `aria-controls`, `tabIndex` roving y navegación con flechas/Home/End.
- Track: `aria-pressed` y label «Paso N: título, etapa, estado».
- Filas de pasos del run: `aria-pressed` + estado en español.
- Checkboxes de runs: «Seleccionar <run>»; ya no están anidados dentro del
  `<a>` de la fila.
- Tachos de plan/tarea/trigger/secreto/bot/adjunto y botones de subir/bajar/
  quitar paso: `aria-label` con el nombre del objeto.
- Chats y transcript: `role="log"` + `aria-live="polite"`.
- Errores: `role="alert"`; spinners: `role="status"`.

### Foco y contraste

- `:focus-visible` global de 2 px (`--accent-2`) y overrides para inputs,
  textarea, select y título del plan.
- `scroll-padding-bottom`/`scroll-margin-bottom` evitan que la FAB tape el foco
  al navegar con Tab.
- Encabezado de página real en Plan (`h1.sr-only` con el nombre del plan) y en
  Run (`h1` = nombre del run; el estado pasa a `StatusPill`).
- `--faint` y placeholders cumplen AA; auditoría automática de contraste sobre
  todo el texto visible de `/`, `/assistant`, `/channels`, `/secrets`, `/mcp`,
  proyecto, plan y run: **0 fallos**.
- `color-scheme: dark` para selects, date pickers y scrollbars nativos.

**Evidencia antes:** logs del triage `evidencia/logs/a11y.log` y
`fields-a11y.log` (`modalRole: null`, `escapeClosedModal: false`,
`focusAfterClose: BODY`).
**Después:** [modal-1440.png](evidencia/paso-3/modal-1440.png),
[modal-375.png](evidencia/paso-3/modal-375.png).

## 4. Textos y vocabulario

- «Carpetas» → «Proyectos» en sidebar, Home y modales; «Nueva carpeta de
  trabajo» → «Nuevo proyecto»; «Cargando carpeta…» → «Cargando proyecto…».
- «Ejecuciones» → «Runs»; «ejecución» → «run» en confirmaciones, banners,
  análisis y 404. El verbo «ejecutar» se mantiene.
- «Triggers» → «Disparadores»; «Autom.» → «Automatizaciones».
- «default» → «predeterminado» en modelos, esfuerzo y textos de herencia.
- Plurales con helper: «1 paso / 6 pasos», «1 run / 3 runs», «1 proyecto /
  2 proyectos»; se eliminaron «día(s)/hora(s)» y «ejecución(es)».
- El estado del paso y el disparador del run se muestran en español
  (`tarea`, `plan`, `Pendiente`, `Completado`).
- «Explicame» ya estaba corregido en el paso 2; se mantiene «Explícame» en el
  tour.

## 5. Clicks ocultos y animaciones

- `.step-tools` se revela con `:focus-within` y queda visible en
  `@media (hover: none)`: en táctil ya no hay acciones invisibles.
- El checkbox de runs salió del `<a>`: no hay controles anidados.
- La tabla apilada usa padding derecho para que la FAB no tape los iconos.
- `.tab-panel` tiene un fade de 180 ms al cambiar de pestaña; `.page` mantiene
  el fade sin desplazar hit targets; `.track-fill` conserva su transición.
- `prefers-reduced-motion` sigue desactivando animaciones y transiciones
  (verificado con `emulateMedia({ reducedMotion: 'reduce' })`).
- No se agregaron animaciones de layout que muevan botones bajo el cursor; el
  barrido de scroll confirma que no hay controles con `opacity: 0` en táctil.

## 6. Reorganización visual (sin rediseño)

- Ritmo vertical consistente (22 px desktop / 16 px mobile) y headers con
  `min-width: 0` para que los títulos largos no rompan el flex.
- Jerarquía: título de página → tabs → panel; las acciones primarias quedan a
  la derecha en desktop y a ancho completo en mobile. En Run, el nombre del run
  es el título y el estado se lee como pill; en Plan, el título editable no
  pierde el encabezado semántico.
- Tabla: cabeceras en versalitas, columnas alineadas, acciones a la derecha y
  una sola fila de metadatos por tarea.
- Cards y paneles conservan tokens (`--panel`, `--line`, `--radius`), tipografía
  del sistema y el acento lima; no se introdujo ninguna librería ni fuente.
- Decisiones contrastadas con `ui-ux-pro-max`: variante dark para dashboards
  (contraste, foco visible, reduced motion), tabla que pasa a cards en mobile y
  foco que no queda obstruido por UI fija (WCAG 2.2).

---

## Archivos tocados en este paso

| Archivo | Cambio |
|---|---|
| `web/src/text.ts` | **Nuevo.** `plural`, `stepsLabel`, `runsLabel`. |
| `web/src/components/Ui.tsx` | Modal accesible (rol, focus trap, Escape, retorno de foco, scroll lock); `Spinner`/`ErrorBox` con roles. |
| `web/src/components/ModelPicker.tsx` | `aria-expanded`/`aria-haspopup`, `aria-label`, roles de listbox/opción, búsqueda etiquetada, Escape en captura, retorno de foco. |
| `web/src/components/Track.tsx` | `aria-pressed`, label por paso, estado en español, grupo etiquetado. |
| `web/src/components/SkillPicker.tsx` | Búsqueda etiquetada y chips «Quitar la skill …». |
| `web/src/components/SecretPicker.tsx` | Chips «Quitar el secreto …». |
| `web/src/components/FloatingAssistant.tsx` | Composer etiquetado; error con `role="alert"`. |
| `web/src/App.tsx` | Logo como botón, «Proyectos»/«Nuevo proyecto», toast `role="status"`, FAB oculto en `/assistant`. |
| `web/src/pages/HomePage.tsx` | Vocabulario, plurales y textos de vacío/error. |
| `web/src/pages/ProjectPage.tsx` | Tabs ARIA + teclado, tabla responsive, fecha sin wrap, plan inline, fila de run sin checkbox anidado, labels/aria, textos y plurales. |
| `web/src/pages/PlanPage.tsx` | Título etiquetado + `h1.sr-only` con el nombre del plan, modelos/aria, acciones de paso etiquetadas, «predeterminado», «Último run», plurales. |
| `web/src/pages/RunPage.tsx` | `h1` = nombre del run con `StatusPill` de estado, «Run»/«tarea», estados de paso en español, transcript `role="log"`, labels de composer y acciones, `aria-pressed`. |
| `web/src/pages/AssistantPage.tsx` | Chat `role="log"`, composer/adjuntos etiquetados, plural de proyectos, vocabulario. |
| `web/src/pages/ChannelsPage.tsx` | Tachos/acciones con aria-label, texto «proyecto», errores `role="alert"`. |
| `web/src/pages/SecretsPage.tsx` | Tacho con aria-label, errores `role="alert"`. |
| `web/src/pages/MCPPage.tsx` | Error `role="alert"`. |
| `web/src/styles.css` | `--faint` AA, `color-scheme`, focus-visible + `scroll-padding`/`scroll-margin`, placeholders, tabla mobile, overflow, sidebar/tabs/plan/run/secretos, riel seguro de la FAB (acciones, formularios y pasos), pills sin wrap, animación de tab, reduced motion. |

`web/dist` se regeneró localmente para verificar; el build embebido en el
binario corresponde al paso 4. No se modificó el backend, `data/` ni las rutas.

---

## Cómo verificarlo a mano

Con el daemon levantado y `NEXUS_WEB_DIR=web/dist`:

1. **375:** abrir `/`, `/assistant`, `/channels`, `/secrets`, `/mcp`, un
   proyecto con sus 7 tabs, un plan y un run. En DevTools, comprobar
   `document.documentElement.scrollWidth === 375`.
2. **Tabla:** en el proyecto a 375, cada tarea debe verse como tarjeta con
   estado, prioridad, fecha, plan inline y acciones; sin scroll horizontal.
3. **Modal:** abrir «Nuevo proyecto»; Tab debe quedar dentro, Escape debe
   cerrar y el foco debe volver al botón. Repetir abriendo el picker de modelo
   dentro de «Nueva tarea»: el primer Escape cierra el picker, el segundo el
   modal.
4. **Tabs:** con foco en «Tareas», usar flechas/Home/End; cambia la pestaña y
   el foco se mueve con ella.
5. **Contraste:** inspeccionar un `.hint`, `.eyebrow` o `.track-stage`
   (`#7e8a9a`); el ratio debe ser ≥4.5:1.
6. **Textos:** no debe aparecer «carpeta», «Ejecuciones» ni «default»; sí
   «Proyectos», «Runs», «Disparadores» y «predeterminado». Los plurales deben
   decir «1 paso / 6 pasos».
7. **Acciones de paso:** a 375 o con emulación táctil, los iconos de subir/
   bajar/quitar deben verse sin hover.
8. **Run:** el `h1` debe ser el nombre del run y el estado un pill; a 375 el
   pill debe bajar de línea sin apretar el título.
9. **FAB:** en Telegram, Secretos, un plan y el proyecto, scrollear hasta el
   final y hasta la mitad; ningún campo, botón de borrar/ejecutar ni acción de
   paso debe quedar debajo de la FAB.

### Automatizado

- `node /tmp/opencode/ui-triage/verify-step3.mjs` → **100/100**: overflow
  1440/375 en todas las rutas y tabs, tabla apilada sin scroll, modales
  (rol/Escape/trap/retorno), picker anidado (primer Escape cierra el picker, segundo el modal), tabs por teclado, labels/aria,
  plurales, vocabulario, foco visible, reduced motion, y barrido de scroll para
  asegurar que la FAB no tape acciones ni campos.
- La misma corrida audita contraste AA sobre el texto visible de las 8 rutas
  y regenera [`evidencia/paso-3/`](evidencia/paso-3/) (1440 y 375).
- `cd web && npm run typecheck && npm run build`.

**Capturas:** [`evidencia/paso-3/`](evidencia/paso-3/) (1440 y 375 de Home,
Asistente, Telegram, Secretos, MCP, proyecto/tareas, runs, plan, run, modales y
panel flotante).

---

## Pendiente

- **Paso 4:** embeber `web/dist` en el binario, rebuild y verificación final.
- Observaciones de backend que siguen abiertas y no se tocaron en este paso:
  `DELETE /api/secrets/:id` no valida `scope`, `project_loaded` siempre es
  `true`, el límite de 30 runs no se indica en la UI y `due_at` se guarda como
  medianoche UTC.
- La FAB fija puede seguir superponiéndose a contenido no accionable (textos,
  hints) al hacer scroll. Los controles ya reservan su riel y el barrido de
  scroll lo verifica; si se quiere eliminar también el solapamiento visual,
  habría que mover la FAB a una barra inferior fija o reservar un riel global.
