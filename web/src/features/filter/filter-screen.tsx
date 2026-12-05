import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo } from "react";

import { isApiError } from "@/api/errors";
import { useFilters, useMe } from "@/api/hooks";
import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { SavedFilter, Task } from "@/api/types.gen";
import { useFilterTasks } from "@/features/filter/use-filter-tasks";
import { HeadingCount } from "@/features/home/heading-count";
import { LoadFailure, SectionsLoading, useRefreshFailure } from "@/features/home/list-states";
import { SectionRule } from "@/features/home/section-rule";
import { useJustAdded } from "@/features/quick-add/just-added";
import { Results, ROW_HEIGHT } from "@/features/search/results";
import { FILTER_BUSY } from "@/features/search/search-screen";
import { WhereError } from "@/features/search/where-error";
import { ScreenHeading, useBehindTask } from "@/features/shell/screen-heading";
import { ScreenNotFound } from "@/features/views/screen-not-found";
import { messageOf } from "@/lib/report";
import { useLayout, type Layout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { useScreenSelection } from "@/slots/keyboard";
import { QuickAddSlot, type QuickAddScreen } from "@/slots/quick-add";
import { Button } from "@/ui/button";
import { VisuallyHidden } from "@/ui/visually-hidden";

/** Quick add's screen: the personal project, no date (phase 2 design 8, owner's decision). */
const FILTER_SCREEN: QuickAddScreen = { kind: "filter" };

/** "1 task", "1,000 tasks". */
function tasksText(n: number): string {
  return n === 1 ? "1 task" : `${n.toLocaleString("en-GB")} tasks`;
}

/** The heading's count: exact once every page is read, else how many so far. */
function countWords(n: number, complete: boolean): { shown: string; said: string } {
  const shown = n.toLocaleString("en-GB");
  return complete
    ? { shown, said: tasksText(n) }
    : { shown: `${shown} so far`, said: `${tasksText(n)} so far` };
}

/** The words of a run the server refused for the filter's text or size: its own, on filter_id. */
function refusalWords(err: unknown): string {
  if (!isApiError(err)) return "";
  const words = err.fields.filter_id?.[0] ?? err.message;
  return words.replace(/\.$/, "");
}

/**
 * A saved filter's screen (phase 2 design 6.6), at /filters/<id>, shown
 * afresh for each filter. Under the heading, the filter's name with the
 * count of its tasks, its clause as a section's rule is shown (one line, a
 * button that opens the whole); then quick add, adding to the personal
 * project, as the Overview's does: a task added here may not match the
 * filter, and shows in "Just added" until the list is read again; then one
 * list, the search's virtualised results, in a task list's default order.
 *
 * The tasks are the server's run of the saved text, read by the filter's
 * id (useFilterTasks), so the name and the rule come from the cached
 * filters and the list from the server: an edit elsewhere shows at the
 * next read. A filter the person's filters do not hold, or the server does
 * not find, is "Saved filter not found", and the filters are read again;
 * nothing is run for one the filters do not hold.
 *
 * When the run fails, the list's place says so, in one alert: a saved text
 * the server now refuses, or a run too long or too large, "This filter
 * doesn't run: <the server's words>.", and, for a refused text, its clause
 * with a caret where POST /filters/validate, which takes no filter turn,
 * finds the mistake; BUSY, the search's words and "Try again"; anything
 * else, report's words and "Try again".
 */
export function FilterScreen({ filterId }: { filterId: string }) {
  const layout = useLayout();
  const qc = useQueryClient();
  const behind = useBehindTask();
  const filters = useFilters();
  const filter = filters.data?.find((f) => f.id === filterId);
  const tasks = useFilterTasks(filterId, { enabled: filter !== undefined, behind });
  const listKey = useMemo(() => keys.filterTasks(filterId), [filterId]);
  const me = useMe().data;
  const completion = useRowCompletion();
  const justAdded = useJustAdded(listKey).ids;

  const list: Task[] = useMemo(() => tasks.data?.pages.flat() ?? [], [tasks.data]);
  // The keyboard's j, k, x and Enter move over the strip's rows, then the list's.
  const ids = useMemo(() => [...justAdded, ...list.map((t) => t.id)], [justAdded, list]);
  const taskOf = useCallback(
    (id: string) => list.find((t) => t.id === id) ?? qc.getQueryData<Task>(keys.task(id)),
    [list, qc],
  );
  const { selectedId } = useScreenSelection(ids, taskOf);
  const complete = !tasks.hasNextPage;
  const { hasNextPage, isFetching, fetchNextPage } = tasks;
  const onNearEnd = useCallback(() => {
    if (hasNextPage && !isFetching) void fetchNextPage({ cancelRefetch: false });
  }, [hasNextPage, isFetching, fetchNextPage]);

  const gone = isApiError(tasks.error) && tasks.error.kind === "not-found";
  const notHeld = filters.data !== undefined && filter === undefined && !filters.isFetching;
  // Gone: the lists that name it (the rail's) are read again.
  useEffect(() => {
    if (gone) void qc.invalidateQueries({ queryKey: keys.filters, exact: true });
  }, [gone, qc]);
  useRefreshFailure({
    isError: tasks.isError && !gone,
    data: tasks.data,
    error: tasks.error,
    errorUpdatedAt: tasks.errorUpdatedAt,
  });

  if (gone || notHeld) {
    return <ScreenNotFound title="Saved filter not found" line="This saved filter was deleted." />;
  }
  if (filter === undefined) {
    // The person's filters are still on their way, or could not be read.
    return filters.isError ? (
      <>
        <ScreenHeading title="Saved filter" />
        <LoadFailure
          error={filters.error}
          busy={filters.isFetching}
          onRetry={() => void filters.refetch()}
          layout={layout}
        />
      </>
    ) : (
      <div aria-busy="true" className="flex flex-col">
        <VisuallyHidden>Loading…</VisuallyHidden>
        <SectionsLoading layout={layout} />
      </div>
    );
  }

  let body;
  if (tasks.data && me) {
    body =
      list.length === 0 ? (
        <p className="text-muted">No tasks match this filter.</p>
      ) : (
        <Results
          tasks={list}
          today={me.today}
          layout={layout}
          selectedId={selectedId}
          completing={completion.completing}
          advanced={completion.advanced}
          onComplete={completion.onComplete}
          complete={complete}
          onNearEnd={onNearEnd}
          label="Tasks"
        />
      );
  } else if (tasks.isError) {
    body = (
      <RunFailure
        error={tasks.error}
        filter={filter}
        busy={tasks.isFetching}
        onRetry={() => void tasks.refetch()}
        layout={layout}
      />
    );
  } else {
    body = <Loading layout={layout} />;
  }

  const count = tasks.data ? countWords(list.length, complete) : null;
  return (
    <>
      <div className="flex flex-col">
        <ScreenHeading title={filter.name}>
          {count ? <HeadingCount shown={count.shown} said={count.said} /> : null}
        </ScreenHeading>
        <SectionRule name={filter.name} sql={filter.where} layout={layout} />
      </div>
      <QuickAddSlot
        layout={layout}
        selectedId={selectedId}
        screen={FILTER_SCREEN}
        listKey={listKey}
      />
      <div aria-busy={tasks.isFetching || undefined} className="flex flex-col">
        {body}
      </div>
    </>
  );
}

/**
 * A run of the filter that failed, in the list's place (design 6.6), one
 * alert. A refusal (VALIDATION_ERROR: the saved text no longer passes the
 * server's checks, or the run took too long or matched too many) says the
 * filter doesn't run, in the server's words; then, if POST /filters/validate
 * refuses the text too, the clause with a caret where it finds the
 * mistake. Nothing is offered to try again: the filter's text must change
 * first.
 */
function RunFailure({
  error,
  filter,
  busy,
  onRetry,
  layout,
}: {
  error: unknown;
  filter: SavedFilter;
  busy: boolean;
  onRetry(): void;
  layout: Layout;
}) {
  const refused = isApiError(error) && error.kind === "validation";
  // The check runs nothing and takes no filter turn; it is asked once a
  // refusal is shown, for the saved text as the cached filters hold it.
  const check = useQuery({
    queryKey: ["filter-check", filter.id, filter.where] as const,
    queryFn: () => api.validateFilter(filter.where),
    enabled: refused,
    staleTime: Infinity,
  });
  if (isApiError(error) && error.kind === "signed-out") return null;
  if (refused) {
    const mistake = check.data && !check.data.valid ? check.data.error : null;
    return (
      <div role="alert" className="flex flex-col gap-3">
        <p className="text-warn [overflow-wrap:anywhere]">
          This filter doesn&apos;t run: {refusalWords(error)}.
        </p>
        {mistake ? (
          <WhereError
            clause={filter.where}
            message={mistake.message}
            position={mistake.position}
            alert={false}
          />
        ) : null}
      </div>
    );
  }
  const busyTurn = isApiError(error) && error.kind === "busy";
  return (
    <div role="alert" className="flex flex-col items-start gap-3">
      <p className="text-warn">{busyTurn ? FILTER_BUSY : messageOf(error)}</p>
      <Button variant="plain" size={layout} disabled={busy} onClick={onRetry}>
        Try again
      </Button>
    </div>
  );
}

/** Rows' shapes while the filter is first run, so the list does not jump in (the search's). */
function Loading({ layout }: { layout: Layout }) {
  return (
    <div data-testid="filter-loading" aria-hidden="true" className="flex flex-col gap-px">
      {[0, 1, 2].map((i) => (
        <div
          key={i}
          data-placeholder=""
          className="rounded-sm bg-chip"
          style={{ height: ROW_HEIGHT[layout] - 1 }}
        />
      ))}
    </div>
  );
}
