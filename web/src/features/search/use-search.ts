import {
  infiniteQueryOptions,
  keepPreviousData,
  useInfiniteQuery,
  useQueryClient,
  type InfiniteData,
} from "@tanstack/react-query";

import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { FilterError, Task } from "@/api/types.gen";
import type { SearchInput } from "@/features/search/parse-input";

/**
 * How many tasks a page of results asks for: the most a task list gives
 * (ops.MaxLimit), so that one request answers nearly every search, and
 * the count it shows is exact. More pages follow as the list is scrolled
 * near its end.
 */
export const PAGE_SIZE = 1000;

/** A clause the server's check refused (POST /filters/validate): its kind, message and position. */
export class ClauseRefused extends Error {
  constructor(readonly refusal: FilterError) {
    super(refusal.message);
    this.name = "ClauseRefused";
  }
}

export const isClauseRefused = (e: unknown): e is ClauseRefused => e instanceof ClauseRefused;

/**
 * One page of a search's results. A title search is the task list's q; a
 * clause is its where, sent exactly as given, and is first checked with
 * POST /filters/validate, which costs no filter turn and says where a
 * mistake is: a clause it refuses is never run.
 */
async function page(input: SearchInput, offset: number, signal: AbortSignal): Promise<Task[]> {
  if (input.mode === "q") {
    return api.listTasks({ q: input.q, limit: PAGE_SIZE, offset }, signal);
  }
  if (offset === 0) {
    const check = await api.validateFilter(input.where);
    if (!check.valid) {
      throw new ClauseRefused(
        check.error ?? { kind: "invalid", message: "The clause was refused.", position: null },
      );
    }
  }
  return api.listTasks({ where: input.where, limit: PAGE_SIZE, offset }, signal);
}

/**
 * The most pages a refetch of a search reads again, from the first. A raw
 * WHERE clause takes the user's one filter turn for each page, up to 2
 * seconds each, and a refetch follows every change and the app regaining
 * focus: reading every page loaded would hold the turn for as many runs,
 * and another tab or the CLI would be told the server is busy. One page
 * answers nearly every search; a second keeps a list scrolled into its
 * second thousand steady. A list scrolled further is read again only so
 * far, and the rest as it is scrolled to again.
 */
export const MAX_REFETCH_PAGES = 2;

/**
 * A search's results, page by page, under keys.search: one of the task
 * lists (keys.ts), so it is refetched after every change and when the app
 * regains focus, through the refetch gate, like the home: the pages
 * loaded, up to MAX_REFETCH_PAGES. While a new search is asked for, the
 * last one's results stay shown (marked busy), so the screen does not
 * jump as the person types. Nothing is asked for while input is null.
 */
export function useSearchResults(input: SearchInput | null, { behind = false } = {}) {
  const mode = input?.mode ?? "q";
  const text = input === null ? "" : input.mode === "q" ? input.q : input.where;
  const qc = useQueryClient();
  // No search is narrowed to a project yet: its scope is null.
  const queryKey = keys.search(mode, text, null);
  const loaded = qc.getQueryData<InfiniteData<Task[], number>>(queryKey)?.pages.length ?? 1;
  const options = infiniteQueryOptions({
    queryKey,
    queryFn: ({ pageParam, signal }) =>
      input === null ? Promise.resolve([]) : page(input, pageParam, signal),
    enabled: input !== null,
    initialPageParam: 0,
    getNextPageParam: (last: Task[], _all: Task[][], lastOffset: number) =>
      last.length < PAGE_SIZE ? undefined : lastOffset + PAGE_SIZE,
    // The last results stay while the next search of the same kind is
    // asked for; a title search's never stand in for a clause's.
    placeholderData: (previous, previousQuery) =>
      previousQuery?.queryKey[2] === mode ? keepPreviousData(previous) : undefined,
    // Behind a task's sheet (search-screen.tsx's SearchBehind), results
    // already here are not read again as it mounts: no one is looking at
    // them, and a clause would take the person's filter turn for nothing.
    // The search itself, shown again by Back, reads them as ever.
    ...(behind ? { refetchOnMount: false } : {}),
  });
  // How many pages a refetch reads, from the first: TanStack's infinite
  // fetch reads its query's pages option (query-core's
  // infiniteQueryBehavior), which useInfiniteQuery's types leave out. Never
  // more than are loaded, or a refetch would read a page not yet asked for.
  // use-search.test.tsx counts the requests.
  return useInfiniteQuery(
    Object.assign(options, { pages: Math.min(Math.max(loaded, 1), MAX_REFETCH_PAGES) }),
  );
}
