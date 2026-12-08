#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$here"

export HA_PORT="${HA_PORT:-6262}"
export DATA_DIR="${DATA_DIR:-./data}"
export COMPOSE_PROJECT_NAME="${COMPOSE_PROJECT_NAME:-hadecl-test}"

mkdir -p secrets "$DATA_DIR/config" "$DATA_DIR/media/movies" "$DATA_DIR/media/tv" "$DATA_DIR/media/music" "$DATA_DIR/media/downloads"
chmod -R a+rwX "$DATA_DIR/media"

if [ ! -s secrets/holyarrs_owner ]; then
  printf '%s\n' 'test-owner-password-1' > secrets/holyarrs_owner
fi
if [ ! -s secrets/holyarrs_api_key ]; then
  echo "hak_$(head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=')" > secrets/holyarrs_api_key
fi
chmod 644 secrets/*

docker compose up -d

key="$(cat secrets/holyarrs_api_key)"
for _ in $(seq 1 150); do
  if curl -sf "http://127.0.0.1:${HA_PORT}/healthz" >/dev/null &&
    curl -sf -H "X-Api-Key: $key" "http://127.0.0.1:${HA_PORT}/api/v1/app/about" >/dev/null; then
    echo "holyarrs ready on port ${HA_PORT}"
    exit 0
  fi
  sleep 0.2
done
echo "holyarrs did not become ready" >&2
docker compose logs holyarrs | tail -30 >&2
exit 1
