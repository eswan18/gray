import { QueryClient, QueryObserver } from "@tanstack/react-query";

import {
  addLabel,
  addProject,
  cachedTask,
  freshestTask,
  markCompleting,
  putTaskInLists,
  replaceTask,
} from "@/api/cache";
import { keys } from "@/api/keys";
import { rollsForward } from "@/api/query-client";
import type { Home, Label, ProjectHome, Task } from "@/api/types.gen";
import {
  home,
  homeSection,
  PERSONAL_PROJECT_ID,
  project,
  projectHome,
  task,
} from "@/test/fixtures";

const TODAY = "2026-12-03";
const rent = task({ title: "Pay rent", due_date: TODAY, display_due_date: TODAY });
const book = task({ title: "Read a book" });
const dentist = task({ title: "Dentist", due_date: "2026-12-05", display_due_date: "2026-12-05" });

function filled() {
  const qc = new QueryClient();
  const h: Home = home([
    homeSection({ key: "today", tasks: [rent], count: 7 }),
    homeSection({ key: "ready", tasks: [book] }),
    homeSection({ key: "coming_up", tasks: [dentist] }),
  ]);
  qc.setQueryData(keys.home, h);
  qc.setQueryData(keys.search("q", "rent", null), [rent, book]);
  qc.setQueryData(keys.search("where", "priority = 4", null), [book, rent]);
  qc.setQueryData(keys.search("q", "dentist", null), [dentist]);
  // A list of pages, as an infinite query keeps one.
  qc.setQueryData(["tasks", "paged"], { pages: [[book], [rent]], pageParams: [0, 1] });
  // A project's screen, and a saved filter's tasks in pages: task lists too.
  const personal = projectHome(
    [homeSection({ key: "today", tasks: [rent] }), homeSection({ key: "later", tasks: [book] })],
    { project: project({ id: PERSONAL_PROJECT_ID, name: "Personal", is_personal: true }) },
  );
  qc.setQueryData(keys.projectHome(PERSONAL_PROJECT_ID), personal);
  qc.setQueryData(keys.filterTasks("f1"), { pages: [[rent, book]], pageParams: [0] });
  qc.setQueryData(keys.task(rent.id), rent);
  const others = {
    me: { id: "me" },
    projects: [project()],
    comments: [{ id: "c1", body: "Paid" }],
  };
  qc.setQueryData(keys.me, others.me);
  qc.setQueryData(keys.projects, others.projects);
  qc.setQueryData(keys.comments(rent.id), others.comments);
  return { qc, h, personal, others };
}

const homeOf = (qc: QueryClient) => qc.getQueryData<Home>(keys.home)!;
const personalOf = (qc: QueryClient) =>
  qc.getQueryData<ProjectHome>(keys.projectHome(PERSONAL_PROJECT_ID))!;
const tasksIn = (qc: QueryClient, key: readonly unknown[]) => qc.getQueryData<Task[]>(key)!;

