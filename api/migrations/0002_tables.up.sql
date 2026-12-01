-- Tables and constraints (spec 6).
--
-- Every table has id, created_at, updated_at and deleted_at; updated_at is
-- kept by a BEFORE UPDATE trigger. Row-level security is enabled and forced
-- at the end, with no policies yet, so only a role that bypasses RLS can
-- read or write until 0003 adds them.
--
-- A task's children (task_events, task_labels, comments) carry its
-- project_id and reference tasks (id, project_id), so every policy tests one
-- column. ON UPDATE CASCADE carries a task's move to another project down to
-- them. task_labels also references labels (id, project_id), so a label can
-- only be attached to a task in its own project, and a task with a label
-- cannot move.

CREATE FUNCTION gray.set_updated_at() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END
$$;

-- users and projects reference each other, so the users -> projects foreign
-- key is added once projects exists.
CREATE TABLE gray.users (
    id                    uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    deleted_at            timestamptz,
    idp_user_id           text        NOT NULL UNIQUE,
    display_name          text,
    -- Must be a zone Postgres accepts. AT TIME ZONE raises
    -- invalid_parameter_value (22023) on an unknown zone, so the write fails
    -- with that error rather than a check violation.
    timezone              text        NOT NULL
        CONSTRAINT users_timezone_check CHECK ((now() AT TIME ZONE timezone) IS NOT NULL),
    personal_project_id   uuid,
    new_task_repeat_mode  text        NOT NULL DEFAULT 'schedule'
        CONSTRAINT users_new_task_repeat_mode_check
        CHECK (new_task_repeat_mode IN ('schedule', 'after_today', 'from_completion')),
    new_task_overdue_mode text        NOT NULL DEFAULT 'stay'
        CONSTRAINT users_new_task_overdue_mode_check
        CHECK (new_task_overdue_mode IN ('stay', 'bump_today', 'bump_next', 'expire'))
);

CREATE TABLE gray.projects (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    name       text        NOT NULL,
    created_by uuid        REFERENCES gray.users (id)
);

ALTER TABLE gray.users
    ADD CONSTRAINT users_personal_project_id_fkey
    FOREIGN KEY (personal_project_id) REFERENCES gray.projects (id);

CREATE TABLE gray.project_members (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    project_id uuid        NOT NULL REFERENCES gray.projects (id),
    user_id    uuid        NOT NULL REFERENCES gray.users (id),
    role       text        NOT NULL
        CONSTRAINT project_members_role_check CHECK (role IN ('owner', 'member')),
    UNIQUE (project_id, user_id)
);

CREATE TABLE gray.tasks (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    deleted_at      timestamptz,
    project_id      uuid        NOT NULL REFERENCES gray.projects (id),
    title           text        NOT NULL,
    description     text,
    priority        smallint    NOT NULL DEFAULT 4,
    due_date        date,
    due_time        time,
    ready_date      date,
    ready_lead_days integer,
    rrule           text,
    repeat_mode     text,
    overdue_mode    text        NOT NULL,
    completed_at    timestamptz,
    created_by      uuid        REFERENCES gray.users (id),
    parent_task_id  uuid        REFERENCES gray.tasks (id),
    position        text,
    assignee_id     uuid        REFERENCES gray.users (id),

    -- The target of the children's composite foreign keys.
    UNIQUE (id, project_id),

    CONSTRAINT tasks_priority_check CHECK (priority BETWEEN 1 AND 4),
    CONSTRAINT tasks_ready_lead_days_check CHECK (ready_lead_days >= 0),
    CONSTRAINT tasks_repeat_mode_check
        CHECK (repeat_mode IN ('schedule', 'after_today', 'from_completion')),
    CONSTRAINT tasks_overdue_mode_check
        CHECK (overdue_mode IN ('stay', 'bump_today', 'bump_next', 'expire')),

    -- A task is repeating when rrule is set and one-off when it is null.
    CONSTRAINT tasks_repeating_needs_due_date
        CHECK (rrule IS NULL OR due_date IS NOT NULL),
    CONSTRAINT tasks_repeating_needs_repeat_mode
        CHECK (rrule IS NULL OR repeat_mode IS NOT NULL),
    CONSTRAINT tasks_repeat_mode_repeating_only
        CHECK (repeat_mode IS NULL OR rrule IS NOT NULL),
    CONSTRAINT tasks_bump_next_repeating_only
        CHECK (overdue_mode <> 'bump_next' OR rrule IS NOT NULL),
    CONSTRAINT tasks_ready_date_one_off_only
        CHECK (ready_date IS NULL OR rrule IS NULL),
    CONSTRAINT tasks_ready_lead_days_repeating_only
        CHECK (ready_lead_days IS NULL OR rrule IS NOT NULL)
);

