import { useQuery, useQueryClient, type QueryKey } from "@tanstack/react-query";
import { useCallback } from "react";

import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { DateString, HomeSection, Task } from "@/api/types.gen";
import { Section, type SectionScope } from "@/features/home/section";
import { useBehindTask } from "@/features/shell/screen-heading";
import { useRowFocusKept } from "@/lib/focus-return";
import type { Layout } from "@/lib/use-layout";
import type { RowCompletion } from "@/slots/complete";
import { useHomeSelection } from "@/slots/keyboard";
import { cn } from "@/ui/cn";

/**
 * The Overview's data (GET /api/internal/home) for a screen built from it:
 * the Overview, Today and Upcoming. As useHome, but behind an open task
 * (useBehindTask) what is cached is not read again as the screen mounts:
 * no one is looking at it, and the list is read again with the others
 * after any change, through the refetch gate.
 */
export function useHomeList() {
  const behind = useBehindTask();
  return useQuery({
    queryKey: keys.home,
    queryFn: ({ signal }) => api.home(signal),
    ...(behind ? { refetchOnMount: false } : {}),
  });
}

/**
 * The ids of a screen's sections' rows, in the order they are read: each
 * section's, a Coming up day's only while it is open (openDays).
 */
export function sectionRowIds(
  sections: readonly HomeSection[],
  openDays: ReadonlySet<DateString>,
): string[] {
  return sections.flatMap((s) =>
    s.tasks
      .filter(
        (t) => !s.group_by_day || (t.display_due_date !== null && openDays.has(t.display_due_date)),
      )
      .map((t) => t.id),
  );
}

/**
 * The keyboard's selection over a screen's rows (ids, in reading order),
 * and focus kept among them when the focused row leaves (focus-return.ts).
 * A row's task is the one the screen shows now: a section's, from the
 * screen's list under listKey (a value with sections), else the "Just
 * added" strip's, from its own key. listKey must keep its identity from
 * one render to the next. Returns the selected row's id.
 */
export function useSectionSelection(listKey: QueryKey, ids: readonly string[]): string | null {
  const qc = useQueryClient();
  const taskOf = useCallback(
    (id: string): Task | undefined =>
      qc
        .getQueryData<{ sections: HomeSection[] }>(listKey)
        ?.sections.flatMap((s) => s.tasks)
        .find((t) => t.id === id) ?? qc.getQueryData<Task>(keys.task(id)),
    [qc, listKey],
  );
  const { selectedId } = useHomeSelection(ids, taskOf);
  useRowFocusKept(ids);
  return selectedId;
}

export interface SectionsProps {
  sections: readonly HomeSection[];
  today: DateString;
  layout: Layout;
  selectedId: string | null;
  completion: RowCompletion;
  /** The days of Coming up that are open: the screen holds them, so the keyboard's order can follow them. */
  openDays: ReadonlySet<DateString>;
  onToggleDay(date: DateString): void;
  /** A read of the list is on its way over the rows shown. */
  busy: boolean;
  /** The project the sections are narrowed to, on a project's screen. */
  scope?: SectionScope;
}

/**
 * A screen's sections, in the order given (the server's), each drawn as
 * the Overview draws one (section.tsx). The Overview, Today and a project's
 * screen are this with other sections.
 */
export function Sections({
  sections,
  today,
  layout,
  selectedId,
  completion,
  openDays,
  onToggleDay,
  busy,
  scope,
}: SectionsProps) {
  return (
    <div
      data-testid="home-sections"
      aria-busy={busy ? true : undefined}
      className={cn("flex flex-col", layout === "phone" ? "gap-[22px]" : "gap-[30px]")}
    >
      {sections.map((section) => (
        <Section
          key={section.key}
          section={section}
          today={today}
          layout={layout}
          selectedId={selectedId}
          completing={completion.completing}
          advanced={completion.advanced}
          onComplete={completion.onComplete}
          openDays={openDays}
          onToggleDay={onToggleDay}
          scope={scope}
        />
      ))}
    </div>
  );
}

/** A Coming up day opened or closed: the set of open days with date toggled. */
export function toggled(days: ReadonlySet<DateString>, date: DateString): ReadonlySet<DateString> {
  const next = new Set(days);
  if (!next.delete(date)) next.add(date);
  return next;
}
