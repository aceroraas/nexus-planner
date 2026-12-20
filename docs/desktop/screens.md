# Pantallas de Nexus Desktop

Inventario del UI actual y su traducción nativa. Cada pantalla indica qué
existe hoy, qué debe conservar el cliente, qué gana con ser nativo y en qué
prioridad entra.

Prioridades:

- **P0**: sin esto el MVP no se puede usar ni instalar.
- **P1**: paridad de configuración y operación diaria.
- **P2**: extras que justifican el cliente pero no bloquean el MVP.

## Shell global

**Hoy:** sidebar de 264 px con marca, Nuevo proyecto, Asistente, Telegram,
Decisiones con Jev, Secretos, Skills, MCP, lista de proyectos y estado de opencode. El contenido va
a la derecha. El asistente flotante aparece en todas las rutas menos
`/assistant`. Toast de respuesta en segundo plano. Presencia para saber si la
ventana está visible.

**Nativo:**

- Ventana principal 1280×800, mínimo 1024×700, high-DPI.
- Sidebar colapsable de 240–280 px.
- Barra superior con título de pantalla, breadcrumb y acciones.
- Barra inferior de estado: opencode, daemon, red, runs activos, permisos
  pendientes.
- Panel contextual derecho opcional para asistente, permisos o detalle.
- `Ctrl+K` command palette.
- `F6`/`Ctrl+1..9` navegación por secciones.
- Estado offline visible, con reconexión.

**Prioridad:** P0.

---

## 1. Primer arranque y conexión

**Ruta actual:** no existe; el navegador pide Basic Auth.

**Para qué:** dejar el cliente listo sin editar archivos a mano.

**Nativo:**

- Detectar `nexusd` en el equipo.
- Si no corre, ofrecer iniciarlo o elegir la ruta del binario.
- Elegir puerto; default `8080`; probar health.
- Pedir/crear la password de Nexus o leer `nexusd.env`.
- Guardar la credencial en el keyring del sistema.
- Detectar opencode y su versión.
- Probar un proyecto de ejemplo o abrir el primero.
- Mostrar diagnóstico: daemon, opencode, carpeta de datos, logs.

**Estados:** detectando, no encontrado, password incorrecta, puerto ocupado,
opencode ausente, listo, error con “Reintentar” y “Abrir logs”.

**Prioridad:** P0.

---

## 2. Inicio / Proyectos

**Ruta actual:** `/` (`web/src/pages/HomePage.tsx`).

**Para qué:** ver el estado del sistema y entrar a un proyecto.

**Hoy:**

- Header “Proyectos”, botón Asistente, Nuevo proyecto.
- Tarjeta de estado de opencode: online/offline, URL, versión, update
  disponible, Abrir UI, copiar CLI, actualizar, changelog.
- Grid de proyectos con nombre, descripción y path.
- Estados de carga, sin proyectos, error y reintento.

**Nativo:**

- Header con saludo operativo y estado de opencode.
- Acciones rápidas: Nuevo proyecto, Abrir carpeta, Asistente, Último run.
- Grid o lista de proyectos; toggle grid/lista.
- Cada proyecto: nombre, path, brief corto, último run, permisos pendientes,
  cambios de carpeta (P2).
- Context menu: Abrir, Editar, Analizar carpeta, Revelar en Explorer,
  Copiar path, Borrar (handoff con confirmación).
- Drag & drop de una carpeta sobre la ventana para crear proyecto.

**Ventaja nativa:** folder picker, drag & drop con path real, notificación de
cambios, abrir en Explorer.

**Prioridad:** P0.

---

## 3. Nuevo proyecto

**Hoy:** modal (`NewProjectModal` en `web/src/App.tsx`).

**Para qué:** registrar una carpeta como proyecto y generar su brief.

**Hoy:**

- Nombre.
- Selector de proyectos abiertos en opencode.
- Ruta escrita a mano.
- Analizar carpeta.
- Brief de hasta 2.000 caracteres.
- Preview de stack/key dirs.
- Crear.

**Nativo:**

- Wizard de 3 pasos: carpeta → brief → confirmar.
- **Elegir carpeta** con diálogo nativo; también arrastrar carpeta.
- Detectar nombre del proyecto desde la carpeta.
- Analizar en segundo plano con progreso.
- Preview del brief, stack, carpetas clave y comandos.
- Advertir si la carpeta ya es proyecto o si no existe.
- Crear y navegar al proyecto.

