#!/usr/bin/env bash
# Fails a promotion PR to main that changes suite code without bumping VERSION.
# Internal PRs against development do not require a version bump: VERSION is
# bumped once when development is promoted to main.
set -euo pipefail

base="${1:-main}"
if [[ "$base" != "main" ]]; then
  echo "Guard de VERSION omitido para PR interna contra $base (el bump se exige al promover a main)."
  exit 0
fi

current="$(tr -d '[:space:]' <VERSION)"
[[ -n "$current" ]] || { echo "VERSION está vacío" >&2; exit 1; }

git fetch --no-tags --depth=1 origin "$base" >/dev/null 2>&1 || true
old="$(git show FETCH_HEAD:VERSION 2>/dev/null | tr -d '[:space:]' || true)"
[[ -n "$old" ]] || old=0.0.0

changed="$(git diff --name-only FETCH_HEAD HEAD -- |
  grep -E '^(cmd/|internal/|web/src/|desktop/(internal/|main\.go|go\.mod|go\.sum|mygo\.json|scripts/)|scripts/|Makefile)' || true)"
[[ -n "$changed" ]] || exit 0

if [[ "$current" == "$old" ]]; then
  echo "Cambios de código sin bump de VERSION ($current) al promover a main." >&2
  echo "Subí VERSION en development para que el próximo release de la suite tenga versión nueva." >&2
  echo "Archivos:" >&2
  printf '  %s\n' $changed >&2
  exit 1
fi

if [[ "$(printf '%s\n%s\n' "$old" "$current" | sort -V | tail -n 1)" != "$current" ]]; then
  echo "VERSION debe ser mayor que $old (ahora $current)." >&2
  exit 1
fi
echo "VERSION $old → $current"
