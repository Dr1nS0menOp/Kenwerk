#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# What stress test 3 did not sample (spec 122, PF2a): CPU per container, iowait, the WAL, commits,
# the queue per job kind and a full /metrics snapshot per sample, so the pool waits, the job timings
# and the event lags can be read for any window afterwards. Run it next to monitor.sh of stress test 3.
#
#   STRESS_OUT=~/stress/out bash monitor-extra.sh <prefix> [seconds-between-samples]
#
# Writes <prefix>.cpu.tsv, <prefix>.proc.tsv, <prefix>.db.tsv, <prefix>.queue.tsv and
# <prefix>.metrics/<epoch>.txt. Stops on Ctrl-C or SIGTERM. Needs docker, psql through the
# Compose project in ~/Kenwerk (the way third/measure.sh reaches it: STRESS_PSQL replaces that command, as a
# whole, to run against another database) and KENWERK_METRICS_TOKEN in ~/Kenwerk/.env.
# STRESS_DOCKER replaces `sudo docker`, which is what monitor.sh uses.
set -eu

# shellcheck source=../third/app-target.sh
. "$(dirname "$0")/../third/app-target.sh"

prefix="${1:?usage: monitor-extra.sh <prefix> [seconds]}"
every="${2:-10}"
base="${STRESS_BASE_URL:-http://127.0.0.1:8080}"
env_file="${KENWERK_ENV:-$HOME/Kenwerk/.env}"
docker_command="${STRESS_DOCKER:-sudo docker}"

token="$(sed -n 's/^KENWERK_METRICS_TOKEN=//p' "$env_file" | head -n 1)"
if [ -z "$token" ]; then
	echo "no KENWERK_METRICS_TOKEN in $env_file" >&2
	exit 1
fi

tab="$(printf '\t')"
sql() {
	run_psql -At -F "$tab" -c "$1"
}

# docker splits $docker_command into words on purpose: it is a command, as STRESS_PSQL is.
docker_run() {
	# shellcheck disable=SC2086
	$docker_command "$@"
}

# A window with empty files is worse than no window: prove the database answers, and that the
# container CPU is readable, before the first sample is written.
if ! sql "select 1" >/dev/null; then
	echo "the database does not answer through run_psql (see third/app-target.sh)" >&2
	exit 1
fi

mkdir -p "$prefix.metrics"
printf 'epoch\tcontainer\tcpu_usec\n' >"$prefix.cpu.tsv"
printf 'epoch\tuser\tnice\tsystem\tidle\tiowait\tirq\tsoftirq\tsteal\n' >"$prefix.proc.tsv"
printf 'epoch\twal_records\twal_bytes\twal_fpi\twal_buffers_full\twal_write\twal_sync\twal_write_ms\twal_sync_ms\tcommits\trollbacks\tcheckpoints_timed\tcheckpoints_req\n' >"$prefix.db.tsv"
printf 'epoch\tkind\tstatus\tjobs\toldest_s\n' >"$prefix.queue.tsv"

sample_cpu() {
	now="$1"
	for name in $(docker_run ps --format '{{.Names}}'); do
		id="$(docker_run inspect --format '{{.Id}}' "$name")"
		stat="/sys/fs/cgroup/system.slice/docker-$id.scope/cpu.stat"
		[ -r "$stat" ] || stat="/sys/fs/cgroup/docker/$id/cpu.stat"
		[ -r "$stat" ] || continue
		usec="$(sed -n 's/^usage_usec //p' "$stat")"
		printf '%s\t%s\t%s\n' "$now" "$name" "$usec" >>"$prefix.cpu.tsv"
	done
}

sample_proc() {
	# The first line of /proc/stat, in ticks since boot: iowait is the 6th number.
	awk -v now="$1" '/^cpu / {print now "\t" $2 "\t" $3 "\t" $4 "\t" $5 "\t" $6 "\t" $7 "\t" $8 "\t" $9}' /proc/stat >>"$prefix.proc.tsv"
}

sample_db() {
	if ! row="$(sql "select w.wal_records, w.wal_bytes, w.wal_fpi, w.wal_buffers_full, w.wal_write, w.wal_sync,
		w.wal_write_time, w.wal_sync_time, d.xact_commit, d.xact_rollback, c.checkpoints_timed, c.checkpoints_req
		from pg_stat_wal w, pg_stat_database d, pg_stat_bgwriter c where d.datname = current_database()")"; then
		echo "database sample failed at $1" >&2
		return 0
	fi
	printf '%s\t%s\n' "$1" "$row" >>"$prefix.db.tsv"
}

sample_queue() {
	if ! rows="$(sql "select kind, status, count(*), coalesce(round(max(extract(epoch from now() - created_at))::numeric, 1), 0)
		from jobs where status in ('queued', 'running') group by kind, status order by kind, status")"; then
		echo "queue sample failed at $1" >&2
		return 0
	fi
	[ -z "$rows" ] || printf '%s\n' "$rows" | while IFS= read -r line; do
		printf '%s\t%s\n' "$1" "$line" >>"$prefix.queue.tsv"
	done
}

sample_metrics() {
	curl -fsS --max-time 8 -H "Authorization: Bearer $token" "$base/metrics" >"$prefix.metrics/$1.txt" ||
		echo "metrics scrape failed at $1" >&2
}

first_sample=1
while true; do
	now="$(date +%s)"
	sample_cpu "$now"
	if [ "$first_sample" = 1 ]; then
		first_sample=0
		if [ "$(wc -l <"$prefix.cpu.tsv")" -le 1 ]; then
			echo "no container CPU readable under /sys/fs/cgroup (cgroup v2 expected): $prefix.cpu.tsv would stay empty" >&2
			exit 1
		fi
	fi
	sample_proc "$now"
	sample_db "$now"
	sample_queue "$now"
	sample_metrics "$now"
	sleep "$every"
done
