#!/usr/bin/env bash
# Nexus Planner installer.
#
# One command, from a clone or from the published release:
#
#   bash scripts/install.sh
#   curl -fsSL https://raw.githubusercontent.com/aceroraas/nexus-planner/main/scripts/install.sh \
#     | NEXUS_REPO=aceroraas/nexus-planner bash
#
# It installs opencode if it is missing, then the Nexus binary, data directory,
# credentials and a user service (systemd when available).
set -euo pipefail

SOURCE="${BASH_SOURCE[0]:-}"
if [[ -n "$SOURCE" && -f "$SOURCE" ]]; then
  ROOT="$(cd "$(dirname "$SOURCE")/.." && pwd)"
else
  ROOT=""
fi

NEXUS_HOME="${NEXUS_HOME:-$HOME/.nexus-planner}"
BIN_DIR="${BIN_DIR:-$HOME/.local/bin}"
ADDR="${NEXUS_ADDR:-0.0.0.0:8080}"
OPENCODE_PORT="${NEXUS_OPENCODE_PORT:-4098}"
VERSION="${NEXUS_VERSION:-latest}"
REPO="${NEXUS_REPO:-}"
NO_SERVICE="${NEXUS_NO_SERVICE:-0}"
CLEANUP_DIR=""

for arg in "$@"; do
  case "$arg" in
    --no-service) NO_SERVICE=1 ;;
    --build) NEXUS_FORCE_BUILD=1 ;;
    --help|-h)
      sed -n '2,12p' "$SOURCE" 2>/dev/null || true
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
  if [[ -n "$CLEANUP_DIR" && -d "$CLEANUP_DIR" ]]; then
    rm -rf "$CLEANUP_DIR"
  fi
}
trap cleanup EXIT

if [[ -z "$REPO" && -n "$ROOT" && -d "$ROOT/.git" ]]; then
  origin="$(git -C "$ROOT" remote get-url origin 2>/dev/null || true)"
  REPO="$(printf '%s' "$origin" | sed -E 's#^.*github\.com[:/]##; s#\.git$##')"
fi

case "$(uname -s | tr '[:upper:]' '[:lower:]')" in
  linux) OS=linux ;;
  darwin) OS=darwin ;;
  *) die "sistema no soportado: $(uname -s). En Windows usá scripts/install.ps1" ;;
esac

case "$(uname -m)" in
  x86_64|amd64) ARCH=x86_64 ;;
  aarch64|arm64) ARCH=arm64 ;;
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
  local oc_arch suffix url tmp
  case "$ARCH" in
    x86_64) oc_arch=x64 ;;
    arm64) oc_arch=arm64 ;;
  esac
  suffix=""
  if ldd --version 2>&1 | grep -qi musl; then
    suffix="-musl"
  fi
  url="https://opencode.ai/update/api/latest/cli/opencode/opencode-${OS}-${oc_arch}${suffix}.tar.gz"
  tmp="$(mktemp -d)"
  info "descargando opencode desde $url"
  curl -fsSL --retry 2 "$url" -o "$tmp/opencode.tar.gz"
  tar xzf "$tmp/opencode.tar.gz" -C "$tmp"
  mkdir -p "$HOME/.opencode/bin"
  local bin
  bin="$(find "$tmp" -type f -name opencode -perm -u+x | head -n 1)"
  [[ -n "$bin" ]] || die "el paquete de opencode no contiene el binario"
  install -m 755 "$bin" "$HOME/.opencode/bin/opencode"
  rm -rf "$tmp"
}

# 1. opencode is the execution runtime: check it before anything else.
OPENCODE_BIN="$(find_opencode || true)"
OPENCODE_VERSION=""
if [[ -n "$OPENCODE_BIN" ]]; then
  OPENCODE_VERSION="$("$OPENCODE_BIN" --version 2>/dev/null | head -n 1 | tr -d '\r' || true)"
fi
if [[ -n "$OPENCODE_BIN" && "$OPENCODE_VERSION" =~ ^v?1\. ]]; then
  warn "opencode v1 detectado; se instalará v2"
  OPENCODE_BIN=""
