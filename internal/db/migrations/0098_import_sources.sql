-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 119, wave CI1: an import of a space backup from Confluence gives each page, comment and
-- file of the backup its id here once, before the first page is written, so a run that stopped
-- goes on with the same ids and makes nothing twice (D8). A row holds the kind and number of
-- the row in the backup, and the id here; no person and no text. It goes with its import. The
-- table is new and the previous release never reads it, so both run side by side. Like every
-- migration since 0049, it may run twice.
CREATE TABLE IF NOT EXISTS import_sources (
    run_id    uuid NOT NULL REFERENCES import_runs (id) ON DELETE CASCADE,
    source    text NOT NULL,
    target_id uuid NOT NULL,
    PRIMARY KEY (run_id, source)
);
