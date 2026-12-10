import { HOME_NAME } from "@/features/home/home-screen";
import {
  countsOf,
  currentScreen,
  inRailOrder,
  letterOf,
  linesOf,
  narrowed,
  projectCountWords,
  railLists,
  readsTheHome,
  screenName,
  todayCountWords,
  todayLine,
  upcomingCountWords,
  type Screen,
} from "@/features/rail/rail-model";
import { openedFrom } from "@/features/task/task-entry";
import { home, homeSection, project, savedFilter, task } from "@/test/fixtures";

// What the rail and the phone's "Go to" list.

describe("a project's letter", () => {
  it.each([
    ["work", "W"],
    ["Work", "W"],
    ["zebra", "Z"],
    ["1st things", "1"],
    ["école", "é"],
    ["ßeta", "ß"],
    // The Kelvin sign is not k: only a to z are upper-cased.
    ["\u{212A}elvin", "\u{212A}"],
    ["ſtar", "ſ"],
    // A grapheme of several code points stays whole: an emoji, a family, a flag.
    ["🌱 Garden", "🌱"],
    ["👨\u{200D}👩\u{200D}👧 Family", "👨\u{200D}👩\u{200D}👧"],
    ["🇯🇵 Trip", "🇯🇵"],
    ["e\u{301}clair", "e\u{301}"],
    // Right to left, as written.
    ["עבודה", "ע"],
    ["\u{202E}evil", "\u{202E}"],
    // White space before the name is passed over.
    ["  plants", "P"],
    ["", ""],
  ])("of %j is %j", (name, letter) => {
    expect(letterOf(name)).toBe(letter);
  });
});

describe("the counts in words", () => {
  it("say Today's overdue tasks only when there are some", () => {
    expect(todayCountWords(5, 2)).toBe("5 tasks, 2 overdue");
    expect(todayCountWords(3, 0)).toBe("3 tasks");
    expect(todayCountWords(1, 1)).toBe("1 task, 1 overdue");
    expect(todayCountWords(0, 0)).toBe("0 tasks");
    expect(todayCountWords(1200, 1001)).toBe("1,200 tasks, 1,001 overdue");
  });

  it("say the slab's line for today: to do and late, nothing when there is nothing", () => {
    expect(todayLine(7, 1)).toBe("7 to do today, 1 late");
    expect(todayLine(3, 0)).toBe("3 to do today");
    expect(todayLine(1, 1)).toBe("1 to do today, 1 late");
    expect(todayLine(0, 0)).toBe("");
    expect(todayLine(1200, 1001)).toBe("1,200 to do today, 1,001 late");
  });

  it("say Upcoming's tasks and a project's open tasks", () => {
    expect(upcomingCountWords(4)).toBe("4 tasks");
    expect(upcomingCountWords(1)).toBe("1 task");
    expect(projectCountWords(8)).toBe("8 open tasks");
    expect(projectCountWords(1)).toBe("1 open task");
    expect(projectCountWords(0)).toBe("0 open tasks");
  });
});

const PERSONAL = project({ name: "Personal", is_personal: true });
const HOMEP = project({ name: "Home" });
const WORK = project({ name: "Work" });
const SIDE = project({ name: "Side project" });
const THIS_WEEK = savedFilter({ name: "This week" });
const WAITING = savedFilter({ name: "Waiting on someone" });

const dated = (n: number) => Array.from({ length: n }, () => task());

const theHome = () =>
  home(
    [
      homeSection({ key: "overdue", tasks: dated(2) }),
      homeSection({ key: "today", tasks: dated(2), count: 3 }),
      homeSection({ key: "ready", tasks: dated(3) }),
      homeSection({ key: "coming_up", tasks: [], count: 4 }),
    ],
    {
      open_counts: [
        { project_id: PERSONAL.id, count: 6 },
        { project_id: WORK.id, count: 8 },
        { project_id: SIDE.id, count: 3 },
      ],
    },
  );

describe("the counts", () => {
  it("are Today's from Overdue and Today, Upcoming's from Coming up, each project's from the open counts", () => {
    const counts = countsOf(theHome());
    expect(counts.today).toBe(5);
    expect(counts.overdue).toBe(2);
    expect(counts.upcoming).toBe(4);
    expect(counts.projects.get(WORK.id)).toBe(8);
    expect(counts.projects.get(HOMEP.id)).toBeUndefined();
  });

  it("count a missing section as empty", () => {
    const h = theHome();
    h.sections = h.sections.filter((s) => s.key !== "overdue");
    expect(countsOf(h)).toMatchObject({ today: 3, overdue: 0, upcoming: 4 });
  });
});

