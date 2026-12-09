import { useMemo } from "react";

import { useHome } from "@/api/hooks";
import { keys } from "@/api/keys";
import { useShownSections } from "@/features/complete/completions";
import { UpcomingDays } from "@/features/home/coming-up";
import { CountWithQuery } from "@/features/home/heading-count";
import { LoadFailure, SectionsLoading, useRefreshFailure } from "@/features/home/list-states";
import { SectionQuery } from "@/features/home/section-query";
import { useSectionSelection } from "@/features/home/sections";
import { ShowAll } from "@/features/home/show-all";
import { upcomingCountWords } from "@/features/rail/rail-model";
import { useJustAdded } from "@/features/quick-add/just-added";
import { ScreenHeading, useBehindTask } from "@/features/shell/screen-heading";
import { Slab } from "@/features/shell/slab";
import { useProvisional } from "@/lib/snapshot";
import { useLayout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { QuickAddSlot, type QuickAddScreen } from "@/slots/quick-add";
import { cn } from "@/ui/cn";
import { RowsWaitContext } from "@/ui/rows-wait";

/** Quick add's screen: the personal project, no date. */
const UPCOMING_SCREEN: QuickAddScreen = { kind: "upcoming" };

/** The screen's name, which its query's button and popover name too. */
const NAME = "Upcoming";

/**
 * Upcoming, at /upcoming: the Overview's Coming up,
 * open, from the Overview's own data. The slab: the heading and the info
 * icon of the section's query as the server sends it, the count under
 * them, and quick add; then each day of
 * the next seven that has tasks, headed by the day and its count, with its
 * rows (UpcomingDays). The answer holds Coming up's first 50 tasks and
 * every day's count over the whole section, so the screen ends in "Show
 * all <N>", to the search with the section's clause, whenever the count
 * passes the rows.
 */
export function UpcomingScreen() {
  const layout = useLayout();
  const phone = layout === "phone";
  // Behind an open task, what is cached is not read again as it mounts.
  const home = useHome({ behind: useBehindTask() });
  // Painted from the snapshot and not yet read: marked busy, its rows waiting.
  const provisional = useProvisional(keys.home);
  const completion = useRowCompletion();
  const justAdded = useJustAdded().ids;
  // Without the rows checked off and gone, until the lists are read again.
  const section = useShownSections(home.data?.sections)?.find((s) => s.key === "coming_up");
  // The rows in the order they are read: the strip's, then day by day.
  const ids = useMemo(
    () => [
      ...(section ? justAdded : []),
      ...(section?.days.flatMap((d) =>
        section.tasks.filter((t) => t.display_due_date === d.date).map((t) => t.id),
      ) ?? []),
    ],
    [section, justAdded],
  );
  const selectedId = useSectionSelection(keys.home, ids);
  useRefreshFailure(home);

  let content;
  if (home.data) {
    content =
      section === undefined || section.count === 0 ? (
        <p className="text-muted">Nothing due in the next seven days.</p>
      ) : (
        <div
          data-testid="home-sections"
          aria-busy={home.isFetching || provisional ? true : undefined}
          className="flex flex-col"
        >
          <UpcomingDays
            section={section}
            today={home.data.today}
            layout={layout}
            selectedId={selectedId}
            completing={completion.completing}
            advanced={completion.advanced}
            onComplete={completion.onComplete}
          />
          {section.count > section.tasks.length ? (
            <div className={cn("flex", phone ? "mt-2" : "mt-4")}>
              <ShowAll section={section} layout={layout} />
            </div>
          ) : null}
        </div>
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
      <Slab
        layout={layout}
        line={
          section ? (
            <CountWithQuery
              count={{
                shown: upcomingCountWords(section.count),
                said: upcomingCountWords(section.count),
              }}
            >
              <SectionQuery name={NAME} sql={section.sql} layout={layout} place="screen" />
            </CountWithQuery>
          ) : undefined
        }
        aside={
          layout === "desktop" ? (
            <QuickAddSlot
              layout={layout}
              selectedId={selectedId}
              screen={UPCOMING_SCREEN}
              part="field"
            />
          ) : undefined
        }
      >
        <ScreenHeading title={NAME} />
      </Slab>
      <QuickAddSlot layout={layout} selectedId={selectedId} screen={UPCOMING_SCREEN} part="strip" />
      <RowsWaitContext value={provisional}>{content}</RowsWaitContext>
    </>
  );
}
