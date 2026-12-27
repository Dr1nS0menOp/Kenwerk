# shellcheck shell=bash
# SPDX-License-Identifier: Apache-2.0
# The machine that lxc-test.sh and packages-test.sh install Kenwerk on (spec 120): a Debian 13
# container that runs systemd, as an LXC container or a small server does. Sourced, with the
# name of the check as $1; needs Docker, a network for apt, and KENWERK_BINARY, the kenwerk
# binary of this checkout.
: "${KENWERK_BINARY:?set KENWERK_BINARY}"
DEBIAN_IMAGE=debian:trixie@sha256:3cda3ca472ce45507a5109c6a3907093e24d9ae67d55954c9a07a45665dafba2
box=kenwerk-$1-test-$$
box_image=kenwerk-deploy-check-systemd:$$
failures=0
fail() {
  echo "FAIL: $*" >&2
  failures=$((failures + 1))
}
cleanup() {
  docker rm -f "$box" >/dev/null 2>&1 || true
  docker image rm "$box_image" >/dev/null 2>&1 || true
}
trap cleanup EXIT

# start_box starts the machine and waits until systemd has started what it starts at boot.
start_box() {
  bash scripts/pull-images.sh "$DEBIAN_IMAGE"
  docker build -q -t "$box_image" - >/dev/null <<DOCKERFILE
FROM $DEBIAN_IMAGE
# The image forbids starting services while packages install (policy-rc.d), which a machine
# that runs systemd does not.
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends systemd systemd-sysv curl ca-certificates && rm -f /usr/sbin/policy-rc.d
CMD ["/sbin/init"]
DOCKERFILE
  docker run -d --name "$box" --privileged --cgroupns=private --tmpfs /run --tmpfs /run/lock "$box_image" >/dev/null
  docker cp "$KENWERK_BINARY" "$box:/root/kenwerk"
  local state
  for _ in $(seq 1 60); do
    state=$(docker exec "$box" systemctl is-system-running 2>/dev/null) || true
    case "$state" in running | degraded) return 0 ;; esac
    sleep 1
  done
  echo "systemd did not start in the container: $state" >&2
  return 1
}

in_box() { docker exec -i "$box" "$@"; }

# sql runs a query on the database kenwerk as the superuser and prints the rows.
sql() { in_box runuser -u postgres -- psql -X -q -tA -v ON_ERROR_STOP=1 -d kenwerk -c "$1"; }

# wait_until runs the command once a second until it succeeds, for at most $1 seconds.
wait_until() {
  local seconds=$1
  shift
  for _ in $(seq 1 "$seconds"); do
    "$@" >/dev/null 2>&1 && return 0
    sleep 1
  done
  return 1
}

