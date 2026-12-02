-- The identity service's username of each user, which GET /api/v1/me
-- answers.
--
-- The server sets it at sign-in from the access token's username claim:
-- identity signs every access token it issues (ES256), and reads the
-- username afresh from its own records at every code exchange and refresh,
-- so a rename reaches Gray within a token's hour, at the user's next
-- lookup. It is identity's, not the user's: PATCH /api/v1/me does not take
-- it, and the server refuses a member a request type does not have.
--
-- NULL is unknown: a user who has not signed in since this migration, or
-- one whose username the server would not store (more than 100 characters,
-- blank, or holding a character that is not printable; the server stores
-- NULL rather than a cut or cleaned name, which could be someone else's).
-- An empty username is never stored. 100 characters is far above
-- identity's own rule for new usernames (3 to 50 of [A-Za-z0-9_]).
--
-- gray_app writes it through a column grant, as the user whose row it is,
-- rather than through gray.ensure_user, so no SECURITY DEFINER function
-- changes. Sign-in runs, in a transaction whose current user is the user
-- it has just found or created, UPDATE gray.users SET username = ... WHERE
-- id = gray.current_user_id(); the users_update policy lets a transaction
-- change its own user's row and no other. The grant is safe because a
-- username decides nothing: a row belongs to its user by id, sign-in finds
-- the user by idp_user_id, and the allowlist compares identity's sub, none
-- of which gray_app may change. A server bug could at worst change the
-- name a user is shown, on that user's own row.
--
-- A filter cannot reach it: api.tasks is unchanged, gray_filter holds
-- nothing on gray.users, and gray.tasks_computed reads gray.users only for
-- the time zone.

ALTER TABLE gray.users ADD COLUMN username text
    CONSTRAINT users_username_length CHECK (char_length(username) BETWEEN 1 AND 100);

GRANT UPDATE (username) ON gray.users TO gray_app;
