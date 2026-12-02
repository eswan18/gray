#!/usr/bin/env bash
# The server image's smoke test:
#
#   scripts/smoke-image.sh <image>
#
# It checks the image's configuration, then runs it as the cluster will:
# migrate reading the owner's connection string from a file, and serve as
# the image's own user, both with a read-only root file system and no
# capabilities, against a Postgres 18 database that the image's own migrate
# brings up to date. It exits 0 when every check passes and 1 otherwise,
# printing the failing container's log. It needs only docker, curl and
# openssl, beside bash and grep.
#
# Every container, network and temporary directory it makes is removed when
# it exits. Every password is generated here with openssl, reaches docker
# through the environment or standard input, never a command line, and is
# never printed: each log printed has them replaced by [redacted].
set -euo pipefail

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
  echo "usage: scripts/smoke-image.sh <image>" >&2
  exit 2
fi
image=$1
root=$(cd "$(dirname "$0")/.." && pwd)

# postgres:18-alpine (18.7-alpine3.24 when pinned), the tag the Go tests'
# internal/testdb runs, pinned by the digest of its multi-platform index, as
# `docker buildx imagetools inspect postgres:18-alpine` prints it.
postgres_image=postgres:18-alpine@sha256:0115267ab5a509022df9319c77be365cef335adb71556c75f60f5360ee247e71

run=gray-smoke-$(openssl rand -hex 4)
label=gray-smoke=$run
db=$run-db
serve=$run-serve
stack=$run-stack
tmp=$(mktemp -d)
chmod 0700 "$tmp"
secrets=()

cleanup() {
  local status=$? ids
  ids=$(docker ps --all --quiet --filter "label=$label" 2>/dev/null || true)
  if [ -n "$ids" ]; then
    # shellcheck disable=SC2086 # one argument per container id
    docker rm --force $ids >/dev/null 2>&1 || true
  fi
  docker network rm "$run" >/dev/null 2>&1 || true
  rm -rf "$tmp"
  if [ "$status" -ne 0 ]; then
    echo "smoke test FAILED: $image" >&2
    exit 1
  fi
}
trap cleanup EXIT
# An unexpected failure outside a function names its line. (Not inherited by
# functions: a function's failure is reported by its caller or its command.)
trap 'echo "FAIL: line $LINENO: $BASH_COMMAND" >&2' ERR

# redact prints its argument with every password replaced.
redact() {
  local text=$1 secret
  for secret in ${secrets[@]+"${secrets[@]}"}; do
    text=${text//$secret/[redacted]}
  done
  printf '%s\n' "$text"
}

# fail reports a failed check, prints the log given, redacted, and exits.
fail() {
  echo "FAIL: $1" >&2
  if [ "$#" -gt 1 ]; then
    echo "--- log ---" >&2
    redact "$2" >&2
    echo "--- end of log ---" >&2
  fi
  exit 1
}

step() { printf '== %s\n' "$*"; }

logs_of() { docker logs "$1" 2>&1 || true; }

# sql runs the SQL on standard input as postgres in database $1 and prints
# what it returns, unaligned, one row per line.
sql() {
  local out
  if ! out=$(docker exec --interactive "$db" psql -X -q -A -t -v ON_ERROR_STOP=1 -U postgres -d "$1" 2>&1); then
    fail "psql in database $1" "$out"
  fi
  printf '%s' "$out"
}

# migrate runs the image's migrate command as the migrate Job does, with
# any further docker options given, and prints its output.
migrate() {
  docker run --rm --label "$label" \
    --read-only --cap-drop ALL --security-opt no-new-privileges \
    --network "$run" \
    --volume "$tmp/migrate:/mnt/migrate:ro" \
    --env DATABASE_URL_FILE=/mnt/migrate/DATABASE_URL \
    "$@" "$image" /app/gray-server migrate 2>&1
}

# start_serve starts the image's default command, serve, detached, as
# container $1, with any further docker options given.
start_serve() {
  local name=$1
  shift
  DATABASE_URL=$app_url docker run --detach --name "$name" --label "$label" \
    --read-only --cap-drop ALL --security-opt no-new-privileges \
    --network "$run" --publish 127.0.0.1::3000 \
    --env DATABASE_URL \
    --env IDP_BASE_URL=http://identity.invalid \
    --env IDP_PUBLIC_URL=https://identity.invalid \
    --env IDP_AUDIENCE=https://smoke.invalid \
    --env APP_BASE_URL=http://localhost:3000 \
    --env ENV=smoke \
    "$@" "$image" >/dev/null
}

running() { [ "$(docker inspect --format '{{.State.Running}}' "$1")" = true ]; }

# The newest migration in this checkout, which the image embeds.
latest=0
for file in "$root"/api/migrations/*.up.sql; do
  name=${file##*/}
  number=$((10#${name%%_*}))
  if [ "$number" -gt "$latest" ]; then
    latest=$number
  fi
done
[ "$latest" -gt 0 ] || fail "no migrations found under $root/api/migrations"

step "1. image configuration: user 1001, CMD serve in exec form, no ENTRYPOINT, port 3000"
user=$(docker image inspect --format '{{json .Config.User}}' "$image")
cmd=$(docker image inspect --format '{{json .Config.Cmd}}' "$image")
entrypoint=$(docker image inspect --format '{{json .Config.Entrypoint}}' "$image")
ports=$(docker image inspect --format '{{json .Config.ExposedPorts}}' "$image")
[ "$user" = '"1001"' ] || fail "Config.User is $user, not \"1001\""
[ "$cmd" = '["/app/gray-server","serve"]' ] || fail "Config.Cmd is $cmd"
case $entrypoint in
  null | '[]') ;;
  *) fail "Config.Entrypoint is $entrypoint, not empty" ;;
