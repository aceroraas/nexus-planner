#!/usr/bin/env bash
# Empaqueta Nexus Desktop con el daemon incluido (P0: portable + instalador).
#
#   bash desktop/scripts/package.sh [--linux|--windows|--all]
#       [--version X.Y.Z] [--out DIR] [--skip-web]
#       [--skip-installer|--require-installer]
#
# Qué hace, en orden:
#   1. Compila el web UI y lo deja en internal/webui/dist (como `make web`),
#      para que el nexusd empaquetado sirva la UI completa. --skip-web lo
#      salta (el daemon queda con la UI que ya hubiera, o sin UI en un
#      clone limpio).
#   2. Compila nexusd del núcleo para cada plataforma y lo deja, solo
#      durante el build, en desktop/resources/<plataforma>/nexusd[.exe].
#      MyGo copia los recursos de esa carpeta junto al ejecutable de esa
#      plataforma (y solo de esa), así el instalador y el portable llevan
#      el daemon al lado de la app, que es donde el desktop lo busca.
#      Al terminar, el binario staged se borra: nunca se commitea.
#   3. Corre `go tool mygo build` (MyGo beta.13 pineado en desktop/go.mod).
#   4. Arma el portable (carpeta autocontenida + README + LICENSE) y junta
#      en --out (default desktop/dist/) los artefactos con SHA256SUMS:
#        - nexus-desktop-<version>-linux-amd64-portable.tar.gz
#        - nexus-desktop-<version>-linux-amd64.tar.gz + install.sh
#          (instalación por usuario de MyGo en ~/.local, con --uninstall)
#        - nexus-desktop_<version>_amd64.deb, .rpm y PKGBUILD (MyGo)
#        - nexus-desktop-<version>-windows-amd64-portable.zip
#        - nexus-desktop-setup-<version>-amd64.exe (instalador NSIS de
#          MyGo, por usuario, sin admin) SOLO si makensis está disponible:
#          en Windows MyGo lo descarga solo; en Linux hay que instalar NSIS
#          (paquete `nsis`). Sin makensis avisa y sigue con el portable;
#          --require-installer convierte eso en error.
#
# No sube nada a ningún lado y no toca data/, la config de opencode ni el
# keyring: solo compila y junta archivos en --out.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DESKTOP_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
ROOT_DIR="$(cd "$DESKTOP_DIR/.." && pwd)"
GO="${GO:-go}"

PLATFORMS="linux/amd64,windows/amd64"
VERSION=""
OUT_DIR="$DESKTOP_DIR/dist"
SKIP_WEB=0
SKIP_INSTALLER=0
REQUIRE_INSTALLER=0

usage() { sed -n '2,34p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --linux) PLATFORMS="linux/amd64" ;;
    --windows) PLATFORMS="windows/amd64" ;;
    --all) PLATFORMS="linux/amd64,windows/amd64" ;;
    --version) VERSION="${2:?--version necesita un valor}"; shift ;;
    --out) OUT_DIR="${2:?--out necesita un valor}"; shift ;;
    --skip-web) SKIP_WEB=1 ;;
    --skip-installer) SKIP_INSTALLER=1 ;;
    --require-installer) REQUIRE_INSTALLER=1 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "opción desconocida: $1 (ver --help)" >&2; exit 2 ;;
  esac
  shift
done

info() { printf '==> %s\n' "$*"; }
warn() { printf 'aviso: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

command -v "$GO" >/dev/null 2>&1 || die "no encontré Go ($GO); instalalo o pasá GO=/ruta/a/go"

# La versión sale de mygo.json salvo --version: una sola fuente para el
# ejecutable, el instalador y los nombres de artefacto.
if [[ -z "$VERSION" ]]; then
  VERSION="$(sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$DESKTOP_DIR/mygo.json" | head -n 1)"
  [[ -n "$VERSION" ]] || die "no pude leer version de desktop/mygo.json; pasá --version"
fi
VERSION="${VERSION#v}"

# --- 1. Web UI embebida en nexusd -------------------------------------------
if [[ "$SKIP_WEB" == 1 ]]; then
  warn "--skip-web: nexusd se empaqueta con el web UI que ya haya en internal/webui/dist (en un clone limpio, sin UI)"
