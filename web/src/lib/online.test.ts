import { act, renderHook } from "@testing-library/react";

import { reachability } from "@/api/session";
import { isOnline, useOnline } from "@/lib/online";

let onLine = true;
beforeEach(() => {
  onLine = true;
  vi.spyOn(navigator, "onLine", "get").mockImplementation(() => onLine);
});
afterEach(() => reachability.report(true));

function browser(next: boolean) {
  onLine = next;
  act(() => {
    window.dispatchEvent(new Event(next ? "online" : "offline"));
  });
}

it("is true while the browser is online and the server answers", () => {
  const { result } = renderHook(() => useOnline());
  expect(result.current).toBe(true);
  expect(isOnline()).toBe(true);
});

it("follows the browser's online and offline events", () => {
  const { result } = renderHook(() => useOnline());
  browser(false);
  expect(result.current).toBe(false);
  browser(true);
  expect(result.current).toBe(true);
});

it("is false from the client's report of an unreachable server until its next success", () => {
  const { result } = renderHook(() => useOnline());
  act(() => reachability.report(false));
  expect(result.current).toBe(false);
  expect(isOnline()).toBe(false);
  act(() => reachability.report(true));
  expect(result.current).toBe(true);
});

it("stops listening when unmounted", () => {
  const remove = vi.spyOn(window, "removeEventListener");
  const { unmount } = renderHook(() => useOnline());
  unmount();
  expect(remove.mock.calls.map(([type]) => type)).toEqual(
    expect.arrayContaining(["online", "offline"]),
  );
});
