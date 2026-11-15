#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
# Measurements of stress test 3 on the app machine (scripts/stress/third/RUNBOOK.md). Each
# prints to stdout; the runbook keeps it with tee. Times are the app machine's clock, which is
# the database's: PostgreSQL runs on the same machine.
#   measure.sh mark <label>              note the moment, in $STRESS_OUT/marks.csv
#   measure.sh events <from> <to>        events by type between two marks or times
#   measure.sh lag <from> <to>           lag of the events through PostgreSQL
#   measure.sh queue                     cursors, retries, dead rows, open transactions
#   measure.sh statements [reset]        costliest statements; reset empties them after
#   measure.sh preflight                 migration, nodes, sizes, PostgreSQL settings
#   measure.sh control                   a tenth of the pages under document control, once
#   measure.sh hold-open <seconds>       one transaction held open that long (B5)
#   measure.sh analyze                   fresh planner statistics, timed
#   measure.sh diffluence <args>         the diffluence command in the app's container
set -u
# shellcheck source=app-target.sh
. "$(dirname "$0")/app-target.sh"

usage() {
  sed -n '3,15p' "$0" >&2
  exit 2
}

[ $# -ge 1 ] || usage
command=$1
shift
case $command in
  mark)
    [ $# -eq 1 ] || usage
    case $1 in *[!a-z0-9-]* | "") echo "a label is lower-case letters, digits and -" >&2; exit 2 ;; esac
    mkdir -p "$STRESS_OUT" || exit 1
    at=$(date -u +%Y-%m-%dT%H:%M:%SZ) || exit 1
    echo "$1,$at" >> "$marks" || exit 1
    echo "mark $1 at $at"
    ;;
  events | lag)
    [ $# -eq 2 ] || usage
    from=$(moment "$1") || exit 1
    to=$(moment "$2") || exit 1
    sql=$stress_dir/events-by-type.sql
    [ "$command" = lag ] && sql=$stress_dir/event-lag.sql
    echo "$command from $from to $to"
    run_psql -v from="$from" -v to="$to" < "$sql"
    ;;
  queue) run_psql < "$stress_dir/queue-state.sql" ;;
  statements)
    reset=0
    [ "${1:-}" = reset ] && reset=1
    run_psql -v reset="$reset" < "$stress_dir/statements.sql"
    ;;
  preflight) run_psql < "$stress_dir/preflight.sql" ;;
  control) run_psql < "$stress_dir/control.sql" ;;
  hold-open)
    [ $# -eq 1 ] || usage
    case $1 in *[!0-9]* | "") usage ;; esac
    run_psql -v seconds="$1" < "$stress_dir/hold-open.sql"
    ;;
  analyze)
    started=$(date +%s)
    printf 'ANALYZE;\n' | run_psql || exit 1
    echo "ANALYZE took $(($(date +%s) - started)) s"
    ;;
  diffluence) run_diffluence "$@" ;;
  *) usage ;;
esac
