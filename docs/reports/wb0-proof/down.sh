#!/bin/bash
# Throwaway proof of wave WB0: remove the containers and the network of a run. The scratch folders
# hold files made by root inside the Playwright container, so they are removed from there.
set -u
docker rm -f -v wb0-drawio-policy wb0-drawio-bare >/dev/null 2>&1
docker network rm wb0-net >/dev/null 2>&1
for dir in "${PW_DIR:-/tmp/wb0-pw}" "${OUT_DIR:-/tmp/wb0-out}"; do
  [ -d "$dir" ] && docker run --rm -v "$dir:/clean" alpine:3.22 sh -c 'rm -rf /clean/* /clean/.[!.]*' 2>/dev/null
  rmdir "$dir" 2>/dev/null
done
exit 0