esac
case $ports in
  *'"3000/tcp"'*) ;;
  *) fail "Config.ExposedPorts is $ports, without 3000/tcp" ;;
esac

step "2. no shell"
if docker run --rm --label "$label" --entrypoint /bin/sh "$image" -c true >/dev/null 2>&1; then
  fail "/bin/sh ran in the image"
fi

step "3. the CA bundle"
ca=$(docker create --label "$label" "$image")
docker cp "$ca:/etc/ssl/certs/ca-certificates.crt" - >"$tmp/ca.tar"
grep -q -a 'BEGIN CERTIFICATE' "$tmp/ca.tar" || fail "/etc/ssl/certs/ca-certificates.crt holds no certificate"
docker rm "$ca" >/dev/null

step "4. a Postgres 18 database owned by a role like Neon's neondb_owner"
docker network create --label "$label" "$run" >/dev/null
# The image requires a superuser password; nothing connects with it, since
# psql runs inside the container over its socket.
postgres_password=$(openssl rand -hex 16)
owner_password=$(openssl rand -hex 16)
app_password=$(openssl rand -hex 16)
secrets+=("$postgres_password" "$owner_password" "$app_password")
POSTGRES_PASSWORD=$postgres_password docker run --detach --name "$db" --label "$label" \
  --network "$run" --env POSTGRES_PASSWORD "$postgres_image" >/dev/null
# Ready over TCP, which the entrypoint's temporary set-up server never
# listens on, so this is the real server.
deadline=$((SECONDS + 60))
until docker exec "$db" pg_isready -q -h 127.0.0.1 -U postgres >/dev/null 2>&1; do
  ((SECONDS < deadline)) || fail "Postgres was not ready within 60 seconds" "$(logs_of "$db")"
  sleep 0.5
done
# The builtin C.UTF-8 locale passes the server's collation rule whatever
# the container's default locale is.
sql postgres >/dev/null <<SQL
CREATE ROLE gray_owner LOGIN CREATEROLE BYPASSRLS NOSUPERUSER PASSWORD '$owner_password';
CREATE DATABASE gray OWNER gray_owner LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8' TEMPLATE template0;
SQL

