#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
# Tests the files and scripts of the .deb and .rpm (spec 120) on Debian 13 with systemd, laid
# out as nfpm lays them out: a first install starts nothing; an upgrade of an installation
# of the layout before keeps its server, which migrates, and says how to move; after the
# steps of "Moving to the worker" in docs/operations/upgrade.md the worker does its work,
# writes the code of a restore asked for by the server's user to its journal, and restores a
# backup over the installation; a removal stops both services. CI's release job builds and installs the real packages. Run
# by scripts/deploy-check.sh; see systemd-box.sh for what it needs.
set -eu
cd "$(dirname "$0")/../.."
. scripts/deploy-check/systemd-box.sh packages

start_box
docker cp deploy/. "$box:/root/deploy"
# shellcheck disable=SC2016 # the shell in the container expands it
in_box sh -e -c '
  apt-get install -y -qq postgresql gnupg dbus >/dev/null 2>&1
  systemctl start dbus
  for _ in $(seq 1 60); do runuser -u postgres -- pg_isready -q && break; sleep 1; done
  install -m 0755 /root/kenwerk /usr/bin/kenwerk
  for unit in kenwerk kenwerk-worker; do
    sed "s#/usr/local/bin/kenwerk#/usr/bin/kenwerk#" "/root/deploy/systemd/$unit.service" >"/usr/lib/systemd/system/$unit.service"
  done
  runuser -u postgres -- psql -X -q -v ON_ERROR_STOP=1 <<SQL
CREATE ROLE kenwerk_owner LOGIN PASSWORD '\''owner-pw'\'';
CREATE ROLE kenwerk_app LOGIN PASSWORD '\''app-pw'\'';
CREATE DATABASE kenwerk OWNER kenwerk_owner;
SQL'
postinstall() { in_box sh /root/deploy/packaging/postinstall.sh configure; }

out=$(postinstall) || fail "postinstall failed on a first install: $out"
grep -q 'systemctl enable --now kenwerk kenwerk-worker' <<<"$out" || fail "a first install does not say what to start: $out"
in_box id kenwerk-worker >/dev/null || fail "no user for the worker"
[ "$(in_box stat -c %U:%a /var/lib/kenwerk-backups /etc/kenwerk-backup | tr '\n' ' ')" = "kenwerk-worker:700 root:750 " ] ||
  fail "the worker's folders are not as spec 120 says"
for unit in kenwerk kenwerk-worker; do
  in_box systemctl is-enabled -q "$unit" && fail "a first install turned on $unit"
done

# The layout before spec 120: the server holds the owner and migrates.
database='127.0.0.1:5432/kenwerk?sslmode=disable'
in_box sh -c "umask 027; cat >/etc/kenwerk/kenwerk.env; chgrp kenwerk /etc/kenwerk/kenwerk.env" <<ENV
KENWERK_PUBLIC_URL=https://wiki.example.com
KENWERK_DATABASE_URL=postgres://kenwerk_app:app-pw@$database
KENWERK_MIGRATE_DATABASE_URL=postgres://kenwerk_owner:owner-pw@$database
ENV
in_box systemctl enable -q --now kenwerk
wait_until 120 serves || fail "the layout before does not serve: $(in_box journalctl -u kenwerk -n 30 --no-pager)"
out=$(postinstall) || fail "postinstall failed on an upgrade: $out"
grep -q 'Moving to the worker' <<<"$out" || fail "an upgrade of the layout before does not say how to move: $out"
wait_until 60 serves || fail "the layout before does not serve after an upgrade"
in_box systemctl is-enabled -q kenwerk-worker && fail "an upgrade turned on the worker"

# The steps of "Moving to the worker", as docs/operations/upgrade.md has them.
# shellcheck disable=SC2016 # the shell in the container expands it
in_box sh -e -c '
  head -c 32 /dev/urandom | base64 >/etc/kenwerk-backup/backup.key
  chgrp kenwerk-worker /etc/kenwerk-backup/backup.key
  chmod 0640 /etc/kenwerk-backup/backup.key
  owner=$(sed -n "s/^KENWERK_MIGRATE_DATABASE_URL=//p" /etc/kenwerk/kenwerk.env)
  app=$(sed -n "s/^KENWERK_DATABASE_URL=//p" /etc/kenwerk/kenwerk.env)
  umask 077
  cat >/etc/kenwerk/worker.env <<ENV
KENWERK_WORKER_PLATFORM=systemd
KENWERK_DATA_DIR=/var/lib/kenwerk
KENWERK_DATABASE_URL=$app
KENWERK_MIGRATE_DATABASE_URL=$owner
KENWERK_BACKUP_DIR=/var/lib/kenwerk-backups
KENWERK_BACKUP_KEY_FILE=/etc/kenwerk-backup/backup.key
KENWERK_BACKUP_SECRETS_DIR=/etc/kenwerk
ENV
  sed -i "/^KENWERK_MIGRATE_DATABASE_URL=/d" /etc/kenwerk/kenwerk.env
  echo KENWERK_MIGRATE_ON_START=false >>/etc/kenwerk/kenwerk.env
  runuser -u postgres -- psql -X -q -v ON_ERROR_STOP=1 -c "GRANT pg_signal_backend TO kenwerk_owner"
  systemctl restart kenwerk
  systemctl enable -q --now kenwerk-worker'
check_worker
check_restore_code
forget_restore_requests
check_restore

in_box sh /root/deploy/packaging/preremove.sh remove
for unit in kenwerk kenwerk-worker; do
  in_box systemctl is-active -q "$unit" && fail "a removal left $unit running"
done

finish packages
