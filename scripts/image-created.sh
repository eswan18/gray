#!/usr/bin/env bash
# The image's created-time check:
#
#   scripts/image-created.sh
#
# It builds the Dockerfile twice with the BuildKit the mainline build pins
# (cloudbuild.yaml's moby/buildkit, read from that file), through buildx's
# docker-container driver as Cloud Build runs it: once, then again as the
# next commit's build would be, with another GIT_SHA and the first build's
# cache. It passes when the second image keeps every layer of the first but
# the last, the server's binary, and its created time is later than the
# first's. Staging's Image Updater (k8s/argocd/image-updater.yaml) takes the
# newest build by exactly that time, and BuildKit gives an image its last
# layer's time: were the last layer one the cache keeps between commits,
# such as the web app's, every commit that leaves it alone would get the same
# time, and the updater could not tell them apart. It exits 0 when every
# check passes and 1 otherwise.
#
# Why that BuildKit, and not this machine's docker build: Docker's own
# builder, with its classic image store, remakes a COPY --link layer whose
# base changed, so its images get a new time whatever the layer order, and a
# check run with it passes either way. The difference from Cloud Build left
# is the cache: here the builder's own, which the second build finds as the
# first left it; there the registry's buildcache tag, written by the build
# before.
#
# The times are compared whole, to the nanosecond, as docker gives them: the
# two builds can finish within the same second.
#
# The builder, its state and the two images it loads are removed when it
# exits; the BuildKit image it pulls is kept, like any pinned image. It
# needs only docker with buildx and openssl, beside bash and sed.
set -euo pipefail
# Byte order, so that the times compare digit by digit.
export LC_ALL=C

if [ "$#" -ne 0 ]; then
  echo "usage: scripts/image-created.sh" >&2
  exit 2
fi
root=$(cd "$(dirname "$0")/.." && pwd)
run=gray-image-created-$(openssl rand -hex 4)
first=$run:first
next=$run:next

cleanup() {
  local status=$?
  docker buildx rm --force "$run" >/dev/null 2>&1 || true
  docker image rm --force "$first" "$next" >/dev/null 2>&1 || true
  if [ "$status" -ne 0 ]; then
    echo "created-time check FAILED" >&2
    exit 1
  fi
}
trap cleanup EXIT

fail() {
  echo "FAIL: $1" >&2
  exit 1
}

# created prints image $1's created time as nanoseconds since the Unix
# epoch. docker image inspect gives it in RFC 3339, to the nanosecond, in UTC
# or in this machine's zone, by docker's version.
created() {
  local t y mo d h mi s frac off=0 days re
  re='^([0-9]{4})-([0-9]{2})-([0-9]{2})T([0-9]{2}):([0-9]{2}):([0-9]{2})(\.([0-9]{1,9}))?(Z|([+-])([0-9]{2}):([0-9]{2}))$'
  t=$(docker image inspect --format '{{.Created}}' "$1")
  [[ $t =~ $re ]] || fail "$1's created time is '$t', not an RFC 3339 time"
  y=$((10#${BASH_REMATCH[1]})) mo=$((10#${BASH_REMATCH[2]})) d=$((10#${BASH_REMATCH[3]}))
  h=$((10#${BASH_REMATCH[4]})) mi=$((10#${BASH_REMATCH[5]})) s=$((10#${BASH_REMATCH[6]}))
  frac="${BASH_REMATCH[8]}000000000"
  if [ "${BASH_REMATCH[9]}" != Z ]; then
    off=$((10#${BASH_REMATCH[11]} * 3600 + 10#${BASH_REMATCH[12]} * 60))
    if [ "${BASH_REMATCH[10]}" = - ]; then
      off=$((-off))
    fi
  fi
  # Days from 1970-01-01 to the date, in the proleptic Gregorian calendar
  # (Howard Hinnant's days_from_civil), for years from 0 on.
  y=$((mo <= 2 ? y - 1 : y))
  days=$(((y / 400) * 146097 + (y % 400) * 365 + (y % 400) / 4 - (y % 400) / 100 +
    (153 * (mo > 2 ? mo - 3 : mo + 9) + 2) / 5 + d - 1 - 719468))
  printf '%d%s\n' $((days * 86400 + h * 3600 + mi * 60 + s - off)) "${frac:0:9}"
}

# layers prints image $1's layers, by the digest of their content, one a
# line.
layers() {
  docker image inspect --format '{{range .RootFS.Layers}}{{println .}}{{end}}' "$1"
}

# build builds the Dockerfile with GIT_SHA $2 and loads it into docker as $1.
build() {
  echo "== building $1, GIT_SHA $2"
  docker buildx build --builder "$run" --progress plain --build-arg GIT_SHA="$2" --tag "$1" --load "$root"
}

buildkit=$(sed -n 's/.*--driver-opt image=\(moby\/buildkit[^[:space:]]*\).*/\1/p' "$root/cloudbuild.yaml")
[[ $buildkit =~ ^moby/buildkit:[^@[:space:]]+@sha256:[0-9a-f]{64}$ ]] ||
  fail "cloudbuild.yaml names no moby/buildkit image pinned by digest: '$buildkit'"
echo "== a builder, $run, with $buildkit"
docker buildx create --name "$run" --driver docker-container --driver-opt image="$buildkit" >/dev/null

build "$first" "$(openssl rand -hex 4)"
build "$next" "$(openssl rand -hex 4)"

before=$(created "$first")
after=$(created "$next")
echo "== $first created $(docker image inspect --format '{{.Created}}' "$first")"
echo "== $next created $(docker image inspect --format '{{.Created}}' "$next")"
# Nanoseconds since 1970 have 19 digits from 2001 until 2286: the same
# number for both, so they compare as strings.
if [ "${#after}" -ne "${#before}" ] || [[ ! $after > $before ]]; then
  fail "the next commit's image was created at $after ns, not later than the first ($before ns): its last layer came from the cache, so staging's Image Updater would not see it as newer"
fi

old=() new=()
while IFS= read -r line; do
  if [ -n "$line" ]; then old+=("$line"); fi
done < <(layers "$first")
while IFS= read -r line; do
  if [ -n "$line" ]; then new+=("$line"); fi
done < <(layers "$next")
n=${#old[@]}
if [ "$n" -lt 2 ] || [ "${#new[@]}" -ne "$n" ]; then
  fail "the first image has $n layers and the next commit's ${#new[@]}"
fi
for ((i = 0; i < n - 1; i++)); do
  [ "${old[i]}" = "${new[i]}" ] ||
    fail "the next commit's image differs from the first at layer $((i + 1)) of $n, not only at its last: a layer below the binary's changes with every commit, or the build did not use the first's cache"
done
[ "${old[n - 1]}" != "${new[n - 1]}" ] ||
  fail "the next commit's image has the first's last layer: the binary's layer is not last, or GIT_SHA did not reach it"

echo "created-time check passed: the next commit's image is newer, with only its last layer new"
