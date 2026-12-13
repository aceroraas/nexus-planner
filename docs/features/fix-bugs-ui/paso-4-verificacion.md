# Fix bugs UI — Paso 4: verificación y build embebido

Fecha: 2026-12-12
Alcance: cierre del plan. Build del front, build del binario con `web/dist`
embebido, recorrido de las 8 pantallas con los casos del triage (1440 y 375) y
revisión de logs de debug/código muerto.

Resultado: **build verde**, **binario con la UI nueva embebida** y
**191/191 checks de Playwright OK** (100 de regresión visual/a11y + 91 de
datos/estado y estados de carga/error).

---

## 1. Build del front

```bash
cd web && npm run build
```

- `tsc --noEmit` sin errores.
- `vite build` OK: 4838 módulos.
- Salida: `dist/assets/index-D0v2Rfc_.js` (724,44 kB, 207,57 kB gzip) y
  `dist/assets/index-CIyVLn81.css` (50,70 kB, 10,20 kB gzip).
- Único warning: el chunk JS supera los 500 kB. Es informativo y no bloquea;
  no se tocó el code-splitting en este plan.
- Log: `/tmp/opencode/fix-ui-step4-web-build.log`.

## 2. Build del binario con la UI embebida

```bash
make build GO=/usr/local/go/bin/go
```

- `make web` regeneró `web/dist` y lo copió a `internal/webui/dist`.
- `go build -o bin/nexusd ./cmd/nexusd` OK con Go 1.26.5.
- `bin/nexusd`: 29.820.937 bytes, sha256
  `c95e8b594cb017bff043c41228f8a3a52754fcdfb0e5d5aa60afe8ddf362b111`.
- Nota de entorno: `make` a secas falló en esta shell no-login porque `go` no
  estaba en `PATH`; con `GO=/usr/local/go/bin/go` compila. En una shell de login
  (`~/.bashrc` agrega `/usr/local/go/bin`) no hace falta el override.

**Cómo se comprobó el embed real:**

1. Se copió `data/` a `/tmp/opencode/nexus-step4-data/` (la base original no se
   tocó) y se levantó el binario nuevo en `127.0.0.1:8081` **desde un cwd sin
   `web/dist`** y **sin `NEXUS_WEB_DIR`**, para forzar la rama `webui.FS`.
2. `GET /` devolvió `index-D0v2Rfc_.js` y `index-CIyVLn81.css`.
3. El JS servido es **byte a byte** igual a
   `internal/webui/dist/assets/index-D0v2Rfc_.js` (sha256
   `36ef6c149c69e4e0410b647ca1bcc2fba6dd2af3a4e53e6f24629dd4a8541c86`).
4. `index.html` servido coincide con `internal/webui/dist/index.html`.
5. El hash del bundle aparece dentro del binario
   (`grep -a index-D0v2Rfc_.js bin/nexusd`).
6. El bundle contiene los strings nuevos: «No pude cargar los proyectos»,
   «opencode sin conexión», «Cargando conversación…», «sin guardar»,
   «Volver al inicio».

El daemon principal de `:8080` se dejó corriendo sin reiniciar (sirve
`web/dist` del disco). El binario nuevo queda listo en `bin/nexusd`; al
reiniciar el servicio toma el embed.

## 3. Recorrido de las 8 pantallas

Automatizado con Playwright/Chromium contra el binario embebido de `:8081`,
locale `es-AR`, TZ `America/Argentina/Buenos_Aires`, 1440×900 y 375×812.

### 3.1 Regresión visual/a11y (suite del paso 3, ahora contra el embed)

**100/100 checks OK.**

- Las 8 rutas cargan a 1440 y 375 sin overflow horizontal (`scrollWidth <=
  innerWidth` en todas).
- Tabs del proyecto (7) con panel visible, tabla del planner en cards a 375,
  sin scroll horizontal, fechas presentes y cabeceras `scope="col"`.
- Plan/Run mobile sin overflow; track con wrap; checkbox fuera del link.
- Sidebar a 44 px, FAB sin tapar acciones en ninguna ruta ni tab.
- Modal con `role="dialog"`, `aria-modal`, label, focus trap, Escape y retorno
  de foco; picker anidado cierra solo con el primer Escape.
- Contraste AA sin fallos en las 8 rutas; botones con nombre accesible.
- `prefers-reduced-motion` desactiva animaciones.
- Capturas: `evidencia/paso-4/*-1440.png` y `*-375.png`.
- `pageerror`: 0. Requests fallidos inesperados: 0.

### 3.2 Datos/estado y casos del triage

**91/91 checks OK.**

