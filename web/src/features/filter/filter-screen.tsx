import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router";

import { isApiError } from "@/api/errors";
import { useFilters, useMe } from "@/api/hooks";
import { keys } from "@/api/keys";
import { useRefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { SavedFilter, Task } from "@/api/types.gen";
import { useShownTasks } from "@/features/complete/completions";
import { useFilterTasks } from "@/features/filter/use-filter-tasks";
import { HeadingCount } from "@/features/home/heading-count";
import { LoadFailure, useRefreshFailure } from "@/features/home/list-states";
import { SectionQuery } from "@/features/home/section-query";
import { arrivedToEdit } from "@/features/manage/edit-entry";
import { FilterEditor, filterDraftName } from "@/features/manage/filter-editor";
import { filterQuestion } from "@/features/manage/questions";
import { deleteFilter } from "@/features/manage/writes";
import { useJustAdded } from "@/features/quick-add/just-added";
import { Results } from "@/features/search/results";
import { FILTER_BUSY } from "@/features/search/search-screen";
import { WhereError } from "@/features/search/where-error";
import { tasksText } from "@/features/rail/rail-model";
import { ScreenHeading, useBehindTask } from "@/features/shell/screen-heading";
import { Slab } from "@/features/shell/slab";
import { ConfirmDialog } from "@/features/task/confirm-dialog";
import { ScreenNotFound } from "@/features/views/screen-not-found";
import { readDraft } from "@/lib/drafts";
import { messageOf } from "@/lib/report";
import { useLayout, type Layout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { useScreenSelection } from "@/features/keyboard/keyboard";
import { QuickAddSlot, type QuickAddScreen } from "@/slots/quick-add";
import { Button } from "@/ui/button";
import { toast } from "@/ui/toast-store";
import { Skeleton, SkeletonRows } from "@/ui/skeleton";
import { HeadingBar } from "@/features/shell/pending";

/** The toast after a saved filter is deleted from its own screen. */
export function deletedFilterToast(name: string): string {
  return `Deleted the filter “${name}”`;
}

/** Quick add's screen: the personal project, no date (the owner's decision). */
const FILTER_SCREEN: QuickAddScreen = { kind: "filter" };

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
 * A saved filter's screen, at /filters/<id>, shown
 * afresh for each filter. The heading, the filter's name, with the count
 * of its tasks and the info icon of its clause, as a section's query is
 * (SectionQuery), and Edit at the right; then quick add, adding to the personal
 * project, as the Overview's does: a task added here may not match the
 * filter, and shows in "Just added" until the list is read again; then one
 * list, the search's virtualised results, in a task list's default order.
 *
 * The tasks are the server's run of the saved text, read by the filter's
 * id (useFilterTasks), so the name and the clause come from the cached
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
  const editing = useEditing(filterId);
  const { editRef, openByHand } = editing;

  // Without the rows checked off and gone, until the lists are read again.
  const list = useShownTasks(useMemo(() => tasks.data?.pages.flat() ?? [], [tasks.data]));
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
        <Slab layout={layout}>
          <ScreenHeading title="Saved filter" />
        </Slab>
        <LoadFailure
          error={filters.error}
          busy={filters.isFetching}
          onRetry={() => void filters.refetch()}
          layout={layout}
        />
      </>
    ) : (
      <>
        <Slab layout={layout}>
          <HeadingBar />
        </Slab>
        <Loading layout={layout} />
      </>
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
        onEdit={editing.open ? undefined : openByHand}
        layout={layout}
      />
    );
  } else {
    body = <Loading layout={layout} />;
  }

  const count = tasks.data ? countWords(list.length, complete) : null;
  // A refused saved text's alert has its own Edit filter: the heading's is left out.
  const refused = !tasks.data && isApiError(tasks.error) && tasks.error.kind === "validation";
  const quickAdd =
    layout === "desktop" ? (
      <QuickAddSlot
        layout={layout}
        selectedId={selectedId}
        screen={FILTER_SCREEN}
        listKey={listKey}
        part="field"
      />
    ) : undefined;
  return (
    <>
      {editing.open ? (
        <Slab
          layout={layout}
          below={
            <div className="mt-4">
              <FilterEditor
                filter={filter}
                layout={layout}
                focusOnOpen={editing.focus}
                onSaved={editing.close}
                onCancel={editing.close}
                onGone={editing.close}
              />
            </div>
          }
          aside={quickAdd}
        >
          <div className="flex items-center justify-between gap-3">
            <ScreenHeading title="Edit filter" />
            <DeleteFilter filter={filter} layout={layout} />
          </div>
        </Slab>
      ) : (
        <Slab
          layout={layout}
          line={count ? <HeadingCount shown={count.said} said={count.said} /> : undefined}
          aside={quickAdd}
        >
          <div className="flex items-start justify-between gap-3">
            <div className="min-w-0">
              <ScreenHeading title={filter.name}>
                <SectionQuery
                  name={filter.name}
                  sql={filter.where}
                  layout={layout}
                  place="screen"
                />
              </ScreenHeading>
            </div>
            {refused ? null : (
              <Button
                ref={editRef}
                variant="plain"
                size={layout}
                aria-label="Edit filter"
                onClick={openByHand}
                className={layout === "phone" ? "-my-1.5" : ""}
              >
                Edit
              </Button>
            )}
          </div>
        </Slab>
      )}
      <QuickAddSlot
        layout={layout}
        selectedId={selectedId}
        screen={FILTER_SCREEN}
        listKey={listKey}
        part="strip"
      />
      <div aria-busy={tasks.isFetching || undefined} className="flex flex-col">
        {body}
      </div>
    </>
  );
}

