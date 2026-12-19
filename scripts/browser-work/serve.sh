#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Runs inside the development container (scripts/dev up): starts the real binary on a database of its
# own and seeds a small organisation, for the browser measurements of scripts/browser-work/measure.sh.
#   serve.sh start small|full   build, start on port 8081, seed
#   serve.sh stop               end the server and drop the database
# The state (seeded.json and the passwords) is kept in bin/browser-work, which the container of the
# browser sees too. Port 8081 and its own database keep it
# apart from scripts/e2e (8080).
set -euo pipefail
shopt -s inherit_errexit
here=$(cd "$(dirname "$0")/../.." && pwd)
: "${KENWERK_TEST_DATABASE_URL:?needs a test database}"

state=$here/bin/browser-work
port=${BW_PORT:-8081}
base_url=http://localhost:$port
db=kenwerk_bw
db_base=${KENWERK_TEST_DATABASE_URL%%\?*}
db_base=${db_base%/*}

# The seeded organisations. small is for the CI smoke; full gives one space of over a thousand pages,
# so that the tree of that space does not come whole (internal/pages/branches.go, firstRows).
sizes_small="--people 30 --groups 4 --spaces 4 --pages 300 --files 20 --labels 50"
sizes_full="--people 200 --groups 10 --spaces 10 --pages 6000 --files 200 --labels 500"

stop_server() {
  if [ -s "$state/server.pid" ]; then
    kill -TERM "$(cat "$state/server.pid")" 2>/dev/null || true
    # The process may be a child of an earlier shell, so wait for it to go by polling.
    for _ in $(seq 1 50); do
      kill -0 "$(cat "$state/server.pid")" 2>/dev/null || break
      sleep 0.2
    done
    rm -f "$state/server.pid"
  fi
}

start() {
  local size=$1 sizes
  case "$size" in
    small) sizes=$sizes_small ;;
    full) sizes=$sizes_full ;;
    *) echo "size must be small or full" >&2; return 2 ;;
  esac
  stop_server
  mkdir -p "$state"
  echo "== build"
  # A fresh set of containers has an empty node_modules volume; CI has installed it already.
  if [ ! -x "$here/web/node_modules/.bin/vite" ]; then
    (cd "$here/web" && npm ci --no-audit --no-fund >/dev/null)
  fi
  (cd "$here/web" && npx vite build >/dev/null)
  (cd "$here" && CGO_ENABLED=0 go build -trimpath -o "$state/kenwerk" ./cmd/kenwerk)

  echo "== database $db"
  psql "$KENWERK_TEST_DATABASE_URL" -q -c "DROP DATABASE IF EXISTS $db WITH (FORCE)" -c "CREATE DATABASE $db"
  export KENWERK_DATABASE_URL="$db_base/$db?sslmode=disable"
  export KENWERK_PUBLIC_URL=$base_url KENWERK_HTTP_ADDR=":$port" KENWERK_DATA_DIR=$state/data
  export KENWERK_LOG_LEVEL=warn KENWERK_SHUTDOWN_DELAY=0s KENWERK_EXAMPLE_SPACE=false
  # The seeding makes thousands of requests through one administrator's session, far past the limits
  # per person (spec 110, D10); here only, they are lifted out of its way.
  export KENWERK_SESSION_REQUESTS_PER_MINUTE=100000 KENWERK_HEAVY_REQUESTS_PER_MINUTE=100000
  rm -rf "$state/data"
  (umask 077 && echo "Measure-$(head -c 18 /dev/urandom | base64 | tr -d '/+=')" >"$state/admin.password")
  "$state/kenwerk" user create-admin --email admin@example.test --name Admin <"$state/admin.password" >/dev/null
  nohup "$state/kenwerk" serve >"$state/server.log" 2>&1 &
  echo $! >"$state/server.pid"
  for _ in $(seq 1 100); do
    curl -sf "$base_url/readyz" >/dev/null && break
    sleep 0.2
  done
  curl -sf "$base_url/readyz" >/dev/null || { tail -30 "$state/server.log" >&2; return 1; }

  echo "== seed ($size)"
  # shellcheck disable=SC2086 # $sizes is a list of options
  SEED_ADMIN_PASSWORD=$(cat "$state/admin.password") python3 -I "$here/scripts/stress/seed.py" --base "$base_url" \
    --admin-email admin@example.test --out "$state/seeded.json" --workers 8 --comments 0 --commenters 0 $sizes \
    | tee "$state/seed.log"
  if grep -qE ', [1-9][0-9]* failed' "$state/seed.log"; then
    echo "the seeding failed for some items; the measurement would be of a smaller organisation" >&2
    return 1
  fi
  # The events of the seeding are handled first, and the planner has the statistics autovacuum would
  # give it on a live instance.
  for _ in $(seq 1 240); do
    [ "$(psql "$KENWERK_DATABASE_URL" -tAc 'SELECT count(*) FROM outbox_events WHERE published_at IS NULL')" = 0 ] && break
    sleep 0.5
  done
  psql "$KENWERK_DATABASE_URL" -q -c ANALYZE
  # Only a database started with compose.measure.yaml has the library loaded; the statements part of
  # measure.sh needs it, and the rest does not.
  libraries=$(psql "$KENWERK_DATABASE_URL" -tAc 'SHOW shared_preload_libraries')
  if [[ $libraries == *pg_stat_statements* ]]; then
    psql "$KENWERK_DATABASE_URL" -q -c 'CREATE EXTENSION IF NOT EXISTS pg_stat_statements'
  fi
  echo "ready: $base_url"
}

stop() {
  stop_server
  psql "$KENWERK_TEST_DATABASE_URL" -q -c "DROP DATABASE IF EXISTS $db WITH (FORCE)"
  # The results folder lives in the state folder by default and outlives the server: CI uploads it
  # when a check fails.
  find "$state" -mindepth 1 -maxdepth 1 ! -name out -exec rm -rf {} +
}

case "${1:-}" in
  start) start "${2:-small}" ;;
  stop) stop ;;
  *) echo "usage: serve.sh start small|full | serve.sh stop" >&2; exit 2 ;;
esac