**Ventaja nativa:** ruta real, sin escribir paths, análisis local, drag & drop.

**Prioridad:** P0.

---

## 4. Proyecto / Tareas

**Ruta actual:** `/projects/:id`, tab `planner`
(`web/src/pages/ProjectPage.tsx`).

**Para qué:** ver y operar los objetivos del proyecto.

**Hoy:**

- Header: path, nombre, brief, Editar, Refrescar, Borrar proyecto.
- Tabs: Tareas, Planes, Runs, Secretos, Automatizaciones, Disparadores,
  Permisos, Alertas.
- Tabla de tareas: estado, prioridad, vence, plan, acciones.
- Acciones: ejecutar, editar, borrar.
- Empty/loading/error.

**Nativo:**

- Tabla virtualizada con columnas configurables.
- Filtros: estado, prioridad, vencimiento, con/sin plan, repetición.
- Búsqueda y command palette.
- Fila seleccionable con panel de detalle a la derecha.
- Acciones inline y context menu.
- “Nueva tarea” con editor lateral, no modal pesado.
- Handoff de borrado con confirmación en la app.
- Estado de watcher de carpeta si está activo (P2).

**Ventaja nativa:** tabla rápida, teclado, context menu, drag para reordenar
prioridad (P2).

**Prioridad:** P0.

---

## 5. Editor de tarea

**Hoy:** `TaskModal` en `ProjectPage.tsx`.

**Para qué:** definir el objetivo y cómo se ejecuta.

**Hoy:**

- Objetivo.
- Detalle / criterios de aceptación.
- Estado, prioridad, vencimiento.
- Tipo: con plan o directa.
- Repetición.
- Plan asociado.
- Instrucción directa, directorio, modelo, esfuerzo.
- Secretos y skills.
- Imágenes adjuntas: hasta 6, 8 MB, `image/*`; se guardan en el núcleo y el
  runner las pasa a cada paso. **Implementado en `v0.3.0`.**
- Guardar/Cancelar.

**Nativo:**

- Panel lateral o ventana hija, con secciones colapsables.
- Objetivo arriba, criterios aparte.
- Selector de plan con búsqueda y preview.
- Model picker con buscador y filtros free/audio/image.
- Skill picker multiselect.
- Secret picker con nombres, nunca valores.
- Validación inline y resumen de errores.
- Guardar con `Ctrl+S`; advertir cambios sin guardar.

**Prioridad:** P0.

---

## 6. Proyecto / Planes

**Ruta actual:** `/projects/:id`, tab `plans`.

**Para qué:** ver los carriles disponibles y crear/editar planes.

**Hoy:**

- Cards de plan: nombre, descripción, pasos, estado del último run, modelo.
- Acciones: Abrir plan, Último run, Ejecutar, Borrar.
- Nuevo plan modal (nombre, estrategia/criterios).

**Nativo:**

- Lista de planes con búsqueda y filtro por estado.
- Card con recorrido resumido y último run.
- Preview de pasos al seleccionar.
- “Nuevo plan” en panel lateral.
- Context menu: Abrir, Ejecutar, Duplicar (P2), Borrar (handoff).

**Prioridad:** P0.

---

## 7. Editor de plan

**Ruta actual:** `/plans/:id` (`web/src/pages/PlanPage.tsx`).

**Para qué:** diseñar el carril completo antes de ejecutarlo.

**Hoy:**

- Título editable.
- Guardar / Ejecutar.
- Banner del último run.
- Modelo y esfuerzo por defecto.
- Recorrido (track).
- Lista de pasos con etapas, reordenar, agregar, quitar.
- Detalle del paso: título, etapa, instrucción, directorio, modelo, esfuerzo,
  skills, secretos, aprobación humana.
- Dirty state y bloqueo de salida.

**Nativo:**

- Layout de tres columnas: lista de pasos, inspector del paso, preview del
  recorrido.
- Reordenar pasos con drag & drop y teclado (`Alt+↑/↓`).
- Agregar/duplicar/eliminar paso.
- Etapas como secciones colapsables.
- Model picker, skill picker y secret picker nativos.
- Editor de instrucción con monospace y medidas legibles.
- Autosave opcional (P2) o guardado explícito con `Ctrl+S`.
- Ejecutar con validación previa: pasos vacíos, modelo, directorio.
- Salir con cambios sin guardar: diálogo nativo.

