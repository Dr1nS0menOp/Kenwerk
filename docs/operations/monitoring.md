# Watching an installation

Written for: operators who run Kenwerk and want to know before people notice.

Kenwerk watches itself (spec 051). You see the same checks in three places:

- **System health** in the console: every check, with what it says and what to do. Every console page shows a band while the disk is running out, and the summary lists the checks that need a look.
- **`kenwerk doctor`** on the command line: the same checks, plus the configuration and the keys, in a short report you can paste into a question. It holds no address, secret or name. It exits 1 when something needs a person now.
- **`/metrics`** for Prometheus, with the rules and the dashboard in [`deploy/monitoring/`](../../deploy/monitoring/).

## The checks

| Check | Fine | Needs a look | Needs a person now |
|---|---|---|---|
| Disk of the stored files | 10% or more free | Less than 10% free, or the growth of the last 30 days would fill it within a month | Less than 2% free: uploads, imports and exports are refused, text still saves |
| Database | Its size, and its growth over 30 days (measured once an hour) | | |
| Backup | Noted in the last 26 hours | None noted, or older than 26 hours | |
| Migrations | All applied, or contract migrations waiting during an upgrade | A contract migration waited a day longer than `KENWERK_CONTRACT_GRACE` | |
| Background work | Runs | A job failed in 7 days, or an event gave up | An event waited more than an hour to reach the queue, or the worker's hourly `kenwerk events check` found a rule of the event log broken (spec 118) |
| Audit log | Events are sealed into the chain within seconds | An event waited more than a minute to be sealed: no worker seals; or the daily check of the chain is more than 48 hours old | An event waited more than 15 minutes, so no checkpoint covers it; or the daily check of the chain failed (spec 113) |
| Mail | Set up | No mail server, or a mail failed in the last day | |
| Login | As set up | An account's password login stopped after many wrong guesses | |
| Release | Built less than 60 days ago, or a developer build | Built more than 60 days ago | |
| Settings tried at start | The mail server, identity provider and publish folder that are set answered when this server started, or nothing was tried yet | One of them did not answer: the line names its setting, `kenwerk config check` gives the reason (OPS-101) | |

The answer is kept for 30 seconds per node. The line *Settings tried at start* is the try of the node that answers, made when it started.

## Alerts by mail

What needs a person is also mailed to every administrator (spec 113), the one who caused it included. Mail must be set up; without it the alert is only recorded.

| Alert | When |
|---|---|
| The audit log failed its daily check | The worker's daily check found the chain broken |
| A new administrator | An account holds the right *administrator* that did not a minute ago: by a grant, a group, SCIM, single sign-on, or being enabled again |
| An administrator recovered access | Someone used recover access on a space or a page |
| Many failed logins | At least 50 failed logins, by password or second factor, within 15 minutes |
| Many refused requests | At least 100 refused requests within 15 minutes |

Each kind is mailed at most once an hour; what happens in between follows in the next mail, after the hour. The first run after an upgrade only notes where things stand. Every alert is recorded in the audit log as `alert.raised`, with its kind, its count and how many administrators were mailed, so it can be read through `GET /api/v1/admin/audit-events?action=alert.raised` too. Nothing is asked of any outside server: the age of a release comes from its own build date.

**A nearly full disk.** Below 2% free, every new file is refused with HTTP 507 and a message that says text still saves. `/readyz` stays `200` and adds `"notes": ["disk_low"]`: a single node keeps serving text, and a load balancer with another node to choose from can prefer that one.

## Metrics

Administration, System health offers the rules and the dashboard of the running release as downloads under **Monitoring files**, from a copy built into the binary that a test keeps equal to `deploy/monitoring/`. The page says whether `/metrics` is on, never the token. Below it, **Log level** shows the level each node runs at; an administrator can raise it for 1, 4 or 24 hours, for every node or one, and it returns by itself (a quieter level needs a system administrator and a second factor). Debug never writes a password, a token or the words of a page, and the witness line of the audit log is written at every level.


