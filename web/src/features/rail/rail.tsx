import {
  CalendarRange,
  LayoutList,
  ListFilter,
  Pin,
  SlidersHorizontal,
  Sun,
  type LucideIcon,
} from "lucide-react";
import {
  useEffect,
  useId,
  useRef,
  type FocusEvent,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import { Link, useLocation } from "react-router";

import { useFilters, useHome, useProjects } from "@/api/hooks";
import {
  countFigure,
  currentScreen,
  manageLine,
  railLists,
  readsTheHome,
  type RailItem,
  type ViewKey,
} from "@/features/rail/rail-model";
import { useRailHost, type RailControl, type RailGroup } from "@/features/rail/rail-host";
import { useRailState } from "@/features/rail/use-rail-state";
import { focusMain } from "@/features/shell/focus-main";
import { toggleRailPin } from "@/lib/rail-pin";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { Bar, useBlinkPassed } from "@/ui/skeleton";
import { Kbd } from "@/ui/kbd";
import { popover } from "@/ui/surface";

/** Each view's icon: distinct shapes, so that Today and Upcoming do not look alike. */
const VIEW_ICONS: Readonly<Record<ViewKey, LucideIcon>> = {
  overview: LayoutList,
  today: Sun,
  upcoming: CalendarRange,
};

/** What the arrow keys, Home and End move between: every link and button of the rail. */
const STOPS = "a[href], button:not(:disabled)";

/**
 * The rail: the desktop's way to every screen,
 * at the left, under the sticky header, sticking under it as the page
 * scrolls. A <nav> named "Go to", after the header and before main in the
 * page and in the tab order ("Skip to tasks" passes over it).
 *
 * Top to bottom: the views (the Overview, Today, Upcoming); the projects,
 * the personal one first, then by creation, each its first letter; the
 * saved filters, by name, each the filter icon, the group left out when
 * there are none; and at the foot, Manage and Keep open. The groups scroll inside it
 * when they are taller than the window; the foot stays.
 *
 * Collapsed it is 56 px wide: each line an icon or a letter, named by its
 * whole name, visually hidden. Open it is 240 px: the names, the groups'
 * names and the counts. It opens over the page, on the popover surface,
 * by hover or keyboard focus (use-rail-state.ts), so that nothing beneath
 * moves; pinned (Keep open, or [), it is open in the page's flow, on the
 * page's ground, and pushes the column right. Its width slides over
 * 150 ms; under reduced motion it does not (index.css).
 *
 * The current screen's line (the list behind an open task, while one is
 * open) is on the chip ground with aria-current="page". Today, Upcoming
 * and each project are described by their count once it is known; the
 * counts come from the Overview's data, asked for only while they show,
 * and only where the screen on show does not read it already.
 *
 * ↑ and ↓ move between its links and buttons, Home and End to the first
 * and last; Escape puts focus back where it was before g p or g f sent it
 * there, else on main, and closes it unless it is pinned.
 */
export function Rail() {
  const location = useLocation();
  const current = currentScreen(location);
  const rail = useRailState();
  const { shown, pinned, openNow, close } = rail;
  const projects = useProjects();
  const filters = useFilters();
  const home = useHome({ enabled: shown && !readsTheHome(current) });
  const lists = railLists({
    projects: projects.data,
    filters: filters.data,
    home: home.data,
    current,
  });

  const navRef = useRef<HTMLElement>(null);
  /** Where focus was before g p or g f sent it into the rail. */
  const returnTo = useRef<HTMLElement | null>(null);

  // The keyboard's g p and g f (rail-host.tsx).
  const host = useRailHost();
  const linesRef = useRef(lists);
  useEffect(() => {
    linesRef.current = lists;
  });
  useEffect(() => {
    if (!host) return;
    const control: RailControl = {
      focusGroup(group: RailGroup) {
        const lines = linesRef.current[group];
        const line = lines?.find((l) => l.current) ?? lines?.[0];
        const link =
          line && navRef.current?.querySelector<HTMLElement>(`[data-rail-line="${line.key}"]`);
        if (!link) return false;
        const active = document.activeElement;
        returnTo.current =
          active instanceof HTMLElement &&
          active !== document.body &&
          !navRef.current?.contains(active)
            ? active
            : null;
        openNow();
        link.focus();
        return true;
      },
    };
    return host.give(control);
  }, [host, openNow]);

  const onKeyDown = (e: KeyboardEvent<HTMLElement>) => {
    if (e.defaultPrevented) return;
    if (e.key === "Escape") {
      e.preventDefault();
      const back = returnTo.current;
      returnTo.current = null;
      close();
      if (back?.isConnected) back.focus();
      else focusMain();
      return;
    }
    const moves = ["ArrowDown", "ArrowUp", "Home", "End"];
    if (!moves.includes(e.key) || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    const stops = [...e.currentTarget.querySelectorAll<HTMLElement>(STOPS)];
    if (stops.length === 0) return;
    const at = stops.indexOf(document.activeElement as HTMLElement);
    const next =
      e.key === "Home"
        ? 0
        : e.key === "End"
          ? stops.length - 1
          : e.key === "ArrowDown"
            ? Math.min(stops.length - 1, at + 1)
            : Math.max(0, at - 1);
    e.preventDefault();
    stops[next].focus();
  };

  const onBlur = (e: FocusEvent<HTMLElement>) => {
    const next = e.relatedTarget;
    if (!(next instanceof Node && e.currentTarget.contains(next))) returnTo.current = null;
    rail.bind.onBlur(e);
  };

  const overPage = rail.open && !pinned;
  return (
    // In the page's flow, the rail takes 56 px, or 240 pinned; open over
    // the page, it is drawn 240 px wide over the column, which keeps its
    // place. Sticky under the header, the window's height less the
    // header's 65 px (header-frame.ts).
    <div
      data-rail=""
      className={cn(
        "sticky top-[65px] z-20 h-[calc(100dvh-65px)] shrink-0 self-start",
        "transition-[width] duration-150 ease-out",
        pinned ? "w-60" : "w-14",
      )}
    >
      {/* The rail's own keys (↑ ↓ Home End Escape) act on its links. */}
      {/* eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions */}
      <nav
        ref={navRef}
        aria-label="Go to"
        {...rail.bind}
        onBlur={onBlur}
        onKeyDown={onKeyDown}
        data-state={shown ? "open" : "closed"}
        className={cn(
          "absolute inset-y-0 left-0 flex flex-col overflow-hidden",
          "transition-[width] duration-150 ease-out",
          shown ? "w-60" : "w-14",
          overPage
            ? cn(popover, "rounded-none border-0 border-r border-line-strong")
            : "border-r border-line bg-bg",
        )}
      >
        <div className="flex min-h-0 flex-1 flex-col overflow-x-hidden overflow-y-auto py-2">
          <ul>
            {lists.views.map((line) => {
              const Icon = VIEW_ICONS[line.key];
              return (
                <RailLine key={line.key} line={line} shown={shown}>
                  <Icon aria-hidden="true" size={18} strokeWidth={1.75} />
                </RailLine>
              );
            })}
          </ul>
          <Group
            name="Projects"
            listName="Projects"
            shown={shown}
            lines={lists.projects}
            failed={projects.isError && !projects.data}
            retrying={projects.isFetching}
            onRetry={() => void projects.refetch()}
            what="your projects"
            mark={(line) => (
              <span
                className={cn(
                  "flex size-6 items-center justify-center rounded-md border text-small font-bold",
                  line.current ? "border-current" : "border-line-strong",
                )}
              >
                <bdi>{line.letter}</bdi>
              </span>
            )}
          />
          <Group
            name="Filters"
            listName="Saved filters"
            shown={shown}
            lines={lists.filters}
            failed={filters.isError && !filters.data}
            retrying={filters.isFetching}
            onRetry={() => void filters.refetch()}
            what="your saved filters"
            mark={() => <ListFilter aria-hidden="true" size={18} strokeWidth={1.75} />}
          />
        </div>
        {/* A column, so that Manage and Keep open span the rail as every line does. */}
        <div className="flex shrink-0 flex-col border-t border-line py-2">
          <RailLink line={manageLine(current)} shown={shown}>
            <SlidersHorizontal aria-hidden="true" size={18} strokeWidth={1.75} />
          </RailLink>
          <button
            type="button"
            aria-pressed={pinned}
            aria-keyshortcuts="["
            onClick={toggleRailPin}
            className={cn(
              "ml-2 mr-[7px] flex h-10 min-w-10 items-center rounded-full text-left whitespace-nowrap",
              pinned ? "bg-chip text-fg" : "text-muted mouse-hover:bg-chip mouse-hover:text-fg",
            )}
          >
            <span aria-hidden="true" className="flex size-10 shrink-0 items-center justify-center">
              <Pin size={16} strokeWidth={1.75} className={cn(pinned && "fill-current")} />
            </span>
            <span className={shown ? "min-w-0 flex-1 truncate text-fg" : "sr-only"}>Keep open</span>
            {shown ? (
              <span aria-hidden="true" className="mr-3 ml-2 flex shrink-0">
                <Kbd>[</Kbd>
              </span>
            ) : null}
          </button>
        </div>
      </nav>
    </div>
  );
}

/**
 * A group of the rail, the projects or the saved filters: its name, bold,
 * while the rail is open (hidden from assistive technology,
 * which hears the list's own name), a rule while it is collapsed, both of
 * one height so that nothing moves as it opens; then its lines. Until its
 * list arrives, three lines' skeletons (ui/skeleton.tsx), unseen for a
 * blink and hidden from assistive technology, the main column saying what
 * loads; left out when there is none; a list that fails says so while the
 * rail is open, with "Try again", and is left out collapsed.
 */
function Group({
  name,
  listName,
  shown,
  lines,
  failed,
  retrying,
  onRetry,
  what,
  mark,
}: {
  name: string;
  listName: string;
  shown: boolean;
  lines: RailItem[] | undefined;
  failed: boolean;
  retrying: boolean;
  onRetry(): void;
  what: string;
  mark(line: RailItem): ReactNode;
}) {
  if (failed && !shown) return null;
  if (!failed && lines === undefined) return <GroupSkeleton name={name} shown={shown} />;
  if (!failed && lines?.length === 0) return null;
  return (
    <>
      <div aria-hidden="true" className="mt-1 flex h-8 shrink-0 items-end px-4 pb-1.5">
        {shown ? (
          <span className="truncate text-[13px] font-bold text-fg">{name}</span>
        ) : (
          <span className="mb-1 w-6 border-t border-line" />
        )}
      </div>
      {failed ? (
        <div className="flex flex-col items-start gap-1 px-4 py-1 whitespace-nowrap">
          <p className="text-small text-muted">Couldn’t load {what}.</p>
          <Button variant="ghost" className="-ml-2" disabled={retrying} onClick={onRetry}>
            Try again
          </Button>
        </div>
      ) : (
        <ul aria-label={listName}>
          {lines?.map((line) => (
            <RailLine key={line.key} line={line} shown={shown}>
              {mark(line)}
            </RailLine>
          ))}
        </ul>
      )}
    </>
  );
}

/** A group's heading and three lines, as skeletons, while its list is first read. */
function GroupSkeleton({ name, shown }: { name: string; shown: boolean }) {
  const seen = useBlinkPassed();
  return (
    <div aria-hidden="true" data-skeleton="" className={cn(!seen && "invisible")}>
      <div className="mt-1 flex h-8 shrink-0 items-end px-4 pb-1.5">
        {shown ? (
          <span className="truncate text-[13px] font-bold text-fg">{name}</span>
        ) : (
          <span className="mb-1 w-6 border-t border-line" />
        )}
      </div>
      {["w-24", "w-32", "w-20"].map((width) => (
        <div key={width} className="ml-2 mr-[7px] flex h-10 items-center">
          <span className="flex size-10 shrink-0 items-center justify-center">
            <Bar className="size-6 rounded-md" />
          </span>
          {shown ? <Bar className={cn("h-3", width)} /> : null}
        </div>
      ))}
    </div>
  );
}

/**
 * One line of the rail: a link named by the whole name (visually hidden
 * while the rail is collapsed, its icon or letter hidden from assistive
 * technology), described by its count in words once known, its count at
 * the right while the rail is open. No title attribute and no tooltip:
 * hovering or focusing the rail opens it, which shows every name.
 */
function RailLine(props: { line: RailItem; shown: boolean; children: ReactNode }) {
  return (
    <li>
      <RailLink {...props} />
    </li>
  );
}

/** A line's link, in a list (RailLine) or alone at the rail's foot (Manage). */
function RailLink({
  line,
  shown,
  children,
}: {
  line: RailItem;
  shown: boolean;
  children: ReactNode;
}) {
  const descriptionId = useId();
  return (
    <Link
      to={line.to}
      data-rail-line={line.key}
      aria-current={line.current ? "page" : undefined}
      aria-describedby={line.description === null ? undefined : descriptionId}
      className={cn(
        "ml-2 mr-[7px] flex h-10 items-center rounded-full whitespace-nowrap",
        line.current
          ? "bg-inverse font-bold text-on-inverse"
          : "font-medium text-fg mouse-hover:bg-chip",
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          "flex size-10 shrink-0 items-center justify-center",
          line.current ? "text-on-inverse" : "text-muted",
        )}
      >
        {children}
      </span>
      <span dir="auto" className={shown ? "min-w-0 flex-1 truncate" : "sr-only"}>
        {line.name}
      </span>
      {shown && line.count !== null ? (
        <span
          aria-hidden="true"
          className={cn(
            "mr-3.5 ml-2 shrink-0 text-small tabular-nums",
            // On the current line's black pill, its own colour, bold: the
            // warning's would not read on it.
            line.current
              ? "font-bold text-on-inverse"
              : line.warn
                ? "font-bold text-warn"
                : "text-muted",
          )}
        >
          {countFigure(line.count)}
        </span>
      ) : null}
      {line.description === null ? null : (
        <span id={descriptionId} hidden>
          {line.description}
        </span>
      )}
    </Link>
  );
}
