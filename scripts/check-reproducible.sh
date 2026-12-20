#!/usr/bin/env bash
# Checks that a release build of HEAD is reproducible.
#
# It builds a GoReleaser snapshot of the committed HEAD twice. The two builds
# run in different directories, with different time zones and umasks, a little
# apart in time and with empty Go build caches, so anything that leaks into the
# output (a path, a timestamp, a mode, cached objects) shows up as a different
# checksum. Exits non-zero unless every archive is byte-for-byte identical.
#
# Uncommitted changes are not part of the check, because each build starts from
# a fresh clone of HEAD.
#
# Set REPRO_KEEP to a directory to keep a copy of the verified dist/ there, for
# example to run further checks on the archives that were just proven stable.
set -euo pipefail

root=$(git rev-parse --show-toplevel)
cd "$root"

if [ -n "$(git status --porcelain)" ]; then
  echo "note: uncommitted changes are ignored; only the committed HEAD is built" >&2
fi

# Compile GoReleaser once, with the normal cache, and run that binary twice.
goreleaser=$(go tool -modfile=tools/goreleaser/go.mod -n goreleaser)

work=$(mktemp -d)
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT

build() {
  local name=$1 tz=$2 mask=$3
  mkdir -p "$work/$name"
  (
    umask "$mask"
    export TZ="$tz" GOCACHE="$work/$name/gocache"
    git clone --quiet --no-local "$root" "$work/$name/src"
    cd "$work/$name/src"
    "$goreleaser" release --snapshot --clean
  ) >"$work/$name/log" 2>&1 || {
    echo "build $name failed:" >&2
    cat "$work/$name/log" >&2
    exit 1
  }
}

echo "building A (UTC, umask 022) ..."
build a UTC 022
sleep 2
echo "building B (Pacific/Auckland, umask 077) ..."
build b Pacific/Auckland 077

a=$(ls "$work"/a/src/dist/*_checksums.txt)
b=$(ls "$work"/b/src/dist/*_checksums.txt)
if diff -u "$a" "$b"; then
  echo "reproducible: $(wc -l <"$a" | tr -d ' ') archives are identical across both builds"
  if [ -n "${REPRO_KEEP:-}" ]; then
    mkdir -p "$REPRO_KEEP"
    cp -R "$work"/a/src/dist/. "$REPRO_KEEP"/
    echo "kept the verified dist/ in $REPRO_KEEP"
  fi
else
  echo "NOT reproducible: the archives above differ between the two builds" >&2
  exit 1
fi
