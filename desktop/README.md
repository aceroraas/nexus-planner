# Nexus Desktop

Esqueleto del cliente nativo local de Nexus Planner. Usa Mygo y la API HTTP de
`nexusd`; no importa ni duplica el núcleo.

## Estado

- Ventana nativa con título.
- Cliente HTTP con Basic Auth.
- Health y listado de proyectos.
- Botón **Probar conexión**.
- Tests de vista y de API sin abrir ventana.

Todavía no hay navegación, folder picker, notificaciones ni instalador.

## Requisitos

- Go 1.27.3+ (`GOTOOLCHAIN=go1.27.3`).
- Mygo `v1.0.0-beta.13`.
- Para ejecutar la ventana en Linux: GTK 4.14+.
- En Windows no hace falta WebView2: es UI nativa.

## Desarrollo

```sh
cd desktop
GOTOOLCHAIN=go1.27.3 go test ./...
GOTOOLCHAIN=go1.27.3 go tool mygo dev
```

`mygo dev` necesita una sesión gráfica y GTK 4 en Linux. En esta máquina no
están instalados, así que el scaffold se valida con `go test` y `go build`.

## Build

```sh
cd desktop
GOTOOLCHAIN=go1.27.3 go tool mygo build -platform windows/amd64
```

El instalador y los recursos se generan en `desktop/build/windows-amd64/`.
El daemon se empaqueta como recurso en un paso posterior.

## Variables

- `NEXUS_URL`: default `http://127.0.0.1:8080`.
- `NEXUS_AUTH_USER`: default `nexus`.
- `NEXUS_AUTH_PASSWORD`: password de Basic Auth.

La password se guardará en el keyring del sistema en el primer arranque; por
ahora se lee del entorno.
