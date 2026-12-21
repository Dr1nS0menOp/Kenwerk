#!/bin/bash
# Throwaway proof of wave WB0: start both editors and run every test in order. The results are
# the JSON files (and a few pictures) in $OUT_DIR, /tmp/wb0-out by default. Run down.sh afterwards.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
. "$here/pw.sh"
bash "$here/up.sh" policy
bash "$here/up.sh" bare
pw_install
for test in t1-explore t3-network t4-look t5-handdrawn t6-autosave t7-readonly t7b-keepview \
  t8-export t9-images t10-messages t11-board t12-menus t13-load-size t14-keyboard t15-configure; do
  echo "== $test"
  pw "$test.mjs"
done
