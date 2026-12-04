import type { MouseEvent } from "react";
import { Outlet, useMatch } from "react-router";

import { SessionGate } from "@/features/session/session-gate";
import { Header } from "@/features/shell/header";
import { OfflineBanner } from "@/features/shell/offline-banner";
import { useLayout } from "@/lib/use-layout";
import { ScreenKeysProvider, ShellShortcuts } from "@/slots/keyboard";
import { PhoneAddButton } from "@/slots/phone";
import { TaskPanelHostSlot, TaskPanelSlot } from "@/slots/task-panel";
import { cn } from "@/ui/cn";
import { Toaster } from "@/ui/toast";

/**
 * Moves focus to main, which the skip link names, without putting #main
 * in the address: the router owns the address.
 */
function skipToMain(event: MouseEvent<HTMLAnchorElement>) {
  const main = document.getElementById("main");
  if (!main) return;
  event.preventDefault();
  if (!main.hasAttribute("tabindex")) main.setAttribute("tabindex", "-1");
  main.focus();
}

/**
 * Every screen's frame (design 9 and 12): routes render into it, so a
 * later screen is a route and a later sidebar a slot here.
 *
 * In order: a skip link to the tasks, first in the tab order and visible
 * on focus; the offline banner, above the session gate so that it shows on
 * the sign-in screen too; the session gate around the header and main (the
 * sign-in, refusal and problem screens in their place); and the toasts,
 * once. At /task/:id the task's panel (Tasks 11 and 13) sits beside the
 * header and main on desktop; on a phone the task is the whole screen, in main, without
 * the header. The panel's host (what it needs from the rest of the app:
 * the toaster, the report, completion, Task 13's pieces) is around it all.
 */
export function Shell() {
  const layout = useLayout();
  const phone = layout === "phone";
  const taskId = useMatch("/task/:id")?.params.id;

  return (
    <div className="flex min-h-dvh flex-col bg-bg text-fg">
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
      <OfflineBanner />
      <SessionGate>
        <TaskPanelHostSlot>
          <ScreenKeysProvider>
            {phone && taskId ? (
              <main id="main" tabIndex={-1} aria-label="Tasks" className="flex-1 outline-none">
                <TaskPanelSlot taskId={taskId} layout={layout} />
              </main>
            ) : (
              // The panel sits beside the header and main, not under the
              // header: from 1,100 px it is as tall as the window and sticks to
              // its top (task-panel.tsx), so it fits the window whether the
              // page is scrolled or not, and adds no height of its own.
              <div className="flex flex-1">
                {/* The sidebar's place: empty in version 1; the switcher of
                  design 12 (Home, Today, Upcoming, each project, each saved
                  filter) goes here, before the header and main. */}
                <div className="flex min-w-0 flex-1 flex-col">
                  <Header layout={layout} />
                  <main
                    id="main"
                    tabIndex={-1}
                    aria-label="Tasks"
                    className="min-w-0 flex-1 outline-none"
                  >
                    <div
                      className={cn(
                        "flex flex-col",
                        phone
                          ? // No padding at the foot: the add button keeps its own room
                            // after main (PhoneAddButton), so the last row is never under it.
                            "px-4 pt-4 gap-[22px]"
                          : "mx-auto max-w-[760px] px-6 pt-7 pb-[72px] gap-[30px]",
                      )}
                    >
                      <Outlet />
                    </div>
                  </main>
                </div>
                {taskId ? <TaskPanelSlot taskId={taskId} layout={layout} /> : null}
              </div>
            )}
            <ShellShortcuts layout={layout} />
            <PhoneAddButton layout={layout} />
          </ScreenKeysProvider>
        </TaskPanelHostSlot>
      </SessionGate>
      <Toaster />
    </div>
  );
}
