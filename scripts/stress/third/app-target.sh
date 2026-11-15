# SPDX-License-Identifier: Apache-2.0
# shellcheck shell=bash
# How the scripts of stress test 3 reach PostgreSQL and the diffluence command on the app
# machine, sourced by measure.sh and g3-check.sh. On the app machine the defaults are those of
# app-vm.sh: the Compose project in ~/Diffluence. STRESS_PSQL and STRESS_DIFFLUENCE replace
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
    (cd ~/Diffluence && sudo docker compose exec -T postgres psql -X -q -U diffluence_owner -d diffluence "$@")
  fi
}

run_diffluence() {
  if [ -n "${STRESS_DIFFLUENCE:-}" ]; then
    # shellcheck disable=SC2086
    $STRESS_DIFFLUENCE "$@" < /dev/null
  else
    (cd ~/Diffluence && sudo docker compose exec -T diffluence diffluence "$@" < /dev/null)
  fi
}

# moment gives the time a label of marks.csv stands for, or its argument when it is a time.
moment() {
  case $1 in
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
