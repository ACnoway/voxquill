#!/bin/sh
set -eu
(cd web && npm ci --no-fund --no-audit && npm run build)
mkdir -p bin
export CGO_ENABLED=0
go build -trimpath -o bin/voxquill-server ./cmd/server
go build -trimpath -o bin/voxquill-worker ./cmd/worker
GOOS=windows GOARCH=amd64 go build -trimpath -o bin/voxquill-worker.exe ./cmd/worker
