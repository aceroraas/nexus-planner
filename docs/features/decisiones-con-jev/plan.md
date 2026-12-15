# Decisiones con Jev (Jev Ready) — plan de entregas

Fecha: 2026-12-14
Estado: Entrega 1 en PR #29 (`feat/decisiones-con-jev-entrega-1`); Entrega 2
implementada en `feat/decisiones-con-jev-entrega-2` (pendiente de PR tras el
merge de la Entrega 1); Entregas 3–5 pendientes, cada una en su propia rama/PR
contra `main`.

## Intención

**Decisiones con Jev** es una capacidad opcional, no una dependencia: donde
Nexus hoy decide de forma binaria o espera a un humano, Jev (el modelo de
decisiones de TypeSafe, servido por **OpenRouter**) devuelve una probabilidad
tipada y el código actúa según ella. Sin API key configurada, Nexus se comporta
exactamente igual que siempre: no hay llamadas, errores, toggles rotos ni
latencia extra.

### Decisiones cerradas por RAAS

- **Proveedor único por ahora:** OpenRouter.
  - Endpoint: `POST https://openrouter.ai/api/v1/decisions`.
  - Modelo fijo: `typesafe/jev-1.14` (no alias `jev-latest`).
- **Key:** configuración global única, tratada como la de Telegram pero cifrada
  con AES-256-GCM (vault). La API nunca devuelve el valor, solo `key_set`.
- **Activación:** al activar se piden credenciales (proveedor OpenRouter + API
  key), se prueba una llamada mínima de juicio y solo si es positiva se guarda
  todo como Jev activado. Si falla, no se guarda nada y se muestra el motivo.
- **Umbral de confianza:** **0.90**, aplicado sobre la probabilidad de la opción
  elegida (`probabilities[choice]`), nunca sobre `confidence`.
- **Modo sombra:** por proyecto; plan y nodo heredan y pueden sobrescribir.
- **Nombre visible en UI:** **Decisiones con Jev** (Jev Ready como alias interno
  de la función).
- **Fallo seguro:** timeout 2 s, sin reintentos de la llamada a Jev dentro del
  run; error/timeout = fallback al comportamiento actual, registrado.
- **Estado mínimo:** solo el resumen necesario para juzgar; sin secretos, sin
  rutas locales innecesarias, sin repo completo.
- **Nunca:** auto-aprobar acciones destructivas, quitar gates humanos existentes
  o reemplazar el modelo que ejecuta los nodos. Jev juzga, no trabaja.
- **Desktop:** paridad por API HTTP en cada entrega, sin duplicar lógica.

## Entregas

### Entrega 1 — Detección y configuración (implementada en `feat/decisiones-con-jev-entrega-1`)

- [x] Cliente HTTP tipado en `internal/jev`: request/response, Choice/Noul/Score,
      timeout 2 s, sin reintentos, errores claros en español.
- [x] Clasificación de acceso: sin key, key rechazada (401), sin acceso (403),
      sin saldo (402), rate limit (429), sin red/timeout, respuesta inválida.
- [x] Configuración global cifrada en SQLite/planner (`jev_config`) con
      proveedor, modelo, umbral 0.90, estado cacheado, latencia y última prueba.
- [x] Activación atómica: prueba primero, guarda solo si es positiva.
- [x] Prueba al guardar, `Startup` una vez al arrancar y `POST /api/jev/test`;
      `GET /api/jev/status` no llama al proveedor.
- [x] API: `GET /api/jev/status`, `POST /api/jev/activate`,
      `POST /api/jev/test`, `DELETE /api/jev/config`.
- [x] Web `/jev` y desktop: estado, key enmascarada, modal de activación,
      Probar conexión, Cambiar key, Quitar key.
- [x] Tests: cliente contra servidor falso (ok, 401/402/403/429, timeout, sin
      red, respuesta inválida), servicio, API, store, cliente desktop y pantalla
      desktop.
- [x] Docs actualizadas: README, `docs/como-arrancar.md`,
      `docs/desktop/screens.md`.
- Aceptación: sin key nada cambia; con key válida estado verde y latencia; con
  key mala motivo claro y no se persiste la key.

