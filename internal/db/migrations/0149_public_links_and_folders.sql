-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Which version of each file a public link shows, by the id of the file, as a build of a site keeps
-- it in its report. A file that was deleted for good takes its own rows along, so only this list
-- still tells that a link shows it. The previous release leaves it empty. Like every migration
-- since 0049, it may run twice.

ALTER TABLE public_links ADD COLUMN IF NOT EXISTS files jsonb;