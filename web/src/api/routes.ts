import { send } from "@/api/client";
import type {
  AccessDecision,
  AccessRequestCreate,
  AccountAccess,
  Comment,
  ErrorReport,
  FeedbackCreate,
  FilterCreate,
  FilterPatch,
  FilterValidation,
  Home,
  ImageRef,
  ImageUpload,
  Label,
  LabelCreate,
  LabelPatch,
  MoveResult,
  OwnAccess,
  Project,
  ProjectCreate,
  ProjectHome,
  ProjectPatch,
  PublicConfig,
  SavedFilter,
  Task,
  TaskCreate,
  TaskEvent,
  TaskListParams,
  TaskPatch,
  User,
  UserPatch,
} from "@/api/types.gen";

const v1 = "/api/v1";

/**
 * An id as one path segment. One that would make no segment at all ("",
 * "." or "..") is refused unsent, as the CLI's refSegment does: the URL
 * would name another route once its dot segments were resolved.
 */
function id(s: string): string {
  if (s === "" || s === "." || s === "..") {
    throw new Error("client: a request's id is not an id");
  }
  return encodeURIComponent(s);
}

/** A task list's parameters as a query: each only when it is set. */
export function listQuery(p: Partial<TaskListParams>): Record<string, string | number> {
  const q: Record<string, string | number> = {};
  if (p.limit) q.limit = p.limit;
  if (p.offset) q.offset = p.offset;
  if (p.sort) q.sort = p.sort;
  if (p.order) q.order = p.order;
  // An empty where or q is left out, as the CLI leaves out an empty where.
  if (p.where) q.where = p.where;
  if (p.filter_id) q.filter_id = p.filter_id;
  if (p.project_id) q.project_id = p.project_id;
  if (p.q) q.q = p.q;
  return q;
}

/**
 * The body of a complete or skip of t: the occurrence it acts on, the
 * task's stored due date (not the date shown, which a bumped task moves),
 * so that a second attempt is refused by the server's occurrence guard and
 * cannot act twice. An undated one-off names none.
 */
function occurrence(t: Task): { occurrence_date?: string } {
  return t.due_date ? { occurrence_date: t.due_date } : {};
}

/**
 * One function per route the app uses, typed with the generated types.
 * Each is async, so that a refusal before sending is a rejection too.
 */
