#!/usr/bin/env bash
# The server image's smoke test:
#
#   scripts/smoke-image.sh <image>
#
# It checks the image's configuration and the web app's files in it, then
# runs it as the cluster will: migrate reading the owner's connection string
# from a file, and serve as the image's own user, both with a read-only root
# file system and no capabilities, against a Postgres 18 database that the
# image's own migrate brings up to date; serve answers the API and the web
# app's page and files. It exits 0 when every check passes and 1 otherwise,
# printing the failing container's log. It needs only docker, curl, openssl
# and tar, beside bash, grep and the other POSIX tools.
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

# The Content-Security-Policy of the web app's page (appPolicy in
# api/internal/api/webapp.go), and the API's, which every other response
# carries (internal/httpx's securityHeaders). internal/api's
# TestSmokeTestKnowsTheAppPolicy holds both to the server's.
app_policy="default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
api_policy="default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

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
    --env MCP_RESOURCE_URL=http://localhost:3000/mcp \
    --env ENV=smoke \
    "$@" "$image" >/dev/null
}

running() { [ "$(docker inspect --format '{{.State.Running}}' "$1")" = true ]; }

# get sends GET $1 to serve at $addr, leaves the response's headers in
# $tmp/headers and its body in $tmp/body, and prints its status.
get() {
  curl --silent --show-error --max-time 10 --dump-header "$tmp/headers" --output "$tmp/body" \
    --write-out '%{http_code}' "http://$addr$1"
}

# header prints the value of the last response's header $1 when it came
# exactly once, and how many came otherwise.
header() {
  local n
  n=$(grep -c -i "^$1:" "$tmp/headers" || true)
  if [ "$n" != 1 ]; then
    printf '%s of them' "$n"
    return
  fi
  grep -i "^$1:" "$tmp/headers" | cut -d: -f2- | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//'
}

# expect sends GET $1 and checks that it answers status $2 with exactly one
# Content-Type $3, Cache-Control $4 and Content-Security-Policy $5, and the
# security headers every response carries.
expect() {
  local path=$1 status pair name want got
  status=$(get "$path") || fail "GET $path failed" "$(logs_of "$serve")"
  [ "$status" = "$2" ] || fail "GET $path answered $status, not $2" "$(cat "$tmp/headers")"
  for pair in "Content-Type=$3" "Cache-Control=$4" "Content-Security-Policy=$5" \
    X-Content-Type-Options=nosniff X-Frame-Options=DENY Referrer-Policy=no-referrer \
    Cross-Origin-Resource-Policy=same-origin; do
    name=${pair%%=*}
    want=${pair#*=}
    got=$(header "$name")
    [ "$got" = "$want" ] || fail "GET $path: $name is '$got', not '$want'" "$(cat "$tmp/headers")"
  done
}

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

step "1. image configuration: user 1001, CMD serve in exec form, no ENTRYPOINT, port 3000, WEB_DIST /app/web"
user=$(docker image inspect --format '{{json .Config.User}}' "$image")
cmd=$(docker image inspect --format '{{json .Config.Cmd}}' "$image")
entrypoint=$(docker image inspect --format '{{json .Config.Entrypoint}}' "$image")
ports=$(docker image inspect --format '{{json .Config.ExposedPorts}}' "$image")
env=$(docker image inspect --format '{{json .Config.Env}}' "$image")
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
case $env in
  *'"WEB_DIST=/app/web"'*) ;;
  *) fail "Config.Env is $env, without WEB_DIST=/app/web" ;;
esac

step "2. no shell, no Node"
if docker run --rm --label "$label" --entrypoint /bin/sh "$image" -c true >/dev/null 2>&1; then
  fail "/bin/sh ran in the image"
fi
if docker run --rm --label "$label" --entrypoint node "$image" --version >/dev/null 2>&1; then
  fail "node ran in the image: the web stage's Node reached the runtime"
fi

step "3. the CA bundle"
ca=$(docker create --label "$label" "$image")
docker cp "$ca:/etc/ssl/certs/ca-certificates.crt" - >"$tmp/ca.tar"
grep -q -a 'BEGIN CERTIFICATE' "$tmp/ca.tar" || fail "/etc/ssl/certs/ca-certificates.crt holds no certificate"

