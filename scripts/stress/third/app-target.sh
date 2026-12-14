# SPDX-License-Identifier: Apache-2.0
# shellcheck shell=bash
# How the scripts of stress test 3 reach PostgreSQL and the kenwerk command on the app
# machine, sourced by measure.sh and g3-check.sh. On the app machine the defaults are those of
# app-vm.sh: the Compose project in ~/Kenwerk. STRESS_PSQL and STRESS_KENWERK replace
# them, as whole commands, to run the scripts against another database, such as the
# development containers.

# The scripts that source this file read their SQL from here.
# shellcheck disable=SC2034
stress_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
STRESS_OUT=${STRESS_OUT:-$HOME/stress3}
marks="$STRESS_OUT/marks.csv"

run_psql() {
  if [ -n "${STRESS_PSQL:-}" ]; then
    # The override is a whole command, split into words on purpose.
    # shellcheck disable=SC2086
    $STRESS_PSQL -X -q "$@"
  else
    (cd ~/Kenwerk && sudo docker compose exec -T postgres psql -X -q -U kenwerk_owner -d kenwerk "$@")
  fi
}

run_kenwerk() {
  if [ -n "${STRESS_KENWERK:-}" ]; then
    # shellcheck disable=SC2086
    $STRESS_KENWERK "$@" < /dev/null
  else
    (cd ~/Kenwerk && sudo docker compose exec -T kenwerk kenwerk "$@" < /dev/null)
  fi
}

# moment gives the time a label of marks.csv stands for, or its argument when it is a time.
# "now" is the present time, for a count that has no mark of its own.
moment() {
  case $1 in
    now) date -u +%Y-%m-%dT%H:%M:%SZ ;;
    *[!a-z0-9-]*) printf '%s\n' "$1" ;;
    *)
      found=$(grep "^$1," "$marks" 2>/dev/null | tail -1 | cut -d, -f2)
      if [ -z "$found" ]; then
        echo "no mark named $1 in $marks" >&2
        return 1
      fi
      printf '%s\n' "$found"
      ;;
  esac
}
