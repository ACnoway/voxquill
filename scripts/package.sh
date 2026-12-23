#!/bin/sh
# Called after build.sh. Keep credentials, model weights and local audio out of the release.
set -eu
export CGO_ENABLED=0
mkdir -p bin
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/bin" "$stage/scripts"
cp bin/voxquill-worker.exe "$stage/bin/"
cp scripts/worker.ps1 "$stage/scripts/"
cp README.md "$stage/"
(cd "$stage" && zip -q release.zip bin/voxquill-worker.exe scripts/worker.ps1 README.md)
mv "$stage/release.zip" bin/voxquill-worker-windows-amd64.zip
for arch in amd64 arm64; do
  GOOS=linux GOARCH=$arch go build -trimpath -ldflags='-s -w' -o "$stage/voxquill-server" ./cmd/server
  tar -czf "bin/voxquill-server-linux-$arch.tar.gz" -C "$stage" voxquill-server README.md
done
cp compose.yaml compose.postgres.yaml bin/
cp .env.example bin/env.example
(cd bin && sha256sum voxquill-worker.exe voxquill-worker-windows-amd64.zip voxquill-server-linux-*.tar.gz compose.yaml compose.postgres.yaml env.example > SHA256SUMS)