/**
 * Whether the filter's editor is open on its screen,
 * and how it opens and closes. It opens of itself when Manage's "Edit…"
 * brought the person (arrivedToEdit: focus in the name), or when a draft
 * of its clause was kept from before a reload or a sign-in's round trip
 * (focus left where it is); by hand from Edit, or the refused text's Edit
 * filter (focus in the name). Closed (saved, cancelled, or the filter
 * found deleted), focus goes back to Edit.
 */
function useEditing(filterId: string) {
  const location = useLocation();
  const [state, setState] = useState<{ open: boolean; focus: boolean }>(() => {
    if (arrivedToEdit(location.state)) return { open: true, focus: true };
    return { open: readDraft(filterDraftName({ id: filterId })) !== "", focus: false };
  });
  const editRef = useRef<HTMLButtonElement>(null);
  const focusEdit = useRef(false);
  useEffect(() => {
    if (state.open || !focusEdit.current) return;
    focusEdit.current = false;
    editRef.current?.focus();
  }, [state.open]);
  return {
    open: state.open,
    focus: state.focus,
    editRef,
    openByHand: () => setState({ open: true, focus: true }),
    close: () => {
      focusEdit.current = true;
      setState({ open: false, focus: false });
    },
  };
}

/**
 * "Delete filter…", beside the heading while the editor is open: it
 * asks first (Cancel focused), and, deleted, the
 * screen leaves for the Overview in the address's place, before the caches
 * forget the filter, with a toast.
 */
function DeleteFilter({ filter, layout }: { filter: SavedFilter; layout: Layout }) {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const navigate = useNavigate();
  const [asking, setAsking] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const question = filterQuestion(filter.name);
  return (
    <>
      <Button
        ref={button}
        variant="ghost"
        size={layout}
        onClick={() => setAsking(true)}
        className="shrink-0 text-warn"
      >
        Delete filter…
      </Button>
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={question.title}
        description={question.description}
        confirmLabel={question.confirm}
        danger
        onConfirm={() =>
          void deleteFilter({ qc, gate }, filter, async (already) => {
            await navigate("/", { replace: true, flushSync: true });
            if (!already) toast.show({ title: deletedFilterToast(filter.name) });
          })
        }
        layout={layout}
        returnFocus={button}
      />
    </>
  );
}

/**
 * A run of the filter that failed, in the list's place, one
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
  onEdit,
  layout,
}: {
  error: unknown;
  filter: SavedFilter;
  busy: boolean;
  onRetry(): void;
  /** Opens the filter's editor, for a text the server refuses; left out while it is open. */
  onEdit?(): void;
  layout: Layout;
}) {
  const refused = isApiError(error) && error.kind === "validation";
  // The check runs nothing and takes no filter turn; it is asked once a
  // refusal is shown, for the saved text as the cached filters hold it.
  const check = useQuery({
    queryKey: ["filter-check", filter.id, filter.where] as const,
    queryFn: ({ signal }) => api.validateFilter(filter.where, signal),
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
        {onEdit ? (
          <Button variant="plain" size={layout} onClick={onEdit} className="self-start">
            Edit filter
          </Button>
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

/** Rows' shapes while the list is first asked for (ui/skeleton.tsx), so it does not jump in. */
function Loading({ layout }: { layout: Layout }) {
  return (
    <Skeleton label="Loading your tasks…" testId="filter-loading">
      <SkeletonRows layout={layout} count={6} />
    </Skeleton>
  );
}