CREATE TABLE gray.task_events (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    deleted_at      timestamptz,
    task_id         uuid        NOT NULL,
    project_id      uuid        NOT NULL,
    kind            text        NOT NULL
        CONSTRAINT task_events_kind_check CHECK (kind IN ('completed', 'skipped')),
    occurrence_date date,
    occurred_at     timestamptz NOT NULL DEFAULT now(),
    actor_id        uuid        REFERENCES gray.users (id),
    CONSTRAINT task_events_task_fkey FOREIGN KEY (task_id, project_id)
        REFERENCES gray.tasks (id, project_id) ON UPDATE CASCADE
);

CREATE TABLE gray.labels (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    project_id uuid        NOT NULL REFERENCES gray.projects (id),
    name       text        NOT NULL,
    -- The target of task_labels' composite foreign key.
    UNIQUE (id, project_id)
);

-- Only live labels hold their name, so a deleted label's name can be reused.
CREATE UNIQUE INDEX labels_project_id_name_live_key
    ON gray.labels (project_id, name) WHERE deleted_at IS NULL;

CREATE TABLE gray.task_labels (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    task_id    uuid        NOT NULL,
    label_id   uuid        NOT NULL,
    project_id uuid        NOT NULL,
    CONSTRAINT task_labels_task_fkey FOREIGN KEY (task_id, project_id)
        REFERENCES gray.tasks (id, project_id) ON UPDATE CASCADE,
    CONSTRAINT task_labels_label_fkey FOREIGN KEY (label_id, project_id)
        REFERENCES gray.labels (id, project_id) ON UPDATE CASCADE
);

CREATE UNIQUE INDEX task_labels_task_id_label_id_live_key
    ON gray.task_labels (task_id, label_id) WHERE deleted_at IS NULL;

CREATE TABLE gray.comments (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    task_id    uuid        NOT NULL,
    project_id uuid        NOT NULL,
    author_id  uuid        REFERENCES gray.users (id),
    body       text        NOT NULL,
    CONSTRAINT comments_task_fkey FOREIGN KEY (task_id, project_id)
        REFERENCES gray.tasks (id, project_id) ON UPDATE CASCADE
);

CREATE TRIGGER set_updated_at BEFORE UPDATE ON gray.users
    FOR EACH ROW EXECUTE FUNCTION gray.set_updated_at();
CREATE TRIGGER set_updated_at BEFORE UPDATE ON gray.projects
    FOR EACH ROW EXECUTE FUNCTION gray.set_updated_at();
CREATE TRIGGER set_updated_at BEFORE UPDATE ON gray.project_members
    FOR EACH ROW EXECUTE FUNCTION gray.set_updated_at();
CREATE TRIGGER set_updated_at BEFORE UPDATE ON gray.tasks
    FOR EACH ROW EXECUTE FUNCTION gray.set_updated_at();
CREATE TRIGGER set_updated_at BEFORE UPDATE ON gray.task_events
    FOR EACH ROW EXECUTE FUNCTION gray.set_updated_at();
CREATE TRIGGER set_updated_at BEFORE UPDATE ON gray.labels
    FOR EACH ROW EXECUTE FUNCTION gray.set_updated_at();
CREATE TRIGGER set_updated_at BEFORE UPDATE ON gray.task_labels
    FOR EACH ROW EXECUTE FUNCTION gray.set_updated_at();
CREATE TRIGGER set_updated_at BEFORE UPDATE ON gray.comments
    FOR EACH ROW EXECUTE FUNCTION gray.set_updated_at();

ALTER TABLE gray.users           ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;
ALTER TABLE gray.projects        ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;
ALTER TABLE gray.project_members ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;
ALTER TABLE gray.tasks           ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;
ALTER TABLE gray.task_events     ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;
ALTER TABLE gray.labels          ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;
ALTER TABLE gray.task_labels     ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;
ALTER TABLE gray.comments        ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;
