import { useQuery } from "@tanstack/react-query";

import { keys } from "@/api/keys";
import { api } from "@/api/routes";

// Each a useQuery over its key and route function, passing the query's
// signal, so that a query TanStack cancels is aborted, queued or in flight.

export function useMe() {
  return useQuery({ queryKey: keys.me, queryFn: ({ signal }) => api.me(signal) });
}

/** The home screen, under keys.home: one of the task lists (keys.ts). */
export function useHome() {
  return useQuery({ queryKey: keys.home, queryFn: ({ signal }) => api.home(signal) });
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
