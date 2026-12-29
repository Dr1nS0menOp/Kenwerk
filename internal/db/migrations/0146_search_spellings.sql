-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Search finds a word with and without its accents, and a word inside text that puts no spaces between
-- words (spec 080, wave FX55). A page keeps its words as written; other_words holds those and, beside
-- them, every other spelling, for the pages that have one. Triggers fill it, so the previous release
-- keeps it right without knowing it. The worker fills it for the pages from before, in small batches;
-- until then a page is found by its words as written. The columns start empty, so nothing is rewritten.
-- Three functions stand in indexes. A restore has no search path and must still build those, so the SQL
-- ones are bound when they are made, and search_vector keeps its path. internal/spelling holds the same
-- rules for what is typed; two tests hold them equal. Like every migration since 0049, it may run twice.

-- Text in lower case without accents. Only Latin and Greek letters lose their marks: elsewhere a mark
-- makes another letter. Not STRICT, though NULL gives NULL: PostgreSQL writes a function into a query only
-- without it, and lists that no index helps call this one for every row.
CREATE OR REPLACE FUNCTION search_fold(t text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    RETURN CASE WHEN octet_length(t) = char_length(t) THEN lower(t) ELSE
        replace(replace(replace(replace(replace(translate(normalize(regexp_replace(normalize(lower(t), NFD),
            '([a-zßæœøłđðħŧıþŋ\u0370-\u03ff])[\u0300-\u036f]+', '\1', 'g'), NFC),
            'øłđðħŧıŋё', 'olddhtinе'), 'ß', 'ss'), 'æ', 'ae'), 'œ', 'oe'), 'þ', 'th'), 'ĳ', 'ij') END;

-- A run of signs without spaces as pairs: each sign with the next, and the last one alone. The marks of
-- a Thai letter belong to it.
CREATE OR REPLACE FUNCTION search_pairs(run text) RETURNS text
    LANGUAGE plpgsql IMMUTABLE STRICT PARALLEL SAFE AS $$
BEGIN
    RETURN (SELECT string_agg(s.sign || COALESCE(s.following, ''), ' ' ORDER BY s.place)
        FROM (SELECT m.part[1] AS sign, m.place, lead(m.part[1]) OVER (ORDER BY m.place) AS following
              FROM regexp_matches(run, '(.[\u0e31\u0e33-\u0e3a\u0e47-\u0e4e]*)', 'g') WITH ORDINALITY m (part, place)) s);
END $$;

-- Text with every run of Chinese, Japanese, Korean and Thai signs written as pairs, and the rest as it is,
-- each letter with its marks as one sign.
CREATE OR REPLACE FUNCTION search_split(t text) RETURNS text
    LANGUAGE plpgsql IMMUTABLE STRICT PARALLEL SAFE AS $$
BEGIN
    IF octet_length(t) = char_length(t) THEN
        RETURN t;
    END IF;
    t := normalize(t, NFC);
    IF t !~ '[\u0e01-\u0e3a\u0e40-\u0e4e\u3005-\u3007\u3041-\u309f\u30a1-\u30fa\u30fc-\u30ff\u31f0-\u31ff\u3400-\u4dbf\u4e00-\u9fff\uac00-\ud7a3\uf900-\ufaff\uff66-\uff9f\U00020000-\U0003ffff]' THEN
        RETURN t;
    END IF;
    RETURN (SELECT string_agg(COALESCE(m.part[1], ' ' || search_pairs(m.part[2]) || ' '), '' ORDER BY m.place)
        FROM regexp_matches(t,
            '([^\u0e01-\u0e3a\u0e40-\u0e4e\u3005-\u3007\u3041-\u309f\u30a1-\u30fa\u30fc-\u30ff\u31f0-\u31ff\u3400-\u4dbf\u4e00-\u9fff\uac00-\ud7a3\uf900-\ufaff\uff66-\uff9f\U00020000-\U0003ffff]+)|([\u0e01-\u0e3a\u0e40-\u0e4e\u3005-\u3007\u3041-\u309f\u30a1-\u30fa\u30fc-\u30ff\u31f0-\u31ff\u3400-\u4dbf\u4e00-\u9fff\uac00-\ud7a3\uf900-\ufaff\uff66-\uff9f\U00020000-\U0003ffff]+)',
            'g') WITH ORDINALITY m (part, place));
END $$;

-- Words with, for each word that has accents, the word without them at the same places. The letter in
-- front keeps the two apart, so a search in quotes finds a word only as it is written. PostgreSQL takes
-- words of at most 2,046 bytes, and here it answers a longer one with an error, which would refuse the
-- comment or the page: the letter in front takes two, and a word that no longer fits is left out. A loop
-- and not a query over the words, which took six times as long for a name of two words.
CREATE OR REPLACE FUNCTION search_folded_beside(v tsvector) RETURNS tsvector
    LANGUAGE plpgsql IMMUTABLE STRICT PARALLEL SAFE AS $$
DECLARE
    word text;
    bare text;
    unchanged text[] := '{}';
    others tsvector;
BEGIN
    FOREACH word IN ARRAY tsvector_to_array(v) LOOP
        IF octet_length(word) = char_length(word) THEN
            unchanged := array_append(unchanged, word);
            CONTINUE;
        END IF;
        bare := search_fold(word);
        IF bare = word OR octet_length(bare) > 2044 THEN
            unchanged := array_append(unchanged, word);
        END IF;
    END LOOP;
    others := ts_delete(v, unchanged);
    IF length(others) = 0 THEN
        RETURN v;
    END IF;
    -- As text every word stands in quotes behind a space, and no word holds a space.
    RETURN (v::text || regexp_replace(' ' || search_fold(others::text), ' ''', ' ''ʬ', 'g'))::tsvector;
END $$;

-- The words of a short text in every spelling, for the indexes on names, files, comments and tasks. In
-- plpgsql, like the functions it calls: PostgreSQL keeps their plans, where it plans an SQL function inside
-- another again for every row. It keeps the search path of now, because a restore builds the indexes
-- without one.
CREATE OR REPLACE FUNCTION search_vector(t text) RETURNS tsvector
    LANGUAGE plpgsql IMMUTABLE STRICT PARALLEL SAFE SET search_path FROM CURRENT AS $$
BEGIN
    IF octet_length(t) = char_length(t) THEN
        RETURN to_tsvector('simple', t);
    END IF;
    RETURN search_folded_beside(to_tsvector('simple', search_split(t)));
END $$;

-- The text of a comment: what its document holds in text, in order.
CREATE OR REPLACE FUNCTION search_comment_text(body jsonb) RETURNS text
    LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
    RETURN (SELECT COALESCE(string_agg(t.part, ' ' ORDER BY t.place), '')
        FROM jsonb_array_elements_text(jsonb_path_query_array(body, '$.**.text')) WITH ORDINALITY t (part, place));

-- The words of a page in every spelling, or NULL when they are all as written already. A page whose
-- words would grow past what a tsvector holds keeps the words as written, and its save succeeds. Not
-- for parallel workers, which may not catch an error.
CREATE OR REPLACE FUNCTION search_other_words(title text, names text, body text) RETURNS tsvector
    LANGUAGE plpgsql IMMUTABLE STRICT AS $$
DECLARE
    apart text[] := ARRAY[search_split(title), search_split(names), search_split(body)];
    words tsvector;
    every tsvector;
BEGIN
    IF octet_length(title) = char_length(title) AND octet_length(names) = char_length(names)
        AND octet_length(body) = char_length(body) THEN
        RETURN NULL;
    END IF;
    -- A curly quote or a dash is no accent: most text of that kind has nothing to keep, and ends here.
    IF apart = ARRAY[title, names, body] AND search_fold(title) = lower(title) AND search_fold(names) = lower(names)
        AND search_fold(body) = lower(body) THEN
        RETURN NULL;
    END IF;
    words := setweight(to_tsvector('simple', apart[1]), 'A') || setweight(to_tsvector('simple', apart[2]), 'B')
        || setweight(to_tsvector('simple', apart[3]), 'C');
    every := search_folded_beside(words);
    IF every = words AND apart = ARRAY[title, names, body] THEN
        RETURN NULL;
    END IF;
    RETURN every;
EXCEPTION WHEN program_limit_exceeded THEN
    RETURN NULL;
END $$;

-- An excerpt of a text with the words marked as they are written. PostgreSQL marks the words as they
-- were typed. Where it finds none of them, finder, a regular expression of their other spellings, says
-- which part to show, and the application marks them there.
CREATE OR REPLACE FUNCTION search_excerpt(t text, words tsquery, finder text) RETURNS text
    LANGUAGE sql STABLE PARALLEL SAFE
    RETURN (SELECT CASE WHEN f.place = 0 THEN f.marked
            WHEN f.place <= 100 THEN left(t, 300)
            ELSE '… ' || regexp_replace(substr(t, f.place - 100, 300), '^\S{0,24}\s+', '') END
        FROM (SELECT h.marked, CASE WHEN finder = '' OR position('[[[' IN h.marked) > 0 THEN 0
                ELSE regexp_instr(t, finder, 1, 1, 0, 'i') END AS place
              FROM (SELECT ts_headline('simple', t, words,
                'StartSel=[[[, StopSel=]]], MaxFragments=2, MaxWords=25, MinWords=8, FragmentDelimiter=" … "') AS marked) h) f);

-- In the order in which a save writes the three tables, so those two cannot wait for each other. A search
-- reads them in another order: when PostgreSQL ends the migration for it, that runs again.
ALTER TABLE search_pages ADD COLUMN IF NOT EXISTS other_words tsvector;
ALTER TABLE search_documents ADD COLUMN IF NOT EXISTS other_words tsvector;
ALTER TABLE search_working ADD COLUMN IF NOT EXISTS other_words tsvector;

CREATE OR REPLACE FUNCTION search_entry_spellings() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.other_words := search_other_words(NEW.title, NEW.attachment_names, NEW.body);
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION search_title_spellings() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.other_words := search_other_words(NEW.title, '', '');
    RETURN NEW;
END $$;

CREATE OR REPLACE TRIGGER search_documents_spellings BEFORE INSERT OR UPDATE OF title, body, attachment_names ON search_documents
    FOR EACH ROW EXECUTE FUNCTION search_entry_spellings();
CREATE OR REPLACE TRIGGER search_working_spellings BEFORE INSERT OR UPDATE OF title, body, attachment_names ON search_working
    FOR EACH ROW EXECUTE FUNCTION search_entry_spellings();
CREATE OR REPLACE TRIGGER search_pages_spellings BEFORE INSERT OR UPDATE OF title ON search_pages
    FOR EACH ROW EXECUTE FUNCTION search_title_spellings();

-- An installation without entries has nothing to bring up to date.
UPDATE search_state SET text_version = 3 WHERE text_version = 2 AND NOT EXISTS (SELECT 1 FROM search_documents);
