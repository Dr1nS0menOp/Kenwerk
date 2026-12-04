#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
# The backup service of compose.yaml (spec 054): the steps of scripts/backup.sh, run from
# inside Compose on an interval, so an installation has backups without anyone remembering.
#   kenwerk-backup loop   back up every KENWERK_BACKUP_INTERVAL (the default)
#   kenwerk-backup once   make one backup and exit with its result
#   kenwerk-backup way-back
#                            after a restore from the console stopped halfway, restore the
#                            safety backup it made first (spec 059)
#   kenwerk-backup app-role  make the application role of the database address, or give it
#                            the password of that address, as the owner; for a managed
#                            database, where no script runs when it is created (spec 099)
# It reads the database as the owner, the data volume and ./secrets read-only, and the key
# from /key/backup.key. Backups go to /backups, encrypted with gpg as backup.sh does, so
# scripts/restore.sh restores them.
#
# Every round, at most a minute apart, it also does what the server no longer may (spec 070):
# it runs the migrations of a new release, signs the audit checkpoints with a key derived
# from the backup key, and writes the code that confirms a restore to this log.
#
# Every step checks its own result: these functions also run on the left of ||, where
# set -e does not apply.
set -uo pipefail
umask 077

target=/backups
key=/key/backup.key
# What this service holds to: how many backups it keeps at least, and how long it waits at
# most. It sits in the backup folder, which the server never reaches (spec 076).
held=$target/.kenwerk-held.json
# Where the two database addresses are: Compose mounts them here, and a cloud template may
# put them elsewhere through the variables the kenwerk binary reads as well.
owner_url_file=${KENWERK_MIGRATE_DATABASE_URL_FILE:-/run/secrets/migrate_database_url}
app_url_file=${KENWERK_DATABASE_URL_FILE:-/run/secrets/database_url}
# The master key is where the server reads it: the file KENWERK_MASTER_KEY_FILE names, as for
# the server, or master.key in the data folder. The keys of a replacement sit beside it.
master_key=${KENWERK_MASTER_KEY_FILE:-/data/master.key}
interval=${KENWERK_BACKUP_INTERVAL:-4h}
keep=${KENWERK_BACKUP_KEEP:-42}
export GNUPGHOME=/tmp/gnupg

log() { printf '%s backup: %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*"; }

# seconds_of turns 90, 30s, 15m, 4h or 1d into seconds; nothing for anything else.
seconds_of() {
  case "$1" in
    *[!0-9smhd]* | '' | [smhd]*) return 1 ;;
    *d) echo $((${1%d} * 86400)) ;;
    *h) echo $((${1%h} * 3600)) ;;
    *m) echo $((${1%m} * 60)) ;;
    *s) echo "${1%s}" ;;
    *) echo "$1" ;;
  esac
}

# setup_problem names what stops a backup before it starts; nothing when all is in place.
setup_problem() {
  if [ ! -s "$key" ]; then
    echo "no backup key in the key folder: run sh scripts/setup-secrets.sh (docs/operations/backup-restore.md)"
  elif [ "$(stat -c %d:%i /key)" = "$(stat -c %d:%i "$target")" ]; then
    echo "the key folder is the backup folder: the key may not sit with the backups it opens"
  else
    case "$keep" in
      '' | *[!0-9]* | 0) echo "KENWERK_BACKUP_KEEP must be a whole number above 0, not $keep" ;;
    esac
  fi
}

# tend does, every round, what only this service may do since spec 070: the migrations of a
# new release, as the owner of the tables, and a checkpoint of the audit chain with the key
# derived from the backup key. A failure is logged and tried again the next round; backups go
# on meanwhile, because a backup may be what an upgrade waits for.
tend() {
  if ! kenwerk worker migrate; then
    log "the migrations did not run; the server shows why on its page. Trying again within a minute"
  fi
  if [ -s "$key" ] && schema_ready; then
    kenwerk worker checkpoint --key "$key" || log "no audit checkpoint was signed this round"
  fi
}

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

# schema_ready is whether Kenwerk has made its tables, so a backup can be noted.
schema_ready() {
  [ "$(as_owner psql -tAc "SELECT to_regclass('audit_events') IS NOT NULL" 2>/dev/null)" = t ]
}

encrypt_to() {
  gpg --batch --yes --quiet --no-symkey-cache --pinentry-mode loopback --passphrase-file "$key" \
    --symmetric --cipher-algo AES256 --s2k-digest-algo SHA512 --compress-algo none --output "$1"
}

