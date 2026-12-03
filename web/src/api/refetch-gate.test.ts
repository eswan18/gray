import { QueryClient, type QueryKey } from "@tanstack/react-query";
import { renderHook } from "@testing-library/react";
import { createElement, type ReactNode } from "react";

import { keys } from "@/api/keys";
import { RefetchGate, RefetchGateProvider, useRefetchGate } from "@/api/refetch-gate";

// The gate holds back every refetch of a task list while an undo window is
// open (web design 6): a refetch runs the server's roll-forward, after
// which the server may refuse the undo.

const A = "task-a";
const B = "task-b";

/** Every query the app keeps, each holding data and none watched. */
const everything: QueryKey[] = [
  keys.me,
  keys.projects,
  keys.labels("p1"),
  keys.home,
  keys.search("q", "rent"),
  keys.search("where", "priority = 1"),
  keys.task(A),
  keys.task(B),
  keys.comments(A),
  keys.comments(B),
];

function setUp() {
  const qc = new QueryClient();
  for (const key of everything) qc.setQueryData(key, { key });
  const gate = new RefetchGate(qc);
  const invalidated = () =>
    everything.filter((key) => qc.getQueryState(key)?.isInvalidated).map((key) => key.join(" "));
  return { qc, gate, invalidated };
}

const lists = ["tasks home", "tasks search q rent", "tasks search where priority = 1"];

it("shapes the keys so that every task list starts with the lists' key, and nothing else does", () => {
  const listKeys = [keys.home, keys.search("q", "rent"), keys.search("where", "priority = 1")];
  for (const key of listKeys) expect(key.slice(0, 1)).toEqual(keys.taskLists);
  for (const key of everything.filter((k) => !lists.includes(k.join(" ")))) {
    expect(key[0], key.join(" ")).not.toBe(keys.taskLists[0]);
  }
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
