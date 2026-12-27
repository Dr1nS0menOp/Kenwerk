#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Holds the behaviour of scripts/pull-images.sh, with a docker that only answers as told: which
# failures of a pull are tried again, how often and how long apart, and which images a file names.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/bin"

# The fake docker: "image inspect" succeeds for the images in the file "present"; "pull" takes
# the next line of the file "answers" as its error, and succeeds on "ok" or when none is left.
cat >"$work/bin/docker" <<'EOF'
#!/bin/sh
case "$1" in
  image) grep -qxF -- "$3" "$FAKE/present" ;;
  pull)
    echo "$3" >>"$FAKE/pulled"
    answer=$(head -n 1 "$FAKE/answers")
    sed -i 1d "$FAKE/answers"
    case "$answer" in
      '' | ok) exit 0 ;;
      *) echo "$answer" >&2; exit 1 ;;
    esac ;;
  *) echo "unexpected: docker $*" >&2; exit 9 ;;
esac
EOF
cat >"$work/bin/sleep" <<'EOF'
#!/bin/sh
echo "$1" >>"$FAKE/slept"
EOF
chmod +x "$work/bin/docker" "$work/bin/sleep"

failed=0
# pull <answers, one per line> <argument>...: one run, leaving status, out, pulled and slept.
pull() {
  export FAKE=$work
  : >"$work/pulled"
  : >"$work/slept"
  printf '%s\n' "$1" >"$work/answers"
  shift
  status=0
  PATH="$work/bin:$PATH" bash scripts/pull-images.sh "$@" >"$work/out" 2>&1 || status=$?
}
# expect <case> <status> <images pulled, in order> <pauses>
expect() {
  local got_pulled got_slept
  got_pulled=$(tr '\n' ' ' <"$work/pulled")
  got_slept=$(tr '\n' ' ' <"$work/slept")
  if [ "$status" != "$2" ] || [ "${got_pulled% }" != "$3" ] || [ "${got_slept% }" != "$4" ]; then
    echo "FAIL: $1: wanted status $2, pulls \"$3\", pauses \"$4\"; got $status, \"${got_pulled% }\", \"${got_slept% }\"" >&2
    cat "$work/out" >&2
    failed=1
  fi
}

: >"$work/present"
bad_gateway='Error response from daemon: received unexpected HTTP status: 502 Bad Gateway'

pull ok a:1
expect "a pull that works is made once" 0 "a:1" ""

pull "$bad_gateway"$'\nok' a:1
expect "a 502 is tried again" 0 "a:1 a:1" "10"

pull "$bad_gateway"$'\n'"$bad_gateway"$'\n'"$bad_gateway"$'\n'"$bad_gateway" a:1 b:1
expect "after four tries it fails, and nothing more is pulled" 1 "a:1 a:1 a:1 a:1" "10 30 90"

for error in \
  'unexpected status from HEAD request to https://registry-1.docker.io/v2/x/manifests/1: 503 Service Unavailable' \
  'received unexpected HTTP status: 500 Internal Server Error' \
  'received unexpected HTTP status: 504 Gateway Timeout' \
  'Get "https://registry-1.docker.io/v2/": net/http: TLS handshake timeout' \
  'Get "https://registry-1.docker.io/v2/": context deadline exceeded (Client.Timeout exceeded while awaiting headers)' \
  'read tcp 10.0.0.2:1->1.2.3.4:443: read: connection reset by peer' \
  'dial tcp 1.2.3.4:443: i/o timeout' \
  'dial tcp: lookup registry-1.docker.io: Temporary failure in name resolution' \
  'failed to copy: httpReadSeeker: failed open: unexpected EOF'; do
  pull "$error"$'\nok' a:1
  expect "tried again: $error" 0 "a:1 a:1" "10"
done

for error in \
  'Error response from daemon: manifest for a@sha256:5020000000000000 not found: manifest unknown: manifest unknown' \
  'failed to resolve reference "docker.io/library/a@sha256:503": not found' \
  'Error response from daemon: pull access denied for a, repository does not exist or may require docker login' \
  'filesystem layer verification failed for digest sha256:abc' \
  'toomanyrequests: You have reached your pull rate limit' \
  'write /var/lib/docker/tmp/x: no space left on device'; do
  pull "$error"$'\nok' a:1
  expect "fails at once: $error" 1 "a:1" ""
done

echo "a:1" >"$work/present"
pull ok a:1 b:1
expect "an image that is here is not pulled" 0 "b:1" ""
pull ok --fresh a:1
expect "--fresh pulls an image that is here" 0 "a:1" ""
: >"$work/present"

cat >"$work/Dockerfile" <<'EOF'
# FROM comment:1
FROM --platform=$BUILDPLATFORM node:26@sha256:aa AS web
FROM golang:1.27 AS build
FROM build AS test
FROM scratch
FROM distroless/static:nonroot@sha256:bb
EOF
pull ok --from "$work/Dockerfile"
expect "every base of a Dockerfile, and no stage" 0 "node:26@sha256:aa golang:1.27 distroless/static:nonroot@sha256:bb" ""

cat >"$work/compose.yaml" <<'EOF'
services:
  db:
    image: postgres:16@sha256:cc
  app:
    image: ${KENWERK_IMAGE:-kenwerk:local}
  scan:
    image: &clamav clamav/clamav:1.5@sha256:dd
  update:
    image: *clamav
  mail:
    image: axllent/mailpit:v1
EOF
pull ok --from "$work/compose.yaml"
expect "the pinned images of a Compose file" 0 "postgres:16@sha256:cc clamav/clamav:1.5@sha256:dd" ""

# shellcheck disable=SC2016 # the file holds the variable's name, as written
echo 'FROM $BASE' >"$work/Dockerfile"
pull ok --from "$work/Dockerfile"
expect "a base it cannot read is an error" 2 "" ""
echo 'RUN true' >"$work/Dockerfile"
pull ok --from "$work/Dockerfile"
expect "a file that names no image is an error" 2 "" ""
pull ok --from "$work/absent"
expect "a missing file is an error" 2 "" ""
pull ok
expect "no image at all is an error" 2 "" ""

[ "$failed" = 0 ] && echo "pull-images: as expected"
exit "$failed"
