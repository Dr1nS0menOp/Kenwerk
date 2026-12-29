-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- phase: expand

-- The files a write of a space from a site has downloaded and whose page is not written yet (spec
-- 125). A row is committed before its object is stored, so no object is ever unknown, and stays
-- until the run lost its snapshot: what no page took up is then queued for removal. The rows of
-- pages that took them stay until then, for the limit on the bytes of one run.
CREATE TABLE IF NOT EXISTS import_staged_files (
    run_id       uuid NOT NULL,
    source       text NOT NULL,
    object_key   text NOT NULL,
    sha256       bytea,
    size         bigint NOT NULL DEFAULT 0,
    content_type text NOT NULL DEFAULT '',
    ready        boolean NOT NULL DEFAULT false,
    consumed     boolean NOT NULL DEFAULT false,
    attempts     integer NOT NULL DEFAULT 1,
    PRIMARY KEY (run_id, source)
);
