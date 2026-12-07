#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
# The backup service of compose.yaml (spec 054), which is the worker of Kenwerk (specs 075 and
# 118). The worker itself is `kenwerk worker run`; this script only keeps the commands an
# operator and the cloud templates already call:
#   kenwerk-backup loop      run the worker (the default): every round, at most a minute apart,
#                            it migrates, signs the audit checkpoints, reports to the console, and
#                            backs up, restores or writes a confirmation code as the console asks
#   kenwerk-backup once      make one backup and exit with its result
#   kenwerk-backup way-back  after a restore from the console stopped halfway, restore the
#                            safety backup it made first (spec 059)
#   kenwerk-backup app-role  make the application role of the database address, or give it
#                            the password of that address, as the owner; for a managed
#                            database, where no script runs when it is created (spec 099)
# The worker reads the database as the owner, the data volume and ./secrets read-only, and the
# key from /key/backup.key. Backups go to /backups, encrypted with gpg as scripts/backup.sh
# does, so scripts/restore.sh restores them.
#
# Every step checks its own result: these functions also run on the left of ||, where set -e
# does not apply.
set -uo pipefail
umask 077

target=${KENWERK_BACKUP_DIR:-/backups}
key=${KENWERK_BACKUP_KEY_FILE:-/key/backup.key}
# Where the two database addresses are: Compose mounts them here, and a cloud template may
# put them elsewhere through the variables the kenwerk binary reads as well.
owner_url_file=${KENWERK_MIGRATE_DATABASE_URL_FILE:-/run/secrets/migrate_database_url}
app_url_file=${KENWERK_DATABASE_URL_FILE:-/run/secrets/database_url}

log() { printf '%s backup: %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*"; }

# as_owner runs a PostgreSQL client as the owner of the tables. The address goes on the
# command line without its password, which goes through PGPASSWORD instead: every process
# of the container can read a command line, but only the process itself and root read its
# environment (spec 072). A key=value address is passed whole.
as_owner() {
  local url rest auth pass
  url=$(cat "$owner_url_file") || return 1
  rest=${url#*://}
  auth=${rest%@*}
  case "$url" in
    postgres://*:*@* | postgresql://*:*@*)
      if [ "$auth" != "$rest" ] && [ "${auth#*:}" != "$auth" ]; then
        pass=${auth#*:}
        # The address percent-encodes the password; PGPASSWORD holds it as it is.
        pass=${pass//\\/\\\\}
        PGPASSWORD=$(printf '%b' "${pass//%/\\x}") "$@" --dbname="${url%%://*}://${auth%%:*}@${rest##*@}"
        return
      fi
      ;;
  esac
  "$@" --dbname="$url"
}

# url_decode undoes the percent-encoding of one part of an address.
url_decode() {
  local s=${1//\\/\\\\}
  printf '%b' "${s//%/\\x}"
}

# app_role makes the role of the application's address, as the owner of the tables, or sets
# its password to the one in that address, and lets it connect and see the schema: what
# deploy/postgres-init.sh does when Compose creates the database. A managed database runs no
# such script, so a cloud template runs this before the server starts (spec 099). The tables
# themselves are granted by Kenwerk after each migration. Running it twice changes nothing.
#
# It refuses a role that is the owner, or that could undo the protection of the audit log:
# the reason the application has a role of its own.
app_role() {
  local url rest auth role pass owner_url owner strong
  url=$(cat "$app_url_file") || return 1
  owner_url=$(cat "$owner_url_file") || return 1
  case "$url" in
    postgres://*:*@* | postgresql://*:*@*) ;;
    *)
      log "the application's database address must be postgres://role:password@host/database"
      return 1
      ;;
  esac
  rest=${url#*://}
  auth=${rest%@*}
  role=$(url_decode "${auth%%:*}")
  pass=$(url_decode "${auth#*:}")
  rest=${owner_url#*://}
  owner=$(url_decode "${rest%%[:@]*}")
  if [ -z "$role" ] || [ -z "$pass" ]; then
    log "the application's database address has no role or no password"
    return 1
  fi
  if [ "$role" = "$owner" ]; then
    log "the application role may not be the owner of the tables: give it a role of its own"
    return 1
  fi
  # The name and the password reach psql through its environment, never its command line,
  # and psql quotes each as an identifier or a literal (spec 072).
  if ! KENWERK_APP_ROLE=$role KENWERK_APP_PASSWORD=$pass as_owner psql -X -q -v ON_ERROR_STOP=1 <<'SQL'; then
\getenv app_role KENWERK_APP_ROLE
\getenv app_password KENWERK_APP_PASSWORD
SELECT format('CREATE ROLE %I LOGIN', :'app_role')
  WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'app_role') \gexec
ALTER ROLE :"app_role" WITH LOGIN PASSWORD :'app_password';
SELECT format('GRANT CONNECT ON DATABASE %I TO %I', current_database(), :'app_role') \gexec
GRANT USAGE ON SCHEMA public TO :"app_role";
SQL
    log "the application role could not be made or given its password"
    return 1
  fi
  strong=$(KENWERK_APP_ROLE=$role as_owner psql -X -tA -v ON_ERROR_STOP=1 <<'SQL'
\getenv app_role KENWERK_APP_ROLE
SELECT rolsuper OR rolcreaterole OR rolbypassrls OR pg_has_role(:'app_role', current_user, 'USAGE')
  FROM pg_roles WHERE rolname = :'app_role';
SQL
  ) || { log "could not check the rights of the application role"; return 1; }
  if [ "$strong" != f ]; then
    log "the application role is a superuser, may create roles, bypasses row security or holds the owner's rights: give it a plain role"
    return 1
  fi
  log "the application role is ready"
}

case "${1:-loop}" in
  loop)
    # The worker in Go (spec 118): a compose.yaml from before this release, which still runs
    # loop, gets it as well.
    exec kenwerk worker run
    ;;
  once)
    exec kenwerk worker once
    ;;
  way-back)
    kenwerk backup restore-way-back --dir "$target" --key "$key"
    ;;
  app-role)
    app_role
    ;;
  *)
    echo "usage: kenwerk-backup [loop|once|way-back|app-role]" >&2
    exit 2
    ;;
esac