**Ventaja nativa:** drag & drop, ventana amplia, inspector fijo, menos scroll.

**Prioridad:** P0.

---

## 8. Proyecto / Runs

**Ruta actual:** `/projects/:id`, tab `runs`.

**Para qué:** historial y control de ejecuciones.

**Hoy:**

- Lista de runs con estado, título, plan, fecha, tokens/costo.
- Selección múltiple y borrado masivo.
- Borrar todos.
- Abrir run.

**Nativo:**

- Tabla con filtros por estado, plan, tarea y fecha.
- Selección con teclado y acciones masivas.
- Context menu: Abrir, Reintentar, Cancelar, Borrar (handoff).
- Badge de run activo en sidebar/tray.
- Notificación nativa al terminar.

**Prioridad:** P0.

---

## 9. Run

**Ruta actual:** `/runs/:id` (`web/src/pages/RunPage.tsx`).

**Para qué:** ver una ejecución paso a paso, intervenir y entender el resultado.

**Hoy:**

- Header con título, estado, progreso, trigger, hora.
- Reintentar, Cancelar, Borrar run.
- Permisos de opencode con Permitir una vez / siempre / Rechazar.
- Track de pasos.
- Métricas: entrada, salida, costo, inicio.
- Detalle del paso: instrucción, modelo, skills, secrets, aprobación,
  reintento.
- Sesión de opencode en vivo: mensajes, tool calls, errores.
- Análisis del asistente y chat del run.

**Nativo:**

- Split view: track/lista de pasos a la izquierda, detalle a la derecha.
- Permisos como banner sticky o notificación nativa; click abre la app.
- Sesión en vivo con autoscroll y pausa.
- Métricas con tooltips y comparación con intentos previos.
- Reintentar desde paso fallido con confirmación.
- Cancelar con confirmación.
- Borrar run: handoff con link a la UI (no borrar por chat).
- Notificación nativa al completar/fallar.
- Mini ventana “Run siempre arriba” (P2).

**Prioridad:** P0.

---

## 10. Asistente

**Ruta actual:** `/assistant` (`web/src/pages/AssistantPage.tsx`).

**Para qué:** conversar con Nexus + opencode, crear/editar cosas y pedir ayuda.

**Hoy:**

- Chat con Markdown.
- Adjuntos por data URL.
- Modelo y esfuerzo.
- Filtros free/audio/imagen.
- Limpiar chat.
- Reenviar y Deshacer el último turno del chat con confirmación de alcance
  (revert nativo de opencode; Deshacer devuelve el texto al composer si está vacío).
- Botón Flotante.
- Tour inicial.
- Avisos en segundo plano y Telegram.

**Nativo:**

- Ventana principal de asistente.
- Panel lateral con contexto de la página actual.
- Adjuntos por drag & drop con path real.
- Model picker con búsqueda.
- Historial y búsqueda.
- Tarjetas de acciones con “Abrir” / “Ir a decidir”.
- Permisos del asistente global en el chat.
- Notificación nativa cuando termina si la ventana no está activa.
- Atajo global para abrir el asistente. **Implementado en `v0.3.0`.**
- Imágenes adjuntas con preview, límite de tamaño y capacidad `image` del
  modelo. **Implementado.**

**Prioridad:** P0.

---

## 11. Asistente flotante / always-on-top

**Hoy:** FAB global y panel flotante; PiP en Chrome/Edge.

**Para qué:** consultar sin salir de la pantalla actual.

**Nativo:**

- Ventana secundaria always-on-top, sin robar foco.
- Tamaño y posición persistentes.
- Contexto de la ventana activa de Nexus.
- Atajo global.
- Notificación/badge de respuesta.
- Cerrar con `Esc`; abrir con `Ctrl+Shift+Space` (P1).

**Ventaja nativa:** always-on-top real, atajo global, notificación, sin
restricciones de PiP.

**Prioridad:** P1 (la base del chat es P0).

---

## 12. Telegram / Canales

**Ruta actual:** `/channels` (`web/src/pages/ChannelsPage.tsx`).

**Para qué:** configurar bots globales de Telegram.

**Hoy:**

- Lista de bots: nombre, chat, estado, token oculto.
- Crear/editar/borrar.
- Token de bot y chat ID.
- Autocompletado desactivado.

