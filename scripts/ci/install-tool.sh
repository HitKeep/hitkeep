#!/usr/bin/env bash
set -euo pipefail

tool="${1:?usage: install-tool.sh <tool> [dest-dir]}"
dest_dir="${2:-${RUNNER_TEMP:-/tmp}/hitkeep-ci-bin}"
root_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
catalog="${root_dir}/devtool/catalog.json"

case "$(uname -s)" in
  Linux) os="linux" ;;
  *)
    printf 'install-tool.sh supports Linux runners only (got %s)\n' "$(uname -s)" >&2
    exit 2
    ;;
esac

case "$(uname -m)" in
  x86_64|amd64) arch="amd64" ;;
  aarch64|arm64) arch="arm64" ;;
  *)
    printf 'unsupported architecture: %s\n' "$(uname -m)" >&2
    exit 2
    ;;
esac

platform="${os}_${arch}"
url="$(jq -er --arg tool "$tool" --arg platform "$platform" '.tool_downloads[$tool][$platform].url' "$catalog")"
sha256="$(jq -er --arg tool "$tool" --arg platform "$platform" '.tool_downloads[$tool][$platform].sha256' "$catalog")"
member="$(jq -r --arg tool "$tool" --arg platform "$platform" '.tool_downloads[$tool][$platform].archive_member // ""' "$catalog")"

mkdir -p "$dest_dir"
if [[ -x "${dest_dir}/${tool}" ]]; then
  printf '%s\n' "${dest_dir}/${tool}"
  exit 0
fi

tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT

download="${tmp_dir}/asset"
curl --fail --silent --show-error --location --retry 3 --retry-all-errors "$url" --output "$download"
printf '%s  %s\n' "$sha256" "$download" | sha256sum --check --status

if [[ -n "$member" ]]; then
  tar -xzf "$download" -C "$tmp_dir" "$member"
  install -m 0755 "${tmp_dir}/${member}" "${dest_dir}/${tool}"
else
  install -m 0755 "$download" "${dest_dir}/${tool}"
fi

if [[ -n "${GITHUB_PATH:-}" ]]; then
  printf '%s\n' "$dest_dir" >> "$GITHUB_PATH"
fi

printf '%s\n' "${dest_dir}/${tool}"
