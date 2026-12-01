-- Roles, schemas and the PUBLIC revocations (spec 5.1, 5.2).
--
-- Roles are cluster-wide, so another database in the same cluster may
-- already have created them. Each is created only when missing, with no
-- password and NOLOGIN. Enabling gray_app's login is a manual, per-cluster step.

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'gray_app') THEN
        CREATE ROLE gray_app NOLOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOINHERIT;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'gray_views') THEN
        CREATE ROLE gray_views NOLOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOINHERIT;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'gray_filter') THEN
        CREATE ROLE gray_filter NOLOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOINHERIT;
    END IF;
END
$$;

-- Tables and functions live in gray; the public views live in api.
CREATE SCHEMA gray;
CREATE SCHEMA api;

REVOKE ALL ON SCHEMA gray, api FROM PUBLIC;

-- Functions the migrating role creates from now on are not callable by
-- PUBLIC; each migration grants EXECUTE per role (spec 5.3). This cannot be
-- scoped with IN SCHEMA gray: per-schema default privileges only add to the
-- global ones, so a per-schema REVOKE leaves PUBLIC's EXECUTE in place.
ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;

-- Membership, so the server can SET LOCAL ROLE gray_filter to run a filter.
GRANT gray_filter TO gray_app;

-- Only gray_app may call set_config, where the migrating role is allowed to
-- arrange that. A role that does not own set_config (Neon's owner, the test
-- owner) changes nothing here: Postgres only warns, or raises
-- insufficient_privilege, which is swallowed. Nothing may depend on this
-- succeeding (spec 5.1).
DO $$
BEGIN
    REVOKE EXECUTE ON FUNCTION pg_catalog.set_config(text, text, boolean) FROM PUBLIC;
    GRANT EXECUTE ON FUNCTION pg_catalog.set_config(text, text, boolean) TO gray_app;
EXCEPTION
    WHEN insufficient_privilege THEN
        NULL;
END
$$;
