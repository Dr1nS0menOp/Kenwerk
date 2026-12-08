#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# Installs Kenwerk in a Debian or Ubuntu LXC container (or any systemd host) with a local
# PostgreSQL, which must be 16 or newer: Debian 13 or Ubuntu 24.04. It runs two services: the
# server, which holds only the application role, and the worker, which holds the owner of the
# tables and the backup key, migrates, signs the audit checkpoints and makes the backups
# (specs 070 and 120). Run as root, next to the kenwerk binary:
#   sh install-lxc.sh https://wiki.example.com
set -eu
public_url=${1:?usage: install-lxc.sh <public url, like https://wiki.example.com>}
here=$(dirname "$0")
[ -f ./kenwerk ] || { echo "put the kenwerk binary next to this script"; exit 1; }

apt-get update -qq
# gnupg encrypts the backups; pg_dump comes with PostgreSQL. D-Bus lets systemd-run run a command
# as the worker, which the console's restore commands do.
apt-get install -y -qq postgresql gnupg dbus
# A container may come with services turned off; the roles below need PostgreSQL running.
systemctl enable --now postgresql
systemctl start dbus
tries=0
until su postgres -c 'pg_isready -q'; do
  tries=$((tries + 1))
  [ "$tries" -lt 60 ] || { echo "PostgreSQL did not start"; exit 1; }
  sleep 1
done

new_password() { od -An -tx1 -N24 /dev/urandom | tr -d ' \n'; }
owner=$(new_password)
app=$(new_password)

id kenwerk >/dev/null 2>&1 || useradd --system --home-dir /var/lib/kenwerk --shell /usr/sbin/nologin kenwerk
# The worker's own user owns the backups; the server's user cannot read what it holds.
id kenwerk-worker >/dev/null 2>&1 ||
  useradd --system --home-dir /var/lib/kenwerk-backups --shell /usr/sbin/nologin kenwerk-worker

# pg_signal_backend lets the worker, as the owner, end the server's sessions before a restore
# makes the tables again, as the superuser of Compose may; it ends no superuser's session.
su postgres -c psql <<SQL
CREATE ROLE kenwerk_owner LOGIN PASSWORD '$owner';
CREATE ROLE kenwerk_app LOGIN PASSWORD '$app';
GRANT pg_signal_backend TO kenwerk_owner;
CREATE DATABASE kenwerk OWNER kenwerk_owner;
SQL

install -m 0755 ./kenwerk /usr/local/bin/kenwerk
install -d -m 0700 -o kenwerk -g kenwerk /var/lib/kenwerk
install -d -m 0700 -o kenwerk-worker -g kenwerk-worker /var/lib/kenwerk-backups
install -d -m 0750 -o root -g kenwerk /etc/kenwerk
# The backup key stays out of /etc/kenwerk, which every backup holds: a backup must never carry
# the key that opens it.
install -d -m 0750 -o root -g kenwerk-worker /etc/kenwerk-backup
database='127.0.0.1:5432/kenwerk?sslmode=disable'
umask 027
cat >/etc/kenwerk/kenwerk.env <<ENV
KENWERK_ROLE=all
KENWERK_HTTP_ADDR=127.0.0.1:8080
KENWERK_PUBLIC_URL=$public_url
KENWERK_DATA_DIR=/var/lib/kenwerk
KENWERK_DATABASE_URL=postgres://kenwerk_app:$app@$database
KENWERK_MIGRATE_ON_START=false
ENV
chgrp kenwerk /etc/kenwerk/kenwerk.env
umask 077
cat >/etc/kenwerk/worker.env <<ENV
KENWERK_WORKER_PLATFORM=systemd
KENWERK_DATA_DIR=/var/lib/kenwerk
KENWERK_DATABASE_URL=postgres://kenwerk_app:$app@$database
KENWERK_MIGRATE_DATABASE_URL=postgres://kenwerk_owner:$owner@$database
KENWERK_BACKUP_DIR=/var/lib/kenwerk-backups
KENWERK_BACKUP_KEY_FILE=/etc/kenwerk-backup/backup.key
KENWERK_BACKUP_SECRETS_DIR=/etc/kenwerk
ENV
if [ ! -s /etc/kenwerk-backup/backup.key ]; then
  head -c 32 /dev/urandom | base64 >/etc/kenwerk-backup/backup.key
fi
chgrp kenwerk-worker /etc/kenwerk-backup/backup.key
chmod 0640 /etc/kenwerk-backup/backup.key

install -m 0644 "$here/systemd/kenwerk.service" /etc/systemd/system/kenwerk.service
install -m 0644 "$here/systemd/kenwerk-worker.service" /etc/systemd/system/kenwerk-worker.service
systemctl daemon-reload
# The worker migrates; the server waits on its page until then (spec 070), and then writes
# master.key, which the worker waits for before its first backup (spec 120).
systemctl enable --now kenwerk kenwerk-worker

echo "Kenwerk runs on 127.0.0.1:8080. Put a TLS reverse proxy in front of it."
echo "The backup key is /etc/kenwerk-backup/backup.key. Keep a copy in a password safe: without it no backup can be restored."
echo "Backups go to /var/lib/kenwerk-backups; copy them off this machine. Codes from the worker: journalctl -u kenwerk-worker"
echo "Create the first administrator:"
echo "  set -a; . /etc/kenwerk/kenwerk.env; set +a"
printf '%s\n' "  printf '%s\\n' 'a long password' | kenwerk user create-admin --email you@example.com --name You"
