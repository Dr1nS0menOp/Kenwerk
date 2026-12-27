#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# The end-to-end specs in groups that CI runs beside each other, from scripts/e2e-shards.txt.
# Each group has a database of its own, so no spec may rely on what a spec of another group left.
#   scripts/e2e-shards.sh check                    every spec file is in exactly one group
#   scripts/e2e-shards.sh run <group> [options]    scripts/e2e with the specs of one group
set -euo pipefail
cd "$(dirname "$0")/.."
list=${E2E_SHARD_LIST:-scripts/e2e-shards.txt}
specs=${E2E_SPEC_DIR:-web/e2e}
# The groups ci.yml runs. A spec in any other group would never be tested.
ci_groups=" design a b collab drawing ai "

check() {
  local status=0 group spec count found=0
  while read -r group _ spec; do
    case "$group" in '' | '#'*) continue ;; esac
    if [[ $ci_groups != *" $group "* ]]; then
      echo "$list: group $group is not one CI runs ($ci_groups)" >&2
      status=1
    fi
    if [ ! -f "$specs/$spec" ]; then
      echo "$list: $spec does not exist in $specs" >&2
      status=1
    fi
  done <"$list"
  for spec in "$specs"/*.spec.ts; do
    spec=${spec##*/}
    found=$((found + 1))
    count=$(awk -v spec="$spec" '$1 !~ /^#/ && $3 == spec' "$list" | wc -l)
    if [ "$count" -eq 0 ]; then
      echo "$spec is in no group: add it to $list" >&2
      status=1
    elif [ "$count" -gt 1 ]; then
      echo "$spec is listed $count times in $list" >&2
      status=1
    fi
  done
  [ "$status" = 0 ] && echo "$list: $found spec files, each in one group"
  return "$status"
}

run() {
  local group=$1 spec filters=()
  shift
  check
  # Playwright reads each argument as a pattern on the whole path, so a bare "roles.spec.ts"
  # would take access-roles.spec.ts too.
  while read -r spec; do
    filters+=("e2e/${spec//./\\.}\$")
  done < <(awk -v group="$group" '$1 == group { print $3 }' "$list")
  # Without a filter scripts/e2e would run every spec.
  if [ "${#filters[@]}" -eq 0 ]; then
    echo "$list has no spec in group $group" >&2
    return 1
  fi
  exec bash scripts/e2e "${filters[@]}" "$@"
}

case "${1:-}" in
  check) check ;;
  run) run "${2:?usage: e2e-shards.sh run <group>}" "${@:3}" ;;
  *) echo "usage: e2e-shards.sh check | run <group> [Playwright options]" >&2; exit 2 ;;
esac