### Entrega 2 — Toggle heredable y modo sombra

- [x] Campo de modo Jev en proyecto, plan y nodo con herencia (`model`/`effort`
      como patrón). Modos: `off`, `shadow`, `on`; primer activado = `shadow`.
      Global desactivado por defecto; se activa por proyecto.
- [x] Runner: al terminar cada nodo con Jev en `shadow`, pregunta si cumplió el
      objetivo del paso (continuar / reintentar / escalar / pedir humano) y
      registra el juicio en el run sin actuar sobre el resultado.
- [x] Estado mínimo acotado: título y objetivo del paso, resumen de salida
      acotado, error si lo hubo, tokens y costo; sin secretos ni rutas
      innecesarias.
- [x] Auditoría por run/paso: pregunta, opciones, probabilidad, acción que habría
      tomado, modelo usado, costo del juicio y fallback/motivo.
- [x] UI del run (web y desktop): decisión visible con probabilidad y acción
      propuesta.
- [x] Cachear detección y actualizar cuando una llamada real falla; sin key no
      hay latencia ni registro.
- [x] Tests: herencia, sombra no altera resultado del run, fallback si Jev falla
      o tarda, timeout 2 s.
- Nota: `on` se guarda y elige el mismo camino de auditoría sin aplicar en esta
      entrega; la actuación real con umbral y topes es la Entrega 3.
- Aceptación: una semana de runs en sombra comparables contra decisiones
  humanas.

### Entrega 3 — Activación con umbral

- [ ] Modo `on`: continuar/reintentar/escalar/pedir humano según probabilidad y
      umbral 0.90.
- [ ] Tope duro de reintentos por nodo y por run (independiente de Jev).
- [ ] Notificación Telegram cuando Jev pide humano, reusando el canal existente.
- [ ] Fallback total ante error/timeout/umbral bajo, auditado.
- [ ] Tests: umbral sobre `probabilities[choice]`, bucle de reintentos cortado,
      fallback, auditoría completa.
- Aceptación: el mismo plan corre con Jev apagado, en sombra y activo, con
  resultados auditables.

### Entrega 4 — Fallos y permisos

- [ ] Clasificación de fallo transitorio/permanente antes de matar el run; solo
      lo transitorio se reintenta, con tope.
- [ ] Pre-clasificación de riesgo de permisos: riesgo bajo pasa, dudoso llega al
      humano, destructivo **siempre** humano.
- [ ] Tests de que ningún permiso destructivo se auto-aprueba en ningún modo.
- Aceptación: fallos transitorios no matan el run; destructivos siempre esperan
  humano.

### Entrega 5 — Ruteo de modelo y optimización de planes

- [ ] Sugerencia de modelo por nodo según dificultad juzgada.
- [ ] Análisis de historial de runs y decisiones para proponer ajustes de plan.
- [ ] Costo por plan terminado medible antes y después.
- Aceptación: propuestas de ajuste y ahorro medibles sin cambiar la historia
  inmutable de runs pasados.

## Reglas de seguridad (todas las entregas)

1. Probabilidad de la opción elegida supera 0.90 para actuar; si no, decide el
   humano o el runner como hoy.
2. Modo sombra primero; activar `on` solo después de comparar contra humanos.
3. Auditoría de cada decisión en el run, visible en web y desktop.
4. Fallo seguro: timeout 2 s, sin reintentos de la llamada a Jev; fallback
   inmediato y registrado.
5. Estado mínimo acotado, documentado y sin secretos.
6. Sin key: sin errores, sin toggles rotos, sin latencia ni rastro.
7. Desktop siempre por API HTTP, sin lógica duplicada en MyGo.

## Verificación por entrega

```bash
go test -race ./...
go vet ./...
cd web && npm run build
cd desktop && GOTOOLCHAIN=go1.27.3 go test -race ./... && GOTOOLCHAIN=go1.27.3 go vet ./...
```

Cada entrega va en su propia rama y PR chico contra `main`, con tests y
documentación actualizados en el mismo PR. Sin commit, push ni merge sin ok de
RAAS.
