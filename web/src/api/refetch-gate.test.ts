import { QueryClient, type QueryKey } from "@tanstack/react-query";
import { renderHook } from "@testing-library/react";
import { createElement, type ReactNode } from "react";

import { keys } from "@/api/keys";
import { RefetchGate, RefetchGateProvider, useRefetchGate } from "@/api/refetch-gate";

// The gate holds back every refetch of a task list while an undo window is
// open: a refetch runs the server's roll-forward, after
// which the server may refuse the undo.

const A = "task-a";
const B = "task-b";

/** Every query the app keeps, each holding data and none watched. */
const everything: QueryKey[] = [
  keys.me,
  keys.projects,
  keys.labels("p1"),
  keys.filters,
  keys.home,
  keys.projectHome("p1"),
  keys.filterTasks("f1"),
  keys.search("q", "rent", null),
  keys.search("where", "priority = 1", null),
  keys.search("where", "priority = 1", "p1"),
  keys.task(A),
  keys.task(B),
  keys.comments(A),
  keys.comments(B),
];

/** A key as the tests below name it: its parts, a search's missing scope "null". */
const name = (key: QueryKey) => key.map(String).join(" ");

function setUp() {
  const qc = new QueryClient();
  for (const key of everything) qc.setQueryData(key, { key });
  const gate = new RefetchGate(qc);
  const invalidated = () =>
    everything.filter((key) => qc.getQueryState(key)?.isInvalidated).map(name);
  return { qc, gate, invalidated };
}

// The task lists: the Overview's, a project's screen's, a saved filter's
// and every search's, scoped to a project or not.
const lists = [
  "tasks home",
  "tasks project p1",
  "tasks filter f1",
  "tasks search q rent null",
  "tasks search where priority = 1 null",
  "tasks search where priority = 1 p1",
];

it("shapes the keys so that every task list starts with the lists' key, and nothing else does", () => {
  const listKeys = [
    keys.home,
    keys.projectHome("p1"),
    keys.filterTasks("f1"),
    keys.search("q", "rent", null),
    keys.search("where", "priority = 1", null),
    keys.search("where", "priority = 1", "p1"),
  ];
  expect(listKeys.map(name)).toEqual(lists);
  for (const key of listKeys) expect(key.slice(0, 1)).toEqual(keys.taskLists);
  for (const key of everything.filter((k) => !lists.includes(name(k)))) {
    expect(key[0], name(key)).not.toBe(keys.taskLists[0]);
  }
  // A search's scope is part of its key, so a scoped search and the same
  // words unscoped are cached apart.
  expect(name(keys.search("q", "rent", "p1"))).not.toBe(name(keys.search("q", "rent", null)));
  // A saved filter's list and a project's screen are lists of their own,
  // whatever their ids.
  expect(name(keys.filterTasks("p1"))).not.toBe(name(keys.projectHome("p1")));
  // A task's own key is not a list's: "task", not "tasks".
  expect(keys.task(A)[0]).not.toBe(keys.taskLists[0]);
});

it("invalidates every task list at once when not held, and nothing else", () => {
  const { gate, invalidated } = setUp();
  expect(gate.held).toBe(false);
  gate.invalidateLists();
  expect(invalidated()).toEqual(lists);
});

it("waits for the last of two holds to be released, then invalidates once", () => {
  const { qc, gate, invalidated } = setUp();
  const spy = vi.spyOn(qc, "invalidateQueries");
  const first = gate.hold();
  const second = gate.hold();
  expect(gate.held).toBe(true);
  gate.invalidateLists();
  gate.invalidateLists();
  expect(invalidated()).toEqual([]);

  first();
  expect(gate.held).toBe(true);
  expect(invalidated()).toEqual([]);
  second();
  expect(gate.held).toBe(false);
  expect(invalidated()).toEqual(lists);
  expect(spy).toHaveBeenCalledTimes(1);
});

it("counts a release called twice once", () => {
  const { gate, invalidated } = setUp();
  const first = gate.hold();
  const second = gate.hold();
  gate.invalidateLists();
  first();
  first();
  expect(gate.held).toBe(true);
  expect(invalidated()).toEqual([]);
  second();
  expect(invalidated()).toEqual(lists);
});

it("refetches nothing on release when nothing was asked for", () => {
  const { qc, gate } = setUp();
  const spy = vi.spyOn(qc, "invalidateQueries");
  gate.hold()();
  expect(spy).not.toHaveBeenCalled();
});

describe("a change to one task", () => {
  it("invalidates the task and every list it could appear in, and nothing else", () => {
    const { gate, invalidated } = setUp();
    gate.taskChanged(A);
    expect(invalidated()).toEqual([...lists, `task ${A}`]);
  });

  it("waits while the gate is held, since reading a task runs roll-forward too", () => {
    const { gate, invalidated } = setUp();
    const release = gate.hold();
    gate.taskChanged(A);
    gate.taskChanged(B);
    expect(invalidated()).toEqual([]);
    release();
    expect(invalidated()).toEqual([...lists, `task ${A}`, `task ${B}`]);
  });

  it("is never touched by invalidateLists", () => {
    const { gate, invalidated } = setUp();
    const release = gate.hold();
    gate.invalidateLists();
    release();
    expect(invalidated()).not.toContain(`task ${A}`);
    expect(invalidated()).not.toContain(`task ${B}`);
  });
});

describe("nextRead", () => {
  /** Whether p has settled, after the promises waiting on it have run. */
  async function settled(p: Promise<void>): Promise<boolean> {
    let done = false;
    void p.then(() => (done = true));
    for (let i = 0; i < 10; i++) await Promise.resolve();
    return done;
  }

  it("settles once the read the last release runs has ended, not at an earlier release", async () => {
    const { qc, gate } = setUp();
    const reads: (() => void)[] = [];
    const invalidate = vi
      .spyOn(qc, "invalidateQueries")
      .mockImplementation(() => new Promise<void>((resolve) => reads.push(resolve)));
    const first = gate.hold();
    const second = gate.hold();
    gate.taskChanged(A);
    const read = gate.nextRead();
    first();
    expect(await settled(read)).toBe(false);
    second();
    expect(invalidate).toHaveBeenCalledWith({ queryKey: keys.taskLists });
    expect(await settled(read)).toBe(false);
    // The lists' read, not the task's own.
    reads[0]();
    expect(await settled(read)).toBe(true);
  });

  it("settles at once when the gate is free, with the read", async () => {
    const { gate } = setUp();
    gate.taskChanged(A);
    const read = gate.nextRead();
    gate.invalidateLists();
    expect(await settled(read)).toBe(true);
  });
});

describe("the provider", () => {
  it("gives its gate to useRefetchGate", () => {
    const gate = new RefetchGate(new QueryClient());
    const wrapper = ({ children }: { children: ReactNode }) =>
      createElement(RefetchGateProvider, { gate, children });
    expect(renderHook(() => useRefetchGate(), { wrapper }).result.current).toBe(gate);
  });

  it("is required", () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    expect(() => renderHook(() => useRefetchGate())).toThrow(/RefetchGateProvider/);
  });
});