**Nativo:**

- Lista de bots con estado de conexión.
- Formulario con token enmascarado y sin autofill.
- Guardar token en el keyring o en la DB cifrada existente.
- Probar bot/chat.
- Deep link a la conversación de Telegram (P2).

**Hecho (P1 entrega 2):** lista de bots globales con estado honesto
(activo/pausado, `token_set`, chat vinculado o esperando el primer
mensaje), conectar/editar con token enmascarado que nunca se muestra
(vacío al editar conserva el guardado), chat opcional, activar/pausar y
borrado con confirmación. Sin «probar bot/chat»: la API no lo ofrece.
Cambiar token/chat de un bot activo avisa pausar/activar o reiniciar
`nexusd`. Deep link sigue P2.

**Prioridad:** P1.

---

## 12.b Decisiones con Jev

**Ruta actual:** `/jev` en la web; sidebar **Decisiones con Jev** en desktop.

**Para qué:** activar y probar la capacidad opcional Jev (TypeSafe vía
OpenRouter) sin que afecte a quien no la usa.

**Hecho (Entrega 1):** estado cacheado sin key (`Jev no configurado`),
activación con API key de OpenRouter enmascarada, prueba contra el proveedor
antes de guardar (solo un resultado positivo cifra y persiste la key), botón
Probar conexión, quitar key y estados claros de error (key rechazada, sin
acceso, sin saldo, sin conexión/timeout). La key nunca vuelve por API.

**Hecho (Entrega 2):** selector de modo Jev por proyecto (`off`/`shadow`/`on`) en
Proyecto, y en plan y paso con herencia visible; el runner en sombra pide el
juicio al terminar cada paso y lo muestra en el run (probabilidad, umbral 0.90,
acción propuesta, modo y fallback si Jev falla) sin alterar el resultado.

**Hecho (Entrega 3):** modo `on` aplica la decisión si supera el umbral 0.90:
continuar, reintentar con topes duros (2 por paso, 5 por run), escalar a modelo
fuerte (`NEXUS_JEV_STRONG_MODEL`) o pedir humano (pausa `waiting_approval`,
botones de continuar/rechazar y notificación por Telegram). El run muestra el
historial de intentos y decisiones aplicadas o salteadas con su motivo.

**Hecho (Entrega 4):** clasificación transitorio/permanente de fallos antes de
continuar/reintentar/escalar; seguridad de permisos con **allowlist
determinística primero** (tests/builds, git de lectura, lectura, edit/write
dentro del proyecto sin `.git`/`.env`/credenciales): lo desconocido/destructivo
va directo a humano sin preguntar a Jev; solo lo allowlisted puede recibir
`once` con riesgo bajo ≥ 0.90. En sombra los permisos se clasifican/auditan sin
aplicar. Circuit breaker de Jev (3 fallos / 30 s, sonda al enfriar).

**Hecho (Entrega 5):** ruteo de modelo económico/fuerte antes de cada paso
(`jev_routing`, sombra registra / activo aplica; un modelo fijado explícito en
paso o plan gana) y **Revisar con Jev** en el plan: historial, costo total,
promedio real por run completado, costo Jev (paso+ruteo+permisos), señales y
sugerencia `keep`/`adjust`/`human` sin editar el plan.

**Hecho (Entrega 6):** tarjeta de calibración en la pantalla Jev con criterio
escrito de activación manual, tipos y cotas FP 95%; cada decisión del run
muestra resultado real (`correcto`/`incorrecto`/`inconcluso`) y daño de
permisos. La web además permite elegir proyecto y exportar JSONL.

**Hecho (Entrega 7):** etiqueta determinística (`destructivo`/`manual`/
`allowlisted`) y su motivo en los permisos pendientes del asistente, visible sin
key; el asistente aplica el mismo flujo de allowlist/Jev en modo sombra/on.

**Hecho (Entrega 8):** tarjeta de análisis tipado en el run (causa, ajuste,
reintento, paso débil, si reemplazó al análisis LLM, costo y resultado real).

**Hecho (E6 telemetría, 2026-12-15):** panel **Telemetría para mejoras** en
Decisiones con Jev con estado, preferencia explícita/default según key Jev,
ventana, retención 365 días, contadores, toggle, **Borrar telemetría guardada**
(solo registros simples) y **Vaciar aprendizaje** (borrado total manual con
confirmación, incluida auditoría de seguridad). Calibración ampliada por tipo y
bucket con FN, gate humano, fallbacks por motivo, latencia, cota Wilson y línea
base de éxitos; run muestra caché/razonamiento, intento/reintento, esperas y
decisiones humanas.

