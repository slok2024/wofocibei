#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p bin

export CGO_ENABLED=0 GOOS=windows

echo "[1/4] Building server windows/amd64..."
GOARCH=amd64 go build -tags sqlite_fts5 -ldflags "-s -w -H windowsgui" -o CBETA-Zen-64.exe ./cmd/server
echo "[2/4] Building server windows/386..."
GOARCH=386 go build -tags sqlite_fts5 -ldflags "-s -w -H windowsgui" -o CBETA-Zen-32.exe ./cmd/server
echo "[3/4] Building builddb windows/amd64..."
GOARCH=amd64 go build -tags sqlite_fts5 -ldflags "-s -w" -o bin/builddb-64.exe ./cmd/builddb
echo "[4/4] Building builddb windows/386..."
GOARCH=386 go build -tags sqlite_fts5 -ldflags "-s -w" -o bin/builddb-32.exe ./cmd/builddb
echo "All Windows binaries built successfully."
