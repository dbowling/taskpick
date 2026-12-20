#!/usr/bin/env bash
# Prints the tag the next release should get, or nothing (and says why on
# stderr) when there is nothing to release. Used by .github/workflows/cut-release.yml.
#
# usage: next-version.sh patch|minor|major [--scheduled] [--first-ok]
#
#   --scheduled  Only release when something that ends up in the binary changed
#                since the last release (Go code, go.mod/go.sum, the GoReleaser
#                config). Documentation and CI changes alone do not warrant one.
#                Without it, any new commit does.
#   --first-ok   Allow creating v0.1.0 when no release exists yet. Without it the
#                first release has to be made by hand, on purpose.
set -euo pipefail

die() { echo "next-version: $*" >&2; exit 2; }

[ $# -ge 1 ] || die "usage: next-version.sh patch|minor|major [--scheduled] [--first-ok]"
bump=$1
shift
scheduled=false
first_ok=false
for arg in "$@"; do
  case $arg in
    --scheduled) scheduled=true ;;
    --first-ok) first_ok=true ;;
    *) die "unknown option $arg" ;;
  esac
done
case $bump in patch | minor | major) ;; *) die "bump must be patch, minor or major, not '$bump'" ;; esac

# The newest stable release tag. Pre-releases (v1.2.3-rc.1) are not a base.
last=$(git tag --list 'v[0-9]*.[0-9]*.[0-9]*' --sort=-v:refname |
  grep -E '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' | head -n 1 || true)

if [ -z "$last" ]; then
  if $first_ok; then
    echo v0.1.0
  else
    echo "no release exists yet; cut v0.1.0 first (see RELEASING.md)" >&2
  fi
  exit 0
fi

if [ "$(git rev-list -n 1 "$last")" = "$(git rev-parse HEAD)" ]; then
  echo "$last already points at HEAD; nothing new to release" >&2
  exit 0
fi

if $scheduled && git diff --quiet "$last..HEAD" -- '*.go' ':(exclude)*_test.go' go.mod go.sum .goreleaser.yaml; then
  echo "nothing that ends up in the binary has changed since $last" >&2
  exit 0
fi

IFS=. read -r major minor patch <<<"${last#v}"
case $bump in
  major) major=$((major + 1)) minor=0 patch=0 ;;
  minor) minor=$((minor + 1)) patch=0 ;;
  patch) patch=$((patch + 1)) ;;
esac
echo "v$major.$minor.$patch"
