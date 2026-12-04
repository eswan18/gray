#!/usr/bin/env bash
# Puts the pinned browser of the web app's end-to-end suite
# (api/internal/webtest) in bin/chrome/ and prints the path of its binary:
# Chrome for Testing's chrome-headless-shell, at one version, for this
# machine's platform, checked against the SHA-256 of that platform's archive.
#
#   scripts/fetch-chrome.sh <version> <platform>=<sha256>...
#
# make e2e-browser runs it with the Makefile's pins (CHROME_VERSION and the
# CHROME_SHA256_* values). The platforms are linux64, linux-arm64, mac-arm64
# and mac-x64; any other machine exits 1, and may point the suite at a Chrome
# of its own with GRAY_CHROME instead.
#
# Google publishes no checksum for these archives, so each pinned SHA-256 was
# computed when the version was pinned, from an archive downloaded then, whose
# MD5 matched the one Google's storage reports for the object (x-goog-hash). An
# archive whose SHA-256 differs from the pin is refused: nothing is unpacked,
# and both values are printed.
#
# It downloads only when it must, and only from the one address below:
#   - bin/chrome/.version-<version>-<platform>, holding the archive's SHA-256,
#     marks a browser already unpacked from the pinned archive; then it does
#     nothing more.
#   - The verified archive is kept in CHROME_ARCHIVE_DIR (bin/chrome-archives
#     by default), which CI caches. A kept archive is checked against the pin
#     again before it is used, and downloaded afresh when it does not match.
set -euo pipefail

usage() {
  echo "usage: $0 <version> <platform>=<sha256>..." >&2
  exit 2
}

[ $# -ge 2 ] || usage
version=$1
shift
case $version in
  *[!0-9.]* | .* | *. | *..*) echo "fetch-chrome: $version is not a Chrome version" >&2; exit 2 ;;
esac

case "$(uname -s)/$(uname -m)" in
  Linux/x86_64) platform=linux64 ;;
  Linux/aarch64 | Linux/arm64) platform=linux-arm64 ;;
  Darwin/arm64) platform=mac-arm64 ;;
  Darwin/x86_64) platform=mac-x64 ;;
  *)
    echo "fetch-chrome: Chrome for Testing has no chrome-headless-shell pinned for $(uname -s)/$(uname -m);" \
      "set GRAY_CHROME to the path of a Chrome of your own to run the suite" >&2
    exit 1
    ;;
esac

want=
for pin in "$@"; do
  name=${pin%%=*}
  sum=${pin#*=}
  case $sum in
    "" | *[!0-9a-f]*) echo "fetch-chrome: $pin: not <platform>=<sha256 in lower-case hex>" >&2; exit 2 ;;
  esac
  [ ${#sum} -eq 64 ] || { echo "fetch-chrome: $pin: a SHA-256 has 64 hex digits" >&2; exit 2; }
  if [ "$name" = "$platform" ]; then
    want=$sum
  fi
done
[ -n "$want" ] || { echo "fetch-chrome: no SHA-256 is pinned for $platform" >&2; exit 1; }

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  else
    shasum -a 256 "$1" | cut -d' ' -f1
  fi
}

command -v unzip >/dev/null 2>&1 || { echo "fetch-chrome: unzip is not installed" >&2; exit 1; }
command -v curl >/dev/null 2>&1 || { echo "fetch-chrome: curl is not installed" >&2; exit 1; }

root=$(cd "$(dirname "$0")/.." && pwd)
dest=$root/bin/chrome
archives=${CHROME_ARCHIVE_DIR:-$root/bin/chrome-archives}
name=chrome-headless-shell-$platform
binary=$dest/$name/chrome-headless-shell
marker=$dest/.version-$version-$platform
archive=$archives/$name-$version.zip
url=https://storage.googleapis.com/chrome-for-testing-public/$version/$platform/$name.zip

if [ -f "$marker" ] && [ "$(cat "$marker")" = "$want" ] && [ -x "$binary" ]; then
  echo "$binary"
  exit 0
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/fetch-chrome.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

if [ -f "$archive" ] && [ "$(sha256 "$archive")" = "$want" ]; then
  echo "fetch-chrome: using the kept archive $archive" >&2
else
  if [ -f "$archive" ]; then
    echo "fetch-chrome: the kept archive $archive does not match the pin; downloading it again" >&2
  fi
  echo "fetch-chrome: downloading $url" >&2
  curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --tlsv1.2 \
    --retry 3 --connect-timeout 30 --max-time 900 --output "$tmp/archive.zip" "$url"
  got=$(sha256 "$tmp/archive.zip")
  if [ "$got" != "$want" ]; then
    {
      echo "fetch-chrome: the archive's SHA-256 is not the pinned one; nothing was unpacked"
      echo "  archive:  $url"
      echo "  pinned:   $want"
      echo "  computed: $got"
    } >&2
    exit 1
  fi
  mkdir -p "$archives"
  mv "$tmp/archive.zip" "$archive"
fi

# The archive matched the pin, so what it unpacks is what was pinned.
mkdir "$tmp/unpacked"
unzip -q "$archive" -d "$tmp/unpacked"
[ -x "$tmp/unpacked/$name/chrome-headless-shell" ] ||
  { echo "fetch-chrome: the archive holds no $name/chrome-headless-shell" >&2; exit 1; }
printf '%s\n' "$want" >"$tmp/unpacked/.version-$version-$platform"
rm -rf "$dest"
mkdir -p "$(dirname "$dest")"
mv "$tmp/unpacked" "$dest"
echo "$binary"
