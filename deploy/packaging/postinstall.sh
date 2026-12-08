#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# After the .deb or .rpm installs or upgrades Kenwerk (spec 057). Debian passes
# "configure"; RPM passes 1 on an install and 2 on an upgrade.
set -e

# Debian has /usr/sbin/nologin, a minimal Fedora only /sbin/nologin or neither.
shell=$(command -v nologin 2>/dev/null || true)
[ -n "$shell" ] || for shell in /usr/sbin/nologin /sbin/nologin /bin/false; do [ -x "$shell" ] && break; done

# system_user makes a system user with a group of the same name, once.
system_user() {
  getent group "$1" >/dev/null 2>&1 || groupadd --system "$1"
  getent passwd "$1" >/dev/null 2>&1 ||
    useradd --system --gid "$1" --home-dir "$2" --no-create-home --shell "$shell" --comment "$3" "$1"
}
system_user kenwerk /var/lib/kenwerk "Kenwerk wiki"
# The worker's own user owns the backups and holds what the server may not (spec 120).
system_user kenwerk-worker /var/lib/kenwerk-backups "Kenwerk worker"

# The data folder holds master.key: only the service may read it.
install -d -m 0700 -o kenwerk -g kenwerk /var/lib/kenwerk
install -d -m 0750 -o root -g kenwerk /etc/kenwerk
install -d -m 0700 -o kenwerk-worker -g kenwerk-worker /var/lib/kenwerk-backups
# The backup key lives here, apart from /etc/kenwerk, which every backup holds.
install -d -m 0750 -o root -g kenwerk-worker /etc/kenwerk-backup

if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload
  # An upgrade restarts a service that runs, as Debian packages do; the checks before an
  # upgrade then decide whether it may migrate (spec 054). A first install never starts it:
  # there is no database address yet. The worker is never turned on here: an installation of
  # the layout before keeps its server, which migrates, until the operator moves (spec 120).
  systemctl try-restart kenwerk.service
  systemctl try-restart kenwerk-worker.service
fi

if [ ! -e /etc/kenwerk/kenwerk.env ] && [ ! -e /etc/kenwerk/kenwerk.yaml ]; then
  cat <<'NEXT'
Kenwerk is installed but not started: it needs a database and a public address first.
See "Packages" in docs/operations/install.md, or /usr/share/doc/kenwerk/, then:
  systemctl enable --now kenwerk kenwerk-worker
NEXT
elif [ ! -e /etc/kenwerk/worker.env ]; then
  cat <<'NEXT'
This installation has no worker yet: the server still holds the owner of the tables, and no
backup is made. Move to the server and the worker as "Moving to the worker" in
docs/operations/upgrade.md says.
NEXT
fi
exit 0