# backup_once makes one backup. It sets name, started and step, so the caller can tell the
# console which backup it was and, on failure, which step failed; the step names no path,
# address or key.
backup_once() {
  local problem stamp work dir extra
  started=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  step="checking the key and folders"
  problem=$(setup_problem)
  if [ -n "$problem" ]; then
    log "no backup made: $problem"
    step="$problem"
    return 1
  fi
  mkdir -p "$GNUPGHOME" || return 1
  stamp=$(date -u +%Y%m%dT%H%M%SZ)
  name=kenwerk-$stamp
  # A backup is written under a name no restore picks, and renamed once every part is in.
  step="clearing an unfinished backup"
  rm -rf -- "$target"/.partial-kenwerk-* || return 1
  work=$target/.partial-kenwerk-$stamp
  dir=$target/$name
  step="making the backup folder"
  mkdir "$work" || return 1
  # The database first: a file that appears after the dump is harmless, but a page that
  # points at a file the backup lacks is not.
  step="dumping the database"
  # The schema ops steers a restore and is never restored, so a backup holds its tables
  # without their rows (spec 059).
  as_owner pg_dump -Fc --exclude-table-data='ops.*' |
    encrypt_to "$work/database.dump.gpg" || return 1
  step="packing the stored files"
  # The keys stay out of the files, also when the master key has another name inside the data
  # folder: they go apart below.
  local in_data=./master.key
  case "$master_key" in /data/*) in_data=./${master_key#/data/} ;; esac
  tar -C /data -czf - --exclude=./master.key --exclude=./master.key.next --exclude=./master.key.previous \
    --exclude="$in_data" --exclude="$in_data.next" --exclude="$in_data.previous" \
    --exclude=./nats . | encrypt_to "$work/files.tar.gz.gpg" || return 1
  step="encrypting the master key"
  encrypt_to "$work/master.key.gpg" <"$master_key" || return 1
  for extra in next previous; do
    if [ -f "$master_key.$extra" ]; then
      encrypt_to "$work/master.key.$extra.gpg" <"$master_key.$extra" || return 1
    fi
  done
  step="packing the secrets"
  tar -C /secrets -cf - . | encrypt_to "$work/secrets.tar.gpg" || return 1
  step="writing the checksums"
  (cd "$work" && sha256sum -- * >SHA256SUMS) || return 1
  # The operator who owns the backup folder restores from it with scripts/restore.sh.
  step="handing the backup to the owner of the folder"
  chown -R "$(stat -c %u:%g "$target")" "$work" || return 1
  mv "$work" "$dir" || return 1
  step="noting the backup for the checks before an upgrade"
  if ! kenwerk backup note >/dev/null; then
    log "the backup in $dir is complete, but noting it in Kenwerk failed: an upgrade that asks for a recent backup will refuse"
    return 1
  fi
  log "backup written to $dir and noted"
  # A restore keeps every backup until it is done: the one it restores may be the oldest.
  [ "${restoring:-}" = 1 ] || prune
}

# key_fingerprint is the start of a SHA-256 of the key, which shows the console that a key
# is there, and when it changed, without saying anything about it.
key_fingerprint() {
  [ -s "$key" ] || return 0
  sha256sum <"$key" | cut -c1-16
}

# report tells the console how the backup went (spec 058). A console that cannot be
# reached must not stop backups, so a failed report is only logged.
report() {
  local reason=$1 size
  if [ "$2" = ok ]; then
    size=$(du -sb "$target/$name" | cut -f1)
    kenwerk backup report --name "$name" --reason "$reason" --started "$started" --size "${size:-0}" >/dev/null ||
      log "the console could not be told about $name"
  else
    # A failure before a name was chosen still reports, under the time it started.
    [ -n "${name:-}" ] || name=kenwerk-$(date -u -d "$started" +%Y%m%dT%H%M%SZ)
    kenwerk backup report --name "$name" --reason "$reason" --started "$started" --failed "failed while $step" >/dev/null ||
      log "the console could not be told that a backup failed"
  fi
}

# attempt makes one backup for reason and tells the console.
attempt() {
  name=
  if backup_once; then
    report "$1" ok
  else
    log "the backup failed while $step"
    report "$1" failed
    return 1
  fi
}

# restore carries out a restore the console asked for (spec 059): kenwerk checks the
# backup and stops every node, this script makes the safety backup, and kenwerk restores
# and checks. Each step writes down where it is, so the console and the waiting page say it.
restore() {
  local id=$1 chosen=$2
  log "restoring $chosen over the installation, as the console asked"
  if ! kenwerk backup restore-prepare --request "$id" --dir "$target" --key "$key"; then
    log "the restore of $chosen did not begin; nothing was changed"
    return 1
  fi
  restoring=1
  if ! attempt request; then
    restoring=
    kenwerk backup restore-abort --request "$id" --step "$step" --dir "$target" --key "$key" ||
      log "could not tell the console that the restore ended"
    return 1
  fi
  restoring=
  if ! kenwerk backup restore-run --request "$id" --safety "$name" --dir "$target" --key "$key"; then
    log "the restore stopped; every node waits. The way back: docker compose run --rm backup way-back"
    return 1
  fi
  log "restored $chosen; the safety backup is $name"
}

# prune keeps the newest $keep backups, and never fewer than this service holds to: fewer
# take effect only once the code from this log was entered in the console (spec 076). When
# that cannot be read, nothing is removed.
prune() {
  local old floor kept=$keep
  if ! floor=$(kenwerk backup held --held "$held"); then
    log "no old backup was removed: what this service holds to could not be read from $held"
    return 0
  fi
  case "$floor" in
    '' | *[!0-9]*)
      log "no old backup was removed: $held gave no number"
      return 0
      ;;
  esac
  [ "$kept" -ge "$floor" ] || kept=$floor
  find "$target" -mindepth 1 -maxdepth 1 -type d -name 'kenwerk-*' | sort | head -n -"$kept" |
    while IFS= read -r old; do
      rm -rf -- "$old" && log "removed the old backup $old"
    done
}

# due_in is how many seconds remain before the next backup is due.
due_in() {
  local newest age
  newest=$(find "$target" -mindepth 1 -maxdepth 1 -type d -name 'kenwerk-*' | sort | tail -n 1)
  [ -n "$newest" ] || { echo 0; return; }
  age=$(($(date +%s) - $(stat -c %Y "$newest")))
  echo $((age >= every ? 0 : every - age))
}

case "${1:-loop}" in
  once)
    attempt manual
    ;;
  way-back)
    kenwerk backup restore-way-back --dir "$target" --key "$key"
    ;;
  app-role)
    app_role
    ;;
  loop)
    if ! every=$(seconds_of "$interval"); then
      log "KENWERK_BACKUP_INTERVAL must look like 4h, 30m or 1d, not $interval"
      exit 2
    fi
    log "backing up every $interval unless the console chose otherwise, keeping the newest $keep"
    retry_at=0
    while true; do
      tend
      if ! schema_ready; then
        log "waiting for the tables of Kenwerk before the first backup"
        sleep 60
        continue
      fi
      # The console decides when (its schedule, or "back up now") and how many to keep.
      # A release from before spec 058 has no answer; then the folder decides, as before.
      if answer=$(kenwerk backup next --default-interval "${every}s" --default-keep "$keep" \
        --key-fingerprint "$(key_fingerprint)" --key "$key" --held "$held" 2>/dev/null); then
        read -r what value keep_now minutes <<<"$answer"
        case "$what" in
          say)
            # The code that confirms keeping fewer backups or backing up less often, typed
            # into the console by someone who can read this log (spec 076).
            log "${answer#say }"
            ;;
          restore)
            # value is the restore, keep_now the backup it restores.
            restore "$value" "$keep_now" || true
            ;;
          code)
            # The restore of value waits for this code, typed into the console by someone who
            # can read this log; the server never holds what makes it (spec 070).
            log "To restore $value, enter this confirmation code in the console: $keep_now (valid $minutes minutes)"
            ;;
          now)
            keep=$keep_now
            # This loop records a failed backup and tries again on schedule: the console
            # shows it, mails the administrators, and the health page warns.
            attempt "$value" || true
            ;;
          *)
            keep=$keep_now
            sleep "$value"
            ;;
        esac
        continue
      fi
      # Rounds stay a minute apart here too, so migrations and checkpoints do not wait for
      # the next backup; a failed backup is tried again after the interval.
      wait=$(due_in)
      now=$(date +%s)
      if [ "$now" -lt "$retry_at" ]; then
        wait=$((retry_at - now))
      fi
      if [ "$wait" -gt 0 ]; then
        sleep "$((wait < 60 ? wait : 60))"
        continue
      fi
      if ! attempt schedule; then
        log "the next try is in $interval"
        retry_at=$(($(date +%s) + every))
      fi
    done
    ;;
  *)
    echo "usage: kenwerk-backup [loop|once|way-back|app-role]" >&2
    exit 2
    ;;
esac
