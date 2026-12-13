# Triage — Conector de la barra de progreso (Track)

Fecha: 2026-12-13
Alcance: paso 1 de 3 del plan «Fix conector barra de progreso». Solo diagnóstico,
**sin cambios en código de producción**.
Componente: [`web/src/components/Track.tsx`](../../../../web/src/components/Track.tsx)
Estilos: `.track`, `.track-rail`, `.track-fill`, `.track-dot` en
[`web/src/styles.css`](../../../../web/src/styles.css) (líneas 331-347 y 465-467).
Consumidores: [`RunPage.tsx`](../../../../web/src/pages/RunPage.tsx) (línea 414) y
[`PlanPage.tsx`](../../../../web/src/pages/PlanPage.tsx) (línea 350).

## Entorno y método

| Aspecto | Valor |
|---|---|
| UI medida | `vite dev` en `http://localhost:5173` (proxy `/api` → `127.0.0.1:8080`), sirviendo el código actual de `web/src` |
| Bundle del daemon | Verificado también contra `web/dist` servido en `http://127.0.0.1:8080` (`assets/index-Bf26vGfq.js`, build 2026-12-12 13:08) |
| Navegador | Chrome headless (Playwright 1.66) |
| Viewports | 1440×900 y 375×812, `deviceScaleFactor: 1` (los recortes de detalle se repiten a 3×) |
| Locale / TZ | `es-AR` / `America/Argentina/Buenos_Aires` |
| Animaciones | `animation-play-state: paused` durante la medición para que la geometría sea determinística |
| Datos | Runs reales del daemon + mocks de estados por intercepción de red (no se escribió nada en `data/`) |

Script reproducible: [`scripts/track-triage.mjs`](scripts/track-triage.mjs)
(geometría + capturas). Los JSON crudos quedan en
[`evidencia/logs/`](evidencia/logs/) (`geom-*.json`, `raw.json`, `measure.log`,
`pixel-rail-scan-*.json`).

Runs usados:

| Caso | Origen | Pasos |
|---|---|---|
| `real-running-3` | run real `894604b0` («mejora en la barra de progreso de los run») | running, pending, pending |
| `real-completed-6` | run real `a61f5c6d` | 6× completed |
| `mock-failed` | mock sobre run real (mismo payload) | completed, completed, failed, pending |
| `mock-waiting-approval` | mock | completed, waiting_approval, pending, pending |
| `mock-all-5-states` | mock | completed, running, waiting_approval, failed, pending |
| `mock-long-8-steps` | mock (títulos realistas, 8 pasos) | 5× completed, running, 3× pending |
| `mock-12-steps` | mock (12 pasos) | 6× completed, running, 6× pending |

> En `data/` no se creó ni modificó ningún run: los casos mock son respuestas
> falsas interceptadas en el navegador.

## Resumen ejecutivo

1. **El riel y el fill se pintan dentro de los círculos** y atraviesan el icono a
   la altura de su centro: `.track-rail`/`.track-fill` están en `top: 21px` y el
   centro del dot de 30px también cae en `y = 21px`. Medición por píxeles: el
   conector cubre **100 % del ancho interior** de los dots intermedios.
2. **El último paso sí queda desconectado**: el riel se calcula con porcentajes
   del `clientWidth`, pero los ítems tienen un mínimo de 166px. Con 6 pasos en
   1440 el track ya desborda (1020 > 1015) y el riel termina **4.58px antes**
   del centro del último dot. Con 8 pasos termina **282px antes**; con 12 pasos,
   **982px antes** al scrollear al final.
3. **En mobile no hay conector**: el media query `max-width: 620px` oculta
   `.track-rail` y `.track-fill` (`display: none`), así que los pasos quedan como
   lista vertical sin ninguna conexión.
4. **El fill no siempre representa el avance**: vale `0px` cuando el único paso
   activo es el primero (`running` en índice 0) y también cuando el avance está
   en un paso `waiting_approval` (ese estado no cuenta como «activo»).

## Hallazgos

### TG-01 · El riel y el fill cruzan el icono de los dots (severidad alta)

Reproduce exactamente el reporte: «la línea o conexión entre ellas tacha el icono
de completado».

Geometría (1440×900, `real-completed-6`):

