#!/bin/sh
# Installs gray, the command-line client of Gray Tasks, for the user who runs
# it:
#
#   curl -fsSL https://graytasks.com/install.sh | sh
#
# It downloads this machine's binary from a release, checks it against the
# release's SHA-256 checksums, and puts it in ~/.local/bin, or
# GRAY_INSTALL_DIR. It never uses sudo. GRAY_VERSION=vX.Y.Z installs that
# release rather than the latest. docs/cli.md, "Installing it", says more.
#
# This file on main is what everyone downloads, the moment it merges: it
# must always work against the latest published release (CLAUDE.md, "The
# command-line client's releases").
#
# Everything is done by main, called on the last line, so a download cut
# off part way runs nothing.

set -eu

# Where gray's releases are downloaded from. This script is the only place
# that knows: the release workflow publishes there, and nothing else
# downloads a binary. <base>/latest/download/<file> is a file of the latest
# release, and <base>/download/<tag>/<file> one of a named release.
# GRAY_RELEASES_URL replaces it, for a test or a mirror.
GRAY_RELEASES_DEFAULT=https://github.com/eswan18/gray/releases

# The temporary files, removed however the script ends.
tmp_dir=
tmp_bin=

say() {
	printf '%s\n' "$*"
}

# fail stops with a message. Each one is fixed text and values this script
# checked first (printable, below), never text from a server or a program,
# which could carry a terminal's control sequences.
fail() {
	printf 'install.sh: %s\n' "$*" >&2
	exit 1
}

cleanup() {
	if [ -n "$tmp_bin" ]; then rm -f "$tmp_bin"; fi
	if [ -n "$tmp_dir" ]; then rm -rf "$tmp_dir"; fi
}

# printable: $1 is printable ASCII alone (LC_ALL is C), so printing it
# cannot move the cursor, retitle a window or do anything else a control
# sequence does.
printable() {
	case $1 in
	*[!\ -~]*) return 1 ;;
	esac
	return 0
}

# plain_word: $1 is a short word of letters, digits, '.', '_' and '-', as
# uname prints, and safe to show.
plain_word() {
	case $1 in
	'' | *[!A-Za-z0-9._-]*) return 1 ;;
	esac
	[ ${#1} -le 32 ]
}

number() {
	case $1 in
	'' | *[!0-9]*) return 1 ;;
	esac
	return 0
}

# valid_tag: $1 is a release's tag, vMAJOR.MINOR.PATCH with an optional
# -prerelease, the shape the release workflow accepts (its TAG_PATTERN; a
# test holds the two alike). Checked before it goes into an address.
valid_tag() {
	_rest=${1#v}
	[ "v$_rest" = "$1" ] || return 1
	_core=${_rest%%-*}
	if [ "$_core" != "$_rest" ]; then
		case ${_rest#*-} in
		'' | *[!0-9A-Za-z.-]*) return 1 ;;
		esac
	fi
	case $_core in
	*.*.*.* | *..* | .* | *.) return 1 ;;
	*.*.*) ;;
	*) return 1 ;;
	esac
	_minor=${_core#*.}
	for _n in "${_core%%.*}" "${_minor%%.*}" "${_core##*.}"; do
		case $_n in
		0) ;;
		0*) return 1 ;;
		*) number "$_n" || return 1 ;;
		esac
	done
	return 0
}

