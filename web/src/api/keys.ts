/**
 * Query keys, shaped so that one change invalidates exactly the lists it
 * can affect. Every list of tasks starts with keys.taskLists, and nothing
 * else does: a change to a task can move it into or out of any of them (a
 * search's WHERE may test any column), so it invalidates them all, and the
 * task's own key, and nothing more (refetch-gate.ts).
 */
export const keys = {
  me: ["me"] as const,
  projects: ["projects"] as const,
  labels: (projectId: string) => ["labels", projectId] as const,
  /** Every list of tasks: the home screen and every search. */
  taskLists: ["tasks"] as const,
  home: ["tasks", "home"] as const,
  search: (mode: "q" | "where", text: string) => ["tasks", "search", mode, text] as const,
  task: (taskId: string) => ["task", taskId] as const,
  comments: (taskId: string) => ["comments", taskId] as const,
};
