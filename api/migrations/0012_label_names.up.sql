-- A label cannot be named like a relative date shortcut.
--
-- The command-line client reads +3d, +2w, +1m and +1y as dates: a plus,
-- digits and one unit letter, in either case. Typed task entry is to read
-- +name as a label, so a label named 3d would make +3d ambiguous. The
-- owner's decision is to forbid such names rather than resolve the
-- ambiguity in a parser: no live label is named one or more ASCII digits
-- followed by exactly one of d, w, m or y, in either case, and nothing
-- else. Then a plus, digits and a unit is always a date, and anything else
-- after a plus is a label. Any number of digits is refused, not only the
-- shortcut's 1 to 4, so that the rule does not move if the shortcut's
-- range does, and so that +12345d is a date too far to accept, never a
-- label. A name beginning with a plus is not refused: +3d as a label is
-- typed ++3d, a plus and then something that is not digits and a unit.
--
-- The regular expression names every character it accepts, the ten ASCII
-- digits and the eight letters, in bracket expressions of literal
-- characters, and is matched with ~, which is case-sensitive. A literal
-- character matches only itself, by code point, so the rule depends on no
-- collation or character class: not on \d or [[:digit:]], which under a
-- Unicode-aware collation may take digits of other scripts, not on a range
-- such as [0-9], and not on ~*, whose case folding is the collation's.
-- Without the n flag, ^ and $ match only at the ends of the string, never
-- at a newline. The server stores a name trimmed of white space and
-- refuses the same names in Go first (internal/rules,
-- IsDateShortcutName), with this rule as the database's guarantee for any
-- other write path; TestLabelNameRuleAgrees holds the two to the same
-- verdicts.
--
-- Only live labels are bound (deleted_at IS NULL), as only live labels
-- hold their names (labels_project_id_name_live_key). Postgres checks
-- every CHECK constraint against the new version of a row on any UPDATE,
-- whichever columns it sets, so a rule on every row would refuse the
-- soft-delete of a label that broke it; this one never refuses a
-- soft-delete, and a deleted label, which no request can see, rename or
-- bring back, keeps whatever name it had.
--
-- The constraint is added validated: every live label is checked now. A
-- live label already named so, in a live project or a deleted one, makes
-- this migration fail with SQLSTATE 23514, check_violation, naming
-- labels_name_not_a_date_shortcut. The file is one transaction, so nothing
-- of it is applied, and golang-migrate leaves version 12 recorded as
-- dirty: only a lock failure is recorded at the previous version again.
-- The release before it keeps serving. To repair: rename or delete each
-- such label (the pre-flight query in docs/deploy-runbook.md, "Migration
-- 12: label names", lists them), record version 11 again as "When a
-- migration fails" in README.md says, and run the migration again.
--
-- 0. gray.labels is locked as migration 0011 locks its tables, though the
--    rule asks it only of a migration that locks two tables or more: one
--    LOCK ... NOWAIT, tried again every 50 ms while a request holds the
--    table, for at most 30 seconds. ADD CONSTRAINT takes ACCESS EXCLUSIVE,
--    and queued for it, as a plain ALTER TABLE would, it would hold up
--    every new request that reads labels, every task read among them,
--    until the request before it finished. If it gives up, with 55P03,
--    nothing is applied and internal/migrate records version 11 again, not
--    dirty, so that the migrate Job's retry starts it over.
-- 1. The rule. Checking the table takes as long as reading it, which is
--    small wherever this runs.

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

-- 1. The rule.
ALTER TABLE gray.labels
    ADD CONSTRAINT labels_name_not_a_date_shortcut
    CHECK (deleted_at IS NOT NULL OR name !~ '^[0123456789]+[dDwWmMyY]$');