# loopback_host: $1, a URL's host and optional port, is this machine's
# loopback address: localhost, 127.0.0.0/8 or [::1], as gray itself allows
# for a server reached over http (docs/cli.md, "The server").
loopback_host() {
	case $1 in
	'[::1]') return 0 ;;
	'[::1]:'*)
		number "${1#\[::1\]:}"
		return
		;;
	esac
	_host=${1%%:*}
	if [ "$_host" != "$1" ]; then
		number "${1#*:}" || return 1
	fi
	[ "$_host" = localhost ] && return 0
	case $_host in
	127.*.*.*) ;;
	*) return 1 ;;
	esac
	case $_host in
	*.*.*.*.* | *..* | *.) return 1 ;;
	esac
	_b=${_host#127.}
	_c=${_b#*.}
	for _n in "${_b%%.*}" "${_c%%.*}" "${_c#*.}"; do
		number "$_n" || return 1
		if [ ${#_n} -gt 3 ] || [ "$_n" -gt 255 ]; then return 1; fi
	done
	return 0
}

# check_base sets base and proto from GRAY_RELEASES_URL, or the default: an
# https address, or http on a loopback address for a test, of the
# characters an address needs and nothing that could be shown as more.
check_base() {
	base=${GRAY_RELEASES_URL:-$GRAY_RELEASES_DEFAULT}
	base=${base%/}
	proto='=https'
	case $base in
	https://?*)
		_tail=${base#https://}
		;;
	http://?*)
		_tail=${base#http://}
		loopback_host "${_tail%%/*}" ||
			fail "GRAY_RELEASES_URL must be https, or http on a loopback address (localhost, 127.0.0.0/8, [::1])"
		proto='=http,https'
		_tail=${_tail#\[::1\]}
		;;
	*)
		fail "GRAY_RELEASES_URL must be https, or http on a loopback address (localhost, 127.0.0.0/8, [::1])"
		;;
	esac
	case $_tail in
	*[!A-Za-z0-9._~:/%+=,-]*)
		fail "GRAY_RELEASES_URL may hold only letters, digits and . _ ~ : / % + = , -"
		;;
	esac
}

# platform sets asset, the release's file for this machine, as the
# Makefile's cli-all names it: gray-<os>-<arch>.
platform() {
	_os=$(uname -s)
	_arch=$(uname -m)
	case $_os in
	Darwin) os=darwin ;;
	Linux) os=linux ;;
	*) os= ;;
	esac
	case $_arch in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) arch= ;;
	esac
	if [ -z "$os" ] || [ -z "$arch" ]; then
		plain_word "$_os" || _os='an unrecognised system'
		plain_word "$_arch" || _arch='an unrecognised machine'
		fail "gray is built for macOS and Linux, each on arm64 (aarch64) or x86_64 (amd64); this is $_os on $_arch"
	fi
	asset=gray-$os-$arch
}

# tools sets fetch and sha, the programs that download and verify, before
# anything is downloaded.
tools() {
	if command -v curl >/dev/null 2>&1; then
		fetch=curl
	elif command -v wget >/dev/null 2>&1; then
		fetch=wget
	else
		fail "neither curl nor wget is installed: install one and run this again"
	fi
	if command -v sha256sum >/dev/null 2>&1; then
		sha=sha256sum
	elif command -v shasum >/dev/null 2>&1; then
		sha=shasum
	else
		fail "neither sha256sum nor shasum is installed, so the download cannot be verified: install one and run this again"
	fi
}

# download fetches the URL $1 to the file $2. Neither tool's own messages
# are shown, since they can quote what the server sent; the status alone
# is, once checked to be a number.
download() {
	if [ "$fetch" = curl ]; then
		# Only https, even across redirects, unless the address is a
		# loopback test's. A failed attempt is tried three more times.
		if _status=$(curl --fail --silent --location --proto "$proto" --proto-redir "$proto" \
			--retry 3 --connect-timeout 30 --write-out '%{http_code}' --output "$2" "$1" 2>/dev/null); then
			return 0
		fi
		case $_status in
		[1-9][0-9][0-9]) fail "downloading $1 failed: the server answered HTTP $_status" ;;
		*) fail "downloading $1 failed: the server could not be reached" ;;
		esac
	fi
	# GNU wget refuses a redirect to http with --https-only; BusyBox's wget
	# has no such option, and then only the first address is known to be
	# https.
	if [ "$proto" = '=https' ] && wget --help 2>&1 | grep -q -e --https-only; then
		wget --quiet --https-only -O "$2" "$1" 2>/dev/null && return 0
	else
		wget -q -O "$2" "$1" 2>/dev/null && return 0
	fi
	fail "downloading $1 failed (wget could not fetch it)"
}

