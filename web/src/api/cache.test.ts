import { QueryClient } from "@tanstack/react-query";

import { cachedTask, markCompleting, putTaskInLists, replaceTask } from "@/api/cache";
import { keys } from "@/api/keys";
import type { Home, Task } from "@/api/types.gen";
import { home, homeSection, project, task } from "@/test/fixtures";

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
  qc.setQueryData(keys.search("q", "rent"), [rent, book]);
  qc.setQueryData(keys.search("where", "priority = 4"), [book, rent]);
  qc.setQueryData(keys.search("q", "dentist"), [dentist]);
  // A list of pages, as an infinite query keeps one.
  qc.setQueryData(["tasks", "paged"], { pages: [[book], [rent]], pageParams: [0, 1] });
  qc.setQueryData(keys.task(rent.id), rent);
  const others = {
    me: { id: "me" },
    projects: [project()],
    comments: [{ id: "c1", body: "Paid" }],
  };
  qc.setQueryData(keys.me, others.me);
  qc.setQueryData(keys.projects, others.projects);
  qc.setQueryData(keys.comments(rent.id), others.comments);
  return { qc, h, others };
}

const homeOf = (qc: QueryClient) => qc.getQueryData<Home>(keys.home)!;
const tasksIn = (qc: QueryClient, key: readonly unknown[]) => qc.getQueryData<Task[]>(key)!;

describe("replaceTask", () => {
  it("puts the task wherever it is shown, and its own key, and nothing else moves", () => {
    const { qc, h, others } = filled();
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
    expect(tasksIn(qc, keys.search("q", "rent"))).toEqual([paid, book]);
    expect(tasksIn(qc, keys.search("where", "priority = 4"))).toEqual([book, paid]);
    expect(qc.getQueryData(["tasks", "paged"])).toEqual({
      pages: [[book], [paid]],
      pageParams: [0, 1],
    });
    expect(qc.getQueryData(keys.task(rent.id))).toEqual(paid);
    expect(qc.getQueryData(keys.me)).toBe(others.me);
    expect(qc.getQueryData(keys.projects)).toBe(others.projects);
    expect(qc.getQueryData(keys.comments(rent.id))).toBe(others.comments);
  });

  it("leaves a list that does not hold the task the same value, so nothing showing it renders again", () => {
    const { qc } = filled();
    const dentistList = tasksIn(qc, keys.search("q", "dentist"));
    replaceTask(qc, { ...rent, title: "Changed" });
    expect(tasksIn(qc, keys.search("q", "dentist"))).toBe(dentistList);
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
    expect(tasksIn(qc, keys.search("q", "rent"))).toEqual([edited, book]);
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
    expect(tasksIn(qc, keys.search("q", "rent"))).toEqual([done, book]);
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
      rentSearch: structuredClone(tasksIn(qc, keys.search("q", "rent"))),
      own: structuredClone(qc.getQueryData(keys.task(rent.id))),
    };
    const restore = markCompleting(qc, rent);
    restore();
    expect(homeOf(qc)).toEqual(before.home);
    expect(tasksIn(qc, keys.search("q", "rent"))).toEqual(before.rentSearch);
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
