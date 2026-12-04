import type { MouseEvent } from "react";
import { Outlet, useMatch, useNavigate } from "react-router";

import { SessionGate } from "@/features/session/session-gate";
import { Header } from "@/features/shell/header";
import { OfflineBanner } from "@/features/shell/offline-banner";
import { useLayout } from "@/lib/use-layout";
import { ShellShortcuts } from "@/slots/keyboard";
import { PhoneAddButton } from "@/slots/phone";
import { TaskPanelSlot } from "@/slots/task-panel";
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
 * once. At /task/:id the task's panel (Task 11) sits beside main on
 * desktop; on a phone the task is the whole screen, in main, without the
 * header.
 */
export function Shell() {
  const layout = useLayout();
  const phone = layout === "phone";
  const navigate = useNavigate();
  const taskId = useMatch("/task/:id")?.params.id;
  const close = () => void navigate("/");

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
        {phone && taskId ? (
          <main id="main" tabIndex={-1} aria-label="Tasks" className="flex-1 outline-none">
            <TaskPanelSlot taskId={taskId} layout={layout} onClose={close} />
          </main>
        ) : (
          <>
            <Header layout={layout} />
            <div className="flex flex-1">
              {/* The sidebar's place: empty in version 1; the switcher of
                  design 12 (Home, Today, Upcoming, each project, each saved
                  filter) goes here, before main. */}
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
                      ? // Room at the foot for the phone's add button (Task 17: 56 px, 26 px
                        // above the safe area), so the last row is never under it.
                        "px-4 pt-4 pb-[calc(96px+env(safe-area-inset-bottom))] gap-[22px]"
                      : "mx-auto max-w-[760px] px-6 pt-7 pb-[72px] gap-[30px]",
                  )}
                >
                  <Outlet />
                </div>
              </main>
              {taskId ? <TaskPanelSlot taskId={taskId} layout={layout} onClose={close} /> : null}
            </div>
          </>
        )}
        <ShellShortcuts layout={layout} />
        <PhoneAddButton layout={layout} />
      </SessionGate>
      <Toaster />
    </div>
  );
}