fi
if [[ -z "$OPENCODE_BIN" ]]; then
  info "opencode no está instalado; instalando el CLI oficial"
  if have curl; then
    if ! curl -fsSL https://opencode.ai/v2/install | bash; then
      warn "el instalador oficial falló; probando el binario standalone"
      install_opencode_tarball
    fi
  else
    die "curl es necesario para instalar opencode automáticamente"
  fi
  OPENCODE_BIN="$(find_opencode || true)"
  OPENCODE_VERSION="$("$OPENCODE_BIN" --version 2>/dev/null | head -n 1 | tr -d '\r' || true)"
fi
[[ -n "$OPENCODE_BIN" ]] || die "opencode sigue sin estar disponible; instalalo desde https://opencode.ai/docs/"
info "opencode: $OPENCODE_BIN (${OPENCODE_VERSION:-versión desconocida})"

# 2. Resolve the Nexus binary: local build, local release, or GitHub release.
NEXUS_BIN=""
if [[ "${NEXUS_FORCE_BUILD:-0}" != "1" && -n "$ROOT" && -x "$ROOT/bin/nexusd" ]]; then
  NEXUS_BIN="$ROOT/bin/nexusd"
fi

if [[ -z "$NEXUS_BIN" && -n "$ROOT" && -f "$ROOT/Makefile" ]]; then
  if have go && have node && have npm; then
    info "compilando Nexus Planner"
    (cd "$ROOT" && make build)
    NEXUS_BIN="$ROOT/bin/nexusd"
  else
    warn "faltan Go/Node para compilar; se usará el binario publicado"
  fi
fi

if [[ -z "$NEXUS_BIN" ]]; then
  asset="nexus-planner-${OS}-${ARCH}.tar.gz"
  if [[ -n "${NEXUS_BINARY_URL:-}" ]]; then
    url="$NEXUS_BINARY_URL"
  else
    [[ -n "$REPO" ]] || die "no se pudo detectar el repositorio. Usá NEXUS_REPO=aceroraas/nexus-planner o NEXUS_BINARY_URL=..."
    base="${NEXUS_BASE_URL:-https://github.com/$REPO/releases}"
    if [[ "$VERSION" == "latest" ]]; then
      url="$base/latest/download/$asset"
    else
      url="$base/download/$VERSION/$asset"
    fi
  fi
  CLEANUP_DIR="$(mktemp -d)"
  info "descargando Nexus Planner desde $url"
  curl -fsSL --retry 2 "$url" -o "$CLEANUP_DIR/$asset"
  tar xzf "$CLEANUP_DIR/$asset" -C "$CLEANUP_DIR"
  NEXUS_BIN="$(find "$CLEANUP_DIR" -type f -name nexusd -perm -u+x | head -n 1)"
  [[ -n "$NEXUS_BIN" ]] || die "el paquete de Nexus no contiene el binario"
fi

info "instalando el binario en $BIN_DIR/nexusd"
mkdir -p "$BIN_DIR" "$NEXUS_HOME/data" "$HOME/.config/systemd/user"
install -m 755 "$NEXUS_BIN" "$BIN_DIR/nexusd"

# 3. Keep an existing database and vault; seed them from the repo on a dev box.
if [[ ! -f "$NEXUS_HOME/data/nexus.db" && -n "$ROOT" && -d "$ROOT/data" ]]; then
  for f in nexus.db master.key; do
    if [[ -f "$ROOT/data/$f" ]]; then
      cp -a "$ROOT/data/$f" "$NEXUS_HOME/data/$f"
    fi
  done
  if [[ -d "$ROOT/data/run-secrets" ]]; then
    cp -a "$ROOT/data/run-secrets" "$NEXUS_HOME/data/run-secrets"
  fi
fi

gen_password() {
  if have openssl; then
    openssl rand -base64 24 | tr -d '\n'
  elif [[ -r /dev/urandom ]]; then
    od -An -N24 -tx1 /dev/urandom | tr -d ' \n'
  else
    printf 'nexus-%s-%s' "$(date +%s)" "$$"
  fi
}

ENV_FILE="$NEXUS_HOME/data/nexusd.env"
if [[ ! -f "$ENV_FILE" ]]; then
  PASS="$(gen_password)"
  cat > "$ENV_FILE" <<ENV
