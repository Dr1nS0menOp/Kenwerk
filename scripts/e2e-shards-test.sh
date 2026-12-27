#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Holds the behaviour of scripts/e2e-shards.sh: a spec in no group or in two fails the check, as
# does a line that runs nothing. Run by "make e2e-shards".
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/specs"
touch "$work/specs/one.spec.ts" "$work/specs/two.spec.ts"

failed=0
# expect <pass|fail> <name of the case> <text the output must hold> <line of the list>...
expect() {
  local want=$1 name=$2 text=$3 got=pass
  shift 3
  printf '%s\n' "$@" >"$work/list"
  E2E_SHARD_LIST="$work/list" E2E_SPEC_DIR="$work/specs" bash scripts/e2e-shards.sh check >"$work/out" 2>&1 || got=fail
  if [ "$got" != "$want" ] || ! grep -qF -- "$text" "$work/out"; then
    echo "FAIL: $name: wanted $want with \"$text\", got $got:" >&2
    cat "$work/out" >&2
    failed=1
  fi
}

expect pass "every spec in one group" "2 spec files" "# a comment" "a 1 one.spec.ts" "b 2 two.spec.ts"
expect fail "a spec in no group" "two.spec.ts is in no group" "a 1 one.spec.ts"
expect fail "a spec in two groups" "one.spec.ts is listed 2 times" \
  "a 1 one.spec.ts" "b 1 one.spec.ts" "b 2 two.spec.ts"
expect fail "a spec twice in one group" "one.spec.ts is listed 2 times" \
  "a 1 one.spec.ts" "a 1 one.spec.ts" "b 2 two.spec.ts"
expect fail "a group that CI does not run" "group c is not one CI runs" "a 1 one.spec.ts" "c 2 two.spec.ts"
expect fail "a line for a file that is gone" "gone.spec.ts does not exist" \
  "a 1 one.spec.ts" "b 2 two.spec.ts" "a 1 gone.spec.ts"

[ "$failed" = 0 ] && echo "e2e-shards.sh behaves"
exit "$failed"