| Elemento | Valor medido |
|---|---|
| `.track-rail` / `.track-fill` | `top: 21px`, `height: 2px`, `position: absolute` |
| `.track-dot` | 30×30px, `border: 2px`, arranca a `y = 6px` dentro del track → centro `y = 21px` |
| Icono (`NodeIcon`) | 15px centrado → ocupa `y = 13.5 … 28.5px` |
| Solapamiento riel ∩ área del glifo | **2×26px = 52px² por dot** (medido en los 6 dots) |
| `.track-item` | `z-index: 1`; el riel queda debajo, pero el fondo del dot es translúcido |
| Fondo dot completed | `rgba(104, 211, 145, 0.08)` → **alpha 0.08** |
| Fondo dot running | `rgba(198, 243, 107, 0.10)` |
| Fondo dot failed | `rgba(255, 110, 110, 0.08)` |
| Fondo dot waiting_approval | `rgba(255, 200, 87, 0.08)` |
| Fondo dot pending | `rgb(17, 21, 27)` (opaco, **sí** tapa el riel) |

Prueba por píxeles
([`pixel-rail-scan-real-completed-6-1440x900.json`](evidencia/logs/pixel-rail-scan-real-completed-6-1440x900.json),
banda de 6px centrada en el riel): en la fila de cobertura completa del riel, el
conector llega con color pleno (`rgb(137, 222, 129)`) **dentro** del círculo:

| Dot | Estado | Ancho interior cubierto por el conector |
|---|---|---|
| 0 | completed | 55.6 % (el riel arranca en su centro) |
| 1 | completed | **100 %** |
| 2 | completed | **100 %** |
| 3 | completed | **100 %** |
| 4 | completed | **100 %** |
| 5 | completed | 40.7 % (el riel termina antes del centro, ver TG-02) |

Por eso los dots `completed`/`running`/`failed`/`waiting_approval` se ven
«tachados» y los `pending` no: la única diferencia es la opacidad del fondo.
Contraste del riel visto a través del dot completed: `rgb(40, 55, 59)` sobre
panel `rgb(17, 21, 27)` → **1.49:1**; el riel solo sobre el panel da **1.27:1**
(`#232a34` sobre `#11151b`), es decir el tramo pendiente es casi invisible.

Capturas: [`real-completed-6-1440x900-track.png`](evidencia/real-completed-6-1440x900-track.png),
detalle 3× [`real-completed-6-1440x900-track-zoom3x.png`](evidencia/real-completed-6-1440x900-track-zoom3x.png),
banda del riel [`rail-band-real-completed-6-1440x900.png`](evidencia/rail-band-real-completed-6-1440x900.png).

El mismo defecto está presente en el bundle que sirve el daemon
([`daemon-8080-served-bundle.json`](evidencia/logs/daemon-8080-served-bundle.json):
`rail.top = 21px`, los 6 dots con alpha 0.08 y `railEndVsLastDotCenter = -4.58`),
así que no es un artefacto del servidor de desarrollo.

### TG-02 · El último paso queda desconectado cuando el track desborda (severidad alta)

El riel se posiciona así (`Track.tsx`, líneas 44-56):

```ts
const center = (index: number) => ((index + 0.5) / n) * 100
<div className="track-rail" style={{ left: `${first}%`, right: `${100 - last}%` }} />
```

Esos porcentajes se resuelven contra el **padding box del track (clientWidth)**,
pero el contenido real de cada ítem no es proporcional: `flex: 1 0 118px` con
`.track-title { max-width: 150px; white-space: nowrap }` y `padding: 0 8px`
implica un mínimo de **166px por paso** (medido). Con más pasos, el track
desborda y el riel queda corto:

| Caso (1440×900) | Ancho track | `scrollWidth` | Track scrollea | Riel termina vs. centro del último dot |
|---|---|---|---|---|
| `real-running-3` | 1015 | 1015 | no | +0.01px (alineado) |
| `real-completed-6` | 1015 | **1020** | sí (5px) | **−4.58px** |
| `mock-long-8-steps` | 1015 | 1319 | sí (304px) | **−282.24px** |
| `mock-12-steps` | 1015 | 2040 | sí (1025px) | **−982.28px** |
| `mock-failed` / `mock-waiting` / `mock-all` (4-5 pasos cortos) | 1015 | 1015 | no | 0px |

