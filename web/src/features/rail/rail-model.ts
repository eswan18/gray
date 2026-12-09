import type { Home, Project, SavedFilter } from "@/api/types.gen";
import { HOME_NAME } from "@/features/home/home-screen";
import { WHITE_SPACE } from "@/features/quick-add/title";
import { listBehind, listScreenOf, type ListScreen } from "@/features/task/task-entry";
import { nameKey } from "@/lib/typed/typed";

/**
 * What the rail (desktop) and the phone's "Go to" sheet both list, and
 * how: the views, the projects and the saved
 * filters, each with its address, its whole name, its count when known
 * and the words a screen reader hears for it, and which of them is the
 * screen on show. Pure: the components read the lists and the Overview's
 * data, and draw what this gives.
 */

/** A screen the rail or the sheet can show as current: a list screen, or Manage. */
export type Screen = ListScreen | { kind: "manage" };

/** Where a task is open: /task/<ref>. */
const TASK_ADDRESS = /^\/task\/[^/]+\/?$/;

/**
 * The screen on show at location, as the rail marks it current: the
 * screen at its own address; behind an open task, the list the task was
 * opened from (task-entry.ts's listBehind), else the Overview; null for
 * an address that shows no screen of the rail's (one not found).
 */
export function currentScreen(location: { pathname: string; state: unknown }): Screen | null {
  const { pathname, state } = location;
  if (TASK_ADDRESS.test(pathname)) {
    const behind = listBehind(state);
    return (behind && listScreenOf(behind.pathname)) ?? { kind: "overview" };
  }
  if (pathname === "/manage" || pathname === "/manage/") return { kind: "manage" };
  return listScreenOf(pathname);
}

/**
 * Whether the screen on show reads the Overview's data itself (the
 * Overview, Today and Upcoming), so that the rail and the sheet, which
 * read it for their counts, need ask for nothing more there.
 */
export function readsTheHome(screen: Screen | null): boolean {
  return screen?.kind === "overview" || screen?.kind === "today" || screen?.kind === "upcoming";
}

/**
 * The letter that stands for a project in the collapsed rail: the first
 * grapheme of its name (white space before it passed over), a to z
 * upper-cased by arithmetic as typed entry treats ASCII, any other as
 * written (an accented letter, an emoji, a right-to-left letter).
 */
export function letterOf(name: string): string {
  const segmenter = new Intl.Segmenter(undefined, { granularity: "grapheme" });
  for (const { segment } of segmenter.segment(name)) {
    const cp = segment.codePointAt(0) ?? 0;
    if (segment.length === 1 && WHITE_SPACE.has(cp)) continue;
    if (segment.length === 1 && cp >= 0x61 && cp <= 0x7a) return String.fromCodePoint(cp - 0x20);
    return segment;
  }
  return "";
}

/**
 * A count as the rail, the sheet and the screens' headings write it:
 * 1,000. The words below are the counts a screen reader hears, the same
 * in the rail and on the screen they count.
 */
export function countFigure(n: number): string {
  return n.toLocaleString("en-GB");
}

const figure = countFigure;

/** A count of tasks in words, as the rail and the screens say it: "1 task", "1,000 tasks". */
export function tasksText(n: number): string {
  return n === 1 ? "1 task" : `${figure(n)} tasks`;
}

/**
 * Today's count in words, for a screen reader (the rail's and the sheet's
 * Today, and Today's own screen): "5 tasks, 2 overdue", or "3 tasks" when
 * none is overdue. total counts the overdue ones too.
 */
export function todayCountWords(total: number, overdue: number): string {
  return overdue > 0 ? `${tasksText(total)}, ${figure(overdue)} overdue` : tasksText(total);
}

/**
 * The slab's line on the Overview and Today: how many are to do today and
 * how many of them are late, "7 to do today, 1 late"; the late part left
 * out when none is, and "" when there is nothing to do today.
 */
export function todayLine(total: number, overdue: number): string {
  if (total === 0) return "";
  return overdue > 0
    ? `${figure(total)} to do today, ${figure(overdue)} late`
    : `${figure(total)} to do today`;
}

/** Upcoming's count in words (the rail's, the sheet's and Upcoming's own): "4 tasks". */
export function upcomingCountWords(total: number): string {
  return tasksText(total);
}

/** A project's open count in words (the rail's, the sheet's and its screen's): "8 open tasks". */
export function projectCountWords(open: number): string {
  return open === 1 ? "1 open task" : `${figure(open)} open tasks`;
}

/** The counts the rail shows, from the Overview's data (keys.home). */
export type Counts = {
  /** Today's: Overdue's count and Today's. */
  today: number;
  /** How many of today's are overdue. */
  overdue: number;
  /** Upcoming's: Coming up's count. */
  upcoming: number;
  /** Each project's open count; a project left out has none open. */
  projects: ReadonlyMap<string, number>;
};

/** The rail's counts from the Overview's data. */
export function countsOf(home: Home): Counts {
  const count = (key: string) => home.sections.find((s) => s.key === key)?.count ?? 0;
  const overdue = count("overdue");
  return {
    today: overdue + count("today"),
    overdue,
    upcoming: count("coming_up"),
    projects: new Map(home.open_counts.map((c) => [c.project_id, c.count])),
  };
}

/** One line of the rail or the sheet. */
export type RailItem = {
  /** Unique among the lines: "overview", "today", "upcoming", "project:<id>", "filter:<id>". */
  key: string;
  /** Its address. */
  to: string;
  /** The whole name, its link's accessible name. */
  name: string;
  /** A project's letter (letterOf); null for a view or a filter. */
  letter: string | null;
  /** Its count, shown while the rail shows counts; null where there is none, or none known yet. */
  count: number | null;
  /** The count in words, the link's description; null with no count. */
  description: string | null;
  /** Today holding an overdue task: its count in the warning colour, and bold. */
  warn: boolean;
  /** The screen on show (aria-current="page"). */
  current: boolean;
};

