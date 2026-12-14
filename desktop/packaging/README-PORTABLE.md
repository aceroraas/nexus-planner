# Nexus Desktop {{VERSION}} — portable

Cliente nativo de Nexus Planner. Esta carpeta es autocontenida: no hay que
instalar nada ni pedir permisos de administrador.

## Uso

- **Windows:** ejecutá `Nexus Desktop.exe`.
- **Linux:** ejecutá `./nexus-desktop` (necesita GTK 4.14+ y sesión gráfica).

Al abrir, si `nexusd` no está corriendo, Inicio ofrece **Iniciar nexusd**:
usa el `nexusd` que viene junto a la app en esta misma carpeta. Si ya hay un
daemon corriendo (por ejemplo el servicio de una instalación anterior), se
conecta a ese y no inicia otro. El daemon iniciado desde acá queda corriendo
aunque cierres la ventana, para que los runs sigan.

La primera vez se genera una password de acceso y se guarda en el keyring
del sistema (Credential Manager en Windows; Secret Service —GNOME Keyring,
KWallet, KeePassXC— en Linux). Sin keyring disponible, el daemon arranca
solo en esta máquina (loopback) sin password y la app lo avisa; también se
puede pasar `NEXUS_AUTH_PASSWORD` en el entorno al lanzar la app.

opencode no viene incluido: se usa el que ya tengas instalado. Sin
opencode, el planner funciona pero los runs y el asistente avisan que no
está disponible.

## Dónde quedan los datos

Nada se guarda dentro de esta carpeta:

| Qué | Windows | Linux |
| --- | --- | --- |
| Datos de nexusd (base, `nexusd.env`, log) | `%LOCALAPPDATA%\NexusPlanner\data` | `~/.nexus-planner/data` |
| Ajustes del desktop (sin secretos) | `%AppData%\nexus-desktop\settings.json` | `~/.config/nexus-desktop/settings.json` |
| Password | Credential Manager | Secret Service (keyring) |

Es la misma carpeta de datos que usa la instalación clásica de Nexus
Planner, así que el portable abre tus proyectos existentes y no pisa la
configuración de opencode.

## Desinstalar

Borrá esta carpeta. Los datos, los ajustes y la password quedan donde están
(tabla de arriba) para la próxima instalación; si también querés borrarlos,
hacelo a mano desde esas rutas.

## Licencia

Apache-2.0, ver `LICENSE`.
