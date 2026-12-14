-- A draft belongs to its uploader. Saving text binds the image exactly
-- once, to a task description or to one comment. Read through the task's
-- policy so that moving it changes access even for the uploader.
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
DO $$
DECLARE
    deadline timestamptz := clock_timestamp() + interval '30 seconds';
BEGIN
    LOOP
        BEGIN
            LOCK TABLE gray.users, gray.tasks, gray.comments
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

CREATE TABLE gray.images (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    created_by uuid NOT NULL REFERENCES gray.users(id),
    task_id    uuid REFERENCES gray.tasks(id),
    comment_id uuid REFERENCES gray.comments(id),
    media_type text NOT NULL CONSTRAINT images_media_type CHECK (media_type IN ('image/png', 'image/jpeg')),
    data       bytea,
    CONSTRAINT images_data CHECK (
        (deleted_at IS NULL) = (data IS NOT NULL) AND octet_length(data) BETWEEN 1 AND 737280)
);
CREATE INDEX images_creator_idx ON gray.images (created_by) WHERE deleted_at IS NULL;
CREATE INDEX images_task_idx ON gray.images (task_id, comment_id) WHERE task_id IS NOT NULL AND deleted_at IS NULL;
CREATE INDEX images_comment_idx ON gray.images (comment_id) WHERE comment_id IS NOT NULL AND deleted_at IS NULL;

-- Only a draft can acquire a parent. Retain the row on removal, but
-- release the bytes. Neither the bytes nor their type are writable.
CREATE FUNCTION gray.guard_image() RETURNS trigger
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
    IF NEW.deleted_at IS NOT NULL THEN
        NEW.data := NULL;
    END IF;
    RETURN NEW;
END
$$;
REVOKE EXECUTE ON FUNCTION gray.guard_image() FROM PUBLIC;
CREATE TRIGGER guard_image BEFORE UPDATE ON gray.images
    FOR EACH ROW EXECUTE FUNCTION gray.guard_image();
CREATE TRIGGER set_updated_at BEFORE UPDATE ON gray.images
    FOR EACH ROW EXECUTE FUNCTION gray.set_updated_at();

ALTER TABLE gray.images ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;
CREATE POLICY images_insert ON gray.images FOR INSERT
    WITH CHECK (created_by = gray.current_user_id() AND task_id IS NULL AND comment_id IS NULL);
-- Scalar lookup by task id, never a scan of all visible tasks.
CREATE POLICY images_select ON gray.images FOR SELECT USING (
    CASE WHEN task_id IS NULL THEN created_by = gray.current_user_id()
         ELSE (SELECT true FROM gray.tasks t WHERE t.id = images.task_id) END);
CREATE POLICY images_update ON gray.images FOR UPDATE USING (
    CASE WHEN task_id IS NULL THEN created_by = gray.current_user_id()
         ELSE (SELECT true FROM gray.tasks t WHERE t.id = images.task_id) END)
WITH CHECK (
    CASE WHEN task_id IS NULL THEN created_by = gray.current_user_id()
         ELSE (SELECT true FROM gray.tasks t WHERE t.id = images.task_id) END);

GRANT SELECT ON gray.images TO gray_app;
GRANT INSERT (created_by, media_type, data) ON gray.images TO gray_app;
GRANT UPDATE (task_id, comment_id, deleted_at) ON gray.images TO gray_app;
