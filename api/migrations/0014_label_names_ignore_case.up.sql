-- A project's live labels have names unique ignoring case.
--
-- Until now the live unique index labels_project_id_name_live_key compared
-- names exactly, so a project could hold Urgent and urgent at once. Typed
-- task entry, in gray and in the web app, matches a +name or #name word to
-- a label ignoring case (internal/cli/typed, Key), so the word named both,
-- and stayed in the title with a note that it was ambiguous. The owner's
-- decision is that a project's live labels never share a name ignoring
-- case.
--
-- "The same name" is what typed entry's Key makes of a name, in the same
-- order, so that no two names the database tells apart are one word to
-- typed entry:
--
--   normalize(name, NFC)   Unicode's composed form, so that an accent
--                          typed as a combining mark is the accented
--                          letter;
--   regexp_replace, btrim  each run of white space one space, and none
--                          around the name: white space is the 25 code
--                          points of Unicode's White_Space property, Go's
--                          unicode.IsSpace, each named in a bracket
--                          expression by its escape, so that no character
--                          class or collation decides it (the eight-digit
--                          \U form, which no editing tool turns into the
--                          invisible character);
--   casefold               Unicode's simple case folding, each code point
--                          to one: under the builtin C.UTF-8 locale of
--                          every Gray database (the safety check's
--                          collation: rule) casefold folds simply, as Key
--                          does, never fully: ß stays ß, never ss, and
--                          dotted capital I (U+0130), which has no simple
--                          folding, stays itself.
--
-- Key maps each code point to the least of its simple folding orbit and
-- casefold to the orbit's folded member, so two names fold alike under one
-- exactly when they fold alike under the other, for every character both
-- know. Postgres 18 reads Unicode 16 and Go's tables Unicode 15: for the
-- case pairs and compositions Unicode 16 added, the database folds names
-- alike that Key tells apart, never the reverse, so it is stricter, never
-- looser. lower() would be looser: it keeps final sigma, the micro sign,
-- the long s and the Greek iota subscript apart from the letters they
-- fold with. TestLabelKeyIsTypedEntrysKey (internal/clitest) compares the two
-- over every code point, every canonical decomposition and every white
-- space character, and names where they differ.
--
-- The rule is a unique index on the folded name, led by project_id and
-- partial on live labels, as 0002's exact one was, so that a deleted
-- label's name can be taken again. It replaces 0002's index, whose rule it
-- holds: two names equal exactly fold alike. Every plan that read labels
-- through the old index by project_id reads the new one so
-- (TestEveryStatementReadsOnlyTheCallersRows, in both statistics states).
-- The server checks first, reading the live label of the project whose
-- name folds alike (internal/store, createLabelTakenSQL and
-- renameLabelTakenSQL, with this expression character for character), so
-- that its refusal can name that label; the index is the guarantee.
--
-- normalize, regexp_replace, btrim and casefold are immutable, as an
-- index needs, and depend only on Postgres's Unicode tables. A major
-- upgrade to a Postgres of a newer Unicode can fold or compose a few
-- characters differently, chiefly ones Unicode 16 left unassigned (and,
-- as Unicode 16 did for U+FB05, a folding added between two existing
-- characters): the schema design, 6.6, says what to do then.
--
-- A database whose live labels already break the rule cannot take the
-- index. So step 1 counts them first and refuses with SQLSTATE 23505,
-- unique_violation, naming the index and saying how many, before Postgres
-- would refuse with a detail quoting one of the names. The file is one
-- transaction, so nothing of it is applied, and golang-migrate leaves
-- version 14 recorded as dirty, as for migration 12: only a lock failure
-- is recorded at the previous version again. The release before it keeps
-- serving. To repair: rename or delete all but one of each set (the
-- pre-flight query in docs/deploy-runbook.md, "Migration 14: label names
-- ignore case", lists them), record version 13 again as "When a migration
-- fails" in README.md says, and run the migration again. Labels are never
-- renamed or merged here: which name to keep is the person's.
--
-- 0. gray.labels is locked as migration 0012 locks it: one LOCK ...
--    NOWAIT, tried again every 50 ms while a request holds the table, for
--    at most 30 seconds, never queued ahead of every task read. If it gives
--    up, with 55P03, nothing is applied and internal/migrate records
--    version 13 again, not dirty, so that the migrate Job's retry starts it
--    over.
-- 1. The count of live labels that share a project and a folded name.
-- 2. The index, built under the lock: labels is small wherever this runs.
-- 3. 0002's exact index goes.

-- 0. Lock first, never queueing.
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
DO $$
DECLARE
    deadline timestamptz := clock_timestamp() + interval '30 seconds';
BEGIN
    LOOP
        BEGIN
            LOCK TABLE gray.labels IN ACCESS EXCLUSIVE MODE NOWAIT;
            RETURN;
        EXCEPTION WHEN lock_not_available THEN
            IF clock_timestamp() >= deadline THEN
                RAISE lock_not_available USING
                    MESSAGE = 'gave up locking the table after 30 seconds: ' || SQLERRM;
            END IF;
            PERFORM pg_sleep(0.05);
        END;
    END LOOP;
END
$$;

-- 1. No live labels that fold alike in one project.
DO $$
DECLARE
    clashing bigint;
BEGIN
    SELECT count(*) INTO clashing
    FROM (
        SELECT count(*) OVER (PARTITION BY project_id, casefold(btrim(regexp_replace(normalize(name, NFC),
            '[\t\n\v\f\r \U00000085\U000000a0\U00001680\U00002000\U00002001\U00002002\U00002003\U00002004\U00002005\U00002006\U00002007\U00002008\U00002009\U0000200a\U00002028\U00002029\U0000202f\U0000205f\U00003000]+',
            ' ', 'g'), ' '))) AS alike
        FROM gray.labels
        WHERE deleted_at IS NULL
    ) l
    WHERE alike > 1;
    IF clashing > 0 THEN
        RAISE unique_violation USING
            MESSAGE = clashing || ' live labels have the name of another live label of their project, ignoring case',
            HINT = 'Rename or delete all but one of each, then run the migration again '
                || '(docs/deploy-runbook.md, "Migration 14: label names ignore case").',
            SCHEMA = 'gray', TABLE = 'labels', CONSTRAINT = 'labels_project_id_folded_name_live_key';
    END IF;
END
$$;

-- 2. The rule.
CREATE UNIQUE INDEX labels_project_id_folded_name_live_key
    ON gray.labels (project_id, casefold(btrim(regexp_replace(normalize(name, NFC),
        '[\t\n\v\f\r \U00000085\U000000a0\U00001680\U00002000\U00002001\U00002002\U00002003\U00002004\U00002005\U00002006\U00002007\U00002008\U00002009\U0000200a\U00002028\U00002029\U0000202f\U0000205f\U00003000]+',
        ' ', 'g'), ' ')))
    WHERE deleted_at IS NULL;

-- 3. The exact index, which the new one subsumes.
DROP INDEX gray.labels_project_id_name_live_key;
