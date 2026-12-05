import { useMemo } from "react";

import { keys } from "@/api/keys";
import type { DateString, HomeSection } from "@/api/types.gen";
import { HeadingCount } from "@/features/home/heading-count";
import { LoadFailure, SectionsLoading, useRefreshFailure } from "@/features/home/list-states";
import {
  sectionRowIds,
  Sections,
  useHomeList,
  useSectionSelection,
} from "@/features/home/sections";
import { tasksText } from "@/features/home/show-all";
import { useJustAdded } from "@/features/quick-add/just-added";
import { ScreenHeading } from "@/features/shell/screen-heading";
import { useLayout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { QuickAddSlot, type QuickAddScreen } from "@/slots/quick-add";

/** The Overview's sections Today shows, by key, in the server's order. */
const TODAY_SECTIONS: ReadonlySet<string> = new Set(["overdue", "today"]);

/** Quick add's screen: a task added here is dated today (phase 2 design 8). */
const TODAY_SCREEN: QuickAddScreen = { kind: "today" };

/** Neither section has a day to open. */
const NO_DAYS: ReadonlySet<DateString> = new Set();

/**
 * Today's count in words, as the rail says it too (phase 2 design 5.5):
 * "5 tasks, 2 overdue", or "3 tasks" when none is overdue.
 */
export function todayCountWords(total: number, overdue: number): string {
  return overdue > 0 ? `${tasksText(total)}, ${overdue} overdue` : tasksText(total);
}

/** Today's sections of the Overview's: Overdue and Today. */
export function todaySections(sections: readonly HomeSection[]): HomeSection[] {
  return sections.filter((s) => TODAY_SECTIONS.has(s.key));
}

/**
 * Today (phase 2 design 6.3), at /today: the Overview's Overdue and Today
 * sections, each as the Overview draws it (its rule, its rows, its "Show
 * all"), from the Overview's own data, so that it asks for nothing more,
 * under the heading "Today" and the count of both, after quick add. When
 * both are empty, the Today section's own line is all there is under quick
 * add. Overdue keeps hide_when_empty.
 */
export function TodayScreen() {
  const layout = useLayout();
  const home = useHomeList();
  const completion = useRowCompletion();
  const justAdded = useJustAdded().ids;
  const sections = useMemo(() => (home.data ? todaySections(home.data.sections) : []), [home.data]);
  const ids = useMemo(
    () => (home.data ? [...justAdded, ...sectionRowIds(sections, NO_DAYS)] : []),
    [home.data, sections, justAdded],
  );
  const selectedId = useSectionSelection(keys.home, ids);
  useRefreshFailure(home);

  const total = sections.reduce((n, s) => n + s.count, 0);
  const overdue = sections.find((s) => s.key === "overdue")?.count ?? 0;

  let content;
  if (home.data) {
    content =
      total === 0 ? (
        <p className="text-muted">Nothing due today.</p>
      ) : (
        <Sections
          sections={sections}
          today={home.data.today}
          layout={layout}
          selectedId={selectedId}
          completion={completion}
          openDays={NO_DAYS}
          onToggleDay={() => {}}
          busy={home.isFetching}
        />
      );
  } else if (home.isError) {
    content = (
      <LoadFailure
        error={home.error}
        busy={home.isFetching}
        onRetry={() => void home.refetch()}
        layout={layout}
      />
    );
  } else {
    content = <SectionsLoading layout={layout} />;
  }

  return (
    <>
      {/* Its count, once known, beside it; the heading stays the same element meanwhile. */}
      <ScreenHeading title="Today">
        {home.data ? (
          <HeadingCount shown={String(total)} said={todayCountWords(total, overdue)} />
        ) : null}
      </ScreenHeading>
      <QuickAddSlot layout={layout} selectedId={selectedId} screen={TODAY_SCREEN} />
      {content}
    </>
  );
}
