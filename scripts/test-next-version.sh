#!/usr/bin/env bash
# Tests next-version.sh against throwaway repositories.
set -euo pipefail

script=$(cd "$(dirname "$0")" && pwd)/next-version.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failures=0

new_repo() {
  rm -rf "$work/r"
  git init -q "$work/r"
  cd "$work/r"
  git config user.name test
  git config user.email test@example.com
  git config commit.gpgsign false
  git config tag.gpgsign false
}

commit() { # commit <file> [content]
  mkdir -p "$(dirname "$1")"
  echo "${2:-$RANDOM}" >"$1"
  git add -A
  git commit -q -m "change $1"
}

expect() { # expect <description> <want> <args...>
  local desc=$1 want=$2
  shift 2
  local got
  got=$("$script" "$@" 2>/dev/null) || got="exit $?"
  if [ "$got" = "$want" ]; then
    echo "ok   $desc"
  else
    echo "FAIL $desc: got '$got', want '$want'"
    failures=$((failures + 1))
  fi
}

new_repo
commit main.go
expect "no release yet, scheduled" "" patch --scheduled
expect "no release yet, manual" "" patch
expect "no release yet, manual, first allowed" "v0.1.0" patch --first-ok
expect "first allowed ignores the bump" "v0.1.0" major --first-ok

git tag v0.1.0
expect "tag at HEAD" "" patch
expect "tag at HEAD, scheduled" "" patch --scheduled

commit README.md
expect "docs only, scheduled" "" patch --scheduled
expect "docs only, manual" "v0.1.1" patch
commit .github/workflows/ci.yml
commit main_test.go
commit internal/ui/model_test.go
expect "tests and CI only, scheduled" "" patch --scheduled

commit internal/update/update.go
expect "go code, scheduled" "v0.1.1" patch --scheduled
expect "minor bump" "v0.2.0" minor --scheduled
expect "major bump" "v1.0.0" major --scheduled

git tag v0.1.9
commit go.mod
expect "go.mod changed, two-digit patch carry" "v0.1.10" patch --scheduled
git tag v0.1.10
commit go.sum
expect "numeric, not lexical, ordering (v0.1.10 > v0.1.9)" "v0.1.11" patch --scheduled
git tag v1.2.3
commit .goreleaser.yaml
expect "goreleaser config, minor from 1.2.3" "v1.3.0" minor --scheduled
expect "major from 1.2.3" "v2.0.0" major

git tag v1.2.4-rc.1
git tag v2.0.0-beta.1
commit foo.go
expect "pre-release tags are not a base" "v1.2.4" patch --scheduled

expect "bad bump" "exit 2" huge
expect "no arguments" "exit 2"
expect "unknown option" "exit 2" patch --nope

if [ "$failures" -ne 0 ]; then
  echo "$failures test(s) failed"
  exit 1
fi
echo "all next-version tests passed"
