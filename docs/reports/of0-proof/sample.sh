#!/bin/bash
# Throwaway proof of wave OF0: sample the cgroup of one container every 2 seconds until the stop
# file appears. Columns: epoch, memory.current (bytes), pids.current, cpu usage (microseconds).
#   sample.sh <container> <outfile> <stopfile>
set -u
id=$(docker inspect -f '{{.Id}}' "$1")
cg=""
for c in "/sys/fs/cgroup/system.slice/docker-$id.scope" "/sys/fs/cgroup/docker/$id"; do
  [ -d "$c" ] && cg=$c && break
done
[ -n "$cg" ] || { echo "no cgroup for $1" >&2; exit 1; }
: > "$2"
while [ ! -e "$3" ]; do
  usec=$(awk '/^usage_usec/ {print $2}' "$cg/cpu.stat")
  echo "$(date +%s) $(cat "$cg/memory.current") $(cat "$cg/pids.current") $usec" >> "$2"
  sleep 2
done
echo "peak $(cat "$cg/memory.peak" 2>/dev/null || echo na)" >> "$2"