describe("the lines", () => {
  const lists = (current: Screen | null = { kind: "overview" }, withHome = true) =>
    railLists({
      projects: [HOMEP, WORK, PERSONAL, SIDE],
      filters: [THIS_WEEK, WAITING],
      home: withHome ? theHome() : undefined,
      current,
    });

  it("list the views, then the projects with the personal one first, then the filters as the server orders them", () => {
    const l = lists();
    expect(l.views.map((v) => [v.name, v.to])).toEqual([
      [HOME_NAME, "/"],
      ["Today", "/today"],
      ["Upcoming", "/upcoming"],
    ]);
    expect(l.projects!.map((p) => [p.name, p.to, p.letter])).toEqual([
      ["Personal", `/projects/${PERSONAL.id}`, "P"],
      ["Home", `/projects/${HOMEP.id}`, "H"],
      ["Work", `/projects/${WORK.id}`, "W"],
      ["Side project", `/projects/${SIDE.id}`, "S"],
    ]);
    expect(l.filters!.map((f) => [f.name, f.to, f.letter])).toEqual([
      ["This week", `/filters/${THIS_WEEK.id}`, null],
      ["Waiting on someone", `/filters/${WAITING.id}`, null],
    ]);
  });

  it("keep the server's order of projects but for the personal one", () => {
    expect(inRailOrder([WORK, HOMEP, PERSONAL]).map((p) => p.name)).toEqual([
      "Personal",
      "Work",
      "Home",
    ]);
  });

  it("carry the counts and their words: Today's in the warning colour while one is overdue", () => {
    const l = lists();
    const [overview, today, upcoming] = l.views;
    expect([overview.count, overview.description]).toEqual([null, null]);
    expect([today.count, today.description, today.warn]).toEqual([5, "5 tasks, 2 overdue", true]);
    expect([upcoming.count, upcoming.description, upcoming.warn]).toEqual([4, "4 tasks", false]);
    expect(l.projects!.map((p) => [p.count, p.description])).toEqual([
      [6, "6 open tasks"],
      [0, "0 open tasks"],
      [8, "8 open tasks"],
      [3, "3 open tasks"],
    ]);
    for (const f of l.filters!) expect([f.count, f.description]).toEqual([null, null]);
  });

  it("carry no count before the Overview's data is known", () => {
    const l = lists({ kind: "overview" }, false);
    for (const line of [...l.views, ...l.projects!, ...l.filters!]) {
      expect([line.count, line.description, line.warn]).toEqual([null, null, false]);
    }
  });

  it("leave Today plain when nothing is overdue", () => {
    const h = theHome();
    h.sections = h.sections.map((s) => (s.key === "overdue" ? { ...s, count: 0, tasks: [] } : s));
    const today = railLists({ projects: [], filters: [], home: h, current: null }).views[1];
    expect([today.count, today.description, today.warn]).toEqual([3, "3 tasks", false]);
  });

  it("leave a group out until its list arrives", () => {
    const l = railLists({
      projects: undefined,
      filters: undefined,
      home: undefined,
      current: null,
    });
    expect(l.views).toHaveLength(3);
    expect(l.projects).toBeUndefined();
    expect(l.filters).toBeUndefined();
  });

  it.each<[Screen | null, string | null]>([
    [{ kind: "overview" }, "overview"],
    [{ kind: "today" }, "today"],
    [{ kind: "upcoming" }, "upcoming"],
    [{ kind: "project", id: WORK.id }, `project:${WORK.id}`],
    [{ kind: "filter", id: WAITING.id }, `filter:${WAITING.id}`],
    [{ kind: "project", id: "unknown" }, null],
    [{ kind: "search" }, null],
    [{ kind: "manage" }, null],
    [null, null],
  ])("mark %j's line current", (current, key) => {
    const l = lists(current);
    const all = [...l.views, ...l.projects!, ...l.filters!];
    expect(all.filter((line) => line.current).map((line) => line.key)).toEqual(
      key === null ? [] : [key],
    );
  });
});

