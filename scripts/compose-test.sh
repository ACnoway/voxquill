#!/bin/sh
# Disposable isolated projects; never read the operator's .env or real database.
set -eu
: "${VQ_IMAGE:?set VQ_IMAGE to an already built local image}"
export VQ_ORIGIN=http://127.0.0.1:8090 VQ_PORT=0 VQ_WORKER_TOKEN='' DATABASE_URL=''
export POSTGRES_PASSWORD=$(openssl rand -hex 24)
for mode in sqlite postgres; do
  export COMPOSE_PROJECT_NAME="vqcheck$(openssl rand -hex 6)"
  set -- -f compose.yaml
  if [ "$mode" = postgres ]; then set -- "$@" -f compose.postgres.yaml; fi
  dc() { docker compose --env-file /dev/null "$@"; }
  trap 'dc "$@" down -v' EXIT
  dc "$@" up -d --wait --wait-timeout 90 --pull never
  dc "$@" exec -T server sh -ec 'test -s /data/setup-token; test -w /data; test "$(id -u)" != 0'
  if [ "$mode" = sqlite ]; then
    dc "$@" exec -T server test -s /data/voxquill.db
  else
    dc "$@" exec -T server test ! -e /data/voxquill.db
  fi
  openssl rand -hex 24 | dc "$@" exec -T server voxquill-server passwd demo
  dc "$@" restart server
  dc "$@" up -d --wait --wait-timeout 90 --pull never
  dc "$@" exec -T server wget -qO- http://127.0.0.1:8090/api/setup | grep -q '"required":false'
  dc "$@" down -v
  trap - EXIT
  echo "$mode Compose OK"
done
