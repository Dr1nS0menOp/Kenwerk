-- SPDX-License-Identifier: Apache-2.0
-- What must hold for the features of stress test 3 after the hard reset of G3, beside the rules
-- of ledger.sql: nothing a rule started is left half done, and nothing the scanner holds is lost.
-- The check runs once the consumers have the head and the load is stopped; a run takes under a second, so two minutes is generous.
-- Prints the same rows as ledger.sql, "holds" or "BREACH", then facts without a verdict.
--   psql -v since=2026-12-14T10:00:00Z < features-check.sql
\set ON_ERROR_STOP on
\pset footer off

SELECT rule, breaches, CASE WHEN breaches = 0 THEN 'holds' ELSE 'BREACH' END AS result FROM (
  SELECT 'F1 a run of a rule still queued or running two minutes after the app was ready' AS rule,
         (SELECT count(*) FROM automation_runs WHERE state IN ('queued', 'running') AND created_at < now() - interval '2 minutes') AS breaches
  UNION ALL
  SELECT 'F2 a job of a rule queued over two minutes after the app was ready',
         (SELECT count(*) FROM jobs WHERE kind LIKE 'automation%' AND status = 'queued' AND created_at < now() - interval '2 minutes')
  UNION ALL
  SELECT 'F3 a file the scanner holds without its attachment',
         (SELECT count(*) FROM file_quarantine q WHERE NOT EXISTS (SELECT 1 FROM attachments a WHERE a.id = q.attachment_id))
) rules ORDER BY rule;

\echo == facts without a verdict
SELECT 'runs of rules since the window began' AS fact, count(*)::text AS value FROM automation_runs WHERE created_at >= :'since'
UNION ALL SELECT 'runs of rules that failed', count(*)::text FROM automation_runs WHERE created_at >= :'since' AND state = 'failed'
UNION ALL SELECT 'files waiting for the scanner', count(*)::text FROM file_quarantine WHERE state = 'pending'
UNION ALL SELECT 'files the scanner rejected', count(*)::text FROM file_quarantine WHERE state = 'rejected'
UNION ALL SELECT 'jobs queued or running', count(*)::text FROM jobs WHERE status IN ('queued', 'running')
UNION ALL SELECT 'jobs failed since the window began', count(*)::text FROM jobs WHERE status = 'failed' AND created_at >= :'since';
