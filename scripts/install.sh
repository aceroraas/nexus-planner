#!/usr/bin/env bash
# Nexus Planner suite installer (Linux).
#
# One profile: nexusd + embedded web UI + desktop. The daemon runs as a
# user service, so the web is available with or without graphics. The
# desktop is the native entry when a graphical session exists.
#
#   bash scripts/install.sh
#   curl -fsSL https://raw.githubusercontent.com/aceroraas/nexus-planner/main/scripts/install.sh \
#     | NEXUS_REPO=aceroraas/nexus-planner bash
#
# Updates replace the app directory (desktop + daemon + web) and keep
# data, settings and the keyring password. --uninstall keeps them too.
set -euo pipefail

SOURCE="${BASH_SOURCE[0]:-}"
if [[ -n "$SOURCE" && -f "$SOURCE" ]]; then
  ROOT="$(cd "$(dirname "$SOURCE")/.." && pwd)"
else
  ROOT=""
fi

NEXUS_HOME="${NEXUS_HOME:-$HOME/.nexus-planner}"
DATA_DIR="$NEXUS_HOME/data"
APP_DIR="${NEXUS_APP_DIR:-$HOME/.local/nexus-desktop.app}"
BIN_DIR="${BIN_DIR:-$HOME/.local/bin}"
DATA_HOME="${XDG_DATA_HOME:-$HOME/.local/share}"
ADDR="${NEXUS_ADDR:-0.0.0.0:8080}"
OPENCODE_PORT="${NEXUS_OPENCODE_PORT:-4098}"
VERSION="${NEXUS_VERSION:-latest}"
REPO="${NEXUS_REPO:-}"
NO_SERVICE="${NEXUS_NO_SERVICE:-0}"
UNINSTALL=0
CLEANUP_DIR=""
PUBLIC_KEY="rvfrh+7/095yrCCduzluxw/ZLCqZ9OvObEEU3zzyHGo="

for arg in "$@"; do
  case "$arg" in
    --no-service) NO_SERVICE=1 ;;
    --uninstall) UNINSTALL=1 ;;
    --help|-h)
      sed -n '2,16p' "$SOURCE" 2>/dev/null || true
      exit 0
      ;;
    --*) echo "opción desconocida: $arg" >&2; exit 2 ;;
    *) REPO="$arg" ;;
  esac
done

info() { printf '==> %s\n' "$*"; }
warn() { printf 'aviso: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

cleanup() {
  [[ -z "$CLEANUP_DIR" || ! -d "$CLEANUP_DIR" ]] || rm -rf "$CLEANUP_DIR"
}
trap cleanup EXIT

if [[ -z "$REPO" && -n "$ROOT" && -d "$ROOT/.git" ]]; then
  origin="$(git -C "$ROOT" remote get-url origin 2>/dev/null || true)"
  REPO="$(printf '%s' "$origin" | sed -E 's#^.*github\.com[:/]##; s#\.git$##')"
fi

case "$(uname -s | tr '[:upper:]' '[:lower:]')" in
  linux) ;;
  *) die "este instalador es para Linux; en Windows usá scripts/install.ps1" ;;
esac

case "$(uname -m)" in
  x86_64|amd64) ARCH=x86_64; SUITE_ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64; SUITE_ARCH=arm64 ;;
  *) die "arquitectura no soportada: $(uname -m)" ;;
esac

find_opencode() {
  local found
  found="$(command -v opencode 2>/dev/null || true)"
  if [[ -n "$found" ]]; then
    printf '%s' "$found"
    return 0
  fi
  if [[ -x "$HOME/.opencode/bin/opencode" ]]; then
    printf '%s' "$HOME/.opencode/bin/opencode"
    return 0
  fi
  return 1
}

install_opencode_tarball() {
  local oc_arch suffix url tmp bin
  case "$ARCH" in
    x86_64) oc_arch=x64 ;;
    arm64) oc_arch=arm64 ;;
  esac
  suffix=""
  if ldd --version 2>&1 | grep -qi musl; then
    suffix="-musl"
  fi
  url="https://opencode.ai/update/api/latest/cli/opencode/opencode-linux-${oc_arch}${suffix}.tar.gz"
  tmp="$(mktemp -d)"
  info "descargando opencode desde $url"
  curl -fsSL --retry 2 "$url" -o "$tmp/opencode.tar.gz"
  tar xzf "$tmp/opencode.tar.gz" -C "$tmp"
  bin="$(find "$tmp" -type f -name opencode -perm -u+x | head -n 1)"
  [[ -n "$bin" ]] || die "el paquete de opencode no contiene el binario"
  mkdir -p "$HOME/.opencode/bin"
  install -m 755 "$bin" "$HOME/.opencode/bin/opencode"
  rm -rf "$tmp"
}

