#!/usr/bin/env bash
set -euo pipefail

version="${1:-${VERSION:-dev}}"
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
mkdir -p dist/release
staging="$(mktemp -d "$PWD/dist/.vibe-agents.XXXXXX")"
trap 'rm -rf -- "$staging"' EXIT

artifacts=(vibe-agent-darwin-arm64 vibe-agent-linux-amd64 vibe-agent-windows-amd64.exe)
# Go 会再次拆分链接参数。仅当本地名称混用两种引号、无法整体引用时才替换空白。
if [[ "$version" == *"'"* && "$version" == *'"'* && "$version" == *[[:space:]]* ]]; then
  version="${version//[[:space:]]/-}"
  printf '构建名称同时含空白和两种引号，引擎版本中的空白已替换为连字符。\n' >&2
fi
flags="-s -w -X main.version=${version}"
if [[ "$version" == *[[:space:]]* ]]; then
  if [[ "$version" == *"'"* ]]; then
    flags="-s -w -X \"main.version=${version}\""
  else
    flags="-s -w -X 'main.version=${version}'"
  fi
fi

# 在独立的 Go 模块中交叉编译，三个目标全部成功后再替换发布文件。
(
  cd agent
  export CGO_ENABLED=0 GOWORK=off
  GOOS=darwin GOARCH=arm64 go build -mod=readonly -trimpath -ldflags "$flags" -o "$staging/${artifacts[0]}" ./cmd/vibe-agent
  GOOS=linux GOARCH=amd64 go build -mod=readonly -trimpath -ldflags "$flags" -o "$staging/${artifacts[1]}" ./cmd/vibe-agent
  GOOS=windows GOARCH=amd64 go build -mod=readonly -trimpath -ldflags "$flags" -o "$staging/${artifacts[2]}" ./cmd/vibe-agent
)

# 单独构建时只校验命令行引擎，桌面打包完成后再合并校验清单。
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