**Prioridad:** completo (seguimiento de resultados con runs reales).

---

## 13. Secretos globales

**Ruta actual:** `/secrets` (`web/src/pages/SecretsPage.tsx`).

**Para qué:** variables cifradas compartidas por proyectos.

**Hoy:**

- Lista de secretos globales (nombre, valor oculto).
- Agregar con prefijo `NEXUS_GLOBAL_`.
- Borrar.
- Validación de nombre.
- Sin autofill.

**Nativo:**

- Lista con búsqueda.
- Formulario con prefijo fijo y valor enmascarado.
- “Mostrar” solo si el usuario lo pide y con confirmación (P2).
- Confirmación de borrado.
- Copiar nombre, nunca valor.

**Prioridad:** P1.

---

## 14. Proyecto / Secretos

**Ruta actual:** `/projects/:id`, tab `secretos`.

**Para qué:** credenciales de un proyecto.

**Hoy:**

- Lista de secretos de proyecto y globales.
- Los globales se editan en Secretos globales.
- Agregar con prefijo `NEXUS_`.
- Borrar solo los del proyecto.

**Nativo:**

- Misma lista con badge `global` / `proyecto`.
- Formulario inline.
- Advertir que un secreto de proyecto pisa al global.
- Confirmación de borrado.

**Prioridad:** P1.

---

## 15. Skills

**Ruta actual:** `/skills` (`web/src/pages/SkillsPage.tsx`).

**Para qué:** ver el catálogo global/proyecto y buscar skills.

**Hoy:**

- Selector Global / proyecto.
- Buscador.
- Lista con nombre, descripción, path, badge global/proyecto.
- Agregar con IA, Buscar con IA, Refrescar.

**Nativo:**

- Árbol global/proyecto o lista con filtros.
- Búsqueda con command palette.
- Abrir carpeta de la skill.
- Preview de SKILL.md.
- Agregar/editar con asistente.
- `find-skills` integrado.

**Prioridad:** P1.

---

## 16. MCP

**Ruta actual:** `/mcp` (`web/src/pages/MCPPage.tsx`).

**Para qué:** leer y editar la config global de MCP de opencode.

**Hoy:**

- Lista de servidores: nombre, tipo, estado, comando/URL.
- Agregar manual / con IA.
- Editar/eliminar.
- Form local/remoto, environment/headers, activo.
- Masking de valores sensibles.
- Backup `.nexus.bak`.

**Nativo:**

- Lista con estado connected/disconnected.
- Formulario local/remoto.
- Mostrar path de `opencode.json`.
- Abrir carpeta de config.
- Confirmación antes de borrar.
- No mostrar valores sensibles.

**Prioridad:** P1.

---

## 17. Proyecto / Automatizaciones

**Ruta actual:** `/projects/:id`, tab `automations`.

**Para qué:** ver y controlar automatizaciones de opencode.

**Hoy:**

- Lista de automatizaciones con estado, trigger, última salida.
- Refrescar, pausar/activar, ejecutar.
- Aviso si opencode no las expone.

**Nativo:**

- Lista con estado y última ejecución.
- Acciones nativas; sin crear/editar (sigue en opencode).
- Link a opencode.
- Notificación de fallo (P2).

**Hecho (P1 entrega 2):** lista con horario, estado, ejecuciones,
última/próxima y salida resumida; pausar/activar/ejecutar ahora;
refrescar. Con opencode viejo (`available:false`) o caído se muestra el
estado en español con el detalle del daemon y reintento, sin esconder
los disparadores. Sin crear/editar (sigue en opencode) y sin link a
opencode.

**Prioridad:** P1.

---

## 18. Proyecto / Disparadores

**Ruta actual:** `/projects/:id`, tab `triggers`.

**Para qué:** programar intervalos o webhooks de Nexus.

**Hoy:**

- Lista con nombre, tipo, destino, próximo run, URL webhook.
- Pausar/activar, borrar.
- Formulario: nombre, tipo, destino, intervalo.
- Copiar webhook.

**Nativo:**

