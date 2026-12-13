# Fix — Conector de la barra de progreso (Track)

Fecha: 2026-12-13
Paso 2 de 3 del plan «Fix conector barra de progreso».
Diagnóstico previo: [`triage.md`](triage.md).

## Cambios

### `web/src/components/Track.tsx`

- Se eliminaron los divs globales `.track-rail` y `.track-fill` (posicionados por
  porcentajes del `clientWidth`) junto con `first`, `last`, `lastActive` y
  `center()`.
- Cada paso dibuja su propio tramo de conector vía `::before` (desktop y mobile) y
  `::after` (mobile). El tramo se colorea según el estado del paso al que llega:
  `seg-completed`, `seg-running`, `seg-advancing`, `seg-failed`,
  `seg-waiting_approval`, `seg-pending`; para el tramo saliente vertical:
  `out-*` (tono del paso siguiente).
- `advancing`: tramo que sale de un paso `running` hacia el siguiente. Hace visible
  el avance cuando el run está en el primer paso (antes el fill medía 0px).
- `waiting_approval` y `failed` ahora cuentan como progreso alcanzado (tramo
  sólido), en lugar de perderse como antes.
- Sin cambios de aria: se conservan `role="group"`, `aria-label` del grupo,
  `aria-label` completo de cada paso, `aria-pressed` y `is-selected`.

### `web/src/styles.css`

- Conector desktop de borde a borde del dot, calculado sobre el ancho del propio
  item (`left: calc(-50% + 15px - 4px)`, `width: calc(100% + 4px - 30px)`): sin
  porcentajes globales, sin desfase por `gap`, sin recorte por overflow, y nunca
  entra al interior de un dot.
- `.track-item { flex: 1 1 118px; min-width: 0 }` → all items have identical width
  (base for the connector geometry) and long tracks no longer overflow at 1440.
  `.track-copy { max-width: 100% }` y `.track-title { max-width: min(150px,100%) }`
  para que los títulos largos recorten con elipsis sin invadir pasos vecinos.
- Fondo de dot opaco por estado: `linear-gradient(rgba(tinte), rgba(tinte)),
  var(--panel)` conserva el color exacto y tapa cualquier resto de línea
  (completed, running, failed y waiting_approval).
- Tramo pendiente punteado con `--faint` (contraste ≈5:1 sobre panel, antes
  1.27:1) y tramo alcanzado sólido con el glow por estado. `flow` solo se aplica a
  `seg-running`/`out-running` y `seg-advancing`/`out-advancing`.
- Mobile (≤620px): se reemplazó `display:none` por conector vertical continuo
  (entrada de 9px sobre el dot y salida del borde inferior del dot al pie de la
  fila), alineado al centro X del dot, sin overflow de página.
- `.track-dot` pasó a `position: relative; z-index: 1` para quedar siempre por
  encima del conector.

## Verificación

Script reproducible: [`scripts/verify-track-fix.mjs`](scripts/verify-track-fix.mjs)
(vite dev + Chrome headless). Logs: [`evidencia/logs/fix-track-verify.json`](evidencia/logs/fix-track-verify.json)
y [`fix-track-verify.log`](evidencia/logs/fix-track-verify.log). Capturas:
[`evidencia/fix/`](evidencia/fix/) (8 casos × 2 viewports, más recortes 3×).

Casos: `real-running-3`, `real-completed-6`, `mock-failed`,
`mock-waiting-approval`, `mock-running-first`, `mock-all-5-states`,
`mock-long-8-steps`, `mock-12-steps`; viewports 1440×900 y 375×812.

Resultado: **8/8 asserts OK en todos los casos y ambos viewports**.

| Assert | Resultado medido |
|---|---|
| Sin riel legacy en DOM | 0 `.track-rail` / `.track-fill` |
| Anchos de paso iguales | diferencia < 0.6px en todos los casos |
| Títulos dentro de su paso | sí (elipsis, sin invadir vecinos) |
| Dots opacos | `background-color` `rgb(17,21,27)`, tinte en capa |
| Cero línea dentro de un dot | 0px de solape en los 8 casos |
| Tramos llegan al dot | hueco ≤ 0.02px (antes 4.58–982px) |
| Track sin overflow en 1440 | `scrollWidth − clientWidth = 0` (8 y 12 pasos incluidos) |
| Mobile sin overflow de página | `document.scrollWidth = 360 ≤ 375` |
| Animación solo en running | `flow` únicamente en `seg-running/advancing` y `out-*` equivalentes |

Estados cubiertos visualmente: pending punteado, completed verde, running accent
animado, waiting_approval ámbar, failed rojo, primer paso running (tramo
`advancing` visible), último paso conectado en desktop y mobile.

Notas:
- El run real `894604b0` cambió de estado durante la verificación (el payload
  actual lo devuelve `canceled` con pasos `completed/failed/failed`), por eso los
  estados en ejecución/falla/aprobación se cubren con mocks interceptados en el
  navegador. No se modificó ningún dato de `data/`.
- Los errores de consola registrados son `HTTP 500 /api/sessions/<id>/messages`
  del daemon, ajenos al track (no hay errores de React ni de CSS).

## Pendiente (paso 3)

- Rebuild del bundle embebido que sirve el daemon (`web/dist` + `go build` del
  binario) y verificación visual contra `127.0.0.1:8080`, que hoy sigue sirviendo
  el bundle anterior.