else
  command -v npm >/dev/null 2>&1 || die "npm no está en PATH y el web UI va embebido en nexusd; instalá Node o usá --skip-web"
  info "compilando el web UI"
  if [[ ! -d "$ROOT_DIR/web/node_modules" ]]; then
    (cd "$ROOT_DIR/web" && npm ci)
  fi
  (cd "$ROOT_DIR/web" && npm run build)
  mkdir -p "$ROOT_DIR/internal/webui/dist"
  cp -R "$ROOT_DIR/web/dist/." "$ROOT_DIR/internal/webui/dist/"
fi

# --- 2. nexusd staged como recurso por plataforma ---------------------------
STAGED=()
cleanup() {
  local f
  for f in "${STAGED[@]:-}"; do
    [[ -n "$f" ]] && rm -f "$f"
  done
  rmdir "$DESKTOP_DIR/resources/linux-amd64" "$DESKTOP_DIR/resources/windows-amd64" 2>/dev/null || true
}
trap cleanup EXIT

stage_nexusd() { # $1=GOOS $2=nombre del binario
  local dir="$DESKTOP_DIR/resources/$1-amd64"
  local out="$dir/$2"
  [[ ! -e "$out" ]] || die "$out ya existe y no lo creé yo; borralo o movelo antes de empaquetar"
  mkdir -p "$dir"
  info "compilando nexusd $1/amd64"
  (cd "$ROOT_DIR" && CGO_ENABLED=0 GOOS="$1" GOARCH=amd64 \
    "$GO" build -trimpath -ldflags "-s -w -X nexus/internal/version.Version=$VERSION" -o "$out" ./cmd/nexusd)
  STAGED+=("$out")
}

[[ "$PLATFORMS" == *linux* ]] && stage_nexusd linux nexusd
[[ "$PLATFORMS" == *windows* ]] && stage_nexusd windows nexusd.exe

# --- 3. Build de MyGo --------------------------------------------------------
MYGO_ARGS=(-platform "$PLATFORMS" -version "$VERSION")
if [[ "$SKIP_INSTALLER" == 1 ]]; then
  MYGO_ARGS+=(-skip-installer)
fi
info "mygo build $PLATFORMS (versión $VERSION)"
(cd "$DESKTOP_DIR" && "$GO" tool mygo build "${MYGO_ARGS[@]}")

# --- 4. Artefactos -----------------------------------------------------------
mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"
ARTIFACTS=()

add_readme_license() { # $1=carpeta destino
  sed "s/{{VERSION}}/$VERSION/g" "$DESKTOP_DIR/packaging/README-PORTABLE.md" > "$1/README.md"
  cp "$ROOT_DIR/LICENSE" "$1/LICENSE"
}

require_file() { [[ -f "$1" ]] || die "falta $1: el build no produjo lo esperado"; }

if [[ "$PLATFORMS" == *linux* ]]; then
  BUILD="$DESKTOP_DIR/build/linux-amd64"
  require_file "$BUILD/nexus-desktop"
  require_file "$BUILD/nexusd"
  PORTABLE="nexus-desktop-$VERSION-linux-amd64-portable"
  STAGE="$(mktemp -d)"
  mkdir -p "$STAGE/nexus-desktop"
  cp "$BUILD/nexus-desktop" "$BUILD/nexusd" "$BUILD/icon.png" \
     "$BUILD/nexus-desktop.desktop" "$STAGE/nexus-desktop/"
  add_readme_license "$STAGE/nexus-desktop"
  chmod 755 "$STAGE/nexus-desktop/nexus-desktop" "$STAGE/nexus-desktop/nexusd"
  tar czf "$OUT_DIR/$PORTABLE.tar.gz" -C "$STAGE" nexus-desktop
  rm -rf "$STAGE"
  ARTIFACTS+=("$PORTABLE.tar.gz")
  # Lo que MyGo genera para instalar en Linux: archive + install.sh por
  # usuario (con --uninstall que conserva datos), deb, rpm y PKGBUILD.
  for f in "nexus-desktop-$VERSION-linux-amd64.tar.gz" install.sh \
           "nexus-desktop_${VERSION}_amd64.deb" \
           "nexus-desktop-$VERSION-1.x86_64.rpm" \
           PKGBUILD nexus-desktop-256x256.png nexus-desktop-512x512.png; do
    require_file "$BUILD/$f"
    cp "$BUILD/$f" "$OUT_DIR/$f"
    ARTIFACTS+=("$f")
  done
