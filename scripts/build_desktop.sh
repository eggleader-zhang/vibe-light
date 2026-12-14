#!/usr/bin/env bash
set -euo pipefail

version="${1:-${VERSION:-dev}}"
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

# 工作流在安装桌面依赖前也会调用此函数，只用 Node.js 计算打包版本。
desktop_semver() {
  node - "$1" <<'JS'
const raw = process.argv[2].trim()
// 保留合法版本的预发布段和构建信息，并遵守 node-semver 的长度与整数范围。
const match = /^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([\da-zA-Z-]+(?:\.[\da-zA-Z-]+)*))?(?:\+[\da-zA-Z-]+(?:\.[\da-zA-Z-]+)*)?$/.exec(raw)
if (match && raw.length <= 256 && match.slice(1, 4).every(part => Number.isSafeInteger(Number(part))) &&
    !match[4]?.split('.').some(part => /^0\d+$/.test(part))) {
  console.log(raw.replace(/^v/, ''))
} else {
  // 短 SHA 也可能全是数字。给带前导零的纯数字段加 g，保留原始位数。
  const suffix = (raw.match(/[a-zA-Z0-9]+/g) || ['dev']).join('.')
    .slice(0, 180).replace(/\.$/, '').replace(/\b0\d+\b/g, 'g$&')
  console.log('1.0.0-' + suffix)
}
JS
}

# 只查询版本时不编译引擎，也不写入资源和发布目录。
if [[ "${2:-}" == --print-semver ]]; then
  desktop_semver "$version"
  exit 0
fi

release="$PWD/dist/release"
agents=(vibe-agent-darwin-arm64 vibe-agent-windows-amd64.exe vibe-agent-linux-amd64)

# 三端引擎由同一次交叉编译生成。本地切换版本时也要避免复用旧的发布目录。
case "$(node -p 'process.platform + "-" + process.arch')" in
  darwin-arm64) native="${agents[0]}" ;;
  win32-x64)    native="${agents[1]}" ;;
  linux-x64)    native="${agents[2]}" ;;
  *)            native= ;;
esac
if [[ ! -s "$release/${agents[0]}" || ! -s "$release/${agents[1]}" || ! -s "$release/${agents[2]}" ]] ||
   [[ -n "$native" && -x "$release/$native" && "$("$release/$native" version)" != "$version" ]]; then
  scripts/build_vibe_agents.sh "$version"
fi

# 契约测试和 electron-builder 都从这里读取引擎，每次都覆盖已有资源。
cd desktop
mkdir -p resources/bin/{mac-arm64,linux-x64,win-x64}
install -m 0755 "$release/${agents[0]}" resources/bin/mac-arm64/vibe-agent
cp -f "$release/${agents[1]}" resources/bin/win-x64/vibe-agent.exe
install -m 0755 "$release/${agents[2]}" resources/bin/linux-x64/vibe-agent
if [[ "${2:-}" == --prepare-only ]]; then
  exit 0
fi

requested="${DESKTOP_TARGETS:-mac win linux}"
read -r -a targets <<< "${requested//,/ }"
if [[ ${#targets[@]} -eq 0 ]]; then
  printf 'DESKTOP_TARGETS 至少需要一个目标。\n' >&2
  exit 2
fi
for target in "${targets[@]}"; do
  case "$target" in
    mac|win|linux) ;;
    *) printf '未知桌面目标 %s，请使用 mac、win 或 linux。\n' "$target" >&2; exit 2 ;;
  esac
done

# Electron 使用合法的 SemVer，更新器使用原始标签。仅覆盖包内元数据。
semver="$(desktop_semver "$version")"
metadata=(--config.extraMetadata.version="$semver" --config.extraMetadata.vibeReleaseTag="$version")
# 本地可指定更新仓库，两者均未设置时沿用 package.json 中的默认值。
update_repo="${VIBE_UPDATE_REPO:-${GITHUB_REPOSITORY:-}}"
if [[ -n "$update_repo" ]]; then
  metadata+=(--config.extraMetadata.vibeUpdateRepo="$update_repo")
fi

mac_files=(Vibe-Light-macOS-arm64.zip)
win_files=(Vibe-Light-Windows-x64-Setup.exe Vibe-Light-Windows-x64-portable.zip)
linux_files=(Vibe-Light-Linux-x64.AppImage Vibe-Light-Linux-x64.deb)

build_target() {
  local platform="$1" arch="$2" file
  shift 2
  # 清除这个目标的旧输出，避免打包遗漏时误收上次构建的同名文件。
  for file in "$@"; do
    rm -f -- "release/$file"
  done
  npx electron-builder "--$platform" "--$arch" --publish never "${metadata[@]}"
  for file in "$@"; do
    if [[ ! -s "release/$file" ]]; then
      printf '桌面目标 %s 的预期产物缺失或为空：desktop/release/%s\n' "$platform" "$file" >&2
      exit 1
    fi
  done
  for file in "$@"; do
    mv -f -- "release/$file" "$release/$file"
  done
}

npm run build
for target in "${targets[@]}"; do
  case "$target" in
    mac)   build_target mac arm64 "${mac_files[@]}" ;;
    win)   build_target win x64 "${win_files[@]}" ;;
    linux) build_target linux x64 "${linux_files[@]}" ;;
  esac
done

# 按发布清单的固定顺序校验，单平台构建也包括目录中其余已生成的安装包。
cd "$release"
artifacts=()
for file in "${mac_files[@]}" "${win_files[@]}" "${linux_files[@]}"; do
  if [[ -f "$file" ]]; then
    artifacts+=("$file")
  fi
done
artifacts+=("${agents[@]}")
sums="$(mktemp .SHA256SUMS.XXXXXX)"
trap 'rm -f -- "$sums"' EXIT
if command -v sha256sum >/dev/null 2>&1; then
  sha256sum "${artifacts[@]}" > "$sums"
else
  shasum -a 256 "${artifacts[@]}" > "$sums"
fi
# mktemp 默认仅允许创建者读取，发布前让其他用户也能读取校验清单。
chmod 0644 "$sums"
mv -f -- "$sums" SHA256SUMS.txt
printf '已生成 Vibe Light %s 的桌面包与统一校验文件，目录为 dist/release/。\n' "$semver"
