#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
# Tests deploy/install-lxc.sh (spec 120) on Debian 13 with systemd: the server serves without
# the owner of the tables; the worker migrates, backs up, signs the audit checkpoints, reports
# what it can do and restores a backup over the installation with the console's command.
# packages-test.sh also checks the code of a restore asked for by the server's user. Run by
# scripts/deploy-check.sh; see systemd-box.sh for what it needs.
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
check_restore

finish lxc
