import { queryOptions, useQuery } from "@tanstack/react-query";

import { keys } from "@/api/keys";
import { api } from "@/api/routes";

// Each a useQuery over its key and route function, passing the query's
// signal, so that a query TanStack cancels is aborted, queued or in flight.
// A task list's key starts with keys.taskLists, so the app's query client
// holds its refetches while the refetch gate is (query-client.ts), and
// nothing here invalidates one: that is the gate's (refetch-gate.ts).

/**
 * The server's public configuration, read once a page and kept for the
 * page's life: it changes only with a deploy, which a page left open
 * meets as a reload (lib/stale-bundle.ts). lib/error-reports.ts reads it
 * through the same query.
 */
export const configQuery = queryOptions({
  queryKey: keys.config,
  queryFn: ({ signal }) => api.config(signal),
  staleTime: Infinity,
  gcTime: Infinity,
});

/** The server's public configuration (configQuery). */
export function useConfig() {
  return useQuery(configQuery);
}

export function useMe() {
  return useQuery({ queryKey: keys.me, queryFn: ({ signal }) => api.me(signal) });
}

/**
 * How a screen reads its list. behind: the screen is the list behind an
 * open task (phase 2 design 6.9; features/shell/screen-heading.tsx's
 * useBehindTask), so what is cached is not read again as it mounts: no
 * one is looking at it, and every list is read again after any change,
 * through the refetch gate.
 */
export interface ListOptions {
  behind?: boolean;
}

/**
 * The Overview's sections and each project's open count, under keys.home:
 * one of the task lists (keys.ts), and the data of the Overview, Today and
 * Upcoming. With enabled false nothing is asked for, and what is cached is
 * still given: the rail and the phone's "Go to" read it only while they
 * show counts.
 */
export function useHome({
  enabled = true,
  behind = false,
}: { enabled?: boolean } & ListOptions = {}) {
  return useQuery({
    queryKey: keys.home,
    queryFn: ({ signal }) => api.home(signal),
    enabled,
    ...(behind ? { refetchOnMount: false } : {}),
  });
}

/**
 * A project's screen's sections, under keys.projectHome: one of the task
 * lists. Nothing is asked for without an id. A project the caller cannot
 * see (unknown, deleted, another account's) is the server's not found.
 */
export function useProjectHome(projectId: string, { behind = false }: ListOptions = {}) {
  return useQuery({
    queryKey: keys.projectHome(projectId),
    queryFn: ({ signal }) => api.projectHome(projectId, signal),
    enabled: projectId !== "",
    ...(behind ? { refetchOnMount: false } : {}),
  });
}

/**
 * The caller's projects. With enabled false nothing is asked for, and what
 * is cached is still given: typed entry reads them only for a project word.
 */
export function useProjects({ enabled = true }: { enabled?: boolean } = {}) {
  return useQuery({
    queryKey: keys.projects,
    queryFn: ({ signal }) => api.projects(signal),
    enabled,
  });
}

/**
 * The labels of projectId; nothing is asked for until there is one. With
 * enabled false nothing is asked for, and what is cached is still given:
 * a row's menu reads them only once its Labels opens.
 */
export function useLabels(
  projectId: string | undefined,
  { enabled = true }: { enabled?: boolean } = {},
) {
  return useQuery({
    queryKey: keys.labels(projectId ?? ""),
    queryFn: ({ signal }) => api.labels(projectId ?? "", signal),
    enabled: enabled && Boolean(projectId),
  });
}

/**
 * The caller's saved filters, by name as the server lists them, under
 * keys.filters: not a task list, so the refetch gate does not hold it.
 * With enabled false nothing is asked for, and what is cached is still
 * given.
 */
export function useFilters({ enabled = true }: { enabled?: boolean } = {}) {
  return useQuery({
    queryKey: keys.filters,
    queryFn: ({ signal }) => api.filters(signal),
    enabled,
  });
}

export function useTask(taskId: string) {
  return useQuery({
    queryKey: keys.task(taskId),
    queryFn: ({ signal }) => api.task(taskId, signal),
  });
}

export function useComments(taskId: string) {
  return useQuery({
    queryKey: keys.comments(taskId),
    queryFn: ({ signal }) => api.comments(taskId, signal),
  });
}
