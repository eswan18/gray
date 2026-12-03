import type { Project, Task, User } from "@/api/types.gen";

/**
 * Builders of complete server values, so a test states only what it is
 * about: task({ title: "Pay rent", priority: 1 }). Each returns every member
 * of its generated type, with the defaults a new task, user or project has.
 */

export const USER_ID = "0f000000-0000-4000-8000-000000000001";
export const PERSONAL_PROJECT_ID = "0f000000-0000-4000-8000-000000000002";

const CREATED = "2026-12-01T12:00:00Z";

let serial = 0;

/** A fresh id, distinct within the test file, whose first eight digits differ. */
export function nextId(): string {
  serial += 1;
  return `${(0xa0000000 + serial).toString(16)}-0000-4000-8000-000000000000`;
}

export function user(overrides: Partial<User> = {}): User {
  return {
    id: USER_ID,
    username: "owner",
    display_name: null,
    timezone: "UTC",
    personal_project_id: PERSONAL_PROJECT_ID,
    new_task_repeat_mode: "schedule",
    new_task_overdue_mode: "stay",
    today: "2026-12-03",
    ...overrides,
  };
}

export function project(overrides: Partial<Project> = {}): Project {
  return {
    id: nextId(),
    name: "Errands",
    is_personal: false,
    created_at: CREATED,
    updated_at: CREATED,
    ...overrides,
  };
}

export function task(overrides: Partial<Task> = {}): Task {
  const id = overrides.id ?? nextId();
  return {
    id,
    short_id: id.slice(0, 8),
    project_id: PERSONAL_PROJECT_ID,
    project_name: "Personal",
    title: "A task",
    description: null,
    priority: 4,
    due_date: null,
    display_due_date: null,
    due_time: null,
    ready_date: null,
    ready_lead_days: null,
    rrule: null,
    repeat_mode: null,
    overdue_mode: "stay",
    completed_at: null,
    labels: [],
    label_ids: [],
    is_overdue: false,
    is_ready: true,
    is_recurring: false,
    is_expired: false,
    parent_task_id: null,
    assignee_id: null,
    position: null,
    created_by: USER_ID,
    created_at: CREATED,
    updated_at: CREATED,
    ...overrides,
  };
}
