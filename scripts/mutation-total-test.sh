#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Holds the behaviour of scripts/mutation-total.sh: it passes only when every share reported and
# the shares together ran every mutation. Run by the nightly job "nightly-mutation-all".
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# share <case> <k> <line>...: the output of share k of 2 as its artifact holds it.
share() {
  local dir=$work/$1/mutation-result-$2
  shift 2
  mkdir -p "$dir"
  printf '%s\n' "$@" >"$dir/mutation.txt"
}

failed=0
# expect <pass|fail> <case> <text the output must hold>
expect() {
  local want=$1 name=$2 text=$3 got=pass
  bash scripts/mutation-total.sh "$work/$name" 2 >"$work/out" 2>&1 || got=fail
  if [ "$got" != "$want" ] || ! grep -qF -- "$text" "$work/out"; then
    echo "FAIL: $name: wanted $want with \"$text\", got $got:" >&2
    cat "$work/out" >&2
    failed=1
  fi
}

head1="running 2 of 3 mutations: share 1 of 2"
head2="running 1 of 3 mutations: share 2 of 2"
share complete 1 "$head1" "caught  a" "MISSED  c"
share complete 2 "$head2" "BROKEN  b (why)"
expect pass complete "all 3 mutations ran"

share missing 1 "$head1" "caught  a" "caught  c"
expect fail missing "share 2 of 2 left no result"

share cut 1 "$head1" "caught  a"
share cut 2 "$head2" "caught  b"
expect fail cut "share 1 of 2 ran 1 of its 2 mutations"

share uncounted 1 "running 1 of 3 mutations: share 1 of 2" "caught  a"
share uncounted 2 "$head2" "caught  b"
expect fail uncounted "2 of 3 mutations ran"

share silent 1 "something broke before the run"
share silent 2 "$head2" "caught  b"
expect fail silent "share 1 of 2 does not say how many mutations it holds"

[ "$failed" = 0 ] && echo "mutation-total.sh behaves"
exit "$failed"
