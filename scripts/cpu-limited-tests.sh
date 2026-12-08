#!/usr/bin/env bash
# cpu-limited-tests.sh runs the Go module's tests as CI's slower machines
# would: every Postgres container the run starts held to half a CPU,
# GOMAXPROCS=1, four packages at once. Only this run's containers are
# throttled, found by their testcontainers session id, so other containers
# on a shared daemon are left alone. Arguments are the packages, ./... by
# default: make test-cpu-limited, or scripts/cpu-limited-tests.sh
# ./internal/dbtest/ from anywhere.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root/api"
[ $# -gt 0 ] || set -- ./...

events=$(mktemp)
fifo=$(mktemp -u)
mkfifo "$fifo"
trap 'rm -f "$events" "$fifo"' EXIT
# Docker 29 has no {{.ID}} in an event's format: with it the loop below
# would throttle nothing, silently.
docker events --filter type=container --filter event=start --filter image=postgres:18-alpine \
	--format '{{.Actor.ID}} {{index .Actor.Attributes "org.testcontainers.sessionId"}}' >"$events" &
watcher=$!

GOMAXPROCS=1 GRAY_REQUIRE_DOCKER=1 go test -p 4 -count=1 -timeout 30m "$@" &
tests=$!

# Computed from the go test process before its first container starts;
# the events file holds every start since before go test began.
session=$(go run "$root/scripts/testcontainers-session.go" "$tests")
echo "cpu-limited-tests: throttling the containers of session $session"

while read -r id label; do
	[ "$label" = "$session" ] || continue
	docker update --cpus 0.5 "$id" >/dev/null
	cpus=$(docker inspect --format '{{.HostConfig.NanoCpus}}' "$id" 2>/dev/null || true)
	if [ -n "$cpus" ] && [ "$cpus" != 500000000 ]; then
		echo "cpu-limited-tests: container $id has NanoCpus $cpus, not 500000000" >&2
	fi
	echo "cpu-limited-tests: held container ${id:0:12} to half a CPU" >&2
done <"$fifo" &
throttle=$!
tail -n +1 -f "$events" >"$fifo" &
tailer=$!

status=0
wait "$tests" || status=$?
kill "$tailer" "$watcher" 2>/dev/null || true
wait "$throttle" 2>/dev/null || true
exit "$status"
