# Contribuir a Nexus Planner

Nexus Planner nació de que existen IA gratis y opencode. La idea es simple:
úsalo, mejóralo y comparte lo que aprendas, sin que nadie se aproveche de
los demás. Se publica bajo Apache-2.0.

## Antes de empezar

- Nexus requiere **opencode** para ejecutar. Sin opencode la UI y el
  planner funcionan, pero los runs fallan con error controlado.
- Para compilar desde fuente necesitas Go 1.26+ y Node 22+.

## Desarrollo

```bash
make dev    # backend + Vite en 5173
make test   # tests Go con -race + build de la UI
make build  # binario con la UI embebida
```

## Cómo proponer un cambio

1. Abre un issue o comenta en uno existente si el cambio es grande, para
   acordar el alcance antes de escribir código.
2. Trabaja en una rama y abre un pull request contra `development`. Las
   features nuevas salen de `main`; las entregas continuas salen de
   `development`. Lo aprobado se acumula en `development` y solo pasa a `main`
   después de revisar y verificar todo development en verde.
3. El PR debe pasar el CI en verde: vet, tests con `-race`, build de la UI y
   builds de Linux y Windows. `VERSION` se sube una sola vez cuando
   `development` se promueve a `main`; las PR internas a `development` no
   necesitan bump.
4. Si corriges un bug, agrega un test de regresión que lo reproduzca.
5. Si cambias comportamiento, actualiza la documentación en el mismo PR
   (`README.md` y `docs/como-arrancar.md`). La doc no queda a medias.
6. Describe en el PR qué cambia, por qué y cómo lo verificaste.

## Estilo

- Go con `gofmt` y `go vet` limpios.
- Mensajes de error claros para el usuario; el detalle técnico va al log.
- Sin secretos en el repo: ni tokens, ni passwords, ni rutas personales.