install_opencode() {
  local bin version
  bin="$(find_opencode || true)"
  version=""
  if [[ -n "$bin" ]]; then
    version="$("$bin" --version 2>/dev/null | head -n 1 | tr -d '\r' || true)"
  fi
  if [[ -n "$bin" && "$version" =~ ^v?1\. ]]; then
    warn "opencode v1 detectado; se instalará v2"
    bin=""
  fi
  if [[ -z "$bin" ]]; then
    info "opencode no está instalado; instalando el CLI oficial"
    if have curl; then
      if ! curl -fsSL https://opencode.ai/v2/install | bash; then
        warn "el instalador oficial falló; probando el binario standalone"
        install_opencode_tarball
      fi
    else
      die "curl es necesario para instalar opencode automáticamente"
    fi
    bin="$(find_opencode || true)"
    [[ -n "$bin" ]] || die "opencode sigue sin estar disponible; instalalo desde https://opencode.ai/docs/"
  fi
  info "opencode: $bin"
  OPENCODE_BIN="$bin"
}

# ---- suite archive and signature -----------------------------------------

manifest_value() {
  sed -n -e 's/^  "'"$1"'": "\([^"]*\)",\{0,1\}$/\1/p' \
         -e 's/^  "'"$1"'": \([0-9][0-9]*\),\{0,1\}$/\1/p' "$2" | head -n 1
}

ed25519_verify() { # key-b64-der, signature-b64, file
  printf '%s\n' '-----BEGIN PUBLIC KEY-----' "$1" '-----END PUBLIC KEY-----' >"$CLEANUP_DIR/key.pem"
  printf '%s' "$2" | openssl base64 -d -A >"$CLEANUP_DIR/signature" 2>/dev/null || return 1
  [[ "$(wc -c <"$CLEANUP_DIR/signature" | tr -d ' ')" = 64 ]] || return 1
  openssl pkeyutl -verify -pubin -inkey "$CLEANUP_DIR/key.pem" -rawin \
    -in "$3" -sigfile "$CLEANUP_DIR/signature" >/dev/null 2>&1
}

verify_suite_archive() { # archive, signature
  command -v openssl >/dev/null 2>&1 || die "openssl es necesario para verificar la firma del release"
  printf '%s' "$PUBLIC_KEY" | grep -Eq '^[A-Za-z0-9+/]{43}=$' || die "public key inválida"
  printf '%s' "$2" | grep -Eq '^[A-Za-z0-9+/]{86}==$' || die "firma inválida en el manifiesto"
  openssl dgst -sha256 -binary <"$1" >"$CLEANUP_DIR/digest" || die "no pude calcular el SHA-256"
  ed25519_verify "MCowBQYDK2VwAyEA$PUBLIC_KEY" "$2" "$CLEANUP_DIR/digest" ||
    die "la firma del release no coincide: no instalo este archivo"
}