`/metrics` answers a scraper that sends the token set in `KENWERK_METRICS_TOKEN`. Names change only with a note in the changelog.

| Metric | What |
|---|---|
| `kenwerk_http_requests_total{method,status}` | Requests, by method and class of status (`2xx`, `5xx`, ...) |
| `kenwerk_http_request_duration_seconds` | How long requests took; a bound at 0.3 seconds for the latency objective |
| `kenwerk_database_up` | Whether the database answered the scrape |
| `kenwerk_queue_healthy` | Whether this node reaches the queue |
| `kenwerk_db_pool_acquired_connections`, `_idle_connections`, `_max_connections` | The connection pool of people's requests |
| `kenwerk_db_background_pool_acquired_connections{pool}`, `kenwerk_db_background_pool_max_connections{pool}` | The pools of background work: `order`, `events` and `work` (spec 122). A background pool that stays full slows its own work, not people's requests |
| `kenwerk_db_acquire_seconds{pool}` | A histogram of the acquire time of each pool (`requests`, `order`, `events`, `work`): the wait for a free connection, plus the making of a new connection (TLS and login) and the health ping of an idle one, which pgx counts as part of acquiring. It also counts an acquire that gave up. A pool that is too small shows in its tail, but a new connection or a slow ping does too, so read the pure wait from the next row (spec 122, M7, D40) |
| `kenwerk_db_pool_waited_acquires_total{pool}`, `kenwerk_db_pool_waited_seconds_total{pool}`, `kenwerk_db_pool_canceled_acquires_total{pool}` | Counters since the node started: acquires that found no free connection and waited, the seconds they waited for a connection to be released or made (without the health ping), and acquires that gave up before they got one. The seconds divided by the acquires is the mean wait of those that waited; if it includes a new connection it is larger than the pool's fault |
| `kenwerk_background_yielded_seconds_total` | Time imports gave way because people were waiting for this node (spec 122) |
| `kenwerk_node_busy` | 1 while every connection of this node's pool of requests is taken or a queue of it is long. The node still serves, and `/readyz` adds the note `busy` |
| `kenwerk_outbox_unpublished`, `kenwerk_outbox_stuck` | Events waiting; those waiting more than an hour |
| `kenwerk_jobs_queued`, `kenwerk_jobs_failed_7d` | Jobs waiting; jobs failed in 7 days |
| `kenwerk_job_wait_seconds{kind}`, `kenwerk_job_run_seconds{kind}` | Histograms, for the jobs this node claimed: how long a job of a kind stood in the queue before its first claim, by the database's clock, and how long its handler ran, also when it failed. A job that goes back to the queue is not counted as waiting again, and a handler that says it is too early is no run |
| `kenwerk_event_failures` | Events that gave up and wait for a replay |
| `kenwerk_events_waiting` | Events in the outbox, waiting for the relay or the sequencer (spec 068) |
| `kenwerk_event_lag_seconds{consumer}`, `kenwerk_event_age_seconds{consumer}`, `kenwerk_event_retries{consumer}` | Once events run through PostgreSQL: how old the oldest event a consumer has not passed is, counted from its sequencing (the lag the consumer is held to) and from the start of the transaction that wrote it (which adds the writer's time), and its events waiting for a retry |
| `kenwerk_event_handled_since_sequenced_seconds{consumer}`, `kenwerk_event_handled_since_written_seconds{consumer}` | Histograms, for the events a consumer of this node handled: how long after its sequencing and after the writing transaction began the batch of the event was committed, or its retry succeeded. The first is the lag of the consumer, with the mark of 1 second at the 95th percentile (spec 068, D9). A failed event is not counted until its retry succeeds, and a batch that did not commit is counted by the node that runs it again |
| `kenwerk_webhook_delivery_lag_seconds`, `kenwerk_webhook_deliveries_due` | How long the oldest webhook delivery that is due has waited to be sent, and how many are due; a retry planned for later is not counted |
| `kenwerk_mail_queued`, `kenwerk_mail_failed_1d` | Mail waiting; mail failed in a day |
| `kenwerk_audit_unsealed_events`, `kenwerk_audit_sealing_lag_seconds` | Audit events waiting for the sealer; how long the oldest has waited (ADR-041) |
| `kenwerk_storage_deletions_queued` | Stored files waiting to be removed |
| `kenwerk_disk_free_bytes`, `kenwerk_disk_total_bytes` | The disk of the stored files, when the store knows it |
| `kenwerk_database_size_bytes` | The database at the last hourly measurement |
| `kenwerk_backup_last_noted_timestamp_seconds` | When a backup was last noted; 0 = never |
| `kenwerk_schema_migration`, `kenwerk_migrations_pending_expand`, `kenwerk_migrations_pending_contract` | How far migrations are |
| `kenwerk_migration_applied_timestamp_seconds` | When the last migration was applied |
| `kenwerk_build_timestamp_seconds` | The date of the commit the release was built from |
| `kenwerk_health_problems`, `kenwerk_health_warnings` | How many checks need a person now, and how many a look |

## Traces

Kenwerk can send traces to an OpenTelemetry collector (spec 060). It is **off** by default, and then nothing leaves the machine and nothing of it runs.

| Setting | Default | What |
|---|---|---|
| `KENWERK_TRACING` | `false` | Switch traces on |
| `KENWERK_TRACING_SAMPLE` | `0.1` | The share of new traces kept, from 0 to 1. A request that arrives inside a sampled trace (a `traceparent` from your proxy) is always kept |
| `OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | `http://localhost:4318` | Where the collector takes OTLP over HTTP |
| `OTEL_EXPORTER_OTLP_HEADERS`, `_CERTIFICATE`, `_TIMEOUT`, `_COMPRESSION` | | Authentication and transport, as OpenTelemetry documents them |
| `OTEL_SERVICE_NAME`, `OTEL_RESOURCE_ATTRIBUTES` | `kenwerk` | The name and labels of this service in your tracing back end |

The first two are settings of Kenwerk: they may sit in the configuration file and show in `kenwerk config check`. The `OTEL_*` variables are the standard ones every collector documents; the exporter reads them itself, so put them in the environment.

What a trace holds:

| Span | Name | Attributes |
|---|---|---|
| A request | The route pattern, such as `GET /api/v1/pages/{id}`; `GET` alone for a request without a route | `http.request.method`, `http.route`, `http.response.status_code` |
| A query | The operation and the first table, such as `SELECT pages` | `db.system.name`, `db.operation.name`, `db.collection.name` |
| An event sent and handled | `queue publish kenwerk.events.page.created`, `queue consume notify` | `messaging.system`, `messaging.destination.name`, `messaging.consumer.group.name` |
| A job and a periodic task | `job page.export`, `task purge-trash` | |
| The audit sealer | `audit seal` | `kenwerk.audit.sealed`: how many events it sealed |
| The backup worker's commands | `backup next`, `backup report`, `backup restore-checked` | |

**Never in a span:** a path, a query string, an id, a statement or its values, a title, page text, a name, an email address, a token, a client address or a user agent. A failure sets the span's status to `error`, or for a database error to its SQLSTATE code, never to the error's message, which can quote a value. A test runs the whole application with tracing on and fails if any span holds such content.

While tracing is on, every log line written inside a request or a job carries `trace_id` and `span_id`, so you can go from a line to its trace and back. While it is off, the request line still carries `trace_id` when your proxy sent a `traceparent`.

What it costs is in [limits.md](limits.md). When the collector cannot be reached, spans are dropped after a queue of 2,048, a request never waits for it, and the log says so at most once a minute.

## Log events

Every line is JSON on standard error, with `time`, `level` and `msg`. The messages below are an interface: they change only with a note in the changelog, and a test checks that each one still exists in the code. Other messages may change without notice.

| `msg` | Level | When |
|---|---|---|
| `http request` | info (debug for `/livez`, `/readyz`, `/metrics`) | Every request: `method`, `path` without query or token, `status`, `duration_ms`, `ip`, `request_id`, `trace_id` |
| `audit checkpoint` | always written, whatever the level | Each signed checkpoint of the audit chain, for a witness outside the database (ADR-039) |
| `AUDIT LOG TAMPERING DETECTED` | error | The check of the audit chain found a change |
| `sealing the audit log failed` | error | The sealer could not put waiting events into the chain |
| `job failed` | error | A queued job ended in failure: `job`, `kind` |
| `periodic task failed` | error | A periodic task failed: `task` |
| `queue: gave up on an event` | warn | An event failed every try and waits for a replay in the console |
| `events: gave up on an event` | warn | The same, once events run through PostgreSQL (spec 068) |
| `outbox relay failed, retrying` | error | Events cannot reach the queue |
| `nats disconnected` | warn | The node lost the queue |
| `sending a mail failed` | warn | One mail failed and will be tried again |
| `request found no database connection in time` | warn | The pool was full for 10 seconds; the request got 503 |
| `readiness check failed` | warn | `/readyz` answered not ready |
| `panic in handler` | error | A request crashed; it got 500 |
| `a setting does not work yet` | warn | A setting tried at start failed (OPS-101): `setting`, `reason` |
| `UPGRADING WITHOUT A RECENT BACKUP: make backups before the next upgrade, which will refuse without one` | warn | The first upgrade of an installation that never noted a backup (ADR-042) |
| `tracing: spans could not be sent` | warn | The collector cannot be reached, at most once a minute |

## Alerts

[`deploy/monitoring/kenwerk-rules.yml`](../../deploy/monitoring/kenwerk-rules.yml) holds two objectives, over 30 days: 99.5% of requests succeed, and 99.5% take less than 300 ms. A fast burn of the error budget pages within minutes and a slow one opens a ticket, as the Google SRE workbook describes. The other alerts are causes that need a person: Kenwerk or its database down, the disk above 85% and above 98% full, no backup in 26 hours, jobs failing, an outbox that does not drain, audit events not sealed for 15 minutes, events that gave up, a contract migration waiting a day, the queue unreachable, mail failing, a release older than 60 days, webhook deliveries that waited 5 minutes, a node busy for 10 minutes (`KenwerkNodeBusy`: it still serves, slowly, so add a node or connections). Change the numbers to your own objective.

## What grows, and what keeps it small

| What | Kept | Cleaner |
|---|---|---|
| Logs | Standard error | Your platform rotates them (Docker, journald) |
| The trash | The retention set in the console | `purge-trash`, hourly |
| Previews | Made again when needed | `purge-previews`, daily |
| Exports | Their download window | `purge-exports`, every 10 minutes |
| Imports | Until they are done; the upload of an import from Confluence that failed stays a day, so it can go on | `purge-imports`, hourly |
| Temporary files of imports, exports and bundles in the data folder, left by a worker that stopped | A day | `sweep-temp-files`, when the worker starts and hourly |
| Published events in the outbox | 7 days | `purge-outbox`, hourly |
| The event log, once events run through PostgreSQL | 7 days, and never an event a consumer has not passed | `clean-up-event-log`, hourly, 10,000 at a time |
| Events that gave up | Their retention | `purge-event-failures`, daily |
| Rule runs, the webhook log, notifications | Their retention | `purge-rule-runs`, `purge-webhook-log`, `purge-notifications`, daily |
| Sessions and one-time codes | Until they expire, or a session is idle for the time the console sets | `purge-identity`, every 10 minutes |
| Finished jobs | 30 days; failed ones 90 days | `purge-finished-work`, daily |
| Sent and dropped mail | 30 days; failed mail 90 days | `purge-finished-work`, daily |
| Nodes that stopped without leaving | A day | `purge-finished-work`, daily |
| Size measurements of the database | 40 days | `purge-finished-work`, daily |
| The queue's files | 7 days per stream | NATS itself |
| Stored files nothing points at | Until an administrator removes them | Care in the console |
| The audit log | The retention set in the console | `kenwerk audit prune`, by the owner of the tables |
| Audit events waiting for the sealer | Seconds | The sealer of every worker, every second |
| Pages, versions and files | For good: they are what people keep | People and the trash |
