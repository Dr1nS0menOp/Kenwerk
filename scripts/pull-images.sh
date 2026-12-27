#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Pulls images before something starts a container from them, so that a registry that is down
# for a moment does not end a run of CI. Up to four tries, 10, 30 and 90 seconds apart, and only
# when the network or the registry failed (a 5xx answer). Every other failure, such as a digest
# the registry does not have, fails at once. scripts/pull-images-test.sh holds this.
#
#   scripts/pull-images.sh [--fresh] [--from FILE]... [IMAGE]...
#
# --from takes the images a file names: every base of a Dockerfile, and every image of a Compose
# file that is pinned by digest, so that no pin is written twice. An image that is already here is
# not pulled, so this also works without a network; --fresh pulls it all the same.
set -euo pipefail

tries=4
first_pause=10
# What the network and a registry say when trying again can help. A digest that is wrong, an
# image that does not exist, a refused login or a rate limit matches none of these.
transient='(HTTP status:?|: ) ?5[0-9][0-9] (Internal Server Error|Bad Gateway|Service Unavailable|Gateway Time-?out)'
transient+='|TLS handshake timeout|i/o timeout|Client\.Timeout|context deadline exceeded'
transient+='|connection reset|connection refused|unexpected EOF|: EOF$|network is unreachable'
transient+='|no such host|Temporary failure in name resolution|server misbehaving'

# images_of prints the images a Dockerfile or a Compose file names, one per line.
images_of() {
  awk '
    $1 == "FROM" {
      i = 2
      while ($i ~ /^--/) i++
      if ($i ~ /\$/) { print "cannot read the image of: " $0 >"/dev/stderr"; unread = 1; exit }
      if ($i != "scratch" && !($i in stage)) print $i
      if (toupper($(i + 1)) == "AS") stage[$(i + 2)] = 1
    }
    $1 == "image:" && $NF ~ /@sha256:/ && $NF !~ /\$/ { print $NF }
    END { if (unread) exit 1 }
  ' "$1"
}

pull() {
  local image=$1 pause=$first_pause try output
  for ((try = 1; try <= tries; try++)); do
    output=$(docker pull --quiet "$image" 2>&1) && return 0
    printf '%s\n' "$output" >&2
    grep -qE -- "$transient" <<<"$output" || break
    [ "$try" -lt "$tries" ] || break
    echo "pull of $image failed, try $try of $tries; again in $pause s" >&2
    sleep "$pause"
    pause=$((pause * 3))
  done
  echo "::error title=image pull::could not pull $image"
  return 1
}

fresh=0
images=()
while [ "$#" -gt 0 ]; do
  case "$1" in
    --fresh) fresh=1 ;;
    --from)
      found=$(images_of "${2:?--from needs a file}") || exit 2
      [ -n "$found" ] || { echo "$2 names no image" >&2; exit 2; }
      mapfile -t -O "${#images[@]}" images <<<"$found"
      shift
      ;;
    -*) echo "usage: pull-images.sh [--fresh] [--from FILE]... [IMAGE]..." >&2; exit 2 ;;
    *) images+=("$1") ;;
  esac
  shift
done
[ "${#images[@]}" -gt 0 ] || { echo "usage: pull-images.sh [--fresh] [--from FILE]... [IMAGE]..." >&2; exit 2; }

for image in "${images[@]}"; do
  if [ "$fresh" = 0 ] && docker image inspect "$image" >/dev/null 2>&1; then continue; fi
  pull "$image" || exit 1
done