download_suite() {
  local base manifest size signature asset url
  if [[ -n "${NEXUS_SUITE_ARCHIVE:-}" ]]; then
    [[ -f "$NEXUS_SUITE_ARCHIVE" ]] || die "no existe $NEXUS_SUITE_ARCHIVE"
    ARCHIVE="$NEXUS_SUITE_ARCHIVE"
    VERSION="${VERSION#v}"
    [[ "$VERSION" == "latest" ]] && VERSION="dev"
    warn "usando archivo local $ARCHIVE (sin verificar firma)"
    return
  fi
  [[ -n "$REPO" ]] || die "no se pudo detectar el repositorio. Usá NEXUS_REPO=aceroraas/nexus-planner"
  base="${NEXUS_BASE_URL:-https://github.com/$REPO/releases}"
  CLEANUP_DIR="$(mktemp -d)"
  if [[ "$VERSION" == "latest" ]]; then
    manifest="$CLEANUP_DIR/update.json"
    info "consultando el último release de $REPO"
    curl -fsSL --retry 2 "$base/latest/download/update-linux-$SUITE_ARCH.json" -o "$manifest" ||
      die "no pude leer el manifiesto de actualización del último release"
    VERSION="$(manifest_value version "$manifest")"
    [[ -n "$VERSION" ]] || die "el manifiesto no declara versión"
    asset="nexus-desktop-$VERSION-linux-$SUITE_ARCH.tar.gz"
    url="$base/download/v$VERSION/$asset"
  else
    VERSION="${VERSION#v}"
    manifest="$CLEANUP_DIR/update.json"
    info "consultando la versión $VERSION"
    curl -fsSL --retry 2 "$base/download/v$VERSION/update-linux-$SUITE_ARCH.json" -o "$manifest" ||
      die "no encontré la versión $VERSION"
    asset="nexus-desktop-$VERSION-linux-$SUITE_ARCH.tar.gz"
    url="$base/download/v$VERSION/$asset"
  fi
  size="$(manifest_value size "$manifest")"
  signature="$(manifest_value signature "$manifest")"
  ARCHIVE="$CLEANUP_DIR/$asset"
  info "descargando $asset"
  curl -fsSL --retry 2 "$url" -o "$ARCHIVE" || die "no pude descargar $url"
  if [[ -n "$size" ]]; then
    actual="$(wc -c <"$ARCHIVE" | tr -d ' ')"
    [[ "$actual" = "$size" ]] || die "el tamaño descargado ($actual) no coincide con el manifiesto ($size)"
  fi
  [[ -n "$signature" ]] || die "el manifiesto no trae firma"
  verify_suite_archive "$ARCHIVE" "$signature"
  info "firma verificada (Ed25519)"
}

# ---- stop, backup and data ------------------------------------------------

stop_pid_file() {
  local pidfile="$DATA_DIR/nexusd.pid" pid exe
  [[ -f "$pidfile" ]] || return 0
  pid="$(head -n 1 "$pidfile" | tr -d ' ')"
  [[ "$pid" =~ ^[0-9]+$ ]] || return 0
  kill -TERM "$pid" 2>/dev/null || true
  for _ in $(seq 1 40); do
    kill -0 "$pid" 2>/dev/null || return 0
    sleep 0.25
  done
  exe="$(readlink -f "/proc/$pid/exe" 2>/dev/null || true)"
  case "$exe" in
    "$APP_DIR"/*|*/nexusd) kill -KILL "$pid" 2>/dev/null || true ;;
    *) warn "nexusd.pid apunta a $exe, que no parece de esta suite; no lo mato" ;;
  esac
}

stop_suite() {
  if have systemctl && systemctl --user show-environment >/dev/null 2>&1; then
    systemctl --user stop nexusd >/dev/null 2>&1 || true
  fi
  stop_pid_file
}

backup_data() {
  local backup
  [[ -d "$DATA_DIR" ]] || return 0
  backup="$DATA_DIR/backups/update-$(date -u +%Y%m%d-%H%M%S)"
  mkdir -p "$backup"
  chmod 700 "$backup"
  for f in nexus.db master.key nexusd.env; do
    [[ -f "$DATA_DIR/$f" ]] && cp -a "$DATA_DIR/$f" "$backup/$f"
  done
  [[ -d "$DATA_DIR/attachments" ]] && cp -a "$DATA_DIR/attachments" "$backup/attachments"
  info "backup de datos en $backup"
}

install_env_file() {
  local pass existing addr
  mkdir -p "$DATA_DIR" "$NEXUS_HOME"
  chmod 700 "$DATA_DIR" "$NEXUS_HOME"
  if [[ -f "$DATA_DIR/nexusd.env" ]]; then
    existing="$(sed -n 's/^NEXUS_ADDR=//p' "$DATA_DIR/nexusd.env" | head -n 1)"
    [[ -n "$existing" ]] && ADDR="$existing"
    return 0
  fi
  pass="$(gen_password)"
  cat >"$DATA_DIR/nexusd.env" <<ENV
NEXUS_ADDR=$ADDR
NEXUS_DATA_DIR=$DATA_DIR
NEXUS_OPENCODE_PORT=$OPENCODE_PORT
NEXUS_OPENCODE_BIN=$OPENCODE_BIN
NEXUS_AUTH_USER=nexus
NEXUS_AUTH_PASSWORD=$pass
NEXUS_LOG_LEVEL=info
PATH=$PATH
ENV
  chmod 600 "$DATA_DIR/nexusd.env"
}

