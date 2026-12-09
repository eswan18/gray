import { act, renderHook } from "@testing-library/react";

import { useVisibleArea } from "@/features/phone/viewport";

// The numbers are an iPhone 17e's in Safari (iOS 26), read from the page:
// a 699 px layout viewport (the root's clientHeight; innerHeight is the
// visual viewport's), and, with the keyboard up, a 362 px visual viewport.
type FakeViewport = EventTarget & {
  height: number;
  offsetTop: number;
  pageTop: number;
  scale: number;
  width: number;
};
function visualViewport(height: number, offsetTop: number, pageTop: number): FakeViewport {
  const vv = Object.assign(new EventTarget(), { height, offsetTop, pageTop, scale: 1, width: 390 });
  Object.defineProperty(window, "visualViewport", { configurable: true, value: vv });
  return vv;
}
function layout(height: number) {
  Object.defineProperty(document.documentElement, "clientHeight", {
    configurable: true,
    value: height,
  });
}
afterEach(() => {
  Object.defineProperty(window, "visualViewport", { configurable: true, value: undefined });
  Object.defineProperty(document.documentElement, "clientHeight", { configurable: true, value: 0 });
});

describe("the visible area", () => {
  it("is null where there is no visualViewport", () => {
    const { result } = renderHook(() => useVisibleArea());
    expect(result.current).toBeNull();
  });

  it("with the keyboard up and the visual viewport at the layout viewport's top: the keyboard covers the rest", () => {
    layout(699);
    visualViewport(362, 0, 0);
    const { result } = renderHook(() => useVisibleArea());
    expect(result.current).toEqual({ top: 0, bottom: 337 });
  });

  it("with the visual viewport moved down the layout viewport: its top hidden, nothing below it", () => {
    layout(699);
    visualViewport(362, 337, 337);
    const { result } = renderHook(() => useVisibleArea());
    expect(result.current).toEqual({ top: 337, bottom: 0 });
  });

  it("follows the visual viewport as it moves and as the keyboard goes", () => {
    layout(699);
    const vv = visualViewport(362, 0, 0);
    const { result } = renderHook(() => useVisibleArea());
    act(() => {
      vv.offsetTop = 100;
      vv.dispatchEvent(new Event("scroll"));
    });
    expect(result.current).toEqual({ top: 100, bottom: 237 });
    act(() => {
      vv.height = 699;
      vv.offsetTop = 0;
      vv.dispatchEvent(new Event("resize"));
    });
    expect(result.current).toEqual({ top: 0, bottom: 0 });
  });
});