/** The view a line stands for. */
export type ViewKey = "overview" | "today" | "upcoming";

/** What the rail and the sheet list: a group is undefined until its list arrives. */
export type RailLists = {
  views: (RailItem & { key: ViewKey })[];
  projects: RailItem[] | undefined;
  filters: RailItem[] | undefined;
};

/** The personal project first, whatever its date, then the rest in the server's order: by creation. */
export function inRailOrder(projects: readonly Project[]): Project[] {
  return [...projects.filter((p) => p.is_personal), ...projects.filter((p) => !p.is_personal)];
}

function isCurrent(current: Screen | null, kind: Screen["kind"], id?: string): boolean {
  if (current?.kind !== kind) return false;
  return id === undefined || ("id" in current && current.id === id);
}

/**
 * The rail's lines: the views (Overview, Today,
 * Upcoming); the projects, personal first, then by creation, each with its
 * letter; the saved filters, by name as the server lists them (code point
 * order). Counts come from home, when given: Today's and Upcoming's from
 * its sections, a project's from its open counts (0 when it has none
 * open); the Overview and the filters have none.
 */
export function railLists({
  projects,
  filters,
  home,
  current,
}: {
  projects: readonly Project[] | undefined;
  filters: readonly SavedFilter[] | undefined;
  home: Home | undefined;
  current: Screen | null;
}): RailLists {
  const counts = home ? countsOf(home) : null;
  const item = (
    fields: Pick<RailItem, "key" | "to" | "name" | "current"> & Partial<RailItem>,
  ): RailItem => ({ letter: null, count: null, description: null, warn: false, ...fields });
  const view = (key: ViewKey, fields: Pick<RailItem, "to" | "name"> & Partial<RailItem>) => ({
    ...item({ key, current: isCurrent(current, key), ...fields }),
    key,
  });
  const views = [
    view("overview", { to: "/", name: HOME_NAME }),
    view("today", {
      to: "/today",
      name: "Today",
      count: counts?.today ?? null,
      description: counts ? todayCountWords(counts.today, counts.overdue) : null,
      warn: (counts?.overdue ?? 0) > 0,
    }),
    view("upcoming", {
      to: "/upcoming",
      name: "Upcoming",
      count: counts?.upcoming ?? null,
      description: counts ? upcomingCountWords(counts.upcoming) : null,
    }),
  ];
  return {
    views,
    projects: projects
      ? inRailOrder(projects).map((p) => {
          const open = counts ? (counts.projects.get(p.id) ?? 0) : null;
          return item({
            key: `project:${p.id}`,
            to: `/projects/${p.id}`,
            name: p.name,
            letter: letterOf(p.name),
            current: isCurrent(current, "project", p.id),
            count: open,
            description: open === null ? null : projectCountWords(open),
          });
        })
      : undefined,
    filters: filters?.map((f) =>
      item({
        key: `filter:${f.id}`,
        to: `/filters/${f.id}`,
        name: f.name,
        current: isCurrent(current, "filter", f.id),
      }),
    ),
  };
}

/**
 * The name of the screen on show, as the phone's header writes it: the
 * view's; a project's or a filter's name
 * from its list, null while the list is on its way, and the not-found
 * screen's heading when the list has no such one; "Not found" for an
 * address that shows no screen of the rail's.
 */
export function screenName(
  screen: Screen | null,
  projects: readonly Project[] | undefined,
  filters: readonly SavedFilter[] | undefined,
): string | null {
  switch (screen?.kind) {
    case undefined:
      return "Not found";
    case "overview":
      return HOME_NAME;
    case "today":
      return "Today";
    case "upcoming":
      return "Upcoming";
    case "search":
      return "Search";
    case "manage":
      return "Manage";
    case "project": {
      if (!projects) return null;
      return projects.find((p) => p.id === screen.id)?.name ?? "Project not found";
    }
    case "filter": {
      if (!filters) return null;
      return filters.find((f) => f.id === screen.id)?.name ?? "Saved filter not found";
    }
  }
}

/**
 * The lines whose names hold what was typed (the phone's "Go to"
 * field), names and text compared as typed entry folds names
 * (nameKey: white space collapsed, case folded as Go folds it), never by
 * toLowerCase; every line when nothing was typed. A group whose list has
 * not arrived stays undefined.
 */
export function narrowed(lists: RailLists, typed: string): RailLists {
  const key = nameKey(typed);
  if (key === "") return lists;
  const keep = <T extends RailItem>(lines: T[]) =>
    lines.filter((l) => nameKey(l.name).includes(key));
  return {
    views: keep(lists.views),
    projects: lists.projects && keep(lists.projects),
    filters: lists.filters && keep(lists.filters),
  };
}

/**
 * Manage's line, at the foot of the rail (above Keep open) and of the
 * phone's "Go to": never narrowed by what is
 * typed, and with no count.
 */
export function manageLine(current: Screen | null): RailItem {
  return {
    key: "manage",
    to: "/manage",
    name: "Manage",
    letter: null,
    count: null,
    description: null,
    warn: false,
    current: current?.kind === "manage",
  };
}

/** Every line of lists in order, the views first. */
export function linesOf(lists: RailLists): RailItem[] {
  return [...lists.views, ...(lists.projects ?? []), ...(lists.filters ?? [])];
}
