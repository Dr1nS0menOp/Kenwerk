#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
# Tests deploy/install-lxc.sh (spec 120) on Debian 13 with systemd: the server serves without
# the owner of the tables; the worker migrates, backs up, signs the audit checkpoints, reports
# what it can do and restores a backup over the installation with the console's command. One
# restore a day is allowed, so packages-test.sh checks the code of a restore asked for by the
# server's user. Run by scripts/deploy-check.sh; see systemd-box.sh for what it needs.
set -eu
cd "$(dirname "$0")/../.."
. scripts/deploy-check/systemd-box.sh lxc

start_box
docker cp deploy/. "$box:/root/deploy"
in_box cp /root/kenwerk /root/deploy/kenwerk
if ! out=$(in_box sh -c 'cd /root/deploy && sh install-lxc.sh https://wiki.example.com' 2>&1); then
  tail -n 30 <<<"$out" >&2
  fail "install-lxc.sh failed"
  finish lxc
fi
grep -q 'journalctl -u kenwerk-worker' <<<"$out" || fail "the script does not say where the worker's codes are: $(tail -n 20 <<<"$out")"
check_worker

# The way back that the console shows under systemd (spec 120, D14), word for word.
as_worker() { in_box systemd-run --wait --pipe -q -p EnvironmentFile=/etc/kenwerk/worker.env kenwerk "$@"; }
backup=$(in_box sh -c 'cd /var/lib/kenwerk-backups && ls -d kenwerk-*' | tail -n 1)
out=$(as_worker backup restore-request --name "$backup" --confirm Kenwerk 2>&1) || fail "the worker's restore request failed: $out"
grep -q 'asked for and confirmed' <<<"$out" || fail "the worker's request was not confirmed by the key: $out"
restored() { in_box journalctl -u kenwerk-worker --no-pager | grep -q '"msg":"restored"'; }
wait_until 240 restored || fail "the worker did not restore: $(in_box journalctl -u kenwerk-worker -n 40 --no-pager)"
wait_until 120 serves || fail "the server does not serve after the restore"
[ "$(in_box stat -c %U:%a /var/lib/kenwerk/master.key)" = kenwerk:600 ] ||
  fail "master.key does not belong to the server's user after the restore: $(in_box stat -c %U:%a /var/lib/kenwerk/master.key)"
[ -z "$(in_box find /var/lib/kenwerk ! -user kenwerk)" ] || fail "restored files do not belong to the server's user"

finish lxc
