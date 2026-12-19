#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# What the browser asks the server for (wave BW0, spec 124): runs the real binary on a seeded
# organisation in the development containers, drives Chromium through four kinds of session (M-0),
# loads the main screens cold and again (M-1), and runs load.js for the same kinds of person, then
# prints the tables of the report. Run it from WSL or Linux, from the repository:
#   scripts/dev up                       the development containers (the CI job e2e has them up)
#   bash scripts/browser-work/measure.sh --smoke          one short session each, structure only (CI)
#   bash scripts/browser-work/measure.sh --statements     the full measurement, with pg_stat_statements
#
# --smoke        a small organisation and sessions of 25 seconds at a tenth of the waits; checks that
#                the answers have their shape and that load.js still sends what each model says
# --statements   also the statements of the database, per session and per route, with the database
#                started by compose.measure.yaml (pg_stat_statements); a database started without it
#                is recreated, so use this from the first `up` on, with the same BW_PROJECT
# --seconds N    the length of each session of the full measurement (default 300)
# --keep         leave the server and its database running
# Environment: BW_PROJECT names the Compose project (default: the one of scripts/dev); BW_OUT is the
# folder of the results (default bin/browser-work/out); BW_K6_HOLD the time of each load.js run (2m).
# The figures are those of the machine it runs on, with other work beside it: for counts and bytes,
# not for time.
set -euo pipefail
shopt -s inherit_errexit
cd "$(dirname "$0")/../.."

smoke=0 statements=0 keep=0 seconds=300
while [ $# -gt 0 ]; do
  case "$1" in
    --smoke) smoke=1 ;;
    --statements) statements=1 ;;
    --keep) keep=1 ;;
    --seconds) seconds=$2; shift ;;
    *) echo "unknown option $1" >&2; exit 2 ;;
  esac
  shift
done

compose=(docker compose)
if [ -n "${BW_PROJECT:-}" ]; then compose+=(-p "$BW_PROJECT"); fi
compose+=(-f compose.dev.yaml)
if [ "$statements" = 1 ]; then compose+=(-f scripts/browser-work/compose.measure.yaml); fi

out=${BW_OUT:-bin/browser-work/out}
in_out=/work/$out
state=/work/bin/browser-work
database_url="postgres://kenwerk:kenwerk@db:5432/kenwerk_bw?sslmode=disable"
types=(reader searcher writer admin)
if [ "$smoke" = 1 ]; then
  size=small seconds=25 pace=0.1 k6_hold=15s
else
  size=full pace=1 k6_hold=${BW_K6_HOLD:-2m}
fi

in_dev() { "${compose[@]}" exec -T dev "$@"; }
in_browser() { "${compose[@]}" --profile e2e run --rm -T e2e "$@"; }
sessions() { in_browser node ../scripts/browser-work/sessions.mjs --seed "$state/seeded.json" \
  --admin-password-file "$state/admin.password" --pace "$pace" "$@"; }

# shellcheck disable=SC2329 # called by the trap below
cleanup() {
  if [ "$keep" != 1 ]; then
    # The folder may already be gone with its containers; the run's own status is what counts.
    in_dev bash scripts/browser-work/serve.sh stop >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

mkdir -p "$out"
rm -f "$out"/*.json "$out"/tables.md
"${compose[@]}" up -d --wait >/dev/null
in_dev bash scripts/browser-work/serve.sh start "$size"

echo "== M-0: the sessions ($seconds s each, waits at $pace)"
for type in "${types[@]}"; do
  if [ "$statements" = 1 ]; then
    in_dev python3 -I scripts/browser-work/statements.py reset --database-url "$database_url"
  fi
  sessions --types "$type" --seconds "$seconds" --out "$in_out/m0-$type.json"
  if [ "$statements" = 1 ]; then
    in_dev python3 -I scripts/browser-work/statements.py snapshot --database-url "$database_url" \
      --out "$in_out/statements-$type.json"
  fi
done

echo "== M-1: first load and reload"
in_browser node ../scripts/browser-work/load-weight.mjs --seed "$state/seeded.json" --out "$in_out/m1.json" \
  --profiles "$([ "$smoke" = 1 ] && echo none || echo none,slow4g)"

if [ "$statements" = 1 ]; then
  echo "== statements per route"
  m0_files=()
  for type in "${types[@]}"; do m0_files+=("$in_out/m0-$type.json"); done
  in_dev python3 -I scripts/browser-work/statements.py probe --database-url "$database_url" \
    --base http://localhost:8081 --seed "$state/seeded.json" --admin-password-file "$state/admin.password" \
    --m0 "${m0_files[@]}" --out "$in_out/probes.json"
fi

echo "== load.js, both models, for the same kinds of person ($k6_hold)"
k6=$(in_dev bash scripts/browser-work/k6.sh)
for persona in reader searcher writer; do
  for model in web legacy; do
    in_dev bash -c "cd '$in_out' && '$k6' run --quiet -e BASE_URL=http://localhost:8081 -e SEED='$state/seeded.json' \
      -e SCENARIO=session -e PERSONA=$persona -e MODEL=$model -e VUS=3 -e HOLD=$k6_hold /work/scripts/stress/load.js \
      && mv 'summary-session${persona}3.json' 'k6-$persona-$model.json'"
  done
done

echo "== checks"
status=0
python3 -I scripts/browser-work/report.py check "$out" || status=$?
python3 -I scripts/browser-work/report.py tables "$out" >"$out/tables.md"
echo "tables: $out/tables.md"
exit "$status"
