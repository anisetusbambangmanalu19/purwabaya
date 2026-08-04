#!/usr/bin/env bash
# Regenerates docs/*.md from Go package doc comments via `go doc -all`.
# Run after any change to package-level or exported-symbol doc comments.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

OUT_DIR="$ROOT_DIR/docs"
mkdir -p "$OUT_DIR"

declare -A PACKAGES=(
  [cmd-purwabaya]="equnix.asia/purwabaya/cmd/purwabaya"
  [model]="equnix.asia/purwabaya/internal/model"
  [nftx]="equnix.asia/purwabaya/internal/nftx"
  [manager]="equnix.asia/purwabaya/internal/manager"
  [arpproxy]="equnix.asia/purwabaya/internal/arpproxy"
  [counter]="equnix.asia/purwabaya/internal/counter"
  [httpapi]="equnix.asia/purwabaya/internal/httpapi"
  [replication]="equnix.asia/purwabaya/internal/replication"
  [auditlog]="equnix.asia/purwabaya/internal/auditlog"
  [billing]="equnix.asia/purwabaya/internal/billing"
  [pipelog]="equnix.asia/purwabaya/internal/pipelog"
)

INDEX="$OUT_DIR/README.md"
{
  echo "# purwabaya package documentation"
  echo
  echo "Generated from Go doc comments via \`go doc -all\` (\`scripts/gen_docs.sh\`)."
  echo "For the HTTP API, see [openapi.yaml](../openapi.yaml)."
  echo
} > "$INDEX"

for name in "${!PACKAGES[@]}"; do
  pkg="${PACKAGES[$name]}"
  out="$OUT_DIR/$name.md"
  {
    echo "# $pkg"
    echo
    echo '```text'
    GOWORK=off go doc -all "$pkg"
    echo '```'
  } > "$out"
  echo "- [$pkg]($name.md)" >> "$INDEX"
  echo "wrote $out"
done

echo "wrote $INDEX"
