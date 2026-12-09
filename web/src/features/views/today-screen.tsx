import { useMemo } from "react";

import { useHome, useMe } from "@/api/hooks";
import { keys } from "@/api/keys";
import type { DateString, HomeSection } from "@/api/types.gen";
import { useShownSections } from "@/features/complete/completions";
import { HeadingCount } from "@/features/home/heading-count";
import { LoadFailure, SectionsLoading, useRefreshFailure } from "@/features/home/list-states";
import { sectionRowIds, Sections, useSectionSelection } from "@/features/home/sections";
import { useJustAdded } from "@/features/quick-add/just-added";
import { todayCountWords, todayLine } from "@/features/rail/rail-model";
import { ScreenHeading, useBehindTask } from "@/features/shell/screen-heading";
import { Slab } from "@/features/shell/slab";
import { useProvisional } from "@/lib/snapshot";
import { useLayout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { QuickAddSlot, type QuickAddScreen } from "@/slots/quick-add";
import { RowsWaitContext } from "@/ui/rows-wait";

/** The Overview's sections Today shows, by key, in the server's order. */
const TODAY_SECTIONS: ReadonlySet<string> = new Set(["overdue", "today"]);

/** Quick add's screen: a task added here is dated today. */
const TODAY_SCREEN: QuickAddScreen = { kind: "today" };

/** Neither section has a day to open. */
const NO_DAYS: ReadonlySet<DateString> = new Set();

/** Today's sections of the Overview's: Overdue and Today. */
export function todaySections(sections: readonly HomeSection[]): HomeSection[] {
  return sections.filter((s) => TODAY_SECTIONS.has(s.key));
}

/**
 * Today, at /today: the Overview's Overdue and Today
 * sections, each as the Overview draws it (its rule, its rows, its "Show
 * all"), from the Overview's own data, so that it asks for nothing more,
 * under the slab: its date, the heading "Today", the count of both, and
 * quick add. When
 * both are empty, the Today section's own line is all there is under quick
 * add. Overdue keeps hide_when_empty.
 */
export function TodayScreen() {
  const layout = useLayout();
  // Behind an open task, what is cached is not read again as it mounts.
  const home = useHome({ behind: useBehindTask() });
  // Painted from the snapshot and not yet read: marked busy, its rows waiting.
  const provisional = useProvisional(keys.home);
  const completion = useRowCompletion();
  const justAdded = useJustAdded().ids;
  // Without the rows checked off and gone, until the lists are read again.
  const shown = useShownSections(home.data?.sections);
  const sections = useMemo(() => (shown ? todaySections(shown) : []), [shown]);
  const ids = useMemo(
    () => (home.data ? [...justAdded, ...sectionRowIds(sections, NO_DAYS)] : []),
    [home.data, sections, justAdded],
  );
  const selectedId = useSectionSelection(keys.home, ids);
  useRefreshFailure(home);

  const me = useMe();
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
          busy={home.isFetching || provisional}
        />
      );
  } else if (home.isError) {
    content = (
      <LoadFailure
        error={home.error}
        busy={home.isFetching || provisional}
        onRetry={() => void home.refetch()}
        layout={layout}
      />
    );
  } else {
    content = <SectionsLoading layout={layout} />;
  }

  return (
    <>
      {/* Its count, once known, under it; the heading stays the same element meanwhile. */}
      <Slab
        layout={layout}
        date={home.data?.today ?? me.data?.today}
        line={
          home.data ? (
            <HeadingCount
              shown={todayLine(total, overdue)}
              said={todayCountWords(total, overdue)}
            />
          ) : undefined
        }
        aside={
          layout === "desktop" ? (
            <QuickAddSlot
              layout={layout}
              selectedId={selectedId}
              screen={TODAY_SCREEN}
              part="field"
            />
          ) : undefined
        }
      >
        <ScreenHeading title="Today" />
      </Slab>
      <QuickAddSlot layout={layout} selectedId={selectedId} screen={TODAY_SCREEN} part="strip" />
      <RowsWaitContext value={provisional}>{content}</RowsWaitContext>
    </>
  );
}