step "3b. the web app's files: the build's output alone, root's, readable by all, writable by no one else"
docker cp "$ca:/app/web" - >"$tmp/web.tar"
docker rm "$ca" >/dev/null
# The owner and group of every entry, by number: GNU tar lists them as one
# field, uid/gid, and bsdtar as two after the link count.
owners=$(tar --numeric-owner -tvf "$tmp/web.tar" | awk '{ print ($2 ~ /\//) ? $2 : $3 "/" $4 }' | sort -u)
[ "$owners" = "0/0" ] || fail "/app/web's files belong to $(printf '%s' "$owners" | tr '\n' ' '), not root alone (0/0)"
# Extracted with their modes as they are (-p), not as this umask would have
# them.
mkdir "$tmp/web"
tar -xpf "$tmp/web.tar" -C "$tmp/web"
dist=$tmp/web/web
for file in index.html theme.js manifest.webmanifest icons/icon-180.png; do
  [ -f "$dist/$file" ] || fail "/app/web has no $file"
done
ls "$dist"/assets/*.js >/dev/null 2>&1 || fail "/app/web/assets holds no script"
found=$(find "$dist" -name node_modules -o -name '*.map' -o -name '*.ts' -o -name '*.tsx' -o -name 'package*.json')
[ -z "$found" ] || fail "/app/web holds more than the build's output: $found"
found=$(find "$dist" -perm -g+w -o -perm -o+w)
[ -z "$found" ] || fail "/app/web holds files others may write: $found"
found=$(find "$dist" \( -type f ! -perm -o+r \) -o \( -type d ! -perm -o+rx \))
[ -z "$found" ] || fail "/app/web holds files user 1001 cannot read: $found"
echo "   /app/web: $(find "$dist" -type f | wc -l | tr -d ' ') files, root's, readable by all"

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

step "7. serve, read-only, as the image's user: /api/live, its checked database, a signed-out request"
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
expect /api/live 200 "application/json; charset=utf-8" no-store "$api_policy"
body=$(cat "$tmp/body")
[ "${body//[[:space:]]/}" = '{"status":"ok"}' ] || fail "GET /api/live answered $body" "$(logs_of "$serve")"
# serve listens only once it has connected as gray_app and its schema
# safety check, which holds the database to the newest migration in the
# build, has passed; it then keeps that connection in its pool.
case $(logs_of "$serve") in
  *'"msg":"starting"'*"\"migration\":$latest"*'"msg":"listening"'*) ;;
  *) fail "serve's log does not show it starting at migration $latest and then listening" "$(logs_of "$serve")" ;;
esac
conns=$(sql gray <<<"SELECT count(*) FROM pg_stat_activity WHERE datname = 'gray' AND usename = 'gray_app'")
[ "$conns" -ge 1 ] || fail "serve holds no connection to the database as gray_app" "$(logs_of "$serve")"
# A request with no caller is the API's JSON 401, from sign-in, before any
# database work.
expect /api/v1/me 401 "application/json; charset=utf-8" no-store "$api_policy"
grep -q '"code":"UNAUTHORIZED"' "$tmp/body" || fail "GET /api/v1/me signed out is not the JSON 401" "$(cat "$tmp/body")"
case $(logs_of "$serve") in
  *'"msg":"starting"'*'"build":"dev"'*) fail "serve's build is dev: GIT_SHA did not reach main.version" "$(logs_of "$serve")" ;;
  *'"msg":"starting"'*'"build":"'*) ;;
  *) fail "serve's starting line names no build" "$(logs_of "$serve")" ;;
esac
# With no Sentry DSN the server runs as before, reporting off, and says so
# (feedback and errors design, 3.3); the public config says so too.
case $(logs_of "$serve") in
  *'"msg":"reporting feedback and errors is off"'*) ;;
  *) fail "serve's log does not say reporting is off without a DSN" "$(logs_of "$serve")" ;;
esac
expect /api/v1/config 200 "application/json; charset=utf-8" no-store "$api_policy"
grep -q '"feedback":false' "$tmp/body" || fail "GET /api/v1/config does not say feedback is off" "$(cat "$tmp/body")"
echo "   serve on $addr: live 200 ${body//[[:space:]]/}, at migration $latest, $conns connection(s) as gray_app; signed out, /api/v1/me 401"

step "7b. the web app: its page, its files, a missing file, a client address, the API beside it"
case $(logs_of "$serve") in
  *'the web app is not served'*) fail "serve does not serve the web app" "$(logs_of "$serve")" ;;
  *'"msg":"api: serving the web app","web_dist":"/app/web"'*) ;;
  *) fail "serve's log does not say it serves the web app from /app/web" "$(logs_of "$serve")" ;;
esac
# The page: never stored, with the app's policy and the other headers.
expect / 200 "text/html; charset=utf-8" no-store "$app_policy"
page=$(cat "$tmp/body")
case $page in
  *'<link rel="manifest" href="/manifest.webmanifest"'*'<div id="root"></div>'*) ;;
  *) fail "GET / is not the app's page, linking its manifest" "$page" ;;
esac
# The element the server fills with the account's tag survives the build,
# and with no account cookie it stays empty.
case $page in
  *'<meta name="gray-account" content="" />'*) ;;
  *) fail "GET / with no account cookie lacks the empty gray-account element" "$page" ;;
esac
script=$(grep -o '/assets/[A-Za-z0-9._-]*\.js' "$tmp/body" | head -n 1 || true)
style=$(grep -o '/assets/[A-Za-z0-9._-]*\.css' "$tmp/body" | head -n 1 || true)
[ -n "$script" ] && [ -n "$style" ] || fail "the page names no script or no stylesheet under /assets/" "$page"
# Its hashed files, cached for good, and a font its stylesheet names; each
# keeps the API's policy.
immutable="public, max-age=31536000, immutable"
expect "$script" 200 "text/javascript; charset=utf-8" "$immutable" "$api_policy"
expect "$style" 200 "text/css; charset=utf-8" "$immutable" "$api_policy"
font=$(grep -o '/assets/[A-Za-z0-9._-]*\.woff2' "$tmp/body" | head -n 1 || true)
[ -n "$font" ] || fail "the stylesheet $style names no font under /assets/"
expect "$font" 200 font/woff2 "$immutable" "$api_policy"
# The files that keep their names, revalidated on every use: the theme
# script, the manifest and every icon it names, and the touch icon.
expect /theme.js 200 "text/javascript; charset=utf-8" no-cache "$api_policy"
expect /manifest.webmanifest 200 application/manifest+json no-cache "$api_policy"
# Each carries the icons' version after its name (web/scripts/icons.mjs).
icons=$(grep -o '"/icons/[A-Za-z0-9._-]*\.png[?=A-Za-z0-9]*"' "$tmp/body" | tr -d '"' || true)
[ -n "$icons" ] || fail "the manifest names no icon" "$(cat "$tmp/body")"
served=0
# shellcheck disable=SC2086 # one path per word; none has a space
for icon in $icons /icons/icon-180.png; do
  expect "$icon" 200 image/png no-cache "$api_policy"
  served=$((served + 1))
done
# A client-side address is the page; a missing file and an unknown API
# path are the JSON 404, never the page.
expect /task/0123abcd 200 "text/html; charset=utf-8" no-store "$app_policy"
[ "$(cat "$tmp/body")" = "$page" ] || fail "GET /task/0123abcd is not the app's page" "$(cat "$tmp/body")"
for path in /assets/missing.js /api/v1/nope; do
  expect "$path" 404 "application/json; charset=utf-8" no-store "$api_policy"
  grep -q '"code":"NOT_FOUND"' "$tmp/body" || fail "GET $path is not the JSON 404" "$(cat "$tmp/body")"
done
# And the API still answers. All of this was served from a read-only root
# file system (start_serve), so none of it writes to disk.
expect /api/live 200 "application/json; charset=utf-8" no-store "$api_policy"
echo "   the web app: the page, $script, $style, $font, the manifest and $served icons; a missing file and an API path, the JSON 404"

step "7c. MCP: its metadata, and /mcp's challenge to a request with no token"
case $(logs_of "$serve") in
  *'"msg":"api: serving MCP","resource":"http://localhost:3000/mcp"'*) ;;
  *) fail "serve's log does not say it serves MCP" "$(logs_of "$serve")" ;;
esac
expect /.well-known/oauth-protected-resource/mcp 200 "application/json; charset=utf-8" no-store "$api_policy"
grep -q '"resource":"http://localhost:3000/mcp"' "$tmp/body" ||
  fail "the MCP metadata names another resource" "$(cat "$tmp/body")"
status=$(curl --silent --show-error --max-time 10 --dump-header "$tmp/headers" --output "$tmp/body" \
  --write-out '%{http_code}' --request POST --header 'Content-Type: application/json' \
  --data '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' "http://$addr/mcp") ||
  fail "POST /mcp failed" "$(logs_of "$serve")"
[ "$status" = 401 ] || fail "POST /mcp with no token answered $status, not 401" "$(cat "$tmp/headers")"
want='Bearer resource_metadata="http://localhost:3000/.well-known/oauth-protected-resource/mcp", scope="gray:read gray:write"'
[ "$(header WWW-Authenticate)" = "$want" ] ||
  fail "POST /mcp's challenge is '$(header WWW-Authenticate)'" "$(cat "$tmp/headers")"
echo "   MCP: the metadata, and a 401 challenge naming it"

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