| Caso | Verificación |
|---|---|
| UI-01 cruce A→B | A demorado 1,6 s + navegación a B: header y tarea de B, nunca los de A. |
| UI-02 Alertas A→B | A `-111`, B `-222`; Guardar deshabilitado; el `PUT` sale a `proj-b` con `chat_id -333`. |
| UI-03 API caída | Sigue en `/`, muestra error y Reintentar; no inventa «0 proyectos» ni onboarding. |
| UI-04 carga | Spinner en las 8 pantallas y **cero** mensajes de vacío antes de la respuesta. |
| UI-04 vacío | Telegram, Secretos, MCP, Asistente, Proyecto y Plan muestran su vacío recién con la respuesta OK. |
| UI-05/08 Plan | Salir con cambios pide confirmación (Cancelar conserva); Guardar desde el paso 3 sigue en el paso 3 y deshabilita Guardar. |
| UI-07 Vence | Tarea `2026-12-12T00:00:00Z` → «12 dic» y modal `2026-12-12`, en TZ -03. |
| UI-09 Runs | La fila muestra «Fix bugs UI», no la etapa `triage`. |
| UI-10/11 errores | 500 visible en MCP, Asistente, Telegram, Secretos, Proyecto y en `PATCH` de tarea; el estado vuelve atrás; Reintentar/Refrescar limpia el error viejo. |
| UI-12 opencode | Con `/api/opencode/status` fallando, sidebar y Home dicen «opencode sin conexión» también después de 5 s. |
| UI-13 404 | Proyecto/Plan/Run: mensaje de dominio + «Volver al inicio». |
| UI-14 polling | Con un plan `running`: 3 lecturas del proyecto en 5,3 s; modelos/skills/secretos **1** cada uno. |
| UI-15 secretos | Global sin tacho en Proyecto; el de proyecto sí lo tiene; tacho con `aria-label`. |
| Volumen | 40 tareas / 15 planes / 30 runs sin overflow a 1440 ni a 375. |
| Embed | Sin `web/dist` en cwd; asset servido = asset embebido; index coincide. |

Logs: `/tmp/opencode/fix-ui-step4-base-final.log` y
`/tmp/opencode/fix-ui-step4-data-final.log`.

## 4. Logs de debug y código muerto

- `git diff -- web/src` no agrega `console.log`, `console.debug`, `debugger`
  ni comentarios `TODO`/`FIXME`/`XXX`/`HACK`.
- `tsc --noEmit --noUnusedLocals --noUnusedParameters` pasa limpio.
- Limpieza hecha en este paso: se quitó la función sin uso `modelOptions` de
  `PlanPage.tsx` y los imports de iconos sin uso `CalendarBlank`,
  `CheckCircle`, `Circle` y `Clock` en `ProjectPage.tsx`. No cambian el bundle
  final (Vite ya los tree-shakeaba); solo dejan el fuente sin ruido.
- No se tocó el backend, no se borraron runs y no se regeneró `data/`.

## 5. Bugs / observaciones que quedan abiertos

1. **UI-15 backend:** `DELETE /api/secrets/{id}` (`deleteSecretByID`) sigue sin
   validar `scope`. La UI ya no ofrece borrar globales desde Proyecto, pero un
   cliente directo de la API todavía puede hacerlo. Requiere fix de backend.
2. **Runs limitados a 30 sin aviso:** `ListRuns(..., 30)`; la UI no indica
   «últimos 30» ni pagina. Observación de producto, no de UI pura.
3. **`project_loaded` siempre `true`:** el bloque «Todavía no hay secretos
   cargados» queda inalcanzable. Es backend.
4. **Bundle > 500 kB:** warning de Vite. No bloquea; evaluar code-splitting en
   otro plan.
5. **Build embebido acumula assets viejos:** `cp -a web/dist/.` no limpia
   `internal/webui/dist`, así que el binario lleva hashes antiguos (solo el
   índice actual se referencia). Infla el binario; conviene limpiar el destino
   en `make web`.
6. **Daemon de `:8080`:** sigue con el proceso viejo en memoria (sirviendo
   `web/dist`). Reiniciar el servicio para pasar al binario embebido nuevo.

## 6. Resumen (5 líneas)

1. `npm run build` y `make build GO=/usr/local/go/bin/go` verdes; warning único de chunk > 500 kB.
2. El binario nuevo se probó sin `web/dist` ni `NEXUS_WEB_DIR` y sirve el bundle embebido byte a byte.
3. Playwright contra el embed: 100/100 visual/a11y y 91/91 datos/estado, a 1440 y 375.
4. Los 19 hallazgos del triage quedan cerrados en UI; solo siguen observaciones de backend/build.
5. Sin logs de debug ni código muerto agregado; `data/`, runs y backend intactos.
