-- Who may use Gray, beside its owners.
--
-- Identity has open registration, so an identity account is no reason to
-- let anyone in. The owners are OWNER_USER_IDS, in the server's
-- configuration; everyone else needs a row here whose standing is granted.
-- A signed-in account without one may ask for one (standing pending), and
-- an owner approves (granted), declines (declined) or later revokes
-- (revoked) it. A granted row says why it was granted: invited, an owner's
-- approval, is the only reason today; another, such as a paid
-- subscription, is one more value of grant_reason's CHECK, written by
-- whatever grants it, with no change to the row's shape.
--
-- A row is keyed by identity's sub, idp_user_id, in its canonical form, as
-- gray.users stores it, and never by a Gray user id: an account without
-- access has no Gray user, since sign-in creates one only once this row,
-- or the configuration, lets the account in. One row an account
-- (account_access_idp_user_id_key): asking again changes nothing.
--
-- What an account that is not let in may store here is bounded: its own
-- one row, a username of at most 100 characters taken from its verified
-- token (as gray.users.username), and a note of at most 500.
--
-- Who is asking. gray_app reaches this table in a transaction that names
-- an identity account rather than a Gray user: app.current_account, set by
-- the first statement of every transaction (internal/db's WithAccount and
-- WithOwner; empty otherwise), read through gray.current_account(); and
-- app.account_owner, set only by WithOwner, which the server calls only for
-- an owner's verified session, read through
-- gray.current_account_is_owner(). Like gray.current_user_id(), each is
-- NULL or false when its setting is missing or malformed, so every policy
-- here fails closed, and a transaction acting as a Gray user (WithUser)
-- sees and writes nothing of this table. A filter cannot set either:
-- gray_filter holds nothing on this table, and the filter's allowlist of
-- functions has no set_config.
--
-- The policies:
--   - an account sees its own row, and asks by inserting it, pending, with
--     the columns gray_app may insert (idp_user_id, username, note); the
--     standing's default is pending, and the policy holds it so;
--   - an owner sees every row and changes the standing, its reason and the
--     time it was decided, which are the only columns gray_app may update:
--     nothing ever rewrites whose row it is, its username or its note.
-- No DELETE, as everywhere; and no policy mentions deleted_at.
--
-- The migration creates a table and two functions, and changes no
-- existing table, policy or view, so it locks nothing anyone else holds.

CREATE FUNCTION gray.current_account() RETURNS text
LANGUAGE sql STABLE
RETURN CASE
    WHEN pg_catalog.pg_input_is_valid(
        pg_catalog.current_setting('app.current_account', true), 'pg_catalog.uuid')
    THEN pg_catalog.current_setting('app.current_account', true)::pg_catalog.uuid::pg_catalog.text
END;

CREATE FUNCTION gray.current_account_is_owner() RETURNS boolean
LANGUAGE sql STABLE
RETURN COALESCE(pg_catalog.current_setting('app.account_owner', true), '') = 'on'
    AND gray.current_account() IS NOT NULL;

REVOKE EXECUTE ON FUNCTION gray.current_account(), gray.current_account_is_owner() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION gray.current_account(), gray.current_account_is_owner() TO gray_app;

CREATE TABLE gray.account_access (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    deleted_at   timestamptz,
    idp_user_id  text        NOT NULL
        CONSTRAINT account_access_idp_user_id_key UNIQUE
        CONSTRAINT account_access_idp_user_id_canonical CHECK (
            CASE WHEN pg_input_is_valid(idp_user_id, 'uuid')
                THEN idp_user_id = idp_user_id::uuid::text
                ELSE false
            END),
    username     text
        CONSTRAINT account_access_username_length CHECK (char_length(username) BETWEEN 1 AND 100),
    note         text
        CONSTRAINT account_access_note_length CHECK (char_length(note) BETWEEN 1 AND 500),
    standing     text        NOT NULL DEFAULT 'pending'
        CONSTRAINT account_access_standing_check
        CHECK (standing IN ('pending', 'granted', 'declined', 'revoked')),
    grant_reason text
        CONSTRAINT account_access_grant_reason_check CHECK (grant_reason IN ('invited')),
    decided_at   timestamptz,
    CONSTRAINT account_access_granted_has_reason CHECK ((standing = 'granted') = (grant_reason IS NOT NULL)),
    CONSTRAINT account_access_decided_has_time CHECK ((standing = 'pending') = (decided_at IS NULL))
);

CREATE TRIGGER set_updated_at BEFORE UPDATE ON gray.account_access
    FOR EACH ROW EXECUTE FUNCTION gray.set_updated_at();

ALTER TABLE gray.account_access ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;

-- Like every policy, these never mention deleted_at, and have no TO clause.
CREATE POLICY account_access_select ON gray.account_access FOR SELECT
    USING (idp_user_id = gray.current_account() OR gray.current_account_is_owner());
CREATE POLICY account_access_insert ON gray.account_access FOR INSERT
    WITH CHECK (idp_user_id = gray.current_account() AND standing = 'pending');
CREATE POLICY account_access_update ON gray.account_access FOR UPDATE
    USING (gray.current_account_is_owner())
    WITH CHECK (gray.current_account_is_owner());

GRANT SELECT ON gray.account_access TO gray_app;
GRANT INSERT (idp_user_id, username, note) ON gray.account_access TO gray_app;
GRANT UPDATE (standing, grant_reason, decided_at) ON gray.account_access TO gray_app;
