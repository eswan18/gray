import { FIRST_ENTRY, isFirstEntry, openedFrom, searchBehind } from "@/features/task/task-entry";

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
});
