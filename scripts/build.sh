#!/usr/bin/env sh
set -eu
mkdir -p bin
CGO_ENABLED=0 go build -o bin/controller ./cmd/controller
CGO_ENABLED=0 go build -o bin/agent ./cmd/agent
CGO_ENABLED=0 go build -o bin/payload ./cmd/payload
