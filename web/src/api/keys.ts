/**
 * Query keys, shaped so that one change invalidates exactly the lists it
 * can affect. Every list of tasks starts with keys.taskLists, and nothing
 * else does: a change to a task can move it into or out of any of them (a
 * search's WHERE may test any column, a saved filter's too), so it
 * invalidates them all, and the task's own key, and nothing more
 * (refetch-gate.ts).
 */
export const keys = {
  me: ["me"] as const,
  /** The signed-in account's own access (GET /api/internal/access/mine). */
  ownAccess: ["access", "mine"] as const,
  /** Every account's access, for an owner (GET /api/internal/access). */
  access: ["access", "all"] as const,
  /** The server's public configuration (GET /api/v1/config), read once a page. */
  config: ["config"] as const,
  projects: ["projects"] as const,
  labels: (projectId: string) => ["labels", projectId] as const,
  /** The saved filters: not a task list (reading them runs no filter). */
  filters: ["filters"] as const,
  /** Every list of tasks: the Overview, a project's screen, a saved filter's tasks and every search. */
  taskLists: ["tasks"] as const,
  /** The Overview's sections and each project's open count (GET /api/internal/home). */
  home: ["tasks", "home"] as const,
  /** A project's screen's sections (GET /api/internal/projects/{id}/home). */
  projectHome: (projectId: string) => ["tasks", "project", projectId] as const,
  /** A saved filter's tasks, page by page (GET /api/v1/tasks?filter_id=…). */
  filterTasks: (filterId: string) => ["tasks", "filter", filterId] as const,
  /**
   * A search's results: a title search (q) or a clause (where), narrowed to
   * the project projectId, or null for none, so that a scoped search and
   * the same words unscoped are cached apart.
   */
  search: (mode: "q" | "where", text: string, projectId: string | null) =>
    ["tasks", "search", mode, text, projectId] as const,
  task: (taskId: string) => ["task", taskId] as const,
  comments: (taskId: string) => ["comments", taskId] as const,
};
