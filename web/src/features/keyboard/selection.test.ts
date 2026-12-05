import { act, renderHook } from "@testing-library/react";

import { takeRowFocus, useSelection } from "@/features/keyboard/selection";

// The keyboard's selection over the rows on screen (plan Task 16): j and k
// move it and stop at the ends; it follows the task through a change of
// the rows, and otherwise goes to the row now at its old place.

function selection(initial: readonly string[]) {
  return renderHook(({ ids }) => useSelection(ids), { initialProps: { ids: initial } });
}

const ABCD = ["a", "b", "c", "d"] as const;

it("selects nothing at first", () => {
  expect(selection(ABCD).result.current.selectedId).toBeNull();
});

it("selects the first row on j from none, and on k from none", () => {
  const j = selection(ABCD);
  act(() => j.result.current.next());
  expect(j.result.current.selectedId).toBe("a");
  const k = selection(ABCD);
  act(() => k.result.current.prev());
  expect(k.result.current.selectedId).toBe("a");
});

it("moves down with j and stops at the last row", () => {
  const { result } = selection(ABCD);
  const seen: (string | null)[] = [];
  for (let i = 0; i < 6; i++) {
    act(() => result.current.next());
    seen.push(result.current.selectedId);
  }
  expect(seen).toEqual(["a", "b", "c", "d", "d", "d"]);
});

it("moves up with k and stops at the first row", () => {
  const { result } = selection(ABCD);
  act(() => result.current.select("c"));
  const seen: (string | null)[] = [];
  for (let i = 0; i < 4; i++) {
    act(() => result.current.prev());
    seen.push(result.current.selectedId);
  }
  expect(seen).toEqual(["b", "a", "a", "a"]);
});

it("stays on the same task when the rows change and it is still shown, wherever it went", () => {
  const { result, rerender } = selection(ABCD);
  act(() => result.current.select("c"));
  rerender({ ids: ["x", "c", "a"] });
  expect(result.current.selectedId).toBe("c");
  // And j goes on from where it is now.
  act(() => result.current.next());
  expect(result.current.selectedId).toBe("a");
});

it("goes to the row now at its old place when its task is gone, else the last, else none", () => {
  const { result, rerender } = selection(ABCD);
  act(() => result.current.select("b"));
  rerender({ ids: ["a", "c", "d"] });
  expect(result.current.selectedId).toBe("c");
  act(() => result.current.select("d"));
  rerender({ ids: ["a", "c"] });
  expect(result.current.selectedId).toBe("c");
  rerender({ ids: [] });
  expect(result.current.selectedId).toBeNull();
  rerender({ ids: ABCD });
  expect(result.current.selectedId).toBeNull();
});

it("follows a Coming up day opened and closed: a row of the day while it is open, the row now in its place once it closes", () => {
  // Today: a, b; Coming up's Friday: f1, f2 (only while open); Ready: r.
  const closed = ["a", "b", "r"];
  const open = ["a", "b", "f1", "f2", "r"];
  const { result, rerender } = selection(closed);
  act(() => result.current.select("b"));
  act(() => result.current.next());
  expect(result.current.selectedId).toBe("r");
  rerender({ ids: open });
  expect(result.current.selectedId).toBe("r");
  act(() => result.current.prev());
  act(() => result.current.prev());
  expect(result.current.selectedId).toBe("f1");
  rerender({ ids: closed });
  // f1 was the third row; the third row is now r.
  expect(result.current.selectedId).toBe("r");
});

it("clears with select(null), and j starts again from the first", () => {
  const { result } = selection(ABCD);
  act(() => result.current.select("c"));
  act(() => result.current.select(null));
  expect(result.current.selectedId).toBeNull();
  act(() => result.current.next());
  expect(result.current.selectedId).toBe("a");
});

it("asks the row moved to, and only it, to take focus; select does not", () => {
  const { result } = selection(ABCD);
  act(() => result.current.next());
  act(() => result.current.next());
  expect(takeRowFocus("a")).toBe(false);
  expect(takeRowFocus("b")).toBe(true);
  expect(takeRowFocus("b")).toBe(false); // used up
  act(() => result.current.select("d"));
  expect(takeRowFocus("d")).toBe(false);
});

it("does nothing on an empty screen", () => {
  const { result } = selection([]);
  act(() => result.current.next());
  act(() => result.current.prev());
  expect(result.current.selectedId).toBeNull();
});