describe("replaceTask", () => {
  it("puts the task wherever it is shown, and its own key, and nothing else moves", () => {
    const { qc, h, personal, others } = filled();
    const paid = { ...rent, title: "Pay rent (December)", due_date: "2027-01-03" };
    replaceTask(qc, paid);

    const after = homeOf(qc);
    expect(after.sections[1].tasks).toEqual([paid]);
    // Every count and every other task as it was; nothing moved between sections.
    expect(after.sections.map((s) => s.count)).toEqual(h.sections.map((s) => s.count));
    expect(after.sections.map((s) => s.tasks.map((t) => t.id))).toEqual(
      h.sections.map((s) => s.tasks.map((t) => t.id)),
    );
    expect(after.sections[2].tasks[0]).toBe(book);
    expect(tasksIn(qc, keys.search("q", "rent", null))).toEqual([paid, book]);
    expect(tasksIn(qc, keys.search("where", "priority = 4", null))).toEqual([book, paid]);
    expect(qc.getQueryData(["tasks", "paged"])).toEqual({
      pages: [[book], [paid]],
      pageParams: [0, 1],
    });
    // A project's screen: the task in its section, the project itself untouched.
    expect(personalOf(qc).sections.map((s) => s.tasks)).toEqual([[], [paid], [], [], [book]]);
    expect(personalOf(qc).project).toBe(personal.project);
    expect(personalOf(qc).sections[4].tasks[0]).toBe(book);
    expect(qc.getQueryData(keys.filterTasks("f1"))).toEqual({
      pages: [[paid, book]],
      pageParams: [0],
    });
    expect(qc.getQueryData(keys.task(rent.id))).toEqual(paid);
    expect(qc.getQueryData(keys.me)).toBe(others.me);
    expect(qc.getQueryData(keys.projects)).toBe(others.projects);
    expect(qc.getQueryData(keys.comments(rent.id))).toBe(others.comments);
  });

  it("leaves a list that does not hold the task the same value, so nothing showing it renders again", () => {
    const { qc } = filled();
    const dentistList = tasksIn(qc, keys.search("q", "dentist", null));
    replaceTask(qc, { ...rent, title: "Changed" });
    expect(tasksIn(qc, keys.search("q", "dentist", null))).toBe(dentistList);
  });

  it("writes the task's own key from the server's answer even when it was not kept", () => {
    const { qc } = filled();
    expect(qc.getQueryData(keys.task(book.id))).toBeUndefined();
    replaceTask(qc, book);
    expect(qc.getQueryData(keys.task(book.id))).toEqual(book);
  });
});

describe("putTaskInLists", () => {
  it("puts the task in every list that shows it, and never on its own key: an edit not yet answered is not the server's", () => {
    const { qc, h } = filled();
    const edited = { ...rent, title: "Pay rent (being edited)" };
    putTaskInLists(qc, edited);
    expect(homeOf(qc).sections[1].tasks).toEqual([edited]);
    expect(homeOf(qc).sections.map((s) => s.count)).toEqual(h.sections.map((s) => s.count));
    expect(tasksIn(qc, keys.search("q", "rent", null))).toEqual([edited, book]);
    expect(qc.getQueryData(["tasks", "paged"])).toEqual({
      pages: [[book], [edited]],
      pageParams: [0, 1],
    });
    // The server's copy stays as it was; a key not kept is not made.
    expect(qc.getQueryData(keys.task(rent.id))).toBe(rent);
    putTaskInLists(qc, { ...book, title: "Read two books" });
    expect(qc.getQueryData(keys.task(book.id))).toBeUndefined();
  });
});

