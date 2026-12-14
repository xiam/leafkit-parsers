#!/bin/sh
# Immutable generator installation, shared by go generate and contract checks.
set -eu
tag=v0.2.0
rev=4bb7898c6d469da894209efd3365ed9cee812e00
repo=https://github.com/xiam/prosa.git
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cache="$root/.tools/prosa-$rev"
# Serialize installation across independent go generate processes. Recheck after
# taking the lock; flock releases automatically if an installer exits.
mkdir -p "$root/.tools"
exec 9>"$cache.lock"
flock 9
if [ ! -x "$cache/bin/prosa" ] || [ ! -x "$cache/bin/yacc2prosa" ] || [ ! -x "$cache/bin/peg2prosa" ]; then
  mkdir -p "$cache"
  if [ ! -d "$cache/source/.git" ]; then
    git clone --quiet --depth 1 --branch "$tag" "$repo" "$cache/source"
  fi
  git -C "$cache/source" checkout --quiet --detach "$rev"
  test "$(git -C "$cache/source" rev-parse HEAD)" = "$rev"
  (cd "$cache/source" && GOWORK=off GOBIN="$cache/bin" go install ./cmd/prosa ./cmd/yacc2prosa ./cmd/peg2prosa)
fi
flock -u 9
exec 9>&-
if [ "${1:-}" = "yacc2prosa" ]; then
  shift
  exec "$cache/bin/yacc2prosa" "$@"
fi
if [ "${1:-}" = "peg2prosa" ]; then
  shift
  exec "$cache/bin/peg2prosa" "$@"
fi
exec "$cache/bin/prosa" "$@"
