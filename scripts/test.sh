#!/bin/sh
# Run from repository root after building the Vue frontend. No existing DB is used.
set -eu
umask 077
password=$(openssl rand -hex 24)
container=$(docker run --rm -d -p 127.0.0.1::5432 -e POSTGRES_PASSWORD="$password" postgres:16-alpine)
trap 'docker stop -t 2 "$container" >/dev/null' EXIT
port=$(docker port "$container" 5432/tcp | cut -d: -f2)
export VQ_TEST_DB="postgres://postgres:$password@127.0.0.1:$port/postgres?sslmode=disable"
mkdir -p bin
go build -o bin/voxquill-worker ./cmd/worker
export VQ_TEST_WORKER="$PWD/bin/voxquill-worker"
for i in $(seq 1 40); do
  if docker exec "$container" pg_isready -q -h 127.0.0.1 -U postgres; then break; fi
  sleep 1
done
go vet ./...
go test -count=1 -race ./...
