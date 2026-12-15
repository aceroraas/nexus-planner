# Decisiones con Jev (Jev Ready) — plan de entregas

Fecha: 2026-12-14
Estado: Entregas 1, 2 y 3 mergeadas en `development` (PR #29, #30 y #31).
Entregas 4 y 5 implementadas juntas en `feat/decisiones-con-jev-entrega-4-5`
(sale de `development`, PR pendiente de revisión) con `VERSION` `0.5.0`.

Flujo acordado: features nuevas salen de `main`, las entregas continuas salen
de `development`. Las PR se revisan contra `development`; cuando todo
`development` está en verde y aprobado pasa a `main`. Si una PR toca código de
la suite, sube `VERSION` según el guard del CI.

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
- **Estado mínimo:** solo el resumen necesario para juzgar; sin valores ni
  nombres de secretos agregados desde el vault, sin rutas locales innecesarias,
  sin repo completo. A OpenRouter viajan textos acotados y sin redacción:
  título/objetivo/salida truncada/error/tokens/costo; para permisos,
  acción/comando/recursos/mensaje; para ruteo, plan/etapa/objetivo; para
  revisión de plan, resumen de historial. No hay que poner secretos en
  instrucciones, salidas, comandos ni permisos.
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
      acotado, error si lo hubo, tokens y costo; sin valores ni nombres de
      secretos ni rutas innecesarias. El texto truncado que viaja a OpenRouter
      no se redacta (ver regla de privacidad).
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

### Entrega 3 — Activación con umbral (implementada en `feat/decisiones-con-jev-entrega-3`)

- [x] Modo `on`: continuar/reintentar/escalar/pedir humano según probabilidad y
      umbral 0.90 sobre `probabilities[choice]`.
- [x] Tope duro de reintentos por nodo (2) y por run (5), independientes de Jev;
      al tocar el tope sigue el comportamiento actual con motivo auditado.
- [x] Escalar a modelo fuerte con `NEXUS_JEV_STRONG_MODEL`, una vez por paso y
      respetando los topes; si falta, no adivina ni cae a un modelo más débil y
      lo audita como no aplicado.
- [x] Pedir humano pausa en `waiting_approval`, reusa el canal de aprobación
      existente (UI + Telegram) y al aprobar continúa / al rechazar falla. Un
      rechazo humano del gate previo es terminal: no se juzga ni registra Jev.
- [x] Fallback total ante error/timeout/umbral bajo, auditado; sin key no hay
      rastro.
- [x] Historial completo de decisiones por paso (`jev_decisions`) con acción
      aplicada o salteada y motivo; UI web y desktop muestran todos los intentos.
- [x] Tests: umbral, ramas continue/retry/escalate/human, tope por paso, tope
      por run, fallback, sin key, auditoría/costos/tokens previos.
- Aceptación: el mismo plan corre con Jev apagado, en sombra y activo, con
  resultados auditables.
- Nota de implementación: `VERSION` sube a `0.4.0` por el guard de CI del flujo
  `development`.

### Entrega 4 — Fallos y permisos (implementada en `feat/decisiones-con-jev-entrega-4-5`)

- [x] Circuit breaker de Jev: tras 3 fallos consecutivos del proveedor, corta
      llamadas automáticas durante 30 s y hace una sonda al enfriar; estado
      `breaker_open`/`breaker_until` visible en `/api/jev/status`.
- [x] Clasificación de fallo transitorio/permanente en la misma llamada de
      juicio (pregunta `failure_transient`); solo transitorio ≥ 0.90 habilita
      continue/retry/escalate, el resto (permanente o sin clasificar) mantiene el
      comportamiento actual con motivo auditado y los topes de E3 siguen
      mandando. `pedir humano` sigue disponible.
- [x] Pre-clasificación de riesgo de permisos (`low`/`dubious`/`high`):
      seguridad con **allowlist determinística primero** (tests/builds, git de
      lectura, lectura acotada sin globs ni recursión/hidden, flags allowlisted
      en pytest/grep/rg, edit/write dentro del proyecto resolviendo symlinks y
      sin `.git`/`.github`/`.env`/credenciales); lo desconocido/destructivo va
      directo a humano sin preguntar a Jev. Si pasa la allowlist, en modo `on` solo `low`
      ≥ 0.90 se responde `once`; dudoso, alto, fallback y debajo de umbral van a
      humano. En `shadow` se clasifican y auditan todos los permisos sin
      aplicar; auditoría en `jev_permissions` (allowlisted/destructive/riesgo).
- [x] Tests: fallo transitorio reintenta y completa, permanente/sin clasificar
      no reintenta, destructivos nunca auto-aprobados en `on`/`shadow`/`off`,
      dudoso/alto/umbral/fallback a humano, breaker fail-fast y recuperación.
- Aceptación: fallos transitorios no matan el run; destructivos siempre esperan
  humano.

### Entrega 5 — Ruteo de modelo y optimización de planes (implementada en `feat/decisiones-con-jev-entrega-4-5`)

- [x] Ruteo de modelo por nodo: pregunta `model_route` (económico/fuerte) con
      umbral 0.90 antes del paso; `shadow` registra sin aplicar, `on` aplica con
      `NEXUS_JEV_ECONOMIC_MODEL` / `NEXUS_JEV_STRONG_MODEL` salvo que paso o
      plan tengan un modelo fijado explícitamente (el explícito gana); auditoría
      en `jev_routing` visible en run web y desktop.
- [x] Historial determinístico por plan (`Store.PlanHistory`): runs, costo total,
      promedio por run completado usando solo costos de runs completados, costo
      Jev sumando decisiones de paso + ruteo + permisos, tokens,
      fallos/decisiones/ruteo por paso y señales repetidas.
- [x] Revisión de plan con Jev (`POST /api/plans/{id}/review` + botón **Revisar
      con Jev** web/desktop): sugerencia `keep`/`adjust`/`human` con umbral y
      fallback; sin key devuelve historial y señales sin errores ni llamadas.
- [ ] Validación con runs reales de que el ahorro de costo se sostiene en el
      tiempo (queda como seguimiento operativo, no bloquea la entrega).
- Aceptación: propuestas de ajuste y ahorro medibles sin cambiar la historia
  inmutable de runs pasados.

## Reglas de seguridad (todas las entregas)

1. Probabilidad de la opción elegida supera 0.90 para actuar; si no, decide el
   humano o el runner como hoy.
2. Modo sombra primero; activar `on` solo después de comparar contra humanos.
3. Auditoría de cada decisión en el run, visible en web y desktop.
4. Fallo seguro: timeout 2 s, sin reintentos de la llamada a Jev; fallback
   inmediato y registrado.
5. Estado mínimo acotado, documentado y sin valores ni nombres de secretos.
   Título, objetivo y salida truncada viajan sin redacción a OpenRouter.
6. Sin key: sin errores, sin toggles rotos, sin latencia ni rastro.
7. Desktop siempre por API HTTP, sin lógica duplicada en MyGo.

## Verificación por entrega

```bash
go test -race ./...
go vet ./...
cd web && npm run build
cd desktop && GOTOOLCHAIN=go1.27.3 go test -race ./... && GOTOOLCHAIN=go1.27.3 go vet ./...
```

Cada entrega va en su propia rama y PR chico contra `development`, con tests y
documentación actualizados en el mismo PR. Sin commit, push ni merge sin ok de
RAAS.
