import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";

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
 * A search's results, page by page, under keys.search: one of the task
 * lists (keys.ts), so it is refetched after every change and when the app
 * regains focus, through the refetch gate, like the home. While a new
 * search is asked for, the last one's results stay shown (marked busy),
 * so the screen does not jump as the person types. Nothing is asked for
 * while input is null.
 */
export function useSearchResults(input: SearchInput | null) {
  const mode = input?.mode ?? "q";
  const text = input === null ? "" : input.mode === "q" ? input.q : input.where;
  return useInfiniteQuery({
    queryKey: keys.search(mode, text),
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
  });
}
