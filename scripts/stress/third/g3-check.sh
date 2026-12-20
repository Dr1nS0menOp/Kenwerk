#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
# The checks after the hard-reset test of spec 068 (G3), on the app machine once the app is
# ready again. It waits until every consumer has reached the head, then runs
# `kenwerk events check` (L1 to L3), `events status`, the ledger (ledger.sql: L1 to L4,
# and every publish the load tool saw acknowledged has its version, its event, and its
# event handled by every consumer) and `kenwerk audit verify`. It exits 1 on any breach.
#   g3-check.sh <acks.csv> <since> <witness id>
# acks.csv comes from acks.py on the load machine; since is a mark or a time; the witness id
# is the one probe.py witness printed.
set -u
# shellcheck source=app-target.sh
. "$(dirname "$0")/app-target.sh"

if [ $# -ne 3 ]; then
  sed -n '3,10p' "$0" >&2
  exit 2
fi
acks=$1
since=$(moment "$2") || exit 1
witness=$3
[ -r "$acks" ] || { echo "cannot read $acks" >&2; exit 1; }
case $witness in *[!0-9a-f-]*) echo "the witness id is a uuid" >&2; exit 2 ;; esac

# The consumers catch up after a restart; a check before that would count work in progress.
behind=unknown
for _ in $(seq 1 36); do
  # A lane's cursor stops below the head when the newest events are in other lanes, so this
  # counts the events of each lane past its cursor, and those not yet in the log.
  behind=$(printf '%s\n' "SELECT (SELECT count(*) FROM event_cursors c JOIN event_log l ON l.lane = c.lane AND l.pos > c.pos)
    + (SELECT count(*) FROM outbox_events WHERE published_at IS NULL);" |
    run_psql -At) || exit 1
  [ "$behind" = 0 ] && break
  echo "$(date +%T) consumers are $behind events behind; waiting"
  sleep 5
done
echo "$(date +%T) behind the head: $behind"

failed=0
run_kenwerk events check || failed=1
run_kenwerk events status || failed=1

ledger=$({
  printf '\\set ON_ERROR_STOP on\n'
  printf 'CREATE TEMP TABLE acks (page_id uuid NOT NULL, version int NOT NULL, at_ms bigint NOT NULL);\n'
  printf 'COPY acks FROM STDIN WITH (FORMAT csv, HEADER true);\n'
  cat "$acks"
  printf '\\.\n'
  cat "$stress_dir/ledger.sql"
} | run_psql -v since="$since" -v witness="$witness") || failed=1
printf '%s\n' "$ledger"
case $ledger in *BREACH*) failed=1 ;; esac

features=$(run_psql -v since="$since" < "$stress_dir/features-check.sql") || failed=1
printf '%s\n' "$features"
case $features in *BREACH*) failed=1 ;; esac

started=$(date +%s)
run_kenwerk audit verify || failed=1
echo "audit verify took $(($(date +%s) - started)) s"
if [ "$failed" -ne 0 ]; then
  echo "G3: a check failed; keep the machine as it is and every file of the run"
  exit 1
fi
echo "G3: every check holds"
