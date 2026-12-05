import { api } from "@/api/routes";
import { keys } from "@/api/keys";
import { PAGE_SIZE, usePagedTasks } from "@/features/search/use-search";

/**
 * A saved filter's tasks (phase 2 design 6.6), page by page, under
 * keys.filterTasks: GET /api/v1/tasks?filter_id=<id>, so that the server
 * runs the saved text, never a copy the browser holds, and parses it again
 * first. Each page is a filter run, taking the person's one filter turn, so
 * it is read as the search's results are (usePagedTasks): a page of 1,000
 * at a time, the next as the list is scrolled near its end, and a refetch,
 * through the refetch gate, reading at most MAX_REFETCH_PAGES pages again.
 * Nothing is asked for until enabled (the filter is known to be the
 * person's); behind an open task, pages already here are not read again
 * as the screen mounts.
 */
export function useFilterTasks(filterId: string, { enabled = true, behind = false } = {}) {
  return usePagedTasks({
    queryKey: keys.filterTasks(filterId),
    page: (offset, signal) =>
      api.listTasks({ filter_id: filterId, limit: PAGE_SIZE, offset }, signal),
    enabled,
    behind,
  });
}
