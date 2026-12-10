import { useMemo } from "react";

import { useHome, useMe } from "@/api/hooks";
import { keys } from "@/api/keys";
import type { Home } from "@/api/types.gen";
import { useShownSections } from "@/features/complete/completions";
import { LoadFailure, SectionsLoading, useRefreshFailure } from "@/features/home/list-states";
import { Sections, useLaidOutSections, useSectionSelection } from "@/features/home/sections";
import { useJustAdded } from "@/features/quick-add/just-added";
import { ScreenHeading, useBehindTask } from "@/features/shell/screen-heading";
import { HeadingCount } from "@/features/home/heading-count";
import { Slab, SlabDay } from "@/features/shell/slab";
import { todayCountWords, todayLine } from "@/features/rail/rail-model";
import { showsWelcome, useWelcome } from "@/features/welcome/welcome-state";
import { useProvisional } from "@/lib/snapshot";
import { useLayout, type Layout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { ShortcutsHint } from "@/features/keyboard/keyboard";
import { QuickAddSlot } from "@/slots/quick-add";
import { WelcomeSlot } from "@/slots/welcome";
import { RowsWaitContext } from "@/ui/rows-wait";

/**
 * The Overview's name as a person meets it (not "Home", which a project
 * of that name makes ambiguous): its visually hidden heading, and the page's
 * title. Tests elsewhere find the screen by it. Names in code no person reads
 * (this
 * file, keys.home, GET /api/internal/home) stay as they are.
 */
export const HOME_NAME = "Overview";

/**
 * The one line of help in place of the sections when every one is empty
 * by layout: on desktop quick add is above it; on a phone the
 * add button opens it. A new account sees the introduction instead, unless
 * it was hidden.
 */
export const EMPTY_HELP: Readonly<Record<Layout, string>> = {
  desktop:
    "Nothing yet. Add a task above: tasks due this week appear under Today and Coming up, the rest under Beyond, at the end.",
  phone:
    "Nothing yet. Add one with the “Add a task” button: tasks due this week appear under Today and Coming up, the rest under Beyond, at the end.",
};

/**
 * The Overview, at /, its
 * heading hidden: the slab, holding today's date, its weekday and how
 * many are to do today and late, and quick add on desktop; then the
 * strip of tasks just added and the server's sections in the
 * order it sends them, Beyond the last group of Coming up
 * (useLaidOutSections, as a project's screen lays them out), then on
 * desktop "? for keyboard shortcuts". While the home is
 * first asked for, three placeholder bars, busy; when it fails, what went
 * wrong and "Try again"; when every section is empty, one line of help.
 * To an account that has never had a task (the home's ever_had_task), the
 * introduction in their place, until it
 * is hidden for the visit or the first task is added; to anyone who asked
 * for it (the account menu), the introduction above the sections. Neither
 * is decided before the home has answered.
 * A refetch (after a change, or when the window regains focus, both
 * through the refetch gate) keeps the rows shown, marked busy, and a
 * refetch that fails keeps them and says so in a toast.
 */
export function HomeScreen() {
  const layout = useLayout();
  // Behind an open task, what is cached is not read again as it mounts.
  const home = useHome({ behind: useBehindTask() });
  // Painted from the snapshot and not yet read: marked busy, its rows waiting.
  const provisional = useProvisional(keys.home);
  const completion = useRowCompletion();
  const justAdded = useJustAdded().ids;
  // Without the rows checked off and gone, until the lists are read again.
  const sections = useShownSections(home.data?.sections);
  const { laidOut, rowIds } = useLaidOutSections(sections);
  // The rows in the order they are read: the "Just added" strip's (above
  // the sections, under quick add), then each section's, Beyond's after
  // Coming up's days.
  const ids = useMemo(
    () => (laidOut ? [...justAdded, ...rowIds] : []),
    [laidOut, rowIds, justAdded],
  );
  const selectedId = useSectionSelection(keys.home, ids);
  useRefreshFailure(home);
  const welcome = useWelcome();
  // The account's today, the home's once it has answered.
  const me = useMe();
  const today = home.data?.today ?? me.data?.today;
  const overdue = sections?.find((s) => s.key === "overdue")?.count ?? 0;
  const dueToday = sections?.find((s) => s.key === "today")?.count ?? 0;

  let content;
  if (home.data && laidOut) {
    const data: Home = home.data;
    const welcomed = showsWelcome(data.ever_had_task, welcome);
    const empty = (sections ?? data.sections).every((s) => s.count === 0);
    content = (
      <>
        {welcomed ? <WelcomeSlot today={data.today} layout={layout} /> : null}
        {!data.ever_had_task && welcomed ? null : empty ? (
          <p className="text-muted">{EMPTY_HELP[layout]}</p>
        ) : (
          <Sections
            {...laidOut}
            today={data.today}
            layout={layout}
            selectedId={selectedId}
            completion={completion}
            busy={home.isFetching || provisional}
          />
        )}
      </>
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
        date={today}
        line={
          sections ? (
            <HeadingCount
              shown={todayLine(overdue + dueToday, overdue)}
              said={todayCountWords(overdue + dueToday, overdue)}
            />
          ) : undefined
        }
        aside={
          layout === "desktop" ? (
            <QuickAddSlot layout={layout} selectedId={selectedId} part="field" />
          ) : undefined
        }
      >
        <ScreenHeading title={HOME_NAME} hidden />
        {today ? <SlabDay date={today} layout={layout} /> : null}
      </Slab>
      <QuickAddSlot layout={layout} selectedId={selectedId} part="strip" />
      <RowsWaitContext value={provisional}>{content}</RowsWaitContext>
      {layout === "desktop" && home.data ? <ShortcutsHint /> : null}
    </>
  );
}
