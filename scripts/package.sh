#!/bin/sh
# Called after build.sh. Keep credentials, model weights and local audio out of the release.
set -eu
export CGO_ENABLED=0
mkdir -p bin
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/scripts" "$stage/docs"
cp docs/worker.png "$stage/docs/"
cp bin/voxquill-worker.exe README.md docs/worker-licenses.txt "$stage/"
cp scripts/worker.ps1 "$stage/scripts/"
(cd "$stage" && zip -q release.zip voxquill-worker.exe scripts/worker.ps1 README.md docs/worker.png worker-licenses.txt)
mv "$stage/release.zip" bin/voxquill-worker-windows-amd64.zip
for arch in amd64 arm64; do
  GOOS=linux GOARCH=$arch go build -trimpath -ldflags='-s -w' -o "$stage/voxquill-server" ./cmd/server
  tar -czf "bin/voxquill-server-linux-$arch.tar.gz" -C "$stage" voxquill-server README.md docs/worker.png
done
cp compose.yaml compose.postgres.yaml bin/
cp .env.example bin/env.example
(cd bin && sha256sum voxquill-worker.exe voxquill-worker-windows-amd64.zip voxquill-server-linux-*.tar.gz compose.yaml compose.postgres.yaml env.example > SHA256SUMS)
