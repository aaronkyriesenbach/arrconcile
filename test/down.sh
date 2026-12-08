#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$here"

export HA_PORT="${HA_PORT:-6262}"
export DATA_DIR="${DATA_DIR:-./data}"
export COMPOSE_PROJECT_NAME="${COMPOSE_PROJECT_NAME:-hadecl-test}"

docker compose down -v --remove-orphans
rm -rf "$DATA_DIR"