describe("markCompleting", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date("2026-12-03T10:15:00.000Z"));
  });

  it("marks the task completed now wherever it is shown, and nothing else", () => {
    const { qc, h } = filled();
    markCompleting(qc, rent);
    const done = { ...rent, completed_at: "2026-12-03T10:15:00.000Z" };
    expect(homeOf(qc).sections[1].tasks).toEqual([done]);
    expect(homeOf(qc).sections.map((s) => s.count)).toEqual(h.sections.map((s) => s.count));
    expect(tasksIn(qc, keys.search("q", "rent", null))).toEqual([done, book]);
    expect(personalOf(qc).sections[1].tasks).toEqual([done]);
    expect(qc.getQueryData(keys.filterTasks("f1"))).toEqual({
      pages: [[done, book]],
      pageParams: [0],
    });
    expect(qc.getQueryData(keys.task(rent.id))).toEqual(done);
  });

  it("writes no key of the task's own that was not kept: a guess is not the server's copy", () => {
    const { qc } = filled();
    markCompleting(qc, book);
    expect(qc.getQueryData(keys.task(book.id))).toBeUndefined();
    expect(homeOf(qc).sections[2].tasks[0].completed_at).toBe("2026-12-03T10:15:00.000Z");
  });

  it("returns what puts the task back exactly as it was", () => {
    const { qc } = filled();
    const before = {
      home: structuredClone(homeOf(qc)),
      rentSearch: structuredClone(tasksIn(qc, keys.search("q", "rent", null))),
      own: structuredClone(qc.getQueryData(keys.task(rent.id))),
    };
    const restore = markCompleting(qc, rent);
    restore();
    expect(homeOf(qc)).toEqual(before.home);
    expect(tasksIn(qc, keys.search("q", "rent", null))).toEqual(before.rentSearch);
    expect(qc.getQueryData(keys.task(rent.id))).toEqual(before.own);
  });

  it("puts back only its guess on the task's own key, never an edit the task was given with", () => {
    // The panel's checkbox completes the task as the panel shows it: the
    // server's copy with an edit not yet answered on top.
    const { qc } = filled();
    const shown = { ...rent, title: "Pay rent (being edited)" };
    const restore = markCompleting(qc, shown);
    expect(qc.getQueryData<Task>(keys.task(rent.id))).toEqual({
      ...rent,
      completed_at: "2026-12-03T10:15:00.000Z",
    });
    restore();
    expect(qc.getQueryData(keys.task(rent.id))).toEqual(rent);
    expect(homeOf(qc).sections[1].tasks).toEqual([shown]);
  });

  it("leaves the task's own key alone on the way back when it was never kept, or the server has answered since", () => {
    const { qc } = filled();
    markCompleting(qc, book)();
    expect(qc.getQueryData(keys.task(book.id))).toBeUndefined();
    const restore = markCompleting(qc, rent);
    const answered = { ...rent, title: "Renamed elsewhere" };
    qc.setQueryData(keys.task(rent.id), answered);
    restore();
    expect(qc.getQueryData(keys.task(rent.id))).toEqual(answered);
  });
});

describe("cachedTask", () => {
  it("is the task's own key when kept, else its copy in a list, else nothing", () => {
    const { qc } = filled();
    expect(cachedTask(qc, rent.id)).toBe(rent);
    expect(cachedTask(qc, book.id)).toEqual(book);
    expect(cachedTask(qc, dentist.id)).toEqual(dentist);
    qc.setQueryData(keys.task(book.id), { ...book, title: "Own" });
    expect(cachedTask(qc, book.id)?.title).toBe("Own");
    expect(cachedTask(qc, "0f000000-0000-4000-8000-00000000dead")).toBeUndefined();
  });
});

describe("freshestTask", () => {
  it("is the copy the server changed last, of the task's own key and every list's", () => {
    const { qc } = filled();
    const later = { ...book, title: "Read two books", updated_at: "2026-12-02T09:00:00Z" };
    qc.setQueryData(keys.search("q", "rent", null), [rent, later]);
    expect(freshestTask(qc, book.id)).toEqual(later);
    const own = { ...book, title: "Own", updated_at: "2026-12-02T10:00:00Z" };
    qc.setQueryData(keys.task(book.id), own);
    expect(freshestTask(qc, book.id)).toEqual(own);
  });

  it("is a list's copy on a tie, which shows the panel's edits not yet answered", () => {
    const { qc } = filled();
    const edited = { ...rent, title: "Pay the rent" };
    putTaskInLists(qc, edited);
    expect(freshestTask(qc, rent.id)?.title).toBe("Pay the rent");
  });

  it("is the same object while nothing changes it, and nothing once every copy has gone", () => {
    const { qc } = filled();
    expect(freshestTask(qc, dentist.id)).toBe(freshestTask(qc, dentist.id));
    qc.setQueryData(keys.home, home());
    qc.removeQueries({ queryKey: keys.search("q", "dentist", null) });
    expect(freshestTask(qc, dentist.id)).toBeUndefined();
  });
});

