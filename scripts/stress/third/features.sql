-- SPDX-License-Identifier: Apache-2.0
-- What the features of stress test 3 did between two moments: runs of rules by kind and how long
-- they took, jobs, audit events of the scanner, rules, tokens and imports, the checkpoints of
-- the audit chain, and the imports. Counts only; no name or text of a page is read.
--   psql -v from=2026-12-14T10:00:00Z -v to=2026-12-14T10:04:00Z < features.sql
\set ON_ERROR_STOP on
\pset footer off

\echo == runs of rules, by kind of rule
SELECT CASE WHEN r.name LIKE 'stress sweep%' THEN 'scheduled sweep'
            WHEN r.name = 'stress edit' THEN 'edit, label and notice'
            WHEN r.name = 'stress signed' THEN 'edit, signed call'
            WHEN r.name = 'stress incoming' THEN 'incoming call, signed call'
            ELSE 'other' END AS kind,
       u.state, count(*) AS runs,
       round(count(*) / greatest(extract(epoch FROM (:'to'::timestamptz - :'from'::timestamptz)), 1), 2) AS per_second,
       round((percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM (u.finished_at - u.created_at))))::numeric, 2) AS took_p50_s,
       round((percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM (u.finished_at - u.created_at))))::numeric, 2) AS took_p95_s,
       round(max(extract(epoch FROM (u.finished_at - u.created_at)))::numeric, 2) AS took_max_s
FROM automation_runs u JOIN automation_rules r ON r.id = u.rule_id
WHERE u.created_at >= :'from' AND u.created_at < :'to'
GROUP BY 1, 2 ORDER BY 1, 2;

\echo == the reports of runs that did not end well, by kind
SELECT left(u.report, 60) AS report, u.state, count(*) AS runs
FROM automation_runs u
WHERE u.created_at >= :'from' AND u.created_at < :'to' AND u.state NOT IN ('done')
GROUP BY 1, 2 ORDER BY 3 DESC LIMIT 10;

\echo == runs of rules still not finished
SELECT u.state, count(*) AS runs, min(u.created_at) AS oldest
FROM automation_runs u WHERE u.state IN ('queued', 'running') GROUP BY 1;

\echo == rules the runs cap paused (a paused rule runs nothing, silently)
SELECT count(*) AS paused_rules, count(*) FILTER (WHERE paused_at >= :'from') AS paused_since_start
FROM automation_rules WHERE paused_at IS NOT NULL;

\echo == jobs by kind
SELECT kind, status, count(*) AS jobs,
       round((percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM (coalesce(started_at, now()) - created_at))))::numeric, 2) AS waited_p95_s,
       round(max(extract(epoch FROM (finished_at - started_at)))::numeric, 1) AS ran_max_s
FROM jobs WHERE created_at >= :'from' AND created_at < :'to' GROUP BY 1, 2 ORDER BY 1, 2;

\echo == audit events of the features
SELECT action, result, count(*) AS events
FROM audit_events
WHERE occurred_at >= :'from' AND occurred_at < :'to'
  AND (action LIKE 'attachment.scan%' OR action LIKE 'rule.%' OR action LIKE 'token.%' OR action LIKE 'assistant.%'
       OR action LIKE 'import.%' OR action = 'space.imported' OR action LIKE 'audit.%' OR action LIKE 'storage.%'
       OR action LIKE 'session.rate%')
GROUP BY 1, 2 ORDER BY 1, 2;

\echo == checkpoints of the audit chain
SELECT count(*) AS checkpoints, min(created_at) AS first, max(created_at) AS last,
       (SELECT count(*) FROM audit_events) AS audit_events_in_all
FROM audit_checkpoints WHERE created_at >= :'from' AND created_at < :'to';

\echo == imports
SELECT id, state, created_at, finished_at,
       round(extract(epoch FROM (finished_at - created_at))::numeric, 1) AS seconds,
       report ->> 'pages' AS pages, report ->> 'versions' AS versions, report ->> 'files' AS files
FROM import_runs WHERE created_at >= :'from' AND created_at < :'to' ORDER BY created_at;

\echo == files waiting for the scanner
SELECT state, count(*) AS files, round(max(extract(epoch FROM (now() - queued_at)))::numeric, 0) AS oldest_s
FROM file_quarantine GROUP BY 1;
