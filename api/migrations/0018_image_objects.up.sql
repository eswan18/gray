-- Deployed environments keep only the size and UUID of each object.
-- Existing inline images, local development and isolated previews retain
-- the original representation. A row can never switch between the two.
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
DO $$
DECLARE
    deadline timestamptz := clock_timestamp() + interval '30 seconds';
BEGIN
    LOOP
        BEGIN
            LOCK TABLE gray.users, gray.images
                IN ACCESS EXCLUSIVE MODE NOWAIT;
            RETURN;
        EXCEPTION WHEN lock_not_available THEN
            IF clock_timestamp() >= deadline THEN
                RAISE lock_not_available USING
                    MESSAGE = 'gave up locking the tables after 30 seconds: ' || SQLERRM;
            END IF;
            PERFORM pg_sleep(0.05);
        END;
    END LOOP;
END
$$;

ALTER TABLE gray.images
    ADD COLUMN object_size integer,
    ADD COLUMN removed_by uuid REFERENCES gray.users(id),
    ADD COLUMN purged_at timestamptz,
    DROP CONSTRAINT images_data,
    ADD CONSTRAINT images_data CHECK (
        CASE WHEN object_size IS NULL THEN
            (deleted_at IS NULL) = (data IS NOT NULL) AND octet_length(data) BETWEEN 1 AND 737280
        ELSE data IS NULL AND object_size BETWEEN 1 AND 737280 END
        AND (purged_at IS NULL OR deleted_at IS NOT NULL)
    );

-- Retire objects in the parent transaction. Physical deletion happens
-- after commit and can be retried without letting a caller see another
-- user's pending removals.
CREATE INDEX images_cleanup_idx ON gray.images (removed_by, deleted_at)
    WHERE removed_by IS NOT NULL AND purged_at IS NULL;

CREATE OR REPLACE FUNCTION gray.guard_image() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.task_id IS NOT NULL AND
        (OLD.task_id, OLD.comment_id) IS DISTINCT FROM (NEW.task_id, NEW.comment_id) THEN
        RAISE insufficient_privilege;
    END IF;
    IF NEW.comment_id IS NOT NULL AND OLD.comment_id IS NULL AND NOT EXISTS (
        SELECT 1 FROM gray.comments c WHERE c.id = NEW.comment_id AND c.task_id = NEW.task_id
            AND c.author_id = gray.current_user_id() AND c.deleted_at IS NULL
    ) THEN
        RAISE insufficient_privilege;
    END IF;
    IF OLD.deleted_at IS NOT NULL AND NEW.deleted_at IS NULL THEN
        RAISE insufficient_privilege;
    END IF;
    IF NEW.deleted_at IS NOT NULL THEN
        IF OLD.deleted_at IS NULL AND OLD.object_size IS NOT NULL THEN
            NEW.removed_by := gray.current_user_id();
        END IF;
        NEW.data := NULL;
    END IF;
    RETURN NEW;
END
$$;

GRANT INSERT (object_size) ON gray.images TO gray_app;
GRANT UPDATE (purged_at) ON gray.images TO gray_app;
