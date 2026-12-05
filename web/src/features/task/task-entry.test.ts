import {
  FIRST_ENTRY,
  inPlaceOf,
  isFirstEntry,
  listBehind,
  listScreenOf,
  openedFrom,
  searchBehind,
  taskLink,
} from "@/features/task/task-entry";

describe("a task's history entry", () => {
  it("says where a row's link opened it from, without the list's own state", () => {
    const state = openedFrom({ pathname: "/search", search: "?q=milk", key: "k1" });
    expect(state).toEqual({ from: { pathname: "/search", search: "?q=milk", key: "k1" } });
    expect(searchBehind(state)).toEqual({ pathname: "/search", search: "?q=milk", key: "k1" });
  });

  it("puts the search behind a phone's sheet only for a task opened from the search", () => {
    expect(searchBehind(openedFrom({ pathname: "/", search: "", key: "k" }))).toBeNull();
    expect(searchBehind(null)).toBeNull();
    expect(searchBehind(FIRST_ENTRY)).toBeNull();
  });

  it("reads what history kept warily: an older build's, or anything else, is no search", () => {
    for (const state of [
      "x",
      { from: "/search" },
      { from: { pathname: "/search", search: 1, key: "k" } },
      { from: { pathname: "/search", search: "?q=a" } },
      { from: { pathname: "/elsewhere", search: "?q=a", key: "k" } },
    ]) {
      expect(searchBehind(state)).toBeNull();
    }
  });

  it("knows where the app started", () => {
    expect(isFirstEntry(FIRST_ENTRY)).toBe(true);
    expect(isFirstEntry({ firstEntry: "yes" })).toBe(false);
    expect(isFirstEntry(openedFrom({ pathname: "/", search: "", key: "k" }))).toBe(false);
    expect(isFirstEntry(undefined)).toBe(false);
  });

  it("keeps where an entry stands when another address takes its place", () => {
    const search = { pathname: "/search", search: "?q=milk", key: "k1" };
    // Where the app started: its first entry's key, or an entry already in its place.
    expect(inPlaceOf({ key: "default", state: null })).toEqual(FIRST_ENTRY);
    expect(inPlaceOf({ key: "k2", state: FIRST_ENTRY })).toEqual(FIRST_ENTRY);
    // Opened from a list: the list stays behind it.
    expect(inPlaceOf({ key: "k2", state: openedFrom(search) })).toEqual({ from: search });
    expect(searchBehind(inPlaceOf({ key: "k2", state: openedFrom(search) }))).toEqual(search);
    // Anything else history kept is left behind.
    expect(inPlaceOf({ key: "k2", state: { focusField: true } })).toEqual({});
    expect(inPlaceOf({ key: "k2", state: "x" })).toEqual({});
  });
});

describe("opening a task", () => {
  it("from a list adds an entry that says which list", () => {
    const home = { pathname: "/", search: "", key: "k1", state: null };
    expect(taskLink(home, "t1")).toEqual({
      to: "/task/t1",
      state: { from: { pathname: "/", search: "", key: "k1" } },
      replace: false,
    });
  });

  it("from another task takes that task's place, where it stood", () => {
    const search = { pathname: "/search", search: "?q=milk", key: "k1" };
    const opened = { pathname: "/task/t1", search: "", key: "k2", state: openedFrom(search) };
    expect(taskLink(opened, "t2")).toEqual({
      to: "/task/t2",
      state: { from: search },
      replace: true,
    });
    // The task the app was opened at: the next stays where the app started.
    const first = { pathname: "/task/t1", search: "", key: "default", state: null };
    expect(taskLink(first, "t2")).toEqual({ to: "/task/t2", state: FIRST_ENTRY, replace: true });
  });
});

describe("the list behind a task", () => {
  const from = (pathname: string, search = "") => openedFrom({ pathname, search, key: "k" });

  it.each([
    ["/", { kind: "overview" }],
    ["/today", { kind: "today" }],
    ["/today/", { kind: "today" }],
    ["/upcoming", { kind: "upcoming" }],
    ["/search", { kind: "search" }],
    ["/projects/0a0b", { kind: "project", id: "0a0b" }],
    ["/projects/a%20b", { kind: "project", id: "a b" }],
    ["/projects/%E0%A4%A", { kind: "project", id: "%E0%A4%A" }],
    ["/filters/0c0d", { kind: "filter", id: "0c0d" }],
  ])("reads %s as a list screen", (pathname, screen) => {
    expect(listScreenOf(pathname)).toEqual(screen);
    expect(listBehind(from(pathname, "?q=a"))).toEqual({ pathname, search: "?q=a", key: "k" });
  });

  it.each([
    "/task/t1",
    "/manage",
    "/nope",
    "/projects",
    "/projects/",
    "/projects/a/b",
    "/filters",
    "/today/x",
    "",
  ])("reads %s as no list, and puts none behind a task opened from it", (pathname) => {
    expect(listScreenOf(pathname)).toBeNull();
    expect(listBehind(from(pathname))).toBeNull();
  });

  it("reads what history kept warily: an older build's, or anything else, is no list", () => {
    for (const state of [
      null,
      undefined,
      "x",
      FIRST_ENTRY,
      { from: "/today" },
      { from: { pathname: "/today", search: 1, key: "k" } },
      { from: { pathname: "/today", search: "" } },
      { from: { pathname: 7, search: "", key: "k" } },
    ]) {
      expect(listBehind(state)).toBeNull();
    }
  });

  it("keeps the list when another task takes the open one's place", () => {
    const project = { pathname: "/projects/0a0b", search: "", key: "k1" };
    const opened = { pathname: "/task/t1", search: "", key: "k2", state: openedFrom(project) };
    expect(listBehind(taskLink(opened, "t2").state)).toEqual(project);
  });
});
