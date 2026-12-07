import { useMemo, useState } from "react";

import { useHome } from "@/api/hooks";
import { keys } from "@/api/keys";
import type { DateString, Home } from "@/api/types.gen";
import { placeBeyond } from "@/features/home/beyond";
import { LoadFailure, SectionsLoading, useRefreshFailure } from "@/features/home/list-states";
import { sectionRowIds, Sections, toggled, useSectionSelection } from "@/features/home/sections";
import { useJustAdded } from "@/features/quick-add/just-added";
import { ScreenHeading, useBehindTask } from "@/features/shell/screen-heading";
import { showsWelcome, useWelcome } from "@/features/welcome/welcome-state";
import { useProvisional } from "@/lib/snapshot";
import { useLayout, type Layout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { ShortcutsHint } from "@/features/keyboard/keyboard";
import { QuickAddSlot } from "@/slots/quick-add";
import { WelcomeSlot } from "@/slots/welcome";
import { RowsWaitContext } from "@/ui/rows-wait";

/**
 * The Overview's name as a person meets it (phase 2 design 6.2; it was
 * "Home" in version 1, which the owner's project of that name made
 * ambiguous): its visually hidden heading, and the page's title. Tests
 * elsewhere find the screen by it. Names in code no person reads (this
 * file, keys.home, GET /api/internal/home) stay as they are.
 */
export const HOME_NAME = "Overview";

/**
 * The one line of help in place of the sections when every one is empty
 * (design 5), by layout: on desktop quick add is above it; on a phone the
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
 * The Overview (web design 5, its home; phase 2 design 6.2), at /, its
 * heading hidden: quick add, then the server's sections in the
 * order it sends them, but for Ready, which is Beyond, the last group of
 * Coming up (beyond.ts), then on desktop "? for keyboard shortcuts".
 * Coming up's open days and whether Beyond is open are held here, for as
 * long as the screen is shown (a task opened over it keeps them), so that
 * the keyboard's order follows them; both start closed. While the home is
 * first asked for, three placeholder bars, busy; when it fails, what went
 * wrong and "Try again"; when every section is empty, one line of help.
 * To an account that has never had a task (the home's ever_had_task), the
 * introduction in their place (web design 5, "A first visit"), until it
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
  const [openDays, setOpenDays] = useState<ReadonlySet<DateString>>(() => new Set());
  const [beyondOpen, setBeyondOpen] = useState(false);
  const justAdded = useJustAdded().ids;
  const placed = useMemo(() => (home.data ? placeBeyond(home.data.sections) : null), [home.data]);
  // The rows in the order they are read: the "Just added" strip's (above
  // the sections, under quick add), then each section's, Beyond's after
  // Coming up's days.
  const ids = useMemo(
    () =>
      placed
        ? [
            ...justAdded,
            ...sectionRowIds(
              placed.sections,
              openDays,
              placed.beyond && { section: placed.beyond, open: beyondOpen },
            ),
          ]
        : [],
    [placed, openDays, beyondOpen, justAdded],
  );
  const selectedId = useSectionSelection(keys.home, ids);
  useRefreshFailure(home);
  const welcome = useWelcome();

  let content;
  if (home.data && placed) {
    const data: Home = home.data;
    const welcomed = showsWelcome(data.ever_had_task, welcome);
    const empty = data.sections.every((s) => s.count === 0);
    content = (
      <>
        {welcomed ? <WelcomeSlot today={data.today} layout={layout} /> : null}
        {!data.ever_had_task && welcomed ? null : empty ? (
          <p className="text-muted">{EMPTY_HELP[layout]}</p>
        ) : (
          <Sections
            sections={placed.sections}
            today={data.today}
            layout={layout}
            selectedId={selectedId}
            completion={completion}
            openDays={openDays}
            onToggleDay={(date) => setOpenDays((days) => toggled(days, date))}
            busy={home.isFetching || provisional}
            beyond={
              placed.beyond && {
                section: placed.beyond,
                open: beyondOpen,
                onToggle: () => setBeyondOpen((open) => !open),
              }
            }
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
      <ScreenHeading title={HOME_NAME} hidden />
      <QuickAddSlot layout={layout} selectedId={selectedId} />
      <RowsWaitContext value={provisional}>{content}</RowsWaitContext>
      {layout === "desktop" && home.data ? <ShortcutsHint /> : null}
    </>
  );
}
