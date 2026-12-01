-- A task's completed_at is no earlier than 1900-01-01 00:00 UTC.
--
-- A task may be created already completed, as an import would, and the
-- server refuses a completed_at in the future or before 1900. This holds the
-- same lower bound in the database, as tasks_due_date_range does for the due
-- date, so that a row written by other means cannot carry a timestamp
-- centuries away that every computation over it must then handle. NULL, an
-- incomplete task, passes, as it does every CHECK.
ALTER TABLE gray.tasks
    ADD CONSTRAINT tasks_completed_at_range
        CHECK (completed_at >= TIMESTAMPTZ '1900-01-01 00:00:00+00');