- Lista con switches.
- Formulario con selector de plan/tarea.
- Copiar URL con un click.
- Confirmación de borrado.
- Notificación si un disparador falla (P2).

**Hecho (P1 entrega 2):** lista con tipo, destino, estado,
último/próximo run y URL de webhook completa con copiar (portapapeles
confidencial); activar/pausar con el PATCH de `enabled`; borrado con
confirmación; formulario nombre/tipo/destino (plan o tarea directa)/
intervalo con validación en español. Editar no existe en la API: la
pantalla dice que se borra y se crea otro.

**Prioridad:** P1.

---

## 19. Proyecto / Permisos

**Ruta actual:** `/projects/:id`, tab `permisos`.

**Para qué:** ver y revocar políticas “Permitir siempre”.

**Hoy:**

- Lista de tools permitidas.
- Revocar.
- Explicación de una vez vs siempre.

**Nativo:**

- Lista con tool, efecto, fecha.
- Revocar con confirmación.
- Enlace a la política de opencode.
- Badge en sidebar si hay permisos activos.

**Hecho (P1 entrega 3):** pantalla Permisos del proyecto con las
políticas guardadas (tool + «permitido siempre»), revocado con
confirmación y vacío/error con reintento. La API solo expone listar y
revocar: crear/editar a mano y la fecha de guardado no existen, y la
pantalla lo dice en vez de fingirlos. Los pedidos pendientes se
responden en el run (una vez/siempre/rechazar), que es a donde llevan
la bandeja, las notificaciones y `nexus://runs/<id>`.

**Prioridad:** P1.

---

## 20. Proyecto / Alertas

**Ruta actual:** `/projects/:id`, tab `telegram`.

**Para qué:** configurar avisos de Telegram del proyecto.

**Hoy:**

- Activar/desactivar.
- Chat propio o global.
- Avisar éxito/fallo/aprobación/avance.
- Formulario con chat ID.

**Nativo:**

- Panel con switches.
- Selector de chat global o propio.
- Probar aviso.
- Estado de vinculación del bot.
- Sin autofill.

**Hecho (P1 entrega 2):** panel con switches y chat propio/global,
defaults del daemon visibles y línea de estado en vivo (si saldrían las
alertas y a qué chat, o por qué no). Sin «probar aviso»: la API no lo
ofrece. En la misma pantalla, los canales legacy del proyecto rotulados
sin uso —el bot solo pollea los globales— con borrado para limpiarlos.

**Prioridad:** P1.

---

## 21. Ajustes de la app

**Ruta actual:** `/settings` (sidebar **Ajustes**).

**Para qué:** controlar el cliente y su relación con el daemon.

**Nativo:**

- Conexión: host, puerto, password, probar.
- Daemon: ruta de `nexusd`, iniciar/detener, iniciar con el sistema.
- opencode: ruta, versión, estado, actualizar.
- Apariencia: tema, densidad, tipografía, accent del sistema.
- Bandeja: mostrar icono, minimizar a bandeja, cerrar a bandeja.
- Notificaciones: activar, sonido, solo cuando no está activa.
- Atajos: asistente global, command palette.
- Updates: versión de suite/daemon, buscar, instalar, reiniciar; el update
  reemplaza desktop + daemon + web y conserva datos.
- Datos: abrir carpeta de datos, logs, backup.

**Prioridad:** P0 (versión mínima: conexión, opencode, updates).

---

## 22. Acerca de / actualizaciones

**Ruta actual:** dentro de **Ajustes → Actualizaciones**.

**Para qué:** versión, changelog, estado del updater.

**Nativo:**

- Versión del cliente, daemon y opencode.
- Buscar actualización.
- Descargar/instalar con progreso.
- Changelog.
- Licencias.
- Diagnóstico y logs.

**Prioridad:** P0 (básico), P1 (updater completo).

---

## 23. Bandeja y notificaciones

**Ruta actual:** no existe.

**Para qué:** operar Nexus sin abrir la ventana.

**Nativo:**

- Icono de bandeja con estado: idle, run activo, permiso pendiente, error.
- Menú: Abrir Nexus, Asistente, Runs activos, Aprobar permisos, Salir.
- Click en notificación: abre el run/proyecto/pantalla exacta.
- Notificaciones: run terminado, run fallido, aprobación pendiente, permiso
  pendiente, respuesta del asistente.