export const api = {
  uploadImage: async (body: ImageUpload, signal?: AbortSignal) =>
    send<ImageRef>({ method: "POST", path: "/api/internal/images", kind: "once", body, signal }),
  me: async (signal?: AbortSignal) =>
    send<User>({ method: "GET", path: `${v1}/me`, kind: "read", signal }),
  updateMe: async (patch: UserPatch) =>
    send<User>({ method: "PATCH", path: `${v1}/me`, body: patch, kind: "repeatable" }),
  logout: async () =>
    send<void>({ method: "POST", path: `${v1}/logout`, kind: "once", empty: true }),
  /**
   * The server's public configuration: here, whether it passes reports on
   * (feedback). Public, touching no
   * database; read once a page (hooks.ts's configQuery).
   */
  config: async (signal?: AbortSignal) =>
    send<PublicConfig>({ method: "GET", path: `${v1}/config`, kind: "read", signal }),
  /**
   * A person's report of a problem or an idea: sent once,
   * never again by itself, since the server sends it on to Sentry; 204 only
   * once Sentry has taken it.
   */
  sendFeedback: async (body: FeedbackCreate) =>
    send<void>({ method: "POST", path: `${v1}/feedback`, body, kind: "once", empty: true }),
  /**
   * An error the app met (lib/error-reports.ts): the web app's
   * own route, sent once and never retried; 204 whether the server queued
   * it or a cap held it back.
   */
  reportError: async (body: ErrorReport) =>
    send<void>({ method: "POST", path: "/api/internal/errors", body, kind: "once", empty: true }),
  /**
   * The signed-in account's own access, whether or not it may use Gray:
   * the web app's own route, for a browser session only. The server
   * answers it without making a Gray user.
   */
  ownAccess: async (signal?: AbortSignal) =>
    send<OwnAccess>({ method: "GET", path: "/api/internal/access/mine", kind: "read", signal }),
  /**
   * Asks Gray's owners to let this account in. Asking again changes
   * nothing, so it may be sent again.
   */
  requestAccess: async (note: string) =>
    send<OwnAccess>({
      method: "POST",
      path: "/api/internal/access/mine",
      body: (note.trim() === "" ? {} : { note }) satisfies AccessRequestCreate,
      kind: "repeatable",
    }),
  /** Every account's access, the newest request first: an owner's alone. */
  accessList: async (signal?: AbortSignal) =>
    send<AccountAccess[]>({ method: "GET", path: "/api/internal/access", kind: "read", signal }),
  /**
   * An owner's decision on one account. The same decision again leaves
   * the account as it is, so it may be sent again.
   */
  decideAccess: async (accessId: string, decision: "approve" | "decline" | "revoke") =>
    send<AccountAccess>({
      method: "POST",
      path: `/api/internal/access/${id(accessId)}/decision`,
      body: { decision } satisfies AccessDecision,
      kind: "repeatable",
    }),
  /**
   * The home screen's sections. The web app's own route, not
   * the public API: outside /api/v1, unstable, and called by nothing else.
   */
  home: async (signal?: AbortSignal) =>
    send<Home>({ method: "GET", path: "/api/internal/home", kind: "read", signal }),
  /**
   * A project's screen: the home's sections scoped to
   * the project, and Later. The web app's own route, as home is; not found
   * unless the project is live and the caller is in it.
   */
  projectHome: async (projectId: string, signal?: AbortSignal) =>
    send<ProjectHome>({
      method: "GET",
      path: `/api/internal/projects/${id(projectId)}/home`,
      kind: "read",
      signal,
    }),
  projects: async (signal?: AbortSignal) =>
    send<Project[]>({
      method: "GET",
      path: `${v1}/projects`,
      query: { limit: 1000 },
      kind: "read",
      signal,
    }),
  // A project or a label from the pickers: a create, so sent once, never
  // again after an answer that does not say (the CLI's gray project add and
  // gray label add). The server trims the name; a label's must be free among
  // its project's live labels, a project's need not be.
  createProject: async (name: string) =>
    send<Project>({
      method: "POST",
      path: `${v1}/projects`,
      body: { name } satisfies ProjectCreate,
      kind: "once",
    }),
  labels: async (projectId: string, signal?: AbortSignal) =>
    send<Label[]>({
      method: "GET",
      path: `${v1}/projects/${id(projectId)}/labels`,
      query: { limit: 1000 },
      kind: "read",
      signal,
    }),
  createLabel: async (projectId: string, name: string) =>
    send<Label>({
      method: "POST",
      path: `${v1}/projects/${id(projectId)}/labels`,
      body: { name } satisfies LabelCreate,
      kind: "once",
    }),
  // Managing, as the CLI's gray project, label and filter
  // commands do it: a rename or an edit is a PATCH, repeatable, since
  // sending the same name twice leaves the same name; a create and a delete
  // are sent once, never again after an answer that does not say. A delete
  // is answered 204. The server has no undelete for any of the three.
  updateProject: async (projectId: string, patch: ProjectPatch) =>
    send<Project>({
      method: "PATCH",
      path: `${v1}/projects/${id(projectId)}`,
      body: patch,
      kind: "repeatable",
    }),
  /** Soft-deletes the project; its tasks, labels and comments go with it. The personal project is refused (400). */
  deleteProject: async (projectId: string) =>
    send<void>({
      method: "DELETE",
      path: `${v1}/projects/${id(projectId)}`,
      kind: "once",
      empty: true,
    }),
  updateLabel: async (labelId: string, patch: LabelPatch) =>
    send<Label>({
      method: "PATCH",
      path: `${v1}/labels/${id(labelId)}`,
      body: patch,
      kind: "repeatable",
    }),
  /** Soft-deletes the label and, in the same transaction, takes it off every task; the tasks stay. */
  deleteLabel: async (labelId: string) =>
    send<void>({
      method: "DELETE",
      path: `${v1}/labels/${id(labelId)}`,
      kind: "once",
      empty: true,
    }),
  task: async (taskId: string, signal?: AbortSignal) =>
    send<Task>({ method: "GET", path: `${v1}/tasks/${id(taskId)}`, kind: "read", signal }),
  listTasks: async (p: Partial<TaskListParams>, signal?: AbortSignal) =>
    send<Task[]>({ method: "GET", path: `${v1}/tasks`, query: listQuery(p), kind: "read", signal }),
  createTask: async (body: TaskCreate) =>
    send<Task>({ method: "POST", path: `${v1}/tasks`, body, kind: "once" }),
  updateTask: async (taskId: string, patch: TaskPatch) =>
    send<Task>({
      method: "PATCH",
      path: `${v1}/tasks/${id(taskId)}`,
      body: patch,
      kind: "repeatable",
    }),
  deleteTask: async (taskId: string) =>
    send<void>({
      method: "DELETE",
      path: `${v1}/tasks/${id(taskId)}`,
      kind: "once",
      empty: true,
    }),
  // Complete and skip name the occurrence they act on, so they are
  // repeatable; an undated one-off names none, and its completion is sent
  // once, as the CLI sends it. Use history.ts's actOnOccurrence, which adds
  // the CLI's check after a retry.
  completeTask: async (t: Task) =>
    send<Task>({
      method: "POST",
      path: `${v1}/tasks/${id(t.id)}/complete`,
      body: occurrence(t),
      kind: t.due_date ? "repeatable" : "once",
      guarded: Boolean(t.due_date),
    }),
  skipTask: async (t: Task) =>
    send<Task>({
      method: "POST",
      path: `${v1}/tasks/${id(t.id)}/skip`,
      body: occurrence(t),
      kind: t.due_date ? "repeatable" : "once",
      guarded: Boolean(t.due_date),
    }),
  reopenTask: async (taskId: string) =>
    send<Task>({ method: "POST", path: `${v1}/tasks/${id(taskId)}/reopen`, kind: "once" }),
  moveTask: async (taskId: string, projectId: string) =>
    send<MoveResult>({
      method: "POST",
      path: `${v1}/tasks/${id(taskId)}/move`,
      body: { project_id: projectId },
      kind: "once",
    }),
  setLabels: async (taskId: string, labelIds: string[]) =>
    send<Task>({
      method: "PUT",
      path: `${v1}/tasks/${id(taskId)}/labels`,
      body: { label_ids: labelIds },
      kind: "repeatable",
    }),
  events: async (taskId: string, limit: number, signal?: AbortSignal) =>
    send<TaskEvent[]>({
      method: "GET",
      path: `${v1}/tasks/${id(taskId)}/events`,
      query: { limit },
      kind: "read",
      signal,
    }),
  comments: async (taskId: string, signal?: AbortSignal) =>
    send<Comment[]>({
      method: "GET",
      path: `${v1}/tasks/${id(taskId)}/comments`,
      query: { limit: 1000 },
      kind: "read",
      signal,
    }),
  addComment: async (taskId: string, body: string) =>
    send<Comment>({
      method: "POST",
      path: `${v1}/tasks/${id(taskId)}/comments`,
      body: { body },
      kind: "once",
    }),
  /**
   * The caller's saved filters, by name in code point order as the server
   * lists them (gray filter list's order), the first 1,000.
   * Reading them runs no filter: a filter's tasks are listTasks with
   * its filter_id.
   */
  filters: async (signal?: AbortSignal) =>
    send<SavedFilter[]>({
      method: "GET",
      path: `${v1}/filters`,
      query: { limit: 1000 },
      kind: "read",
      signal,
    }),
  /** A saved filter: its name, and its clause stored exactly as given. */
  createFilter: async (body: FilterCreate) =>
    send<SavedFilter>({ method: "POST", path: `${v1}/filters`, body, kind: "once" }),
  updateFilter: async (filterId: string, patch: FilterPatch) =>
    send<SavedFilter>({
      method: "PATCH",
      path: `${v1}/filters/${id(filterId)}`,
      body: patch,
      kind: "repeatable",
    }),
  deleteFilter: async (filterId: string) =>
    send<void>({
      method: "DELETE",
      path: `${v1}/filters/${id(filterId)}`,
      kind: "once",
      empty: true,
    }),
  /**
   * Checks a clause as saving it would, running nothing, taking no filter
   * turn and touching no table. signal stops a check no longer wanted (the
   * filter's editor drops one when the text changes).
   */
  validateFilter: async (where: string, signal?: AbortSignal) =>
    send<FilterValidation>({
      method: "POST",
      path: `${v1}/filters/validate`,
      body: { where },
      kind: "repeatable",
      signal,
    }),
};
