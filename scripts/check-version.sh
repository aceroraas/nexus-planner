#!/usr/bin/env bash
# Fails a PR that changes suite code without bumping VERSION. Docs and
# workflow-only changes do not need a release.
set -euo pipefail

base="${1:-main}"
current="$(tr -d '[:space:]' <VERSION)"
[[ -n "$current" ]] || { echo "VERSION está vacío" >&2; exit 1; }

git fetch --no-tags --depth=1 origin "$base" >/dev/null 2>&1 || true
old="$(git show FETCH_HEAD:VERSION 2>/dev/null | tr -d '[:space:]' || true)"
[[ -n "$old" ]] || old=0.0.0

changed="$(git diff --name-only FETCH_HEAD...HEAD -- |
  grep -E '^(cmd/|internal/|web/src/|desktop/(internal/|main\.go|go\.mod|go\.sum|mygo\.json|scripts/)|scripts/|Makefile)' || true)"
[[ -n "$changed" ]] || exit 0

if [[ "$current" == "$old" ]]; then
  echo "Cambios de código sin bump de VERSION ($current)." >&2
  echo "Subí VERSION para que el cambio salga en el próximo release de la suite." >&2
  echo "Archivos:" >&2
  printf '  %s\n' $changed >&2
  exit 1
fi

if [[ "$(printf '%s\n%s\n' "$old" "$current" | sort -V | tail -n 1)" != "$current" ]]; then
  echo "VERSION debe ser mayor que $old (ahora $current)." >&2
  exit 1
fi
echo "VERSION $old → $current"
