#!/bin/sh
# Prepare the patched Xray core and generate the Go overlay that applies it.
#
# Go 1.27 refuses an overlay replacement for a file beneath GOMODCACHE
# ("Files beneath GOMODCACHE must not be replaced"), so the pinned module is
# copied once to a writable, git-ignored build tree and the build uses a
# generated alternate go.mod that points at that copy:
#
#   .build/xray-core/<version>/          copy of the pinned module
#   .build/xray-core/overlay.mod         go.mod copy with one replace line
#   .build/xray-core/overlay.sum         go.sum copy
#   .build/xray-core/overlay.json        generated overlay (this script's output)
#
# The overlay still carries the actual change: every file under
# patches/xray-core/<module-version>/ replaces the copied module file of the
# same relative path. No patched file is ever written into the copy, so the
# patch sources in this repository remain the only authority.
#
# Usage:
#   scripts/xray-overlay.sh                  # write the overlay JSON to stdout
#   scripts/xray-overlay.sh path/to/file.json
#
# Then pass the same file to every Go command, with the generated modfile:
#   go build -modfile=.build/xray-core/overlay.mod -mod=readonly -trimpath \
#       -overlay=.build/xray-core/overlay.json ./...
#
# See patches/xray-core/README.md for the hunks and their justification.
set -eu

cd "$(dirname "$0")/.."
repo=$(pwd)
module=github.com/xtls/xray-core
out=${1:-}

# `go list -m -f '{{.Dir}}'` prints an empty Dir and exits 0 on a cold module
# cache, so download the pinned module first instead of treating that as a
# missing patch target. This keeps CI and scripts/build.sh working on a cache
# miss. GOFLAGS is cleared for these lookups: when a caller exported the
# overlay modfile (which replaces the module with our .build copy), resolving
# through it would point at the copy this script is about to manage.
GOFLAGS= go mod download "$module"

moddir=$(GOFLAGS= go list -m -f '{{.Dir}}' "$module")
version=$(GOFLAGS= go list -m -f '{{.Version}}' "$module")
if [ -z "$moddir" ] || [ ! -d "$moddir" ]; then
	echo "cannot locate $module in the module cache after 'go mod download'" >&2
	exit 1
fi
patchdir="patches/xray-core/$version"
if [ ! -d "$patchdir" ]; then
	echo "no patch directory for $module@$version (expected $patchdir)" >&2
	exit 1
fi

buildtree=".build/xray-core"
copy="$buildtree/$version"
mkdir -p "$buildtree"

# Refresh the copy only when it is missing or came from a different source
# directory. Patch edits only change the overlay's right-hand side.
stamp="$buildtree/stamp"
want="$moddir $version"
if [ ! -f "$stamp" ] || [ "$(cat "$stamp")" != "$want" ] || [ ! -d "$copy" ]; then
	rm -rf "$copy"
	cp -a "$moddir" "$copy"
	chmod -R u+w "$copy"
	printf '%s\n' "$want" >"$stamp"
fi

# The alternate go.mod keeps -mod=readonly meaningful and carries the one
# machine-independent relative replacement; go 1.27 records it as
# ./.build/xray-core/<version>, so binaries stay reproducible.
cp go.mod "$buildtree/overlay.mod"
grep -q '^replace github.com/xtls/xray-core ' "$buildtree/overlay.mod" ||
	printf '\nreplace github.com/xtls/xray-core => ./%s/%s\n' "$buildtree" "$version" >>"$buildtree/overlay.mod"
cp go.sum "$buildtree/overlay.sum"

# JSON-escape a path: a checkout path may contain quotes or backslashes and
# must not break the generated file.
json_escape() {
	printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

entries=$(mktemp "${TMPDIR:-/tmp}/routelatch-overlay.XXXXXX")
trap 'rm -f "$entries"' EXIT INT TERM
: >"$entries"

first=1
# sort makes the generated file deterministic; only .go files are patched.
for src in $(find "$patchdir" -type f -name '*.go' | sort); do
	rel=${src#"$patchdir"/}
	target="$repo/$copy/$rel"
	if [ ! -f "$target" ]; then
		echo "patch $src has no counterpart in $module@$version" >&2
		exit 1
	fi
	if [ "$first" -eq 1 ]; then
		first=0
	else
		printf ',\n' >>"$entries"
	fi
	printf '  "%s": "%s"' "$(json_escape "$target")" "$(json_escape "$repo/$src")" >>"$entries"
done

if [ -n "$out" ]; then
	mkdir -p "$(dirname "$out")"
	{
		printf '{\n  "Replace": {\n'
		cat "$entries"
		printf '\n  }\n}\n'
	} >"$out"
else
	printf '{\n  "Replace": {\n'
	cat "$entries"
	printf '\n  }\n}\n'
fi