gen_password() {
  if have openssl; then
    openssl rand -base64 24 | tr -d '\n'
  else
    od -An -N24 -tx1 /dev/urandom | tr -d ' \n'
  fi
}

# ---- install/uninstall app -------------------------------------------------

write_desktop_entry() {
  local src="$APP_DIR/nexus-desktop.desktop" dst="$DATA_HOME/applications/nexus-desktop.desktop"
  mkdir -p "$DATA_HOME/applications"
  if [[ -f "$src" ]]; then
    sed -e "s|^Exec=.*|Exec=\"$APP_DIR/nexus-desktop\"|" \
        -e "s|^Icon=.*|Icon=$APP_DIR/icon.png|" "$src" >"$dst"
  else
    cat >"$dst" <<DESKTOP
[Desktop Entry]
Type=Application
Name=Nexus Desktop
Comment=Cliente nativo de Nexus Planner
Exec="$APP_DIR/nexus-desktop"
Icon=$APP_DIR/icon.png
Terminal=false
Categories=Development;Utility;
MimeType=x-scheme-handler/nexus;
DESKTOP
  fi
  if ! grep -q '^MimeType=.*x-scheme-handler/nexus' "$dst" 2>/dev/null; then
    printf 'MimeType=x-scheme-handler/nexus;\n' >>"$dst"
  fi
  if have update-desktop-database; then
    update-desktop-database "$DATA_HOME/applications" >/dev/null 2>&1 || true
  fi
}

install_app() {
  local staging old="$APP_DIR.old"
  staging="$(mktemp -d)"
  tar xzf "$ARCHIVE" -C "$staging"
  [[ -x "$staging/nexus-desktop" ]] || die "el archivo no contiene nexus-desktop"
  [[ -x "$staging/nexusd" ]] || die "el archivo no contiene nexusd (la suite va completa)"
  if pgrep -f "$APP_DIR/nexus-desktop" >/dev/null 2>&1; then
    rm -rf "$staging"
    die "cerrá Nexus Desktop antes de instalar o actualizar la suite (el updater desde Ajustes lo hace solo)"
  fi
  stop_suite
  backup_data
  if [[ -d "$APP_DIR" ]]; then
    rm -rf "$old"
    mv "$APP_DIR" "$old"
  fi
  if ! mv "$staging" "$APP_DIR"; then
    [[ -d "$old" ]] && mv "$old" "$APP_DIR"
    die "no pude mover la versión nueva; restauré la anterior"
  fi
  rm -rf "$old"
  mkdir -p "$BIN_DIR"
  if [[ -e "$BIN_DIR/nexus-desktop" && ! -L "$BIN_DIR/nexus-desktop" ]] ||
     [[ -L "$BIN_DIR/nexus-desktop" && "$(readlink "$BIN_DIR/nexus-desktop")" != "$APP_DIR/nexus-desktop" ]]; then
    warn "dejo $BIN_DIR/nexus-desktop: no es el enlace de esta suite"
  else
    ln -sf "$APP_DIR/nexus-desktop" "$BIN_DIR/nexus-desktop"
  fi
  write_desktop_entry
  info "suite instalada en $APP_DIR"
}

install_service() {
  local unit="$HOME/.config/systemd/user/nexusd.service"
  if [[ "$NO_SERVICE" == "1" ]]; then
    info "NEXUS_NO_SERVICE=1: no registro el servicio"
    return 0
  fi
  if have systemctl && systemctl --user show-environment >/dev/null 2>&1; then
    mkdir -p "$(dirname "$unit")"
    cat >"$unit" <<UNIT
[Unit]
Description=Nexus Planner suite daemon (web + planner)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=$NEXUS_HOME
EnvironmentFile=$DATA_DIR/nexusd.env
ExecStart=$APP_DIR/nexusd
Restart=always
RestartSec=3
KillMode=mixed
TimeoutStopSec=10

[Install]
WantedBy=default.target
UNIT
    if systemctl --user daemon-reload \
      && systemctl --user enable nexusd >/dev/null \
      && systemctl --user restart nexusd; then
      loginctl enable-linger "$USER" >/dev/null 2>&1 || true
      info "servicio nexusd activo (systemctl --user status nexusd)"
      return 0
    fi
    warn "no pude activar systemd; arrancando en segundo plano"
  fi
  start_background
}

