import { ChevronDown, CornerDownLeft, Plus } from "lucide-react";
import { useLocation } from "react-router";

import { HOME_NAME } from "@/features/home/home-screen";
import { currentScreen } from "@/features/rail/rail-model";
import { screenHeadingClass } from "@/features/shell/screen-heading";
import type { Layout } from "@/lib/use-layout";
import { Slab } from "@/features/shell/slab";
import { cn } from "@/ui/cn";
import { fieldFrame } from "@/ui/field-frame";
import { Kbd } from "@/ui/kbd";
import { Bar, Skeleton, SkeletonRows, SkeletonSections, TextBar } from "@/ui/skeleton";
import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * What the shell draws where data will come before GET /me has answered
 * (the session gate's pending session, session-pending.ts), and the pieces a
 * screen draws in the place of what needs /me: quick add's frame, the account
 * button's. Each is the
 * shape of what replaces it, in its place, so that nothing moves when it
 * does.
 */

/**
 * Quick add's inline frame (quick-add.tsx) while /me has not answered:
 * its border, its +, a bar where the field's words go, the n key, More's
 * box and Add's, at the field's own height. Nothing in it can be focused.
 */
export function QuickAddFrame() {
  return (
    <div
      aria-hidden="true"
      data-quick-add-frame=""
      className={cn(fieldFrame, "rounded-2xl bg-raised")}
    >
      <div className="flex items-center gap-2.5 py-[11px] pr-2 pl-4">
        <Plus size={16} className="shrink-0 text-muted" />
        <span className="min-w-0 flex-1">
          <TextBar textClass="text-[15px]" width="w-40" />
        </span>
        <span className="flex shrink-0 items-center gap-2">
          <Kbd>n</Kbd>
          {/* More's and Add's own boxes and words, drawn as bars, so that they are their size. */}
          <span className="inline-flex items-center gap-1 rounded-full bg-chip px-2.5 py-1 text-meta text-transparent motion-safe:animate-skeleton">
            More
            <ChevronDown size={14} />
          </span>
          <span className="-my-1 inline-flex min-h-8 items-center gap-1.5 rounded-full border border-transparent bg-chip px-4 py-1 font-bold text-transparent motion-safe:animate-skeleton">
            Add
            <CornerDownLeft size={14} />
          </span>
        </span>
      </div>
    </div>
  );
}

/** A screen's heading whose words are not known yet (a project's, a saved filter's): its line, as a bar. */
export function HeadingBar() {
  return <TextBar textClass={screenHeadingClass} width="w-44" />;
}

/** The account button's circle (account-menu.tsx), before /me has said who is signed in. */
export function AccountSkeleton({ layout }: { layout: Layout }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "inline-flex shrink-0 items-center justify-center",
        layout === "phone" && "size-11",
      )}
    >
      <span className="block size-7 rounded-full border border-line bg-chip motion-safe:animate-skeleton" />
    </span>
  );
}

/** The phone's add button (features/phone/add-button.tsx), in its place, before /me has answered. */
export function PhoneAddSkeleton() {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "fixed right-[18px] bottom-[calc(26px+env(safe-area-inset-bottom))] z-30",
        "block h-14 w-[106px] rounded-full bg-chip motion-safe:animate-skeleton",
      )}
    />
  );
}

/**
 * A screen's heading as the screen will draw it: its words where the
 * address names them, else its line as a bar under a visually hidden
 * name of the kind of screen ("Project", "Saved filter"). A plain
 * heading, not ScreenHeading: the screen names the page, and takes focus,
 * itself, once it mounts.
 */
function Heading({ title, kind }: { title: string | null; kind: string }) {
  if (title !== null) return <h1 className={screenHeadingClass}>{title}</h1>;
  return (
    <h1>
      <VisuallyHidden>{kind}</VisuallyHidden>
      <span aria-hidden="true">
        <HeadingBar />
      </span>
    </h1>
  );
}

/**
 * Main's content before GET /me has answered: the screen the address
 * names (behind a task, the list it was opened from, else the Overview),
 * as skeletons in the shape the screen will have. The Overview, Today,
 * Upcoming and a project's screen: quick add's frame on desktop, then
 * sections; a saved filter's, the search and Manage: rows.
 */
export function PendingScreen({ layout }: { layout: Layout }) {
  const location = useLocation();
  const screen = currentScreen(location);
  const desktop = layout === "desktop";
  switch (screen?.kind) {
    case "overview":
    case "today":
    case "upcoming":
    case "project": {
      const title =
        screen.kind === "today" ? "Today" : screen.kind === "upcoming" ? "Upcoming" : null;
      const dated = screen.kind === "overview" || screen.kind === "today";
      return (
        <>
          <Slab
            layout={layout}
            date={dated ? "pending" : undefined}
            aside={desktop ? <QuickAddFrame /> : undefined}
          >
            {screen.kind === "overview" ? (
              <>
                <h1 className="sr-only">{HOME_NAME}</h1>
                <span aria-hidden="true">
                  <TextBar textClass={screenHeadingClass} width="w-40" />
                </span>
              </>
            ) : (
              <Heading title={title} kind="Project" />
            )}
          </Slab>
          <SkeletonSections layout={layout} />
        </>
      );
    }
    case "filter":
    case "search":
    case "manage":
      return (
        <>
          <Slab layout={layout}>
            <Heading
              title={
                screen.kind === "search" ? "Search" : screen.kind === "manage" ? "Manage" : null
              }
              kind="Saved filter"
            />
          </Slab>
          <Skeleton label={screen.kind === "manage" ? "Loading…" : "Loading your tasks…"}>
            <SkeletonRows layout={layout} count={6} />
          </Skeleton>
        </>
      );
    default:
      return (
        <Skeleton label="Loading…">
          <Bar className="h-3 w-1/2" />
        </Skeleton>
      );
  }
}
