#!/usr/bin/env bash
# Regenera docs/api/referencia-go.md a partir de los comentarios de godoc.
# Requiere Go y debe ejecutarse en WSL2 Debian (el host Windows solo edita).
set -euo pipefail

cd "$(dirname "$0")/.."
OUT=docs/api/referencia-go.md

{
  echo "# Referencia Go (generada)"
  echo
  echo "!!! warning \"Archivo generado\""
  echo "    No editar a mano. Regenerar con \`./scripts/gen-api-ref.sh\`."
  echo
  echo "Generado desde \`go doc -all\` sobre el árbol de trabajo actual."
  echo

  for pkg in ./internal/runner ./internal/api; do
    name="${pkg#./}"
    echo "## Paquete \`${name}\`"
    echo
    echo '```text'
    go doc -all "$pkg"
    echo '```'
    echo
  done
} > "$OUT"

echo "escrito: $OUT"
