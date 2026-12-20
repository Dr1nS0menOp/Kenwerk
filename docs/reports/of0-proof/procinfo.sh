#!/bin/bash
# Throwaway proof of wave OF0: users, capabilities, no-new-privs and seccomp of every process of a container.
#   procinfo.sh <container>
set -u
printf '%-8s %-8s %-18s %-18s %s %s\n' PID USER COMM CapEff NoNewPrivs Seccomp
for pid in $(docker top "$1" -eo pid | tail -n +2); do
  [ -r "/proc/$pid/status" ] || continue
  comm=$(cat "/proc/$pid/comm")
  user=$(awk '/^Uid:/ {print $2}' "/proc/$pid/status")
  eff=$(awk '/^CapEff:/ {print $2}' "/proc/$pid/status")
  nnp=$(awk '/^NoNewPrivs:/ {print $2}' "/proc/$pid/status")
  sec=$(awk '/^Seccomp:/ {print $2}' "/proc/$pid/status")
  printf '%-8s %-8s %-18s %-18s %s %s\n' "$pid" "$user" "$comm" "$eff" "$nnp" "$sec"
done
