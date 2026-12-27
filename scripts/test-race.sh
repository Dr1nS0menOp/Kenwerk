#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Every Go test under the race detector, as "make test-race" runs them. internal/app holds most
# of the tests, and one process runs them one after another, so its tests are dealt over
# TEST_SHARDS processes (default 4) that run beside the other packages. Each test the package
# lists runs exactly once, in one shard; the shards together are checked against that list.
# Every test creates its own database, so the processes share nothing but the server.
#
# TEST_JOB=k/n runs one of n parts, so that CI can give each its own runner: part 1 is every
# package but internal/app, parts 2 to n deal the tests of internal/app, TEST_SHARDS processes
# each. The n parts together run exactly what a run without TEST_JOB runs.
set -eu
shards=${TEST_SHARDS:-4}
case "$shards" in
  '' | *[!0-9]* | 0) echo "TEST_SHARDS must be a whole number above zero, not $shards" >&2; exit 2 ;;
esac
job=1 jobs=1
if [ -n "${TEST_JOB:-}" ]; then
  job=${TEST_JOB%%/*} jobs=${TEST_JOB#*/}
  if ! [[ $TEST_JOB =~ ^[1-9][0-9]*/[1-9][0-9]*$ ]] || [ "$jobs" -lt 2 ] || [ "$job" -gt "$jobs" ]; then
    echo "TEST_JOB must be k/n with n at least 2 and k from 1 to n, not $TEST_JOB" >&2
    exit 2
  fi
fi
# Which processes of internal/app, numbered 0 to total-1, run here.
total=$shards first=0 count=$shards others=1
if [ "$jobs" -gt 1 ]; then
  total=$(((jobs - 1) * shards))
  if [ "$job" = 1 ]; then
    count=0
  else
    first=$(((job - 2) * shards)) others=0
  fi
fi
app=./internal/app
# circl, the SLH-DSA library (spec 112), is built without the race detector's instrumentation:
# one signature takes about 57 s instrumented against about 1 s without, which no test budget
# holds. Its own code shares no memory between goroutines; Kenwerk's code around it is still
# instrumented, so a race in how Kenwerk calls it is still found.
# The time limit is per process. A shard of internal/app took 17 to 35 minutes on a hosted runner,
# and 45 to 50 on a loaded build machine that ran two shards, so 45 minutes ended good runs; 60 keeps
# room for that load and still ends a real hang within the hour. When the step takes more than 40
# minutes on a hosted runner, raise the default number of shards instead of the limit.
flags=(-race '-gcflags=github.com/cloudflare/circl/...=-race=false' -count=1 -timeout=60m)
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT

# The tests, examples and fuzz targets of internal/app, one name per line, dealt over the shards.
# "go test -list" compiles the package as the shards will, so they reuse the build.
deal_app_tests() {
  if ! go test "${flags[@]}" -list '.*' "$app" >"$out/listed" 2>&1; then
    cat "$out/listed"
    exit 1
  fi
  if ! grep -E '^(Test|Example|Fuzz)' "$out/listed" >"$out/unsorted"; then
    echo "internal/app lists no tests" >&2
    exit 1
  fi
  sort "$out/unsorted" >"$out/names"
  awk -v n="$total" -v dir="$out" '{ print > (dir "/shard." ((NR - 1) % n)) }' "$out/names"
  # A shard regexp names every test of the shard in full, so it matches nothing else.
  cat "$out"/shard.* | sort | cmp -s - "$out/names" || {
    echo "the shards of internal/app do not hold exactly its tests" >&2
    exit 1
  }
}

if [ "$count" -gt 0 ]; then
  deal_app_tests
fi
pids=()
if [ "$others" = 1 ]; then
  app_pkg=$(go list "$app")
  go list ./... | grep -vxF "$app_pkg" >"$out/others"
  # shellcheck disable=SC2046 # one package path per word, as go list prints them
  go test "${flags[@]}" $(cat "$out/others") >"$out/result.others" 2>&1 &
  pids+=("$!")
fi
for ((i = first; i < first + count; i++)); do
  shard=$out/shard.$i
  [ -f "$shard" ] || continue
  go test "${flags[@]}" -run "^($(paste -sd '|' "$shard"))\$" "$app" >"$out/result.app.$i" 2>&1 &
  pids+=("$!")
done
status=0
for pid in "${pids[@]}"; do
  wait "$pid" || status=1
done
if [ "$others" = 1 ]; then
  cat "$out/result.others"
fi
for ((i = first; i < first + count; i++)); do
  [ -f "$out/result.app.$i" ] || continue
  echo "internal/app, shard $i of $total:"
  cat "$out/result.app.$i"
done
exit "$status"