Además, aunque el riel acompaña el scroll, su **ancho** se fija al `clientWidth`
(porcentaje del padding box) y no al contenido real: al scrollear al final del
track (`mock-long-8-steps`, `scrollLeft = 304`) el último dot queda en
`rel 929.8px` y el riel termina en `rel 647.56px`; el hueco sin conector es de
**282px**. En `mock-12-steps` el hueco es de **982px**.

Segundo motivo, independiente del overflow: el riel va **de centro a centro**, no
de borde a borde. Aun cuando está alineado (`mock-failed`: riel `x [126.88,
888.13]`, último dot centro `888.13`), la línea entra al círculo y se detiene en
su centro en vez de terminar en el borde. El último tramo nunca se lee como
«conectado»; en el primer dot pasa lo mismo del otro lado.

Incluso sin overflow hay un desfase sistemático por los `gap: 4px`: la fórmula
ignora los gaps (asume `n` tramos iguales), por lo que el error crece con el
índice (0.42px en el dot 0 → 4.58px en el dot 5 con 6 pasos; `maxDotDriftPx` en
los JSON).

Capturas del hueco: [`mock-long-8-steps-1440x900-scroll-end.png`](evidencia/mock-long-8-steps-1440x900-scroll-end.png),
[`mock-12-steps-1440x900-scroll-end.png`](evidencia/mock-12-steps-1440x900-scroll-end.png).

### TG-03 · Mobile 375×812: no existe conector (severidad alta)

En `@media (max-width: 620px)` (styles.css, línea 465):

```css
.track-rail, .track-fill { display: none; }
```

Medición a 375×812 (todos los casos):

| Métrica | Valor |
|---|---|
| `.track-rail` | `display: none`, ancho 0 |
| `.track-fill` | `display: none`, ancho 0 |
| Dots con riel visible dentro | **0 de n** |
| Layout | `flex-direction: column`, `gap: 0` |
| Centro X de los dots | 44px (todos alineados) |
| Separación vertical entre centros | 62.5px a 80.5px según wrap del título |
| Track | 306px de ancho, `scrollWidth` 312 (`overflow-x: visible`) |
| Documento | `scrollWidth` 360 < 375 → sin overflow de página |

Los pasos se ven como lista suelta: no hay línea vertical que una un paso con el
siguiente (y tampoco una forma de mostrar avance). Captura:
[`real-completed-6-375x812-track.png`](evidencia/real-completed-6-375x812-track.png).

### TG-04 · El fill no refleja el avance real (severidad media)

`lastActive` solo considera `completed` y `running` (`Track.tsx`, líneas 48-52), y
el largo del fill se mide hasta el **centro** de ese dot:

| Caso | Pasos | `lastActive` | Ancho del fill | Esperado visualmente |
|---|---|---|---|---|
| `real-running-3` | running, pending, pending | índice 0 | **0px** | el paso en ejecución debería verse activo |
| `mock-waiting-approval` | completed, waiting_approval, … | índice 0 | **0px** | el run está frenado esperando aprobación y no se muestra |
| `mock-all-5-states` | completed, running, waiting_approval, failed, pending | índice 1 | 203px (hasta el centro del dot running) | el tramo hasta el dot running queda corto y atraviesa el icono |
| `mock-failed` | completed, completed, failed, pending | índice 1 | 253.75px | el tramo llega solo al 2.º paso y el fallido queda sin conexión |

`waiting_approval` no está en la lista y `failed` tampoco: un run detenido en esos
estados pierde el tramo de progreso.

### TG-05 · Detalles menores confirmados

- `.track` conserva `overflow-x: auto` con `scrollbar-width: thin`: en desktop
  aparece scroll horizontal incluso con 6 pasos (5px), sin indicación visual.
- El fill solo anima (`flow`) si el último paso activo es `running`; el resto de
  los estados queda estático, que es correcto, pero conviene mantener esa regla
  cuando el conector pase a ser por segmentos.
- El track del **Plan** (`PlanPage.tsx`) usa el mismo componente con estados del
  plan, así que hereda todos estos defectos.

## Cobertura de estados