NEXUS_ADDR=$ADDR
NEXUS_DATA_DIR=$NEXUS_HOME/data
NEXUS_OPENCODE_PORT=$OPENCODE_PORT
NEXUS_OPENCODE_BIN=$OPENCODE_BIN
NEXUS_AUTH_USER=nexus
NEXUS_AUTH_PASSWORD=$PASS
NEXUS_LOG_LEVEL=info
PATH=$PATH
ENV
  chmod 600 "$ENV_FILE"
else
  PASS="$(sed -n 's/^NEXUS_AUTH_PASSWORD=//p' "$ENV_FILE" | head -n 1)"
  if [[ -z "$PASS" ]]; then
    warn "el archivo $ENV_FILE no tiene NEXUS_AUTH_PASSWORD; la UI quedará sin auth"
  fi
  EXISTING_ADDR="$(sed -n 's/^NEXUS_ADDR=//p' "$ENV_FILE" | head -n 1)"
  if [[ -n "$EXISTING_ADDR" ]]; then
    ADDR="$EXISTING_ADDR"
  fi
fi

start_background() {
  set -a
  # shellcheck disable=SC1090
  . "$ENV_FILE"
  set +a
  if [[ -f "$NEXUS_HOME/nexusd.pid" ]]; then
    kill "$(cat "$NEXUS_HOME/nexusd.pid")" 2>/dev/null || true
    rm -f "$NEXUS_HOME/nexusd.pid"
  fi
  setsid nohup "$BIN_DIR/nexusd" >>"$NEXUS_HOME/nexusd.log" 2>&1 < /dev/null &
  printf '%s' "$!" > "$NEXUS_HOME/nexusd.pid"
  info "nexusd arrancado en segundo plano (log: $NEXUS_HOME/nexusd.log)"
}

# 4. Service: systemd user unit when possible, background process otherwise.
if [[ "$NO_SERVICE" == "1" ]]; then
  info "NEXUS_NO_SERVICE=1: no se registra el servicio"
elif have systemctl && systemctl --user show-environment >/dev/null 2>&1; then
  cat > "$HOME/.config/systemd/user/nexusd.service" <<UNIT
[Unit]
Description=Nexus Planner daemon
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=$NEXUS_HOME
EnvironmentFile=$ENV_FILE
ExecStart=$BIN_DIR/nexusd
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
  else
    warn "no se pudo activar el servicio systemd; arrancando en segundo plano"
    start_background
  fi
else
  warn "systemd de usuario no disponible; arrancando en segundo plano"
  start_background
fi

# 5. Health check, so the final message is not a lie.
PORT="${ADDR##*:}"
HEALTH_URL="http://127.0.0.1:${PORT}/api/health"
ready=0
for _ in $(seq 1 20); do
  if have curl; then
    if [[ -n "$PASS" ]]; then
      code="$(curl -s -o /dev/null -w '%{http_code}' -u "nexus:$PASS" "$HEALTH_URL" 2>/dev/null || true)"
    else
      code="$(curl -s -o /dev/null -w '%{http_code}' "$HEALTH_URL" 2>/dev/null || true)"
    fi
    if [[ "$code" == "200" ]]; then
      ready=1
      break
    fi
  fi
  sleep 0.5
done

LAN_IP="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
[[ -n "$LAN_IP" ]] || LAN_IP="IP_LAN"

echo
if [[ "$ready" == "1" ]]; then
  echo "Nexus Planner instalado y respondiendo."
else
  echo "Nexus Planner instalado. El daemon todavía no responde; revisá el log."
fi
echo "  UI:       http://${LAN_IP}:${PORT}"
echo "  Local:    http://127.0.0.1:${PORT}"
echo "  Usuario:  nexus"
echo "  Password: ${PASS:-ver $ENV_FILE}"
echo "  Datos:    $NEXUS_HOME/data"
if [[ "$NO_SERVICE" != "1" ]] && have systemctl && systemctl --user show-environment >/dev/null 2>&1; then
  echo "  Servicio: systemctl --user status nexusd"
  echo "  Logs:     journalctl --user -u nexusd -f"
else
  echo "  Logs:     $NEXUS_HOME/nexusd.log"
fi
echo
echo "Abrí la UI: el asistente te hace el tour de primeros pasos."
