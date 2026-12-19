#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Makes sure the pinned k6 is in bin/load-tools, where scripts/load/smoke.sh keeps it, and prints the
# path of the program. k6 is a test tool, not a dependency (docs/dependencies.md).
#   K6=$(bash scripts/browser-work/k6.sh)
set -euo pipefail
here=$(cd "$(dirname "$0")/../.." && pwd)

# Kept equal to the pin in scripts/load/smoke.sh: the same release archive, checked by its sha256.
K6_VERSION=v2.4.0
K6_SHA256=5a5ecf23529ccf93135bc7e5b0c1cd5126ecf5f2672e22eed1556a0ab74abb87
tools=$here/bin/load-tools
archive=$tools/k6-$K6_VERSION.tar.gz

mkdir -p "$tools"
if [ ! -s "$archive" ]; then
  curl -fsSL --retry 3 -o "$archive.part" \
    "https://github.com/grafana/k6/releases/download/$K6_VERSION/k6-$K6_VERSION-linux-amd64.tar.gz"
  mv "$archive.part" "$archive"
fi
if ! echo "$K6_SHA256  $archive" | sha256sum -c --quiet - >&2; then
  rm -f "$archive"
  echo "k6 $K6_VERSION does not have the pinned sha256: refused" >&2
  exit 1
fi
tar -xzf "$archive" -C "$tools" --strip-components=1 "k6-$K6_VERSION-linux-amd64/k6"
echo "$tools/k6"
