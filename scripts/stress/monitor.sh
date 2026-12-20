#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
# Samples the app machine every 5 seconds while a test runs: CPU and memory per container,
# the machine's CPU and disk, database connections by state, /readyz, the audit sealer's
# lag and the event gauges of spec 068. Each start writes its files anew: give a restart,
# such as after a reset of the machine, a new out file.
# Usage on the app machine: bash monitor.sh <out file> &   (stop it with kill)
out=$1
cd ~/Kenwerk || exit 1
echo "time,container,cpu,mem" > "$out.containers"
echo "time,us,sy,wa,id,disk_util" > "$out.machine"
echo "time,active,idle,idle_in_tx,waiting" > "$out.db"
echo "time,readyz" > "$out.ready"
echo "time,gauge,value" > "$out.events"
echo "time,files_waiting,oldest_file_waiting_s,runs_queued,runs_running" > "$out.features"
while true; do
  t=$(date +%s)
  # The file is the operator's own; only docker needs sudo.
  # shellcheck disable=SC2024
  sudo docker stats --no-stream --format "$t,{{.Name}},{{.CPUPerc}},{{.MemUsage}}" >> "$out.containers"
  vmstat 1 2 | tail -1 | awk -v t="$t" '{print t","$13","$14","$16","$15}' | tr -d '\n' >> "$out.machine"
  iostat -dx 1 2 | awk '/^(sda|vda|sdb)/{u=$NF} END{print ","u}' >> "$out.machine"
  sudo docker compose exec -T postgres psql -U kenwerk_owner -d kenwerk -tAc \
    "SELECT $t, count(*) FILTER (WHERE state='active'), count(*) FILTER (WHERE state='idle'),
            count(*) FILTER (WHERE state LIKE 'idle in%'), count(*) FILTER (WHERE wait_event_type='Lock')
     FROM pg_stat_activity WHERE datname='kenwerk'" | tr '|' ',' >> "$out.db"
  echo "$t,$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 http://127.0.0.1:8080/readyz)" >> "$out.ready"
  # How far the audit sealer is behind (spec 052), and the events of spec 068: rows waiting
  # for the sequencer, and the lag and retries of each consumer. Needs the metrics token.
  token=$(grep -E '^KENWERK_METRICS_TOKEN=' .env | cut -d= -f2)
  metrics=$(curl -s --max-time 5 -H "Authorization: Bearer $token" http://127.0.0.1:8080/metrics)
  lag=$(printf '%s\n' "$metrics" | awk '/^kenwerk_audit_sealing_lag_seconds /{print $2}')
  echo "$t,${lag:-}" >> "$out.seal"
  printf '%s\n' "$metrics" | awk -v t="$t" '/^kenwerk_(events_waiting|event_lag_seconds|event_retries|event_failures|jobs_queued|jobs_failed_7d|audit_unsealed_events|outbox_unpublished|db_pool_acquired_connections)[ {]/{print t","$1","$2}' >> "$out.events"
  # The queues of the features of stress test 3: files waiting for the scanner and the age of the
  # oldest, runs of rules waiting and running, and the jobs waiting by kind.
  sudo docker compose exec -T postgres psql -U kenwerk_owner -d kenwerk -tAc \
    "SELECT $t,
            (SELECT count(*) FROM file_quarantine WHERE state = 'pending'),
            COALESCE((SELECT extract(epoch FROM now() - min(queued_at)) FROM file_quarantine WHERE state = 'pending'), 0)::int,
            (SELECT count(*) FROM automation_runs WHERE state = 'queued'),
            (SELECT count(*) FROM automation_runs WHERE state = 'running')" | tr '|' ',' >> "$out.features"
  sleep 3
done