describe("addProject and addLabel", () => {
  const made = (id: string, name: string, projectId = "p1"): Label => ({
    id,
    project_id: projectId,
    name,
    created_at: "2026-12-04T09:00:00Z",
    updated_at: "2026-12-04T09:00:00Z",
  });

  it("put a new project last in the cached list, as the server lists them (by when made), and know it has no labels", async () => {
    const qc = new QueryClient();
    const first = project({ name: "Personal" });
    const garden = project({ name: "Garden" });
    qc.setQueryData(keys.projects, [first]);
    await addProject(qc, garden);
    expect(qc.getQueryData(keys.projects)).toEqual([first, garden]);
    expect(qc.getQueryData(keys.labels(garden.id))).toEqual([]);
    // Once only, should the list have been read with it already.
    await addProject(qc, garden);
    expect(qc.getQueryData(keys.projects)).toEqual([first, garden]);
  });

  it("put a new label in the cached list where the server lists it: by name by code point, then id", async () => {
    const qc = new QueryClient();
    const errands = made("b", "errands");
    const zebra = made("c", "Zebra");
    qc.setQueryData(keys.labels("p1"), [zebra, errands]);
    await addLabel(qc, made("a", "health"));
    await addLabel(qc, made("0", "Apple"));
    expect(qc.getQueryData<Label[]>(keys.labels("p1"))!.map((l) => l.name)).toEqual([
      "Apple",
      "Zebra",
      "errands",
      "health",
    ]);
    // Another project's list is not touched.
    expect(qc.getQueryData(keys.labels("p2"))).toBeUndefined();
  });

  it("read the list instead when none is cached, rather than show one entry as the whole list", async () => {
    const qc = new QueryClient();
    const reads = { projects: 0, labels: 0 };
    // Observed, as a screen would hold them, so that invalidating reads them.
    const off = [
      new QueryObserver(qc, {
        queryKey: keys.projects,
        queryFn: () => (reads.projects++, []),
        enabled: false,
      }).subscribe(() => {}),
      new QueryObserver(qc, {
        queryKey: keys.labels("p1"),
        queryFn: () => (reads.labels++, []),
        enabled: false,
      }).subscribe(() => {}),
    ];
    const spy = vi.spyOn(qc, "invalidateQueries");
    await addProject(qc, project({ name: "Garden" }));
    await addLabel(qc, made("a", "health"));
    expect(qc.getQueryData(keys.projects)).toBeUndefined();
    expect(qc.getQueryData(keys.labels("p1"))).toBeUndefined();
    expect(spy.mock.calls.map(([f]) => f?.queryKey)).toEqual([keys.projects, keys.labels("p1")]);
    off.forEach((f) => f());
  });

  it("stop a read of the list already on its way, which could land without the new one", async () => {
    const qc = new QueryClient();
    const errands = made("b", "errands");
    qc.setQueryData(keys.labels("p1"), [errands]);
    const late = qc.fetchQuery({
      queryKey: keys.labels("p1"),
      queryFn: () => new Promise<Label[]>((resolve) => setTimeout(() => resolve([errands]), 10)),
      staleTime: 0,
    });
    late.catch(() => {});
    const health = made("a", "health");
    await addLabel(qc, health);
    await new Promise((r) => setTimeout(r, 20));
    expect(qc.getQueryData(keys.labels("p1"))).toEqual([errands, health]);
  });

  it("touch no task list or task: neither runs the server's roll-forward, and the refetch gate holds neither", async () => {
    const { qc, h } = filled();
    await addProject(qc, project({ name: "Garden" }));
    await addLabel(qc, made("a", "health"));
    expect(homeOf(qc)).toBe(h);
    expect(rollsForward(keys.projects)).toBe(false);
    expect(rollsForward(keys.labels("p1"))).toBe(false);
    expect(rollsForward(keys.filters)).toBe(false);
    // The lists that do run it: every one under keys.taskLists.
    for (const key of [
      keys.home,
      keys.projectHome("p1"),
      keys.filterTasks("f1"),
      keys.search("q", "rent", "p1"),
    ]) {
      expect(rollsForward(key)).toBe(true);
    }
  });
});
