#!/usr/bin/env bash
set -euo pipefail

name="${1:?请指定 BuildKit builder 名称}"
config="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/buildkitd.toml"
# 与 home_backend 使用相同的 BuildKit 镜像版本。
buildkit_image="${BUILDKIT_IMAGE:-moby/buildkit:buildx-stable-1@sha256:cec9f139f45e93c5c69c60f8b07cfad9f43f4ef6b6a6cd917527fea5ff2e3dea}"

docker buildx version
if ! docker buildx inspect "$name" >/dev/null 2>&1; then
  docker buildx create --name "$name" --driver docker-container --use \
    --driver-opt "image=$buildkit_image" --driver-opt network=host \
    --driver-opt "env.http_proxy=${HTTP_PROXY:-}" \
    --driver-opt "env.https_proxy=${HTTPS_PROXY:-}" \
    --driver-opt "env.no_proxy=${NO_PROXY:-.eggleader.site}" \
    --buildkitd-flags '--allow-insecure-entitlement network.host' \
    --buildkitd-config "$config"
fi
docker buildx use "$name"
docker buildx inspect --bootstrap "$name"