serves() { in_box curl -fsS http://127.0.0.1:8080/readyz; }

# environment_of prints the environment of the main process of a unit, one variable a line.
environment_of() {
  # shellcheck disable=SC2016 # the shell in the container expands it
  in_box sh -c 'tr "\0" "\n" </proc/"$(systemctl show -p MainPID --value "$1")"/environ' sh "$1"
}

# has_backup says whether the worker wrote a finished backup.
has_backup() { in_box sh -c 'ls /var/lib/kenwerk-backups/kenwerk-*/SHA256SUMS'; }

# check_worker checks what the worker did on its own: it migrated, backed up into a folder of
# its own user, signed an audit checkpoint and reported what it can do.
check_worker() {
  wait_until 180 serves || fail "the server does not serve after the worker started: $(in_box journalctl -u kenwerk-worker -n 30 --no-pager)"
  wait_until 180 has_backup || fail "the worker made no backup: $(in_box journalctl -u kenwerk-worker -n 30 --no-pager)"
  [ "$(in_box sh -c 'stat -c %U /var/lib/kenwerk-backups/kenwerk-*' | sort -u)" = kenwerk-worker ] ||
    fail "the backups are not the worker's own"
  [ "$(sql "SELECT platform FROM ops.workers")" = systemd ] || fail "no worker reported as systemd"
  sql "SELECT capabilities FROM ops.workers" | grep -q restore || fail "the worker cannot restore: $(sql "SELECT capabilities, problem FROM ops.workers")"
  [ "$(sql "SELECT count(*) > 0 FROM audit_checkpoints")" = t ] || fail "no audit checkpoint was signed"
  if environment_of kenwerk | grep -q MIGRATE_DATABASE_URL; then fail "the server holds the owner of the tables"; fi
  environment_of kenwerk | grep -qx KENWERK_MIGRATE_ON_START=false || fail "the server would migrate"
  if in_box runuser -u kenwerk -- cat /etc/kenwerk-backup/backup.key >/dev/null 2>&1; then
    fail "the server's user can read the backup key"
  fi
}

# check_restore_code asks for a restore as the server's user, who cannot read the backup key,
# and checks that the worker writes its confirmation code to its journal. A day allows one
# restore, so a box that checks a whole restore after this clears the request first
# (forget_restore_requests).
check_restore_code() {
  local backup out
  backup=$(sql "SELECT name FROM backup_runs WHERE ok ORDER BY name DESC LIMIT 1")
  # shellcheck disable=SC2016 # the shell in the container expands it
  out=$(in_box runuser -u kenwerk -- sh -c 'set -a; . /etc/kenwerk/kenwerk.env; set +a
    exec kenwerk backup restore-request --name "$1" --confirm Kenwerk' sh "$backup" 2>&1) ||
    fail "the server's user could not ask for a restore: $out"
  grep -q 'journalctl -u kenwerk-worker' <<<"$out" || fail "the request does not say where the code is: $out"
  # shellcheck disable=SC2329 # wait_until calls it by name
  code_shown() { in_box journalctl -u kenwerk-worker --no-pager | grep -q 'enter this confirmation code in the console'; }
  wait_until 120 code_shown || fail "no confirmation code in the worker's journal"
}

# forget_restore_requests removes the restores asked for on this test box, as the superuser,
# so the limit of one a day leaves room for a whole restore after check_restore_code.
forget_restore_requests() { sql "DELETE FROM ops.restores" >/dev/null; }

# check_restore restores the newest backup over the installation with the worker's own
# command, as the console's way back shows it under systemd (spec 120, D14), and checks that
# the server serves again with its files. It needs the owner of the tables to hold
# pg_signal_backend, or the worker cannot end the server's sessions.
check_restore() {
  local backup out
  backup=$(in_box sh -c 'cd /var/lib/kenwerk-backups && ls -d kenwerk-*' | tail -n 1)
  out=$(in_box systemd-run --wait --pipe -q -p EnvironmentFile=/etc/kenwerk/worker.env \
    kenwerk backup restore-request --name "$backup" --confirm Kenwerk 2>&1) || fail "the worker's restore request failed: $out"
  grep -q 'asked for and confirmed' <<<"$out" || fail "the worker's request was not confirmed by the key: $out"
  # shellcheck disable=SC2329 # wait_until calls it by name
  restored() { in_box journalctl -u kenwerk-worker --no-pager | grep -q '"msg":"restored"'; }
  wait_until 240 restored || fail "the worker did not restore: $(in_box journalctl -u kenwerk-worker -n 40 --no-pager)"
  wait_until 120 serves || fail "the server does not serve after the restore"
  [ "$(in_box stat -c %U:%a /var/lib/kenwerk/master.key)" = kenwerk:600 ] ||
    fail "master.key does not belong to the server's user after the restore: $(in_box stat -c %U:%a /var/lib/kenwerk/master.key)"
  [ -z "$(in_box find /var/lib/kenwerk ! -user kenwerk)" ] || fail "restored files do not belong to the server's user"
}

# finish prints the result of the check named $1.
finish() {
  if [ "$failures" -gt 0 ]; then
    echo "$1: $failures failure(s)" >&2
    exit 1
  fi
  echo "$1: every case passed"
}
