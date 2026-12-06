import type {
  Home,
  HomeDay,
  HomeSection,
  Project,
  ProjectHome,
  SavedFilter,
  Task,
  User,
} from "@/api/types.gen";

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

/**
 * A saved filter as the server sends one: a name and a clause, stored
 * exactly as given.
 */
export function savedFilter(overrides: Partial<SavedFilter> = {}): SavedFilter {
  return {
    id: nextId(),
    name: "Urgent",
    where: "priority = 1 AND completed_at IS NULL",
    position: null,
    created_at: CREATED,
    updated_at: CREATED,
    ...overrides,
  };
}

/**
 * The home's sections as the server sends them (store.HomeSections), with
 * nothing in them.
 */
const HOME_SECTIONS: readonly HomeSection[] = [
  {
    key: "overdue",
    name: "Overdue",
    sql: "due_date < CURRENT_DATE AND completed_at IS NULL",
    hide_when_empty: true,
    group_by_day: false,
  },
  {
    key: "today",
    name: "Today",
    sql: "due_date = CURRENT_DATE AND completed_at IS NULL",
    hide_when_empty: false,
    group_by_day: false,
  },
  {
    key: "ready",
    name: "Ready",
    sql: "is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)",
    hide_when_empty: false,
    group_by_day: false,
  },
  {
    key: "coming_up",
    name: "Coming up",
    sql: "due_date BETWEEN CURRENT_DATE + 1 AND CURRENT_DATE + 7 AND completed_at IS NULL",
    hide_when_empty: false,
    group_by_day: true,
  },
].map((s) => ({ ...s, count: 0, limit: 50, tasks: [], days: [] }));

/**
 * Later, the fifth section a project's screen has and the Overview has not
 * (phase 2 design 10.3), with nothing in it.
 */
const LATER: HomeSection = {
  key: "later",
  name: "Later",
  sql: "NOT is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)",
  count: 0,
  limit: 50,
  tasks: [],
  hide_when_empty: true,
  group_by_day: false,
  days: [],
};

/** A project's screen's sections as the server sends them: the home's four, then Later. */
const PROJECT_SECTIONS: readonly HomeSection[] = [...HOME_SECTIONS, LATER];

/** Tasks counted by their shown due date, in order of date. */
function daysOf(tasks: readonly Task[]): HomeDay[] {
  const days: HomeDay[] = [];
  for (const t of tasks) {
    if (t.display_due_date === null) continue;
    const day = days.find((d) => d.date === t.display_due_date);
    if (day) day.count += 1;
    else days.push({ date: t.display_due_date, count: 1 });
  }
  return days.sort((a, b) => (a.date < b.date ? -1 : a.date > b.date ? 1 : 0));
}

/**
 * One section of the home, the server's section of that key with
 * overrides: count defaults to how many tasks it is given, and Coming up's
 * days to its tasks counted by date.
 */
export function homeSection(overrides: Partial<HomeSection> & { key: string }): HomeSection {
  const base = PROJECT_SECTIONS.find((s) => s.key === overrides.key);
  if (!base) throw new Error(`fixtures: no home section ${overrides.key}`);
  const tasks = overrides.tasks ?? [];
  return {
    ...base,
    count: tasks.length,
    days: base.group_by_day ? daysOf(tasks) : [],
    ...overrides,
    tasks,
  };
}

/**
 * The home: the server's four sections, in order, each replaced by the one
 * given with its key; an account that has had a task, so that an empty one
 * is not a new account, which is welcomed instead (ever_had_task false).
 */
export function home(sections: HomeSection[] = [], overrides: Partial<Home> = {}): Home {
  return {
    today: "2026-12-03",
    sections: HOME_SECTIONS.map(
      (s) => sections.find((given) => given.key === s.key) ?? homeSection({ key: s.key }),
    ),
    open_counts: [],
    ever_had_task: true,
    ...overrides,
  };
}

/**
 * A project's screen (GET /api/internal/projects/{id}/home): the project
 * Work unless one is given, and the server's five sections, in order, each
 * replaced by the one given with its key.
 */
export function projectHome(
  sections: HomeSection[] = [],
  overrides: Partial<ProjectHome> = {},
): ProjectHome {
  return {
    today: "2026-12-03",
    project: project({ name: "Work" }),
    sections: PROJECT_SECTIONS.map(
      (s) => sections.find((given) => given.key === s.key) ?? homeSection({ key: s.key }),
    ),
    ...overrides,
  };
}