describe("the screen on show", () => {
  const behind = (pathname: string) => ({
    pathname: "/task/0123abcd",
    state: openedFrom({ pathname, search: "", key: "k" }),
  });

  it.each<[string, Screen | null]>([
    ["/", { kind: "overview" }],
    ["/today", { kind: "today" }],
    ["/upcoming", { kind: "upcoming" }],
    ["/projects/p1", { kind: "project", id: "p1" }],
    ["/filters/f1", { kind: "filter", id: "f1" }],
    ["/search", { kind: "search" }],
    ["/manage", { kind: "manage" }],
    ["/nope", null],
    ["/projects", null],
  ])("at %s is %j", (pathname, screen) => {
    expect(currentScreen({ pathname, state: null })).toEqual(screen);
  });

  it("behind an open task is the list it was opened from", () => {
    expect(currentScreen(behind("/projects/p1"))).toEqual({ kind: "project", id: "p1" });
    expect(currentScreen(behind("/today"))).toEqual({ kind: "today" });
    expect(currentScreen(behind("/filters/f1"))).toEqual({ kind: "filter", id: "f1" });
    expect(currentScreen(behind("/search"))).toEqual({ kind: "search" });
  });

  it("behind a task opened from outside the app, or from no list, is the Overview", () => {
    expect(currentScreen({ pathname: "/task/0123abcd", state: null })).toEqual({
      kind: "overview",
    });
    expect(currentScreen(behind("/manage"))).toEqual({ kind: "overview" });
    expect(currentScreen({ pathname: "/task/0123abcd", state: { from: "/today" } })).toEqual({
      kind: "overview",
    });
  });
});

describe("the screen's name", () => {
  it.each<[Screen | null, string | null]>([
    [{ kind: "overview" }, HOME_NAME],
    [{ kind: "today" }, "Today"],
    [{ kind: "upcoming" }, "Upcoming"],
    [{ kind: "search" }, "Search"],
    [{ kind: "manage" }, "Manage"],
    [{ kind: "project", id: WORK.id }, "Work"],
    [{ kind: "project", id: "gone" }, "Project not found"],
    [{ kind: "filter", id: WAITING.id }, "Waiting on someone"],
    [{ kind: "filter", id: "gone" }, "Saved filter not found"],
    [null, "Not found"],
  ])("of %j is %j", (screen, name) => {
    expect(screenName(screen, [WORK], [WAITING])).toBe(name);
  });

  it("is not known for a project or a filter while its list is on its way", () => {
    expect(screenName({ kind: "project", id: WORK.id }, undefined, [])).toBeNull();
    expect(screenName({ kind: "filter", id: WAITING.id }, [], undefined)).toBeNull();
  });
});

describe("narrowing by what was typed", () => {
  const lists = () =>
    railLists({
      projects: [PERSONAL, HOMEP, WORK, project({ name: "École" })],
      filters: [THIS_WEEK, WAITING],
      home: undefined,
      current: null,
    });
  const names = (typed: string) => linesOf(narrowed(lists(), typed)).map((l) => l.name);

  it("keeps every line, views first, when nothing was typed", () => {
    expect(names("")).toEqual([
      HOME_NAME,
      "Today",
      "Upcoming",
      "Personal",
      "Home",
      "Work",
      "École",
      "This week",
      "Waiting on someone",
    ]);
    expect(names("   ")).toHaveLength(9);
  });

  it("keeps the lines whose names hold it, case folded as typed entry folds names", () => {
    expect(names("wo")).toEqual(["Work"]);
    expect(names("WO")).toEqual(["Work"]);
    expect(names("école")).toEqual(["École"]);
    expect(names("o")).toEqual(
      expect.arrayContaining(["Upcoming", "Personal", "Home", "Work", "Waiting on someone"]),
    );
    expect(names(" this   WEEK ")).toEqual(["This week"]);
    expect(names("zz")).toEqual([]);
  });

  it("leaves a group not yet arrived undefined", () => {
    const n = narrowed(
      railLists({ projects: undefined, filters: undefined, home: undefined, current: null }),
      "to",
    );
    expect(n.views.map((v) => v.name)).toEqual(["Today"]);
    expect(n.projects).toBeUndefined();
    expect(n.filters).toBeUndefined();
  });
});

describe("the screens that read the Overview's data themselves", () => {
  it("are the Overview, Today and Upcoming", () => {
    expect(readsTheHome({ kind: "overview" })).toBe(true);
    expect(readsTheHome({ kind: "today" })).toBe(true);
    expect(readsTheHome({ kind: "upcoming" })).toBe(true);
    expect(readsTheHome({ kind: "project", id: "p" })).toBe(false);
    expect(readsTheHome({ kind: "search" })).toBe(false);
    expect(readsTheHome(null)).toBe(false);
  });
});