step "5. migrate from DATABASE_URL_FILE, read-only, twice"
# The temporary directory is the owner's alone; the directory mounted into
# the container, and the file in it, are readable by any user, as a CSI
# secrets volume's are, so that user 1001 can read them on any host.
mkdir -m 0755 "$tmp/migrate"
(umask 022 && printf '%s\n' "postgres://gray_owner:$owner_password@$db:5432/gray?sslmode=disable" >"$tmp/migrate/DATABASE_URL")
# The first run as the image's own user, as a preview's migrate
# initContainer runs it (no securityContext); the second as the migrate
# Job's securityContext runs it, user 1001 named explicitly. The second has
# nothing to apply.
for user_option in "" "--user=1001"; do
  who="migrate ${user_option:-as the image user}"
  # shellcheck disable=SC2086 # no option at all on the first run
  if ! out=$(migrate $user_option); then
    fail "$who exited non-zero" "$out"
  fi
  case $out in
    *"$owner_password"*) fail "$who printed the owner's password" "$out" ;;
  esac
  case $out in
    *"database is up to date"*) ;;
    *) fail "$who did not say the database is up to date" "$out" ;;
  esac
  case $out in
    *" build=dev"*) fail "$who: the build is dev, so GIT_SHA did not reach main.version" "$out" ;;
    *" build="*) ;;
    *) fail "$who: the success line names no build" "$out" ;;
  esac
  build=${out##* build=}
  build=${build%%[[:space:]]*}
  echo "   $who: up to date, build=$build"
done
state=$(sql gray <<<'SELECT version, dirty FROM public.schema_migrations')
[ "$state" = "$latest|f" ] || fail "schema_migrations is '$state', not '$latest|f'"

step "6. migrate refuses DATABASE_URL and DATABASE_URL_FILE together"
code=0
out=$(migrate --env DATABASE_URL=postgres://unused.invalid/gray) || code=$?
[ "$code" -eq 1 ] || fail "migrate with both variables exited $code, not 1" "$out"
case $out in
  *"both DATABASE_URL and DATABASE_URL_FILE are set"*) ;;
  *) fail "migrate with both variables did not say why it refused" "$out" ;;
esac

step "7. serve, read-only, as the image's user: /api/live, then /api/health"
sql gray >/dev/null <<SQL
ALTER ROLE gray_app LOGIN PASSWORD '$app_password';
SQL
app_url="postgres://gray_app:$app_password@$db:5432/gray?sslmode=disable"
start_serve "$serve"
addr=""
live=""
deadline=$((SECONDS + 60))
while ((SECONDS < deadline)); do
  running "$serve" || fail "serve exited before /api/live answered" "$(logs_of "$serve")"
  if [ -z "$addr" ]; then
    addr=$(docker port "$serve" 3000/tcp 2>/dev/null || true)
    addr=${addr%%$'\n'*}
  fi
  if [ -n "$addr" ]; then
    live=$(curl --silent --output /dev/null --write-out '%{http_code}' --max-time 2 "http://$addr/api/live" || true)
    if [ "$live" = 200 ]; then
      break
    fi
  fi
  sleep 0.5
done
[ "$live" = 200 ] || fail "GET /api/live did not answer 200 within 60 seconds (last: ${live:-none})" "$(logs_of "$serve")"
health=$(curl --silent --show-error --max-time 10 --write-out '\n%{http_code}' "http://$addr/api/health") ||
  fail "GET /api/health failed" "$(logs_of "$serve")"
status=${health##*$'\n'}
body=${health%$'\n'*}
[ "$status" = 200 ] || fail "GET /api/health answered $status: $body" "$(logs_of "$serve")"
[ "${body//[[:space:]]/}" = '{"status":"ok"}' ] || fail "GET /api/health answered $body" "$(logs_of "$serve")"
case $(logs_of "$serve") in
  *'"msg":"starting"'*'"build":"dev"'*) fail "serve's build is dev: GIT_SHA did not reach main.version" "$(logs_of "$serve")" ;;
  *'"msg":"starting"'*'"build":"'*) ;;
  *) fail "serve's starting line names no build" "$(logs_of "$serve")" ;;
esac
echo "   serve on $addr: live 200, health 200 ${body//[[:space:]]/}"

step "8. a clean stop"
docker stop --time 40 "$serve" >/dev/null
code=$(docker inspect --format '{{.State.ExitCode}}' "$serve")
[ "$code" = 0 ] || fail "serve exited $code after SIGTERM, not 0" "$(logs_of "$serve")"
case $(logs_of "$serve") in
  *'"msg":"stopped"'*) ;;
  *) fail "serve's log does not say it stopped" "$(logs_of "$serve")" ;;
esac

step "9. the parser's stack check runs in this image: a 1 MB stack limit refuses the start"
start_serve "$stack" --ulimit stack=1048576:1048576
deadline=$((SECONDS + 30))
while running "$stack"; do
  ((SECONDS < deadline)) || fail "with a 1 MB stack limit serve was still running after 30 seconds" "$(logs_of "$stack")"
  sleep 0.5
done
code=$(docker inspect --format '{{.State.ExitCode}}' "$stack")
[ "$code" = 1 ] || fail "with a 1 MB stack limit serve exited $code, not 1" "$(logs_of "$stack")"
case $(logs_of "$stack") in
  *"the filter parser's stack"*) ;;
  *) fail "with a 1 MB stack limit serve stopped for another reason" "$(logs_of "$stack")" ;;
esac

echo "smoke test passed: $image"
