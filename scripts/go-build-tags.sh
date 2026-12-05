#!/usr/bin/env bash

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

mode="${1:-default}"
case "$mode" in
  default|common)
    variant=self-hosted
    field=tags
    ;;
  cloud)
    variant=cloud
    field=tags
    ;;
  csv)
    variant=self-hosted
    field=csv
    ;;
  cloud-csv)
    variant=cloud
    field=csv
    ;;
  goflags)
    variant=self-hosted
    field=goflags
    ;;
  golangci)
    variant=self-hosted
    field=golangci
    ;;
  *)
    cat >&2 <<'EOF'
Usage: scripts/go-build-tags.sh [default|common|cloud|csv|cloud-csv|goflags|golangci] [extra tags...]
EOF
    exit 2
    ;;
esac

shift || true
if command -v jq >/dev/null 2>&1 && [[ -f "$ROOT_DIR/devtool/catalog.json" ]]; then
  for tag in "$@"; do
    if [[ ! "$tag" =~ ^[A-Za-z0-9_]+$ ]]; then
      printf 'invalid Go build tag %q\n' "$tag" >&2
      exit 1
    fi
  done
  tags_json="$(jq -er --arg id "$variant" '.variants[] | select(.id == $id) | .build_tags' "$ROOT_DIR/devtool/catalog.json")"
  extra_json="$(printf '%s\n' "$@" | jq -R 'select(length > 0)' | jq -s '.')"
  tags_csv="$(jq -rn --argjson base "$tags_json" --argjson extra "$extra_json" '($base + $extra) | unique | join(",")')"
  case "$field" in
    tags) printf '%s\n' "${tags_csv//,/ }" ;;
    csv) printf '%s\n' "$tags_csv" ;;
    goflags) printf '%s\n' "-trimpath -tags=${tags_csv}" ;;
    golangci) printf '%s\n' "--build-tags=${tags_csv}" ;;
  esac
  exit 0
fi

args=("$ROOT_DIR/hk" ci go-config "$field" --variant "$variant" --output plain)
for tag in "$@"; do
  args+=(--extra-tag "$tag")
done
exec "${args[@]}"
