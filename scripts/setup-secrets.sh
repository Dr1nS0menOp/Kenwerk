#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# Creates the secret files compose.yaml needs. It never overwrites existing ones.
set -eu
cd "$(dirname "$0")/.."
umask 077
mkdir -p secrets
# Only this user may open the folder, also when it was made before with another mode: the
# files below must stay readable to the users inside the containers, which Compose hands
# them to as they are, so the folder is what keeps every other user of this machine out.
chmod 700 secrets

new_password() { od -An -tx1 -N24 /dev/urandom | tr -d ' \n'; }

[ -f secrets/db_owner_password.txt ] || new_password >secrets/db_owner_password.txt
[ -f secrets/db_app_password.txt ] || new_password >secrets/db_app_password.txt
owner=$(cat secrets/db_owner_password.txt)
app=$(cat secrets/db_app_password.txt)
[ -f secrets/migrate_database_url.txt ] ||
  printf 'postgres://kenwerk_owner:%s@postgres:5432/kenwerk?sslmode=disable' "$owner" >secrets/migrate_database_url.txt
[ -f secrets/database_url.txt ] ||
  printf 'postgres://kenwerk_app:%s@postgres:5432/kenwerk?sslmode=disable' "$app" >secrets/database_url.txt
# The containers read these as users of their own (PostgreSQL and the server), and Compose
# mounts each file with the owner and mode it has here, so the files themselves stay
# readable; the folder above keeps them from the other users of this machine.
chmod 644 secrets/*.txt
echo "secrets are in ./secrets. Keep this folder out of git and back it up."

# The key of the backup service (spec 054). It stays out of ./secrets, which every backup
# holds: a backup must never carry the key that opens it. The service gives every backup
# to the owner of ./backups, so this user can restore it.
mkdir -p backup-key backups
if [ ! -s backup-key/backup.key ]; then
  head -c 32 /dev/urandom | base64 >backup-key/backup.key
  echo "the backup key is backup-key/backup.key. Keep a copy in a password safe: without it no backup can be restored."
fi
