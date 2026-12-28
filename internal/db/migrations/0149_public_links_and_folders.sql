-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Which version of each file a public link shows, by the id of the file, as a build of a site keeps
-- it in its report. A file that was deleted for good takes its own rows along, so only this list
-- still tells that a link shows it. The previous release leaves it empty. Like every migration
-- since 0049, it may run twice.

ALTER TABLE public_links ADD COLUMN IF NOT EXISTS files jsonb;

-- The same moment as withdrawn_at when the rule for what is public took the site down, and not a
-- person. Only then may a build that nobody asked for bring it back. The previous release leaves it
-- as it is, so a site that it withdraws counts as withdrawn by a person.
ALTER TABLE public_sites ADD COLUMN IF NOT EXISTS rule_withdrawn_at timestamptz;

-- Which folders in the folder for public sites this installation made, so that a clean-up leaves
-- those of another one alone. mark is the end of the name of a site's folder, which is the end of
-- its id, or the SHA-256 of the address of a link. No row refers to a site, a space or a page:
-- a folder has to be known as ours after they are deleted for good. building_since is set while the
-- page of a link is being written.
CREATE TABLE IF NOT EXISTS public_folders (
    mark           text PRIMARY KEY,
    building_since timestamptz
);

-- What is there already: the sites and links on record, and the sites that were deleted since.
INSERT INTO public_folders (mark)
SELECT right(target, 8) FROM public_sites
UNION SELECT encode(COALESCE(token_hash, sha256(convert_to(token, 'UTF8'))), 'hex') FROM public_links
UNION SELECT right(replace(object_id, '-', ''), 8) FROM audit_events WHERE action = 'site.created'
ON CONFLICT DO NOTHING;
