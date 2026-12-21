#!/bin/bash
# Throwaway proof of wave OF0: remove the containers and networks of one engine (or both).
set -u
for s in ${*:-col eo}; do
  docker rm -f -v "of0-engine-$s" "of0-stub-$s" >/dev/null 2>&1
  docker network rm "of0-$s" >/dev/null 2>&1
done
docker network rm of0-front >/dev/null 2>&1
exit 0