# install_dir sets dir and dest, creating dir if need be: no sudo, so the
# directory must be one this user can write.
install_dir() {
	dir=${GRAY_INSTALL_DIR:-}
	if [ -z "$dir" ]; then
		[ -n "${HOME:-}" ] || fail "HOME is not set: set GRAY_INSTALL_DIR to the directory to install gray in"
		dir=$HOME/.local/bin
	fi
	case $dir in
	/*) ;;
	*) fail "the directory to install gray in must be an absolute path (GRAY_INSTALL_DIR)" ;;
	esac
	printable "$dir" ||
		fail "the directory to install gray in has characters this script will not print: set GRAY_INSTALL_DIR to another"
	[ "$dir" = / ] || dir=${dir%/}
	dest=$dir/gray
	mkdir -p "$dir" 2>/dev/null || fail "could not create $dir: set GRAY_INSTALL_DIR to a directory you can write"
	[ -w "$dir" ] || fail "$dir is not writable by you: set GRAY_INSTALL_DIR to a directory you can write"
	[ ! -d "$dest" ] || fail "$dest is a directory: move it, or set GRAY_INSTALL_DIR to another directory"
}

# sha256 prints the SHA-256 of the file $1, read on stdin so that no file
# name can change the line it prints.
sha256() {
	if [ "$sha" = sha256sum ]; then
		sha256sum <"$1" | awk '{ print $1 }'
	else
		shasum -a 256 <"$1" | awk '{ print $1 }'
	fi
}

main() {
	# Byte-wise matching and sorting, whatever the user's locale.
	LC_ALL=C
	export LC_ALL

	check_base
	tag=${GRAY_VERSION:-}
	if [ -n "$tag" ]; then
		valid_tag "$tag" || fail "GRAY_VERSION must be a release's tag, such as v1.2.3 or v1.2.3-rc.1"
		from=$base/download/$tag
	else
		from=$base/latest/download
	fi
	platform
	tools
	install_dir

	trap cleanup EXIT
	trap 'exit 1' HUP INT TERM
	tmp_dir=$(mktemp -d) || fail "could not create a temporary directory"
	# The binary is downloaded beside where it goes, so that moving it into
	# place is a rename: an interrupted run leaves no half-written gray, and
	# a gray that is running keeps running the file it started from.
	tmp_bin=$(mktemp "$dir/.gray.XXXXXX") || fail "could not create a temporary file in $dir"

	# The checksums first: a release without this machine's binary stops
	# before the large download. Two requests for the latest release can
	# straddle a new one's publication, which shows as a mismatch below;
	# running again then installs the new one.
	download "$from/checksums.txt" "$tmp_dir/checksums.txt"
	_expected=$(awk -v name="$asset" '$2 == name || $2 == "*" name { print $1 }' "$tmp_dir/checksums.txt")
	[ -n "$_expected" ] || fail "the release's checksums.txt has no line for $asset: nothing was installed"
	case $_expected in
	*[!0-9a-f]*) fail "the release's checksums.txt has no single SHA-256 for $asset: nothing was installed" ;;
	esac
	[ ${#_expected} -eq 64 ] || fail "the release's checksums.txt has no single SHA-256 for $asset: nothing was installed"

	download "$from/$asset" "$tmp_bin"
	_actual=$(sha256 "$tmp_bin")
	[ "$_actual" = "$_expected" ] ||
		fail "$asset does not match its SHA-256 in the release's checksums.txt: nothing was installed"

	# Run it before it replaces anything: a binary this machine cannot run,
	# or one that is not the release asked for, leaves the old gray alone.
	# Its configuration is an empty directory, so that nothing of the
	# user's can make it fail or print otherwise.
	chmod 0755 "$tmp_bin"
	if ! _said=$(GRAY_OUTPUT=text GRAY_CONFIG_DIR="$tmp_dir" "$tmp_bin" version </dev/null 2>/dev/null); then
		fail "the downloaded gray does not run on this machine: nothing was installed"
	fi
	case $_said in
	"gray "*) printable "$_said" || _said= ;;
	*) _said= ;;
	esac
	[ -n "$_said" ] || fail "the downloaded gray printed no version it could show: nothing was installed"
	if [ -n "$tag" ]; then
		case $_said in
		"gray $tag "*) ;;
		*) fail "the downloaded gray is not $tag: nothing was installed" ;;
		esac
	fi

	mv -f "$tmp_bin" "$dest" || fail "could not move gray into $dir"
	tmp_bin=

	say "Installed gray in $dest:"
	say "  $_said"
	run=gray
	case ":${PATH:-}:" in
	*":$dir:"*)
		_first=$(command -v gray 2>/dev/null || true)
		if [ -n "$_first" ] && [ "$_first" != "$dest" ]; then
			printable "$_first" || _first='another gray'
			say "Note: $_first comes before it on your PATH, so that one runs as gray. Remove it, or put $dir first."
			run=$dest
		fi
		;;
	*)
		say "Note: $dir is not on your PATH. Add it in your shell's profile:"
		say "  export PATH=\"$dir:\$PATH\""
		run=$dest
		;;
	esac
	say "Next, sign in: $run login"
}

main "$@"
