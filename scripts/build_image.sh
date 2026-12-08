#!/usr/bin/env bash
set -euo pipefail

if (( $# < 4 )); then
  printf '用法  %s <镜像> <Dockerfile> <构建目录> <缓存引用> [附加镜像标签 ...]\n' "$0" >&2
  exit 2
fi
image="$1"
dockerfile="$2"
context="$3"
cache="$4"
shift 4
started=$SECONDS

tags=(--tag "$image")
for tag in "$@"; do
  tags+=(--tag "$tag")
done

docker buildx build --platform linux/amd64 --network host --allow network.host --file "$dockerfile" --push \
  "${tags[@]}" \
  --cache-from "type=registry,ref=$cache" \
  --cache-to "type=registry,ref=$cache,mode=max,image-manifest=true,oci-mediatypes=true" \
  --build-arg "HTTP_PROXY=${HTTP_PROXY:-}" \
  --build-arg "HTTPS_PROXY=${HTTPS_PROXY:-}" \
  --build-arg "NO_PROXY=${NO_PROXY:-}" "$context"
printf '已构建并推送镜像 %s，用时 %d 秒。\n' "$image" "$((SECONDS - started))"
