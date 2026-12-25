#!/usr/bin/env bash
# Build the tablet's link agent: build/link/rmlink-agent-armv7, with a version like
# the apps' build ids (time + hash of the sources), shown by rmctl status.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
id=$(date -u +%m%d%H%M%S)-$( (cd "$root/link" && find cmd/rmlink-agent internal go.mod go.sum -type f ! -name '*_test.go' ! -path '*/testdata/*' -print0 | LC_ALL=C sort -z | xargs -0 sha256sum) | sha256sum | cut -c1-6)
mkdir -p "$root/build/link"
(cd "$root/link" && CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath \
  -ldflags="-s -w -X main.agentVersion=$id" -o "$root/build/link/rmlink-agent-armv7" ./cmd/rmlink-agent)
echo "built link agent $id"
