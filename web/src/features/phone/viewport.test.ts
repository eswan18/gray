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

  it("with the keyboard up and the visual viewport at the layout viewport's foot: nothing to raise, the foot below it", () => {
    layout(699);
    visualViewport(362, 337, 368);
    const { result } = renderHook(() => useVisibleArea());
    expect(result.current).toEqual({ height: 362, bottom: 0, foot: 730 });
  });

  it("with the keyboard up and the visual viewport at the layout viewport's top: raised by the rest, the foot where the page shows", () => {
    layout(699);
    visualViewport(362, 0, 284);
    const { result } = renderHook(() => useVisibleArea());
    expect(result.current).toEqual({ height: 362, bottom: 337, foot: 646 });
  });

  // Safari scrolls the page to bring a field into sight; when the layout
  // viewport and the visual viewport move together, only the window says
  // so. A foot left where it was showed the scrim between the sheet and
  // the keyboard's bar.
  it("follows the page's scroll when the visual viewport moves with it and says nothing", () => {
    layout(699);
    const vv = visualViewport(362, 0, 344);
    const { result } = renderHook(() => useVisibleArea());
    expect(result.current?.foot).toBe(706);
    act(() => {
      vv.pageTop = 284;
      window.dispatchEvent(new Event("scroll"));
    });
    expect(result.current).toEqual({ height: 362, bottom: 337, foot: 646 });
  });

  it("follows the visual viewport's own resize, as the keyboard goes", () => {
    layout(699);
    const vv = visualViewport(362, 0, 0);
    const { result } = renderHook(() => useVisibleArea());
    act(() => {
      vv.height = 699;
      vv.dispatchEvent(new Event("resize"));
    });
    expect(result.current).toEqual({ height: 699, bottom: 0, foot: 699 });
  });
});
