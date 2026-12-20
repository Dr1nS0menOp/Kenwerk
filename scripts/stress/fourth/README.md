<!-- SPDX-License-Identifier: Apache-2.0 -->
# Stress test 4: the measuring tools (spec 122, PF2a)

What stress test 4 needs besides the load tool, the seed and the sampler of stress test 3. This
folder holds only additions. Read it as a delta on the runbook of stress test 3
(`../third/RUNBOOK.md`): its order of levels and its seed stay as they are, and `../load.js` has
the loads that runbook uses (wave ST4P, see the head of that file). These tools read what the
tools of stress test 3 write: `../third/features.py` (the tokens file, the rule spaces),
`../monitor.sh` and `../summarise.py`. Copy the whole folder `scripts/stress` and keep
`scripts/browser-work/routes.mjs` beside it as `../browser-work/routes.mjs`, which `load.js` imports.
`bash scripts/stress/check.sh` checks the two sets together, without a server.

Nothing in this folder changes `../load.js`. Stress test 3 ran the model of the load tool as it was
then: add `-e MODEL=legacy` to a run that is to be laid beside its numbers.

## What the app now reports

The app, from PF2a on, exports on `/metrics` (see `docs/operations/monitoring.md`):

| Metric | Answers |
| --- | --- |
| `kenwerk_db_acquire_seconds{pool}` | the acquire time of each pool: the wait, plus a new connection and the ping of an idle one; gave-up acquires included. A tail here is not yet a pool that is too small |
| `kenwerk_db_pool_waited_acquires_total{pool}`, `..._waited_seconds_total{pool}`, `..._canceled_acquires_total{pool}` | how often a pool was full, and the pure wait (seconds waited / acquires that waited); read a too-small pool from these |
| `kenwerk_job_wait_seconds{kind}`, `kenwerk_job_run_seconds{kind}` | queue wait and run time per kind |
| `kenwerk_event_handled_since_sequenced_seconds{consumer}`, `..._since_written_seconds{consumer}` | the lag of every consumer, from both moments |
| `kenwerk_event_age_seconds{consumer}` | the age of the oldest event a consumer has not handled |

Pools, lanes and readiness are the existing gauges: `kenwerk_db_*_pool_*`, `kenwerk_node_busy`.

## Before the run

1. **PostgreSQL.** `psql -U kenwerk_owner -d kenwerk -f postgres-measure.sql`, then restart the app
   so that new connections load `auto_explain`. Switch off again with `-v off=1`. Check
   `pg_stat_wal` (`wal_sync`, `wal_sync_time`) on the test server once: it was tested on
   PostgreSQL 16 on a development machine, where the sync count is zero because `fsync` is off.
2. **Sampler.** In a second window, `STRESS_OUT=~/stress/out bash monitor-extra.sh $STRESS_OUT/extra 10`.
   It writes cumulative CPU per container, `/proc/stat` (iowait), the WAL, commits and
   checkpoints, the queue per job kind, and a full `/metrics` snapshot every 10 s, so any window
   can be read afterwards. It reaches PostgreSQL as `../third/measure.sh` does (the Compose
   project in `~/Kenwerk`; `STRESS_PSQL` replaces that command) and stops at once, with a message,
   when the database does not answer or no container CPU is readable.
3. **Rule spaces for F1.** The even spread of `features.py automation --spaces 6` gave 13.7 runs a
   second instead of 4, because the seeded spaces differ in size. Choose by page count (`F` is
   `python3 -I ../third/features.py --base "$STRESS_BASE_URL" --admin-email "$STRESS_ADMIN_EMAIL"`,
   with `SEED_ADMIN_PASSWORD` set, as in the runbook of stress test 3):

   ```
   python3 -I pick_rule_spaces.py --seed seeded.json --out seeded-f1.json --events-rate 20 --runs-rate 4 \
       --psql "sudo docker compose exec -T postgres psql -U kenwerk_owner -d kenwerk"
   F --seed seeded-f1.json automation --spaces <N as printed>
   ```

   The load tool keeps `seeded.json`. Check the runs a second in the first minute of F1 (count
   `automation_runs` per 10 s) before going on; the aim is 4, not 13.7.
4. **Tokens for the paired probe and F6.** `F --seed "$STRESS_SEED" --out "$STRESS_OUT/tokens-step.json" tokens --count 200 --tokens-file "$STRESS_OUT/tokens.json"`
   writes a list of `{"api": ..., "mcp": ...}`, one pair a person: `load.js` reads it as `TOKENS`
   (with `TOKEN_VUS`) and `mcp_paired_probe.py` as `--tokens`. The file holds live secrets: keep it
   on the load machine, outside the repository.

## During and after

- **Busy answers per route.** Run k6 with `--out json=$STRESS_OUT/points-<level>.json` as well, then
  `python3 -I busy_by_route.py $STRESS_OUT/points-<level>.json`. The 24% at L2 of stress test 3
  could not be told by route, because only three routes had a threshold.
- **Waits and lags of a window.** `python3 -I metrics_quantiles.py --dir $STRESS_OUT/extra.metrics --from <epoch> --to <epoch>`
  prints count, mean, p50, p95 and p99 of every histogram in the window; `--only pool`, `--only job`
  or `--only event` narrows it. Quantiles that fall in the last finite bucket are marked `>`. A
  restart of the app inside the window is refused, because the counters start again.
- **Event lag from the database.** `psql ... -v from=<time> -v to=<time> -f event-lag.sql`
  gives p50, p95 and max for the sequencer, notifications, webhooks and rule runs from
  `created_at` and from `sequenced_at`; `-v by_type=1` splits by event type. It replaces
  `../third/event-lag.sql` (which `measure.sh lag` still runs) for this test.
- **The paired probe of `/mcp`.**
  `python3 -I mcp_paired_probe.py --base $STRESS_BASE_URL --seed $STRESS_SEED --tokens $STRESS_OUT/tokens.json --pairs 1000 --out $STRESS_OUT/mcp-paired.json`.
  Median of the differences with its 95% interval; the mark is 10 ms at most, the aim 5 ms.
  Run it at L1 and again at the level where the node is busiest.

## The series of stress test 4 that these tools serve

- **B5**, without a release, then a release alone at 20 events a second: read the pool waits and
  the event lag of both windows with `metrics_quantiles.py`.
- **F4** twice, with the virus scanner on and off: `pg_stat_wal`, WAL sync time and CPU per
  container from the sampler.
- **The feed probe** at L1, at B3 and 10 minutes into B5, and **B2** with 1,000 watchers: read the
  slow plans from the log (`docker compose logs postgres`) beside the metrics of that minute.

## Tests

`python3 -I -m unittest discover -s scripts/stress/fourth -p 'test_*.py'`, or `bash scripts/stress/check.sh`
for these and the tools of stress test 3 together (it also runs ruff and shellcheck, and
`k6 inspect` over the variables of `load.js`).
