-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 125, wave CI2a: an import of a space from a Confluence Cloud site holds the token of the
-- administrator who started it, sealed, for as long as the run reads, and not a moment longer. The
-- row is the connection: it is made when the token is saved and checked, before a space is chosen,
-- and its id becomes the id of the run, so the sealed token is bound to one run (SEC-356). Deleting
-- the row wipes the token; every end of a run does. The table is new and the previous release never
-- reads it. import_runs gets where its content came from, with a default that is what every row
-- before it is. Like every migration since 0049, it may run twice.
CREATE TABLE IF NOT EXISTS import_connections (
    id          uuid PRIMARY KEY,
    created_by  uuid NOT NULL,
    -- site is the address the administrator gave: the site, or the gateway of the vendor.
    site        text NOT NULL CHECK (length(site) <= 300),
    -- credential is the token and the address of its person, sealed in both layers; never read back.
    credential  bytea NOT NULL,
    -- calls_per_minute is the pace the administrator allows the read (spec 125, D17).
    calls_per_minute integer NOT NULL DEFAULT 300 CHECK (calls_per_minute BETWEEN 60 AND 1200),
    -- resumes counts how often a read that a stopped worker left was taken up again.
    resumes     integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE import_runs ADD COLUMN IF NOT EXISTS source text NOT NULL DEFAULT 'upload'
    CHECK (source IN ('upload', 'site'));
ALTER TABLE import_runs ADD COLUMN IF NOT EXISTS source_site text NOT NULL DEFAULT ''
    CHECK (length(source_site) <= 300);