| Estado | Caso 1440 | Caso 375 | ¿Conector dibujado? | Riel dentro del dot |
|---|---|---|---|---|
| pending | todos | todos | sí (riel tenue) / no en 375 | no (fondo opaco lo tapa) |
| running | `real-running-3`, `mock-all`, `mock-long-8` | sí | sí | **sí** (alpha 0.10) |
| completed | `real-completed-6`, mocks | sí | sí | **sí** (alpha 0.08) |
| failed | `mock-failed`, `mock-all` | sí | sí | **sí** (alpha 0.08) |
| waiting_approval | `mock-waiting`, `mock-all` | sí | sí | **sí** (alpha 0.08) |
| 0 activos | `mock-waiting` | sí | riel sí, fill 0px | — |
| track con overflow | `mock-long-8`, `mock-12` | (columna) | riel corto | último dot desconectado |

## Evidencia

- Capturas de página completa y del panel del track por caso y viewport:
  [`evidencia/`](evidencia/) (43 archivos `*-1440x900-page.png`,
  `*-1440x900-track.png`, `*-375x812-page.png`, `*-375x812-track.png`,
  `*-scroll-end.png` y los recortes `-track-zoom3x.png`).
- Bundle del daemon: [`daemon-8080-real-completed-6-1440x900-track.png`](evidencia/daemon-8080-real-completed-6-1440x900-track.png).
- Geometría por caso: [`evidencia/logs/geom-*.json`](evidencia/logs/) (rects,
  `getComputedStyle` de riel/fill/dots, composición del riel bajo el fondo del
  dot, `centerDriftPx`, gaps riel/fill vs. primer y último dot, estado
  `scrollToEnd`).
- Resumen tabular de la corrida: [`evidencia/logs/measure.log`](evidencia/logs/measure.log).
- Escaneo de píxeles del riel: [`evidencia/logs/pixel-rail-scan-real-completed-6-1440x900.json`](evidencia/logs/pixel-rail-scan-real-completed-6-1440x900.json).

## Recomendaciones para el paso 2 (fix)

Referencia de aceptación, alineada con el detalle de la tarea:

1. **Oclusión real de los dots.** El fondo de cada dot debe ser opaco (o cubrir el
   riel con una capa `inset`): p. ej. `background: var(--panel)` con el tinte por
   `box-shadow: inset 0 0 0 30px rgba(...)` o `color-mix()`, manteniendo el color
   por estado. Ningún píxel del riel/fill debe quedar dentro del área interior
   del dot a la altura de su centro.
2. **Conector por segmentos, no por porcentajes globales.** Un
   `.track-item::before/::after` por tramo (del borde del dot al borde del dot
   siguiente) resuelve de una vez: el desfase por `gap`, el recorte cuando el
   track desborda y el scroll. Alternativa mínima: riel con `left`/`right`
   derivados del rect real (una variable `--n` no alcanza por el min-width).
3. **Último paso conectado.** El tramo debe llegar hasta el borde del último dot
   (gap ≤ 2px) y quedar dentro del contenido scrolleable. Assert: con el track
   scrolleado al final, el riel/fill sigue tocando el borde del último dot
   (`0 ≤ riel.right − dot.left ≤ 2`), y el riel no se superpone al interior de
   ningún dot.
4. **Mobile.** Reemplazar el `display: none` por un conector vertical entre filas
   (línea de 2px entre el borde inferior del dot y el superior del siguiente),
   coloreada por el estado del tramo. Sin overflow: 375×812 debe quedar con
   `document.scrollWidth ≤ innerWidth`.
5. **Estados.** Incluir `waiting_approval` como avance alcanzado (y definir si
   `failed` pinta el tramo hasta el dot fallido), y cubrir el caso
   `running`/`waiting_approval` en el índice 0 con un tramo visible (hoy el fill
   mide 0px).
6. **Contraste.** El tramo pendiente hoy es 1.27:1 sobre el panel; conviene un
   punteado/atenuado con al menos 3:1 y el tramo activo con el glow actual, sin
   animación fuera de `running`.
7. **Aria/selección intactos.** Conservar `aria-label` completo del botón, los
   estados por clase y `is-selected`; las líneas siguen `aria-hidden="true"`.

## Notas

- No se modificó código de producción en este paso: `web/src/components/Track.tsx`
  y `web/src/styles.css` quedaron intactos (los cambios que figuran en `git
  status` son anteriores a este paso).
- No se escribieron datos en `data/` ni se alteraron runs; los estados `failed` y
  `waiting_approval` se simularon por intercepción de red.
