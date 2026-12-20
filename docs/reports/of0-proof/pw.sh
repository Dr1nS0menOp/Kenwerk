#!/bin/bash
# Throwaway proof of wave OF0: source this on the build VM. It gives `pw <script> [-e VAR=value]...`,
# which runs one browser script in the Playwright image on the front network only, so the browser
# can reach the stand-in host and nothing else.
R=/srv/work/kenwerk-wave-of0

pw_install() {
  if [ ! -d "$R/pw/node_modules/playwright" ]; then
    mkdir -p "$R/pw"
    docker run --rm --user 1000:1000 -e HOME=/tmp -v "$R/pw:/pw" -w /pw mcr.microsoft.com/playwright:v1.64.1-noble \
      sh -c 'npm init -y >/dev/null 2>&1; npm i --no-audit --no-fund playwright@1.64.1 2>&1 | tail -2'
  fi
}

pw() {
  local s=$1
  shift
  mkdir -p "$R/pw/tests"
  cp "$R"/proof/tests/*.mjs "$R/pw/tests/"
  docker run --rm --network of0-front --ipc=host --user 1000:1000 -e HOME=/tmp "$@" \
    -v "$R/pw:/pw:ro" -v "$R/out:/out" -w /pw/tests \
    mcr.microsoft.com/playwright:v1.64.1-noble node "$s"
}

fe() { docker run --rm --network of0-front alpine:3.22 wget -qO- "$@"; }

wait_ready() {
  for _ in $(seq 1 60); do
    fe http://kenwerk:8080/api/discovery >/dev/null 2>&1 && return 0
    sleep 2
  done
  return 1
}

fresh_logs() {
  rm -rf "$R/out/saves" "$R/out/shots"
  : > "$R/out/stub.log"
}
