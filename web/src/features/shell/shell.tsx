import { useRef, type MouseEvent } from "react";
import { Outlet, useMatch } from "react-router";

import { SessionGate } from "@/features/session/session-gate";
import { Rail } from "@/features/rail/rail";
import { RailProvider } from "@/features/rail/rail-host";
import { focusMain } from "@/features/shell/focus-main";
import { TaskRefresh } from "@/features/shell/task-refresh";
import { Header } from "@/features/shell/header";
import { OfflineBanner } from "@/features/shell/offline-banner";
import { PendingScreen, PhoneAddSkeleton } from "@/features/shell/pending";
import { useSessionPending } from "@/features/session/session-pending";
import { useLayout, usePanelOver } from "@/lib/use-layout";
import { ScreenKeysProvider, ShellShortcuts } from "@/features/keyboard/keyboard";
import { PhoneAddButton } from "@/features/phone/add-button";
import { RowMenuProvider } from "@/features/row-menu/row-menu";
import { TaskPanelHostSlot, TaskPanelSlot } from "@/slots/task-panel";
import { cn } from "@/ui/cn";
import { Toaster } from "@/ui/toast";

/** The skip link moves focus to main (focusMain), without putting #main in the address: the router owns the address. */
function skipToMain(event: MouseEvent<HTMLAnchorElement>) {
  if (!document.getElementById("main")) return;
  event.preventDefault();
  focusMain();
}

/**
 * Every screen's frame: routes render into it.
 *
 * In order: a skip link to the tasks, first in the tab order and visible
 * on focus, which passes over the header and the rail; the offline
 * banner, above the session gate so that it shows on the sign-in screen
 * too; the session gate around the header, the rail and main (the
 * sign-in, refusal and problem screens in their place); and the toasts,
 * once. The header sticks to the top of the window on desktop; under it,
 * the rail (features/rail), desktop only, then main, whose column is
 * centred in the room beside the rail.
 *
 * At /task/:id the task's panel (Tasks 11 and 13) sits beside the header
 * and main on desktop where the column keeps 552 px of content beside it,
 * and over main, below the header, where it would not (usePanelOver, by
 * the width and the rail's pin), main then inert while it is open, the
 * header and the rail still in reach; on a phone the task is a sheet over
 * the header and main (task-sheet.tsx), which are inert while it is open.
 * The panel's host (what it needs from the rest of the app: the toaster,
 * the report, completion, the pieces of task-pieces.ts) and the task's
 * navigation (its one close, shared with the keyboard's Escape) are around
 * it all, and inside them the rows' one menu of quick actions
 * (features/row-menu), which the keyboard opens too, and the rail's host,
 * through which the g keys reach the rail.
 *
 * At a task's address main shows the list the task was opened from, on
 * both layouts, as it was at its own address (the routes' list host,
 * list-host.tsx); a task opened from outside the app has the Overview
 * behind it.
 */
export function Shell() {
  return (
    <div className="flex min-h-dvh flex-col bg-bg text-fg">
      <SkipLink />
      <OfflineBanner />
      <SessionGate>
        <SignedIn />
      </SessionGate>
      <Toaster />
    </div>
  );
}

function SkipLink() {
  return (
    <a
      href="#main"
      onClick={skipToMain}
      className={cn(
        "sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-50",
        "focus:rounded-md focus:bg-raised focus:px-3 focus:py-2 focus:shadow-[0_4px_14px_rgba(0,0,0,0.12)]",
      )}
    >
      Skip to tasks
    </a>
  );
}

/**
 * What the session gate shows to someone signed in. Before GET /me has
 * answered, with the page's account tag (session-pending.ts), main holds
 * the screen's skeleton (pending.tsx) in place of the screen, and the
 * phone's add button its circle; the header, the rail and a task's panel
 * are themselves, each with skeletons where its data will come.
 */
function SignedIn() {
  const layout = useLayout();
  const main = useRef<HTMLElement>(null);
  const pending = useSessionPending();
  const phone = layout === "phone";
  const taskId = useMatch("/task/:id")?.params.id;
  // A task open where its panel lies over the page (usePanelOver), below
  // the header. The header stays in reach, held at the top; the page
  // beneath the panel is out of reach, as under a dialog, so that neither
  // Tab nor the keys land on a row the panel covers.
  const over = usePanelOver() && !phone && taskId !== undefined;
  // A phone with a task open: its sheet lies over the whole page.
  const sheet = phone && taskId !== undefined;

  return (
    <TaskPanelHostSlot>
      <RailProvider>
        <ScreenKeysProvider>
          <RowMenuProvider>
            {/* The panel sits beside the header and main, not under the
              header: beside the column it is as tall as the window and sticks
              to its top (task-panel.tsx), so it fits the window whether the
              page is scrolled or not, and adds no height of its own.
              Narrower, it lies over main, below the header (over). A phone's
              sheet is portalled over everything. */}
            <div className="flex flex-1">
              <div className="flex min-w-0 flex-1 flex-col" inert={sheet}>
                <Header layout={layout} />
                {/* On desktop the rail, under the header and before main:
                  in the page's flow 56 px wide, or 240
                  pinned, and the column centred in the room beside it. */}
                <div className="flex min-w-0 flex-1">
                  {phone ? null : <Rail />}
                  <main
                    ref={main}
                    id="main"
                    tabIndex={-1}
                    aria-label="Tasks"
                    inert={over}
                    className="min-w-0 flex-1 outline-none"
                  >
                    {!pending && <TaskRefresh main={main} phone={phone} />}
                    <div
                      className={cn(
                        "flex flex-col",
                        phone
                          ? // No padding at the foot: the add button keeps its own room
                            // after main (PhoneAddButton), so the last row is never under it.
                            "px-4 pt-4 gap-5"
                          : "mx-auto max-w-[800px] px-6 pt-2 pb-[72px] gap-6",
                      )}
                    >
                      {pending ? <PendingScreen layout={layout} /> : <Outlet />}
                    </div>
                  </main>
                </div>
              </div>
              {taskId ? <TaskPanelSlot taskId={taskId} layout={layout} /> : null}
            </div>
            <ShellShortcuts layout={layout} />
            {pending && phone ? <PhoneAddSkeleton /> : <PhoneAddButton layout={layout} />}
          </RowMenuProvider>
        </ScreenKeysProvider>
      </RailProvider>
    </TaskPanelHostSlot>
  );
}
