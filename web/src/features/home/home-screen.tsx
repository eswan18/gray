import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useState } from "react";

import { isApiError } from "@/api/errors";
import { useHome } from "@/api/hooks";
import { keys } from "@/api/keys";
import type { DateString, Home, Task } from "@/api/types.gen";
import { Section } from "@/features/home/section";
import { useJustAdded } from "@/features/quick-add/just-added";
import { useDocumentTitle } from "@/lib/document-title";
import { useRowFocusKept } from "@/lib/focus-return";
import { messageOf } from "@/lib/report";
import { useLayout, type Layout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { ShortcutsHint, useHomeSelection } from "@/slots/keyboard";
import { QuickAddSlot } from "@/slots/quick-add";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { toast } from "@/ui/toast-store";
import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * The home screen's name as a person meets it: its visually hidden
 * heading, and the page's title. Tests elsewhere find the screen by it.
 */
export const HOME_NAME = "Home";

/** A new account's one line of help (design 5), by layout: on desktop quick add is above it; on a phone the add button opens it. */
export const EMPTY_HELP: Readonly<Record<Layout, string>> = {
  desktop:
    "Nothing yet. Add a task above: tasks with a date appear under Today and Coming up, the rest under Ready.",
  phone:
    "Nothing yet. Add one with the “Add a task” button: tasks with a date appear under Today and Coming up, the rest under Ready.",
};

/**
 * The ids of the rows on screen, in the order they are read: the "Just
 * added" strip's (above the sections, under quick add), then each
 * section's, a Coming up day's only while it is open.
 */
function rowIds(
  home: Home,
  openDays: ReadonlySet<DateString>,
  justAdded: readonly string[],
): string[] {
  return [...justAdded, ...sectionIds(home, openDays)];
}

function sectionIds(home: Home, openDays: ReadonlySet<DateString>): string[] {
  return home.sections.flatMap((s) =>
    s.tasks
      .filter(
        (t) => !s.group_by_day || (t.display_due_date !== null && openDays.has(t.display_due_date)),
      )
      .map((t) => t.id),
  );
}

/**
 * The home screen (design 5): quick add, then the server's sections in the
 * order it sends them, then on desktop "? for keyboard shortcuts". While the home is
 * first asked for, three placeholder bars, busy; when it fails, what went
 * wrong and "Try again"; when every section is empty, one line of help.
 * A refetch (after a change, or when the window regains focus, both
 * through the refetch gate) keeps the rows shown, marked busy, and a
 * refetch that fails keeps them and says so in a toast.
 */
export function HomeScreen() {
  const layout = useLayout();
  const home = useHome();
  const completion = useRowCompletion();
  const [openDays, setOpenDays] = useState<ReadonlySet<DateString>>(() => new Set());
  const justAdded = useJustAdded().ids;
  const ids = useMemo(
    () => (home.data ? rowIds(home.data, openDays, justAdded) : []),
    [home.data, openDays, justAdded],
  );
  const qc = useQueryClient();
  // A row's task as the screen has it now: a section's from the home, the
  // strip's from its own key.
  const taskOf = useCallback(
    (id: string): Task | undefined =>
      qc
        .getQueryData<Home>(keys.home)
        ?.sections.flatMap((s) => s.tasks)
        .find((t) => t.id === id) ?? qc.getQueryData<Task>(keys.task(id)),
    [qc],
  );
  const { selectedId } = useHomeSelection(ids, taskOf);
  useRowFocusKept(ids);
  useDocumentTitle(HOME_NAME);
  useRefreshFailure(home);

  const toggleDay = (date: DateString) =>
    setOpenDays((prev) => {
      const next = new Set(prev);
      if (!next.delete(date)) next.add(date);
      return next;
    });

  let content;
  if (home.data) {
    const data = home.data;
    content = data.sections.every((s) => s.count === 0) ? (
      <p className="text-muted">{EMPTY_HELP[layout]}</p>
    ) : (
      <div
        data-testid="home-sections"
        aria-busy={home.isFetching ? true : undefined}
        className={cn("flex flex-col", layout === "phone" ? "gap-[22px]" : "gap-[30px]")}
      >
        {data.sections.map((section) => (
          <Section
            key={section.key}
            section={section}
            today={data.today}
            layout={layout}
            selectedId={selectedId}
            completing={completion.completing}
            advanced={completion.advanced}
            onComplete={completion.onComplete}
            openDays={openDays}
            onToggleDay={toggleDay}
          />
        ))}
      </div>
    );
  } else if (home.isError) {
    content = (
      <div role="alert" className="flex flex-col items-start gap-3">
        <p>{messageOf(home.error)}</p>
        <Button
          variant="plain"
          size={layout}
          disabled={home.isFetching}
          onClick={() => void home.refetch()}
        >
          Try again
        </Button>
      </div>
    );
  } else {
    content = <Loading layout={layout} />;
  }

  return (
    <>
      <VisuallyHidden asChild>
        <h1>{HOME_NAME}</h1>
      </VisuallyHidden>
      <QuickAddSlot layout={layout} selectedId={selectedId} />
      {content}
      {layout === "desktop" && home.data ? <ShortcutsHint /> : null}
    </>
  );
}

/**
 * The first section's shape while the home is first asked for: a heading's
 * bar, the rule's, and a row's, so the column does not jump when the
 * sections arrive in their place.
 */
function Loading({ layout }: { layout: Layout }) {
  const bar = "rounded-sm bg-chip";
  return (
    <div data-testid="home-loading" aria-busy="true" className="flex flex-col">
      <VisuallyHidden>Loading your tasks…</VisuallyHidden>
      <div data-placeholder="" className={cn(bar, "h-3 w-24")} />
      <div data-placeholder="" className={cn(bar, "mt-2 mb-2 h-3 w-3/4")} />
      <div
        data-placeholder=""
        className={cn(bar, "w-full", layout === "phone" ? "h-[52px]" : "h-[38px]")}
      />
    </div>
  );
}

/**
 * When a refetch fails while rows are shown, they stay, and a toast says
 * the screen may be out of date, once per failure. Not when signed out
 * (the session gate shows sign-in) or unreachable (the offline banner
 * says so).
 */
function useRefreshFailure(home: ReturnType<typeof useHome>) {
  const failedWithData = home.isError && home.data !== undefined;
  const err = home.error;
  const at = home.errorUpdatedAt;
  useEffect(() => {
    if (!failedWithData) return;
    if (isApiError(err) && (err.kind === "signed-out" || err.kind === "unavailable")) return;
    toast.show({ title: "Couldn't refresh your tasks.", description: messageOf(err) });
  }, [failedWithData, err, at]);
}
