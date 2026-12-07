import { useQueryClient, type QueryKey } from "@tanstack/react-query";
import { useCallback } from "react";

import { keys } from "@/api/keys";
import type { DateString, HomeSection, Task } from "@/api/types.gen";
import type { Beyond } from "@/features/home/beyond";
import { Section, type SectionScope } from "@/features/home/section";
import { useRowFocusKept } from "@/lib/focus-return";
import type { Layout } from "@/lib/use-layout";
import type { RowCompletion } from "@/slots/complete";
import { useScreenSelection } from "@/features/keyboard/keyboard";
import { cn } from "@/ui/cn";

/**
 * The ids of a screen's sections' rows, in the order they are read: each
 * section's, a Coming up day's only while it is open (openDays), and on the
 * Overview, after Coming up's, Beyond's while it is open.
 */
export function sectionRowIds(
  sections: readonly HomeSection[],
  openDays: ReadonlySet<DateString>,
  beyond?: Pick<Beyond, "section" | "open"> | null,
): string[] {
  return sections.flatMap((s) => {
    if (!s.group_by_day) return s.tasks.map((t) => t.id);
    const days = s.tasks
      .filter((t) => t.display_due_date !== null && openDays.has(t.display_due_date))
      .map((t) => t.id);
    return beyond?.open ? [...days, ...beyond.section.tasks.map((t) => t.id)] : days;
  });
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
  const { selectedId } = useScreenSelection(ids, taskOf);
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
  /** The Overview's Beyond (placeBeyond), drawn at the end of the section grouped by day. */
  beyond?: Beyond | null;
}

/**
 * A screen's sections, in the order given (the server's), each drawn as
 * the Overview draws one (section.tsx). The Overview, Today and a project's
 * screen are this with other sections; the Overview's Beyond goes to the
 * section grouped by day.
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
  beyond,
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
          beyond={section.group_by_day ? beyond : undefined}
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
