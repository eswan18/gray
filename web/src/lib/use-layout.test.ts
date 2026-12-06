import { act, renderHook } from "@testing-library/react";

import { setRailPinned } from "@/lib/rail-pin";
import { useLayout, usePanelOver } from "@/lib/use-layout";
import { setMedia } from "@/test/media";

// Where an open task's panel lies (phase 2 design 5.2): beside the column
// when the column keeps 552 px of content beside it, else over the page.
// With the rail collapsed (56 px) that is from 1,100 px wide; with it
// pinned (240 px), from 1,280 px. A phone has no panel: its task is a
// sheet.

afterEach(() => setRailPinned(false));

/** Whether the panel lies over the page at width px, the rail collapsed or pinned. */
function overAt(width: number, pinned: boolean): boolean {
  setMedia({ width });
  setRailPinned(pinned);
  const { result, unmount } = renderHook(() => usePanelOver());
  const over = result.current;
  unmount();
  return over;
}

it.each([
  // width, collapsed, pinned
  [390, false, false],
  [767, false, false],
  [768, true, true],
  [1000, true, true],
  [1099, true, true],
  [1100, false, true],
  [1200, false, true],
  [1279, false, true],
  [1280, false, false],
  [1440, false, false],
])("at %i px lies over the page: collapsed %s, pinned %s", (width, collapsed, pinned) => {
  expect(overAt(width, false)).toBe(collapsed);
  expect(overAt(width, true)).toBe(pinned);
});

it("follows the window's width and the pin as they change", () => {
  setMedia({ width: 1200 });
  const { result } = renderHook(() => usePanelOver());
  expect(result.current).toBe(false);
  act(() => setRailPinned(true));
  expect(result.current).toBe(true);
  act(() => setMedia({ width: 1300 }));
  expect(result.current).toBe(false);
  act(() => setMedia({ width: 1279 }));
  expect(result.current).toBe(true);
  act(() => setRailPinned(false));
  expect(result.current).toBe(false);
  act(() => setMedia({ width: 1099 }));
  expect(result.current).toBe(true);
});

it("is the phone's layout below 768 px", () => {
  setMedia({ width: 767 });
  expect(renderHook(() => useLayout()).result.current).toBe("phone");
  // In act: the first hook is still mounted, and hears the change.
  act(() => setMedia({ width: 768 }));
  expect(renderHook(() => useLayout()).result.current).toBe("desktop");
});