- No notificar si la ventana está activa y enfocada (configurable).

**Hecho (P1 entrega 3):** icono por estado (ámbar si algo espera
decisión), tooltip y menú con aprobaciones y permisos contados por
separado —incluidos los pedidos dentro de runs activos, que el watcher
lee de `/api/runs/{id}/permissions`—, cada decisión pendiente como ítem
que abre el run exacto o el asistente, notificaciones sin duplicar y
sin suprimir cuando la ventana está oculta o sin foco, y presencia
(`/api/presence`) para que Telegram no duplique. Decidir desde el menú
sigue sin hacerse: el menú navega a donde se decide con contexto.
Cerrar a bandeja no existe todavía (cerrar la ventana sale de la app).

**Prioridad:** P0 para notificaciones, P1 para menú completo.

---

## 24. Command palette / búsqueda global

**Estado:** implementado en desktop: `Ctrl+K` o **Buscar…** en la sidebar.

**Para qué:** navegar y actuar sin mouse.

**Nativo:**

- `Ctrl+K`.
- Buscar proyectos, planes, tareas, runs, skills, MCP, secretos, Telegram,
  permisos del proyecto y automatizaciones.
- Acciones: nuevo proyecto, nueva tarea, nuevo plan, ejecutar plan, abrir
  asistente, secretos, skills, MCP, Telegram, logs, ajustes, alertas/permisos
  del proyecto y automatizaciones.
- Resultados con tipo y path.

**Prioridad:** P2.

---

## 25. Vigilancia de carpetas

**Estado:** implementada en desktop: toggle por proyecto, badge `cambios`,
ignorados `.git`, `node_modules`, `dist`, `build` y `vendor`, y preview de
brief sin ejecutar runs automáticamente.

**Para qué:** saber que el proyecto cambió y mantener el brief al día.

**Nativo:**

- Watch por proyecto, opt-in.
- Ignorar `.git`, `node_modules`, `dist`, `build`, `vendor`.
- Debounce.
- Badge “cambios” en el proyecto.
- Ofrecer “Analizar carpeta” o “Actualizar brief”, no ejecutar runs solo.
- Notificación nativa opcional.

**Prioridad:** P2.

---

## 26. Logs

**Ruta actual:** `/logs` (sidebar **Logs**). Sin terminal.

**Para qué:** diagnosticar `nexusd` y opencode sin buscar archivos.

**Nativo:**

- Últimas 250 líneas del archivo `nexusd.log` o de
  `journalctl --user -u nexusd`.
- Incluye stdout/stderr de opencode cuando lo arranca el daemon.
- Copiar con secretos enmascarados.
- Refrescar. Si el daemon/opencode es externo, se indica la fuente.
- Sin terminal integrada: opencode ya tiene la suya.

**Prioridad:** implementado en `v0.3.0`.

---

## 27. Mini ventana de run

**Estado:** implementada en desktop (botón en Run y command palette).

**Para qué:** seguir un run mientras se trabaja en otra app.

**Nativo:**

- Ventana compacta always-on-top.
- Estado, paso actual, tokens, costo.
- Permiso pendiente con acciones.
- Abrir run completo.
- Cerrar/minimizar.

**Prioridad:** P2.

---

## Estados que toda pantalla debe cubrir

- **Loading:** skeleton o spinner con etiqueta.
- **Empty:** qué falta y acción primaria.
- **Error:** mensaje claro, detalle técnico opcional, Reintentar.
- **Offline:** daemon/opencode caído, reconexión automática.
- **Permission:** pedir permiso sin bloquear la navegación.
- **Dirty:** cambios sin guardar, confirmación al salir.
- **Success:** toast discreto, sin celebrar de más.
- **Disabled:** explicar por qué, no solo gris.
- **Long content:** truncar con tooltip y copiar path/ID.
- **High-DPI:** iconos y texto nítidos.
- **Reduced motion:** sin animaciones innecesarias.
- **Keyboard:** foco visible, orden lógico, `Esc`, `Enter`, `Ctrl+S`.

## Fuera del MVP

- Editar la UI web existente para que se parezca al cliente nativo.
- Duplicar la lógica del runner o del asistente.
- Modo servidor/remoto.
- Multiusuario.
- Sincronización en la nube.
- Reescribir todo el UI en una sola pasada.

El cliente nativo crece por pantallas, no por reescritura big-bang.
