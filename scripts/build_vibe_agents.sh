#!/usr/bin/env bash
set -euo pipefail

version="${1:-${VERSION:-dev}}"
if [[ ! "$version" =~ ^[a-zA-Z0-9._+-]+$ ]]; then
  printf '版本号只能包含字母、数字、点、下划线、加号和连字符。\n' >&2
  exit 2
fi

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
mkdir -p dist/release
staging="$(mktemp -d dist/.vibe-agents.XXXXXX)"
trap 'rm -rf -- "$staging"' EXIT

artifacts=(vibe-agent-darwin-arm64 vibe-agent-linux-amd64 vibe-agent-windows-amd64.exe)
export CGO_ENABLED=0
flags="-s -w -X main.version=$version"
GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$flags" -o "$staging/${artifacts[0]}" ./cmd/vibe-agent
GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$flags" -o "$staging/${artifacts[1]}" ./cmd/vibe-agent
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$flags" -o "$staging/${artifacts[2]}" ./cmd/vibe-agent

(
  cd "$staging"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${artifacts[@]}"
  else
    shasum -a 256 "${artifacts[@]}"
  fi
) > "$staging/SHA256SUMS.txt"

for artifact in "${artifacts[@]}" SHA256SUMS.txt; do
  mv -f -- "$staging/$artifact" "dist/release/$artifact"
done
printf '已生成 vibe-agent %s 的三个平台二进制和校验文件，目录为 dist/release/。\n' "$version"
