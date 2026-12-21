#!/bin/bash
# Throwaway proof of wave WB0: source this. It gives
#   pw_install      the Playwright module, once, in $PW_DIR
#   pw <script> [-e VAR=value]...   runs one script of tests/ in the Playwright image, on the
#                                   internal network wb0-net only, so the browser reaches the two
#                                   draw.io containers and nothing else
# The scripts get the repository's frame-messages.ts read-only, so the host page of the proof
# uses the very code that Kenwerk's page uses to check messages.
# REPO_DIR is the repository root (default: three folders above this file); OUT_DIR is where the
# scripts write their results (JSON and a few pictures).
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PW_IMAGE=mcr.microsoft.com/playwright:v1.64.1-noble
PW_DIR=${PW_DIR:-/tmp/wb0-pw}
OUT_DIR=${OUT_DIR:-/tmp/wb0-out}
PROOF_DIR=${PROOF_DIR:-$here}
REPO_DIR=${REPO_DIR:-$(cd "$here/../../.." && pwd)}

pw_install() {
  if [ ! -d "$PW_DIR/node_modules/playwright" ]; then
    mkdir -p "$PW_DIR"
    docker run --rm -e HOME=/tmp -v "$PW_DIR:/pw" -w /pw "$PW_IMAGE" \
      sh -c 'npm init -y >/dev/null 2>&1; npm i --no-audit --no-fund playwright@1.64.1 2>&1 | tail -2'
  fi
}

pw() {
  local script=$1
  shift
  mkdir -p "$OUT_DIR"
  docker run --rm --network wb0-net --ipc=host -e HOME=/tmp -e NODE_NO_WARNINGS=1 "$@" \
    -v "$PW_DIR/node_modules:/proof/node_modules:ro" \
    -v "$PROOF_DIR/tests:/proof/tests:ro" \
    -v "$REPO_DIR/web/src/components/frame-messages.ts:/proof/frame-messages.ts:ro" \
    -v "$OUT_DIR:/out" -w /proof/tests "$PW_IMAGE" node "$script"
}
