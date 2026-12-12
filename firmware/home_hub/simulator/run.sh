#!/usr/bin/env bash
set -euo pipefail
simulator_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
cmake -S "$simulator_dir" -B "$simulator_dir/../build/simulator" -G Ninja
cmake --build "$simulator_dir/../build/simulator" --parallel 4
exec python3 "$simulator_dir/serve.py" "$@"