fi

if [[ "$PLATFORMS" == *windows* ]]; then
  BUILD="$DESKTOP_DIR/build/windows-amd64"
  require_file "$BUILD/Nexus Desktop.exe"
  require_file "$BUILD/nexusd.exe"
  PORTABLE="nexus-desktop-$VERSION-windows-amd64-portable"
  STAGE="$(mktemp -d)"
  mkdir -p "$STAGE/Nexus Desktop"
  cp "$BUILD/Nexus Desktop.exe" "$BUILD/nexusd.exe" "$BUILD/icon.png" \
     "$STAGE/Nexus Desktop/"
  add_readme_license "$STAGE/Nexus Desktop"
  if command -v zip >/dev/null 2>&1; then
    (cd "$STAGE" && zip -qr "$OUT_DIR/$PORTABLE.zip" "Nexus Desktop")
  else
    warn "zip no está en PATH; dejo la carpeta portable sin comprimir en $OUT_DIR/$PORTABLE"
    cp -R "$STAGE/Nexus Desktop" "$OUT_DIR/$PORTABLE"
  fi
  rm -rf "$STAGE"
  [[ -f "$OUT_DIR/$PORTABLE.zip" ]] && ARTIFACTS+=("$PORTABLE.zip")

  INSTALLER="nexus-desktop-setup-$VERSION-amd64.exe"
  if [[ -f "$BUILD/$INSTALLER" ]]; then
    cp "$BUILD/$INSTALLER" "$OUT_DIR/$INSTALLER"
    ARTIFACTS+=("$INSTALLER")
  elif [[ "$SKIP_INSTALLER" == 1 ]]; then
    info "instalador salteado por --skip-installer"
  elif [[ "$REQUIRE_INSTALLER" == 1 ]]; then
    die "MyGo no generó $INSTALLER porque makensis (NSIS) no está disponible. En Linux: instalá el paquete nsis y reintentá. En Windows: corré desktop/scripts/package.ps1 y MyGo descarga NSIS solo."
  else
    warn "sin instalador Windows: falta makensis (NSIS) en esta máquina. El portable .zip sí quedó listo. Para el instalador: instalá NSIS (paquete nsis en Linux) o corré desktop/scripts/package.ps1 en Windows, donde MyGo lo descarga solo."
  fi
fi

# Manifests firmados y archivo de update de Windows para Mygo Updater.
# El archivo de Linux ya es el mismo que se copió como install archive.
for target in linux-amd64 windows-amd64; do
  build="$DESKTOP_DIR/build/$target"
  manifest="$build/update-$target.json"
  if [[ -f "$manifest" ]]; then
    cp "$manifest" "$OUT_DIR/update-$target.json"
  fi
done
if [[ "$PLATFORMS" == *windows* ]]; then
  upd="nexus-desktop-$VERSION-windows-amd64.tar.gz"
  if [[ -f "$DESKTOP_DIR/build/windows-amd64/$upd" ]]; then
    cp "$DESKTOP_DIR/build/windows-amd64/$upd" "$OUT_DIR/$upd"
    ARTIFACTS+=("$upd")
  fi
fi

if command -v sha256sum >/dev/null 2>&1 && [[ ${#ARTIFACTS[@]} -gt 0 ]]; then
  (cd "$OUT_DIR" && sha256sum "${ARTIFACTS[@]}" > SHA256SUMS)
fi

info "artefactos en $OUT_DIR:"
for f in "${ARTIFACTS[@]:-}"; do
  [[ -n "$f" ]] && printf '  %s\n' "$f"
done
[[ -f "$OUT_DIR/SHA256SUMS" ]] && printf '  SHA256SUMS\n'
