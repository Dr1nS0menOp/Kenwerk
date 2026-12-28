#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Holds the behaviour of scripts/point-main.sh, with a gh and a docker that only answer as told:
# the tag main moves for the newest commit of main alone, and only when all images are there.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/bin"

# The fake gh prints the file "newest" as the newest commit of main, and fails without one.
cat >"$work/bin/gh" <<'EOF'
#!/bin/sh
cat "$FAKE/newest"
EOF
# The fake docker: "inspect" fails for the image in the file "missing"; "create" writes down what
# it moved, and fails as often as the file "failures" has lines, and always for the tag in "refused".
cat >"$work/bin/docker" <<'EOF'
#!/bin/sh
case "$3" in
  inspect) ! grep -qxF -- "$4" "$FAKE/missing" ;;
  create)
    if [ -s "$FAKE/failures" ]; then sed -i 1d "$FAKE/failures"; exit 1; fi
    if grep -qxF -- "$5" "$FAKE/refused"; then exit 1; fi
    echo "$5 <- $6" >>"$FAKE/moved" ;;
  *) echo "unexpected: docker $*" >&2; exit 9 ;;
esac
EOF
printf '#!/bin/sh\n' >"$work/bin/sleep"
chmod +x "$work/bin/gh" "$work/bin/docker" "$work/bin/sleep"

mine=1111111122222222333333334444444455555555
other=9999999922222222333333334444444455555555
registry=ghcr.io/owner
all="$registry/kenwerk-backup:main <- $registry/kenwerk-backup:main-11111111
$registry/kenwerk-collab:main <- $registry/kenwerk-collab:main-11111111
$registry/kenwerk:main <- $registry/kenwerk:main-11111111"

failed=0
# expect <case> <status> <tags moved>: one run on the files prepared before it, then clean files.
expect() {
  local status=0
  : >"$work/moved"
  FAKE=$work PATH="$work/bin:$PATH" GITHUB_REPOSITORY=Owner/Kenwerk GITHUB_SHA=$mine \
    bash scripts/point-main.sh "$registry" >"$work/out" 2>&1 || status=$?
  if [ "$status" != "$2" ] || [ "$(cat "$work/moved")" != "$3" ]; then
    printf 'FAIL: %s: wanted status %s and "%s"; got %s and "%s"\n' "$1" "$2" "$3" "$status" "$(cat "$work/moved")" >&2
    cat "$work/out" >&2
    failed=1
  fi
  prepare
}
prepare() {
  echo "$mine" >"$work/newest"
  : >"$work/missing"
  : >"$work/failures"
  : >"$work/refused"
}
prepare

rm "$work/newest"
expect "the newest commit cannot be asked" 1 ""
echo '{"message":"Not Found"}' >"$work/newest"
expect "the answer is no commit" 1 ""
echo "$registry/kenwerk:main-11111111" >"$work/missing"
expect "one image is not there, so none moves" 1 ""
printf 'x\nx\nx\nx\nx\n' >"$work/failures"
expect "the registry keeps refusing" 1 ""
echo "$registry/kenwerk-collab:main" >"$work/refused"
expect "the registry refuses halfway, so the run fails and the server stays" 1 \
  "$registry/kenwerk-backup:main <- $registry/kenwerk-backup:main-11111111"
printf 'x\nx\n' >"$work/failures"
expect "the registry refuses twice" 0 "$all"
echo "$other" >"$work/newest"
expect "main has a newer commit" 0 ""
expect "the newest commit" 0 "$all"

[ "$failed" = 0 ] && echo "point-main: every case holds"
exit "$failed"
