-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- A public link is known by a hash of its address (SHA-256), as sessions and tokens are; the
-- address itself is shown once, to the person who makes the link. Every row made before gets
-- its hash here. The previous release still reads and writes token, so this release keeps
-- writing it too, and works beside it and after a rollback; a row the previous release writes
-- meanwhile has no hash, and this release reads it by its address. The column may be empty
-- from now on, so the next release can stop writing it; a contract migration after that
-- empties it.
ALTER TABLE public_links ADD COLUMN IF NOT EXISTS token_hash bytea;
ALTER TABLE public_links ALTER COLUMN token DROP NOT NULL;
UPDATE public_links SET token_hash = sha256(convert_to(token, 'UTF8'))
    WHERE token_hash IS NULL AND token IS NOT NULL;
