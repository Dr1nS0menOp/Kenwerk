#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# The upgrade promise, tested (blueprint 07): the old version serves traffic, the
# new version starts on the same database and migrates it, both run side by side,
# and the old one stops. Not one request may fail. Then the old version starts
# again on the migrated database, as a rollback does.
#
#   scripts/upgrade-test.sh <old binary> <new binary>
#
# Needs KENWERK_TEST_DATABASE_URL pointing at a role that may create databases.
set -euo pipefail
# A failure inside $(...) stops the test too, not only one outside it.
shopt -s inherit_errexit
old=$1
new=$2
: "${KENWERK_TEST_DATABASE_URL:?needs a test database}"

work=$(mktemp -d)
db="dfl_upgrade_$$"
base=${KENWERK_TEST_DATABASE_URL%%\?*}
base=${base%/*}
url="$base/$db?sslmode=disable"
pids=()
stop_all() {
  # The traffic loop runs until the stop file exists. Without it here, a failure before step 4
  # leaves the loop running and the wait below never returns.
  if [ -n "${work:-}" ] && [ -d "$work" ]; then touch "$work/stop"; fi
  if [ -n "${traffic_pid:-}" ]; then kill "$traffic_pid" 2>/dev/null || true; fi
  for p in "${pids[@]:-}"; do kill "$p" 2>/dev/null || true; done
  wait 2>/dev/null || true
  psql "$KENWERK_TEST_DATABASE_URL" -q -c "DROP DATABASE IF EXISTS $db WITH (FORCE)" || true
  rm -rf "$work"
}
trap stop_all EXIT
psql "$KENWERK_TEST_DATABASE_URL" -q -c "CREATE DATABASE $db"

export KENWERK_DATABASE_URL=$url KENWERK_PUBLIC_URL=http://localhost:8091 KENWERK_LOG_LEVEL=warn KENWERK_SHUTDOWN_DELAY=1s

serve() { # binary port data-dir log
  KENWERK_HTTP_ADDR=":$2" KENWERK_DATA_DIR="$3" "$1" serve >"$4" 2>&1 &
  pids+=($!)
  for _ in $(seq 1 100); do
    curl -sf "http://localhost:$2/readyz" >/dev/null && return 0
    sleep 0.1
  done
  echo "server on port $2 did not get ready:"
  cat "$4"
  exit 1
}

echo "1. the old version starts and takes traffic"
echo 'correct horse battery staple' | KENWERK_DATA_DIR="$work/old" "$old" user create-admin --email admin@example.com --name Admin >/dev/null
serve "$old" 8091 "$work/old" "$work/old.log"
old_pid=${pids[-1]}

cookie="$work/jar"
login() { curl -s -o /dev/null -w '%{http_code}' -c "$cookie" -H 'Content-Type: application/json' \
  -d '{"email":"admin@example.com","password":"correct horse battery staple"}' "http://localhost:$1/api/v1/auth/login"; }
[ "$(login 8091)" = 200 ]

# Traffic: reads and writes, as a colleague would cause. The load balancer here
# is a file naming the ports that are in rotation.
echo 8091 >"$work/ports"
traffic() {
  local i=0 status port paths
  while [ ! -e "$work/stop" ]; do
    i=$((i + 1))
    mapfile -t ports <"$work/ports"
    port=${ports[$((i % ${#ports[@]}))]}
    paths=(/api/v1/me /readyz)
    # The audit log is a heavy read, of which one person may make 120 a minute on each node
    # (spec 110). A round takes at least the 50 ms below, so one in 15 rounds asks for it at
    # most 80 times a minute, even when one node takes every round. An odd number, so the
    # reads alternate between two nodes in rotation. Asked every round, a fast runner went
    # past the limit and the node rightly answered 429.
    if [ $((i % 15)) = 0 ]; then paths+=('/api/v1/admin/audit-events?limit=5'); fi
    for path in "${paths[@]}"; do
      status=$(curl -s -m 10 -o /dev/null -w '%{http_code}' -b "$cookie" "http://localhost:$port$path" || echo 000)
      echo "$port $path $status" >>"$work/requests"
    done
    # A login writes a session, an audit event and an outbox event. Not every
    # round: older releases count each login against the limit per address.
    if [ $((i % 4)) = 0 ]; then
      status=$(curl -s -m 10 -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' \
        -d '{"email":"admin@example.com","password":"correct horse battery staple"}' "http://localhost:$port/api/v1/auth/login" || echo 000)
      echo "$port login $status" >>"$work/requests"
    fi
    sleep 0.05
  done
}
traffic &
traffic_pid=$!
sleep 2

# Writes cross versions too (OPS-071): what one release stores, the other must read. Most
# upgrade failures come through stored data and messages, not through reads (spec 053).
call() { # port method path [json body]: prints the answer, fails unless it is 2xx
  local out code body=()
  [ $# -ge 4 ] && body=(-d "$4")
  out=$(curl -s -m 20 -b "$cookie" -X "$2" -H 'Content-Type: application/json' "${body[@]}" \
    -w '\n%{http_code}' "http://localhost:$1$3") || out=$'\n000'
  code=${out##*$'\n'}
  if [ "${code:0:1}" != 2 ]; then
    echo "$2 $3 on port $1 answered $code: ${out%$'\n'*}" >&2
    return 1
  fi
  printf '%s' "${out%$'\n'*}"
}
field() { grep -o "\"$1\":\"[^\"]*\"" | head -1 | cut -d'"' -f4; }
doc() { printf '{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"%s"}]}]}' "$1"; }
contains() { # text what: fails with both when the text lacks it
  case $1 in *"$2"*) return 0 ;; esac
  echo "expected \"$2\" in: ${1:0:300}" >&2
  return 1
}
write_on() { # port tag: a page published, a draft, a comment and a file; prints the page
  local page file
  page=$(call "$1" POST /api/v1/pages "{\"space_id\":\"$space\",\"parent_id\":null,\"title\":\"Written by $2\"}" | field id)
  [ -n "$page" ] || return 1
  call "$1" POST "/api/v1/pages/$page/publish" "{\"title\":\"Written by $2\",\"document\":$(doc "published by $2"),\"base_version\":0}" >/dev/null
  call "$1" PUT "/api/v1/pages/$page/draft" "{\"title\":\"Written by $2\",\"document\":$(doc "draft by $2"),\"base_version\":1}" >/dev/null
  call "$1" POST "/api/v1/pages/$page/comments" "{\"body\":$(doc "comment by $2")}" >/dev/null
  file=$(curl -s -m 20 -b "$cookie" -H 'Content-Type: application/octet-stream' --data-binary "file by $2" \
    "http://localhost:$1/api/v1/pages/$page/attachments?filename=$2.txt" | field id)
  [ -n "$file" ] || { echo "the upload on port $1 failed" >&2; return 1; }
  echo "$page"
}
read_on() { # port page tag: everything write_on stored, read through another release
  local file
  contains "$(call "$1" GET "/api/v1/pages/$2")" "published by $3"
  contains "$(call "$1" GET "/api/v1/pages/$2/draft")" "draft by $3"
  contains "$(call "$1" GET "/api/v1/pages/$2/comments")" "comment by $3"
  file=$(call "$1" GET "/api/v1/pages/$2/attachments" | field id)
  [ "$(call "$1" GET "/api/v1/attachments/$file/content")" = "file by $3" ] ||
    { echo "the file written by $3 reads differently on port $1" >&2; return 1; }
}
space=$(call 8091 POST /api/v1/spaces '{"key":"UPGRADE","name":"Written across versions"}' | field id)
by_old=$(write_on 8091 old)

newest() { psql "$url" -tAc 'SELECT max(version) FROM schema_migrations'; }
before=$(newest)
old_knew_boards=$(psql "$url" -tAc "SELECT count(*) FROM schema_migrations WHERE name LIKE '%whiteboard%'")

# As an operator does before an upgrade, a backup is noted; an upgrade asks for one of at
# most a day (ADR-040). A release from before "backup note" existed cannot note one, and
# the new binary does it then.
KENWERK_DATA_DIR="$work/old" "$old" backup note >/dev/null 2>&1 ||
  KENWERK_DATA_DIR="$work/old" "$new" backup note >/dev/null

echo "2. the new version starts on the same database and migrates it"
# Every node of an installation has the same key (KENWERK_MASTER_KEY_FILE) and the same
# file store; each keeps its own queue folder.
mkdir -p "$work/new" "$work/old/objects"
cp "$work/old/master.key" "$work/new/master.key"
ln -s "$work/old/objects" "$work/new/objects"
serve "$new" 8092 "$work/new" "$work/new.log"
printf '8091\n8092\n' >"$work/ports"
# A real upgrade leaves one marker in the audit log before it migrates (OPS-041).
after=$(newest)
markers=$(psql "$url" -tAc "SELECT count(*) FROM audit_events WHERE action = 'system.upgrade_started'")
echo "migrations $before to $after, upgrade markers: $markers"
if [ "$after" != "$before" ] && [ "$markers" != 1 ]; then
  echo "the upgrade left $markers markers, not one"
  exit 1
fi
sleep 3

echo "3. both versions serve side by side, and each reads what the other wrote"
read_on 8092 "$by_old" old
by_new=$(write_on 8092 new)
read_on 8091 "$by_new" new
sleep 3

# Spec 068: an operator switches the events from NATS to PostgreSQL. A release from before the
# switch holds it up while it runs, so it comes once that release stops.
events_cmd() { KENWERK_DATA_DIR="$work/new" "$new" events "$@"; }
switch_events() {
  local out
  if out=$(events_cmd switch postgres 2>&1); then
    echo "$out"
    return 0
  fi
  case $out in
    *"from before the switch"*) echo "release N is older than the switch, which waits: $out"; return 1 ;;
  esac
  echo "the switch failed: $out" >&2
  exit 1
}
echo "3b. an operator switches the events to PostgreSQL while both run"
switched_beside_old=
if switch_events; then
  switched_beside_old=1
  # Events of both releases now go through the log.
  by_new_switched=$(write_on 8092 new-switched)
  by_old_switched=$(write_on 8091 old-switched)
  read_on 8091 "$by_new_switched" new-switched
  read_on 8092 "$by_old_switched" old-switched
fi

# Spec 121 (AU4): a rule of format 2 waits while a node of an older release runs, because that
# release may drop what it does not know when it saves the rule. A node is older when it knows
# fewer migrations, so the rule waits exactly when this upgrade migrated; even an old release that
# knows format 2 may not know every step of it. Without a new migration it is saved at once. A
# rule that stays in format 1 is saved as before, and the old release reads it. The check of the
# old release says whether it knows format 2, for the rollback in step 5.
each_definition='{"trigger":{"kind":"schedule","every":"weekly","at":"09:00"},"actions":[{"type":"for_each","set":{"kind":"inactive","months":12},"steps":[{"type":"add_label","label":"old"}]}]}'
rule_each="{\"name\":\"Each\",\"enabled\":false,\"definition\":$each_definition}"
rule_plain='{"name":"Plain","enabled":false,"definition":{"trigger":{"kind":"schedule","every":"weekly","at":"09:00"},"actions":[{"type":"find_pages","older_days":365},{"type":"add_label","label":"old"}]}}'
save_rule() { # port body: prints the status of the save, and keeps the answer in $work/rule
  curl -s -m 20 -b "$cookie" -X POST -H 'Content-Type: application/json' -d "$2" \
    -o "$work/rule" -w '%{http_code}' "http://localhost:$1/api/v1/admin/rules" || echo 000
}
echo "3c. a rule of format 2 waits while the old release runs; format 1 crosses both"
call 8092 PUT /api/v1/admin/experimental '{"on":["automation","rule_cards"]}' >/dev/null
old_knows_format=
case $(call 8091 POST /api/v1/admin/rules/check "{\"definition\":$each_definition}" 2>/dev/null || true) in
  *'"format":2'*) old_knows_format=1 ;;
esac
plain=$(call 8092 POST /api/v1/admin/rules "$rule_plain" | field id)
contains "$(call 8091 GET "/api/v1/rules/$plain")" '"name":"Plain"'
status=$(save_rule 8092 "$rule_each")
if [ "$after" = "$before" ]; then
  [ "$status" = 201 ] || { echo "no node is older, yet the save answered $status: $(cat "$work/rule")" >&2; exit 1; }
  each=$(field id <"$work/rule")
else
  [ "$status" = 409 ] && contains "$(cat "$work/rule")" older_release_running ||
    { echo "a rule of format 2 beside the old release answered $status: $(cat "$work/rule")" >&2; exit 1; }
  each=
fi
# Spec 118, wave CS2b (CSL-447): a worker of each release does its rounds on the database both
# servers share, while both serve. A worker of the release before has no ops.tasks in its code and
# must go on beside the table; a worker of this release finds servers that know nothing of its rows.
# Its data folder holds no master.key, so it makes no backup and leaves the rest to the servers.
worker_beside() { # binary tag
  local folder="$work/worker-$2" pid rows=0 before status=0 usage
  mkdir -p "$folder"
  # The usage of a release names the commands it has; one from before the worker in Go lacks it.
  usage=$("$1" worker 2>&1 || true)
  case $usage in
    *'worker run'*) ;;
    *)
      echo "the $2 release has no worker of this kind; nothing to run beside the other servers"
      return 0
      ;;
  esac
  before=$(psql "$url" -tAc 'SELECT count(*) FROM ops.workers')
  KENWERK_DATA_DIR="$folder" KENWERK_BACKUP_DIR="$folder/backups" KENWERK_BACKUP_KEY_FILE="$folder/none.key" \
    KENWERK_BACKUP_SECRETS_DIR="$folder/secrets" "$1" worker run >"$folder/log" 2>&1 &
  pid=$!
  for _ in $(seq 1 100); do
    rows=$(psql "$url" -tAc 'SELECT count(*) FROM ops.workers')
    [ "$rows" -gt "$before" ] && break
    sleep 0.2
  done
  if [ "$rows" -le "$before" ]; then
    echo "the worker of the $2 release did not report beside the servers:"
    tail -10 "$folder/log"
    kill "$pid" 2>/dev/null || true
    return 1
  fi
  sleep 2
  kill -TERM "$pid"
  wait "$pid" || status=$?
  if [ "$status" != 0 ]; then
    echo "the worker of the $2 release stopped with $status:"
    tail -10 "$folder/log"
    return 1
  fi
  if grep -qi 'panic' "$folder/log"; then
    echo "the worker of the $2 release panicked:"
    tail -20 "$folder/log"
    return 1
  fi
}
echo "3d. a worker of each release does its rounds beside both servers"
worker_beside "$new" new
worker_beside "$old" old
# Neither worker left a failure behind: the servers still read the shared tables.
call 8091 GET /api/v1/me >/dev/null
call 8092 GET /api/v1/me >/dev/null
echo "4. the load balancer drops the old node, which then stops gracefully"
echo 8092 >"$work/ports"
sleep 1
kill -TERM "$old_pid"
wait "$old_pid" || true
sleep 3

touch "$work/stop"
wait "$traffic_pid"

total=$(wc -l <"$work/requests")
failed=$(grep -vc ' 200$' "$work/requests" || true)
on_old=$(grep -c '^8091 ' "$work/requests" || true)
on_new=$(grep -c '^8092 ' "$work/requests" || true)
echo "requests: $total (old $on_old, new $on_new), failed: $failed"
if [ "$failed" -gt 0 ]; then
  grep -v ' 200$' "$work/requests" | sort | uniq -c | sort -rn | head
  echo "--- old log"; tail -5 "$work/old.log"
  echo "--- new log"; tail -5 "$work/new.log"
  exit 1
fi
[ "$on_old" -gt 0 ] && [ "$on_new" -gt 0 ]

if [ -z "$switched_beside_old" ]; then
  echo "4a. release N stopped: the switch goes through now"
  switch_events || { echo "the switch still waits after release N stopped" >&2; exit 1; }
  by_new_switched=$(write_on 8092 new-switched)
fi

# A node that stopped counts after a minute; then the rule of format 2 is saved.
if [ -z "$each" ]; then
  echo "4c. the old release stopped: a rule of format 2 is saved"
  for _ in $(seq 1 90); do
    status=$(save_rule 8092 "$rule_each")
    [ "$status" = 409 ] || break
    sleep 1
  done
  [ "$status" = 201 ] || { echo "a rule of format 2 after the old release stopped answered $status: $(cat "$work/rule")" >&2; exit 1; }
  each=$(field id <"$work/rule")
  stored=$(psql "$url" -tAc "SELECT format FROM automation_rules WHERE id = '$each'")
  [ "$stored" = 2 ] || { echo "a rule with a For each step was stored as format $stored" >&2; exit 1; }
fi
# Every event of the log reached every consumer, and the NATS consumers of the new release
# finished what they held: then the worker notes the drain, within a minute.
echo "4b. every event of the log reaches every consumer, and NATS drains"
settled() {
  psql "$url" -tAc "SELECT (SELECT transport = 'postgres' AND nats_drained_at IS NOT NULL FROM event_transport)
    AND (SELECT count(*) FROM event_log) > 0
    AND (SELECT count(DISTINCT consumer) FROM event_cursors) = 4
    AND NOT EXISTS (SELECT 1 FROM event_cursors c JOIN event_log l ON l.lane = c.lane AND l.pos > c.pos)
    AND NOT EXISTS (SELECT 1 FROM event_retries)"
}
for _ in $(seq 1 300); do
  [ "$(settled)" = t ] && break
  sleep 0.5
done
if [ "$(settled)" != t ]; then
  echo "the events did not settle after the switch:"
  events_cmd status || true
  psql "$url" -c "SELECT consumer, lane, pos FROM event_cursors ORDER BY 1, 2" -c "SELECT pos, lane, type FROM event_log ORDER BY pos"
  tail -5 "$work/new.log"
  exit 1
fi
echo "events in the log: $(psql "$url" -tAc 'SELECT count(*) FROM event_log')"
events_cmd check
events_cmd status

echo "5. rolling back: the old version starts again on the migrated database"
# The new node stops first, as in a rollback; the old one keeps its own queue folder.
for p in "${pids[@]}"; do kill -TERM "$p" 2>/dev/null || true; done
wait 2>/dev/null || true
pids=()
serve "$old" 8091 "$work/old" "$work/rollback.log"
status=$(login 8091)
if [ "$status" = 200 ]; then
  status=$(curl -s -o /dev/null -w '%{http_code}' -b "$cookie" http://localhost:8091/api/v1/me)
fi
if [ "$status" != 200 ]; then
  echo "after the rollback, a login and a read answered $status"
  tail -5 "$work/rollback.log"
  exit 1
fi
read_on 8091 "$by_old" old
read_on 8091 "$by_new" new
read_on 8091 "$by_new_switched" new-switched
# Spec 128: a release from before the whiteboard does not know the kind and leaves it out of
# its tree. The part cannot be on beside it, so the row is written as the new release left
# it; the page beside it shows that the tree would list a row written this way.
if [ "$old_knew_boards" = 0 ]; then
  for kind in page whiteboard; do
    psql "$url" -v ON_ERROR_STOP=1 -qc "WITH made AS (
        INSERT INTO pages (id, origin_instance_id, space_id, position, title, status, current_version, created_by, updated_by, owner_id, kind)
        SELECT gen_random_uuid(), origin_instance_id, id, 1000, 'Rollback $kind', 'published', 1, created_by, created_by, created_by, '$kind'
        FROM spaces WHERE id = '$space' RETURNING id)
      INSERT INTO page_tree (ancestor_id, descendant_id, depth) SELECT id, id, 0 FROM made"
  done
  tree=$(call 8091 GET "/api/v1/spaces/$space/tree")
  contains "$tree" "Rollback page"
  case $tree in
    *"Rollback whiteboard"*) echo "the old release lists a whiteboard in its tree" >&2; exit 1 ;;
  esac
fi
# The old release reads a rule of format 2, judges what it does not know a problem, and so never
# switches it on or runs it.
if [ -z "$old_knows_format" ]; then
  rolled=$(call 8091 GET "/api/v1/rules/$each")
  case $rolled in
    *'"problems":[]'* | *'"problems":null'*) echo "the old release sees no problem in a rule of format 2: ${rolled:0:300}" >&2; exit 1 ;;
  esac
  status=$(curl -s -m 20 -b "$cookie" -X PUT -H 'Content-Type: application/json' -o "$work/rule" -w '%{http_code}' \
    -d "{\"name\":\"Each\",\"enabled\":true,\"definition\":$each_definition}" "http://localhost:8091/api/v1/rules/$each" || echo 000)
  [ "$status" != 200 ] || { echo "the old release switched on a rule of format 2" >&2; exit 1; }
fi
contains "$(call 8091 GET "/api/v1/rules/$plain")" '"name":"Plain"'
# The events and jobs both releases left behind went through: none failed, none set aside,
# and the outbox empties (OPS-070). After the switch, a release that knows it sequences what
# waits; one from before it publishes to NATS, as before.
for _ in $(seq 1 60); do
  [ "$(psql "$url" -tAc 'SELECT count(*) FROM outbox_events WHERE published_at IS NULL')" = 0 ] && break
  sleep 0.5
done
left=$(psql "$url" -tAc "SELECT
  (SELECT count(*) FROM outbox_events WHERE published_at IS NULL) || ' unsent events, ' ||
  (SELECT count(*) FROM event_failures) || ' events set aside, ' ||
  (SELECT count(*) FROM jobs WHERE status = 'failed') || ' failed jobs'")
echo "after both releases: $left"
if [ "$left" != "0 unsent events, 0 events set aside, 0 failed jobs" ]; then
  tail -5 "$work/rollback.log"
  exit 1
fi
kill -TERM "${pids[-1]}"
wait "${pids[-1]}" || true
pids=()

echo "6. the audit chain written by both versions is intact, and so is the event log"
KENWERK_DATA_DIR="$work/new" "$new" audit verify
events_cmd check
echo "upgrade test passed"