start_background() {
  set -a
  # shellcheck disable=SC1090
  . "$DATA_DIR/nexusd.env"
  set +a
  stop_pid_file
  setsid nohup "$APP_DIR/nexusd" >>"$NEXUS_HOME/nexusd.log" 2>&1 < /dev/null &
  printf '%s' "$!" >"$DATA_DIR/nexusd.pid"
  info "nexusd arrancado en segundo plano"
}

health_check() {
  local port="${ADDR##*:}" pass code
  pass="$(sed -n 's/^NEXUS_AUTH_PASSWORD=//p' "$DATA_DIR/nexusd.env" | head -n 1)"
  for _ in $(seq 1 80); do
    code="$(curl -s -o /dev/null -w '%{http_code}' -u "nexus:$pass" "http://127.0.0.1:$port/api/health" 2>/dev/null || true)"
    [[ "$code" = "200" ]] && return 0
    sleep 0.5
  done
  return 1
}

uninstall() {
  stop_suite
  if have systemctl && systemctl --user show-environment >/dev/null 2>&1; then
    systemctl --user disable nexusd >/dev/null 2>&1 || true
  fi
  rm -f "$HOME/.config/systemd/user/nexusd.service"
  rm -rf "$APP_DIR"
  if [[ -L "$BIN_DIR/nexus-desktop" && "$(readlink "$BIN_DIR/nexus-desktop")" = "$APP_DIR/nexus-desktop" ]]; then
    rm -f "$BIN_DIR/nexus-desktop"
  fi
  rm -f "$DATA_HOME/applications/nexus-desktop.desktop"
  if have update-desktop-database; then
    update-desktop-database "$DATA_HOME/applications" >/dev/null 2>&1 || true
  fi
  info "suite desinstalada. Datos, ajustes y password quedan en $DATA_DIR"
}

warn_graphics() {
  if [[ -z "${DISPLAY:-}" && -z "${WAYLAND_DISPLAY:-}" ]]; then
    info "sin sesión gráfica: usá la web; podés abrir el desktop cuando tengas una"
    return
  fi
  if have ldconfig && ! ldconfig -p 2>/dev/null | grep -q 'libgtk-4\.so'; then
    warn "el desktop necesita GTK 4.14+; la web funciona igual. Instalá libgtk-4-1 (Debian/Ubuntu) o gtk4 (Fedora/Arch)"
  fi
}

main() {
  if [[ "$UNINSTALL" == "1" ]]; then
    uninstall
    return
  fi
  install_opencode
  download_suite
  if [[ -n "${NEXUS_SUITE_ARCHIVE:-}" && "${NEXUS_VERSION:-}" == "latest" ]]; then
    VERSION="dev"
  fi
  info "instalando Nexus suite $VERSION"
  install_env_file
  install_app
  install_service
  if [[ "$NO_SERVICE" != "1" ]]; then
    if health_check; then
      info "nexusd responde"
    else
      warn "nexusd todavía no responde; revisá $NEXUS_HOME/nexusd.log o journalctl --user -u nexusd"
    fi
  fi
  warn_graphics
  local lan pass port
  port="${ADDR##*:}"
  lan="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
  [[ -n "$lan" ]] || lan="IP_LAN"
  pass="$(sed -n 's/^NEXUS_AUTH_PASSWORD=//p' "$DATA_DIR/nexusd.env" | head -n 1)"
  echo
  echo "Nexus suite instalada."
  echo "  Web:      http://${lan}:${port}"
  echo "  Local:    http://127.0.0.1:${port}"
  echo "  Desktop:  menú de aplicaciones → Nexus Desktop (si hay gráficos)"
  echo "  Usuario:  nexus"
  echo "  Password: ${pass:-ver $DATA_DIR/nexusd.env}"
  echo "  Datos:    $DATA_DIR"
  if [[ "$NO_SERVICE" != "1" ]] && have systemctl && systemctl --user show-environment >/dev/null 2>&1; then
    echo "  Servicio: systemctl --user status nexusd"
    echo "  Logs:     journalctl --user -u nexusd -f"
  else
    echo "  Logs:     $NEXUS_HOME/nexusd.log"
  fi
}

main "$@"
