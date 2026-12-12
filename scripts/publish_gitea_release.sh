#!/usr/bin/env bash
set +x
set -euo pipefail

tag="${RELEASE_TAG:-}"
prerelease=false
# 标签和手工指定的版本正式发布，main 的每次提交单独预发布。
if [[ -z "$tag" && "${GITHUB_REF:-}" == refs/tags/v* ]]; then
  tag="${GITHUB_REF#refs/tags/}"
fi
if [[ -z "$tag" ]]; then
  if [[ "${GITHUB_REF:-}" != refs/heads/main ]]; then
    printf '当前引用没有待发布的版本。\n'
    exit 0
  fi
  prerelease=true
elif [[ "$tag" == [Ll][Aa][Tt][Ee][Ss][Tt] || ! "$tag" =~ ^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$ ]]; then
  printf '正式发布标签格式无效或使用了保留名称 latest。\n' >&2
  exit 2
fi

: "${GITHUB_SERVER_URL:?缺少 Gitea 服务地址}"
: "${GITHUB_REPOSITORY:?缺少 Gitea 仓库路径}"
: "${GITHUB_TOKEN:?缺少 Gitea Actions 令牌}"
commit="${BUILD_SHA:-${GITHUB_SHA:?缺少当前提交 SHA}}"
repo_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
if [[ "$prerelease" == true ]]; then
  tag="${MAIN_RELEASE_TAG:-${VERSION:-}}"
  if [[ -z "$tag" ]]; then
    commit_date="$(TZ=UTC git -C "$repo_dir" show -s --format=%cd --date=format:%Y%m%d "$commit")"
    tag="main-${commit_date}-${commit:0:7}"
  fi
  if [[ ! "$tag" =~ ^main-[0-9]{8}-[0-9a-f]{7}$ ]]; then
    printf '预发布标签须符合 main-YYYYMMDD-<7 位提交 SHA> 格式。\n' >&2
    exit 2
  fi
fi

server="${GITHUB_SERVER_URL%/}"
api="$server/api/v1/repos/$GITHUB_REPOSITORY/releases"
asset_dir="${1:-$repo_dir/dist/release}"
artifacts=(
  Vibe-Light-macOS-arm64.zip
  Vibe-Light-Windows-x64-Setup.exe
  Vibe-Light-Windows-x64-portable.zip
  Vibe-Light-Linux-x64.AppImage
  Vibe-Light-Linux-x64.deb
  vibe-agent-darwin-arm64
  vibe-agent-linux-amd64
  vibe-agent-windows-amd64.exe
  SHA256SUMS.txt
)
# 先检查全部附件，避免在构建不完整时更新已有发布。
for asset in "${artifacts[@]}"; do
  if [[ ! -s "$asset_dir/$asset" ]]; then
    printf '发布文件缺失或为空 %s\n' "$asset_dir/$asset" >&2
    exit 1
  fi
done

cd -- "$asset_dir"
response="$(mktemp)"
trap 'rm -f -- "$response"' EXIT

gitea_request() {
  local method="$1" url="$2"
  shift 2
  # 通过标准输入传递鉴权头，避免把令牌放入日志或 curl 参数。
  printf 'Authorization: token %s\n' "$GITHUB_TOKEN" |
    curl --disable --noproxy '*' --silent --show-error --connect-timeout 15 --max-time 600 \
      --header @- --header 'Accept: application/json' --request "$method" \
      --output "$response" --write-out '%{http_code}' "$@" "$url"
}

require_status() {
  local method="$1" url="$2" expected="$3" actual
  shift 3
  actual="$(gitea_request "$method" "$url" "$@")" || return 1
  if [[ "$actual" != "$expected" ]]; then
    printf 'Gitea 请求 %s %s 返回 HTTP %s，期望 %s。\n' "$method" "$url" "$actual" "$expected" >&2
    return 1
  fi
}

release_id() {
  python3 -c 'import json, sys; print(int(json.load(sys.stdin)["id"]))' < "$response"
}

payload="$(python3 - "$tag" "$commit" "$prerelease" "$server/$GITHUB_REPOSITORY" <<'PY'
import json
import sys

tag, commit, prerelease, repo = sys.argv[1:]
body = f"""构建提交 [`{commit}`]({repo}/commit/{commit})。

### 桌面小程序（推荐）

桌面包已内置本机引擎。按系统选择一个附件，校验后安装。

- macOS ARM64（Apple 芯片）下载 `Vibe-Light-macOS-arm64.zip`，解压后将 Vibe Light 拖入「应用程序」。
- Windows x64 安装版运行 `Vibe-Light-Windows-x64-Setup.exe`。便携版解压 `Vibe-Light-Windows-x64-portable.zip` 后运行目录中的 `Vibe Light.exe`。
- Linux x64 下载 `Vibe-Light-Linux-x64.AppImage`，赋予执行权限后运行。Debian / Ubuntu 用户也可安装 `Vibe-Light-Linux-x64.deb`。

### 命令行引擎（无界面环境可选）

按系统下载 `vibe-agent-darwin-arm64`、`vibe-agent-linux-amd64` 或 `vibe-agent-windows-amd64.exe`。运行引擎的 `version` 子命令应输出 `{tag}`。

### SHA256 校验

下载同一版本的 `SHA256SUMS.txt`。用实际文件名替换下方的 `文件名`，将输出的哈希值与清单中该文件所在行的第一列比对。

- macOS 使用 `shasum -a 256 文件名`
- Linux 使用 `sha256sum 文件名`
- Windows PowerShell 使用 `Get-FileHash -Algorithm SHA256 文件名`"""
print(json.dumps({
    "tag_name": tag,
    "name": f"Vibe Light {tag}",
    "body": body,
    "target_commitish": commit,
    "draft": False,
    "prerelease": prerelease == "true",
}, ensure_ascii=False))
PY
)"

release_by_tag="$api/tags/$tag"
json_args=(--header 'Content-Type: application/json' --data-binary "$payload")
status="$(gitea_request GET "$release_by_tag")"
case "$status" in
  200)
    id="$(release_id)"
    require_status PATCH "$api/$id" 200 "${json_args[@]}"
    ;;
  404)
    require_status POST "$api" 201 "${json_args[@]}"
    id="$(release_id)"
    ;;
  *)
    printf '查询 Gitea Release %s 返回 HTTP %s。\n' "$tag" "$status" >&2
    exit 1
    ;;
esac

asset_api="$api/$id/assets"
require_status GET "$asset_api" 200
# 只替换本次构建的九个文件，保留 Release 下的其他附件。
old_assets="$(python3 -c '
import json
import sys

names = set(sys.argv[1:])
for asset in json.load(sys.stdin):
    if asset["name"] in names:
        print(asset["name"], int(asset["id"]), sep="\t")
' "${artifacts[@]}" < "$response")"

for asset in "${artifacts[@]}"; do
  while IFS=$'\t' read -r name old_id; do
    if [[ "$name" == "$asset" ]]; then
      require_status DELETE "$asset_api/$old_id" 204
    fi
  done <<< "$old_assets"
  require_status POST "$asset_api?name=$asset" 201 --form "attachment=@$asset"
  printf '已上传 %s\n' "$asset"
done
printf '已发布 Gitea Release %s，提交 %s。\n' "$tag" "$commit"
