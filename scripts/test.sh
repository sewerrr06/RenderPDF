#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
# Queue tests require an empty Redis instance. Never run them against the app.
container=$(docker run --rm -d -p 127.0.0.1::6379 redis:7-alpine)
trap 'docker stop "$container" >/dev/null' EXIT
addr=$(docker port "$container" 6379/tcp)
export RENDERPDF_TEST_REDIS="redis://$addr/0"
export TEST_REDIS_URL="redis://$addr/1"
go test -race -count=1 ./...
go vet ./...
