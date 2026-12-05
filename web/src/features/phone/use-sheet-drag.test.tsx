import { act, fireEvent, render, screen } from "@testing-library/react";

import { SHEET_SETTLE_MS, useSheetDrag } from "@/features/phone/use-sheet-drag";

// The sheet is 760 px tall, so its threshold is 190 px (sheet-drag.ts).
const HEIGHT = 760;

beforeEach(() => {
  vi.useFakeTimers();
});

function Sheet({ onClose, onPress }: { onClose(): void; onPress(): void }) {
  const drag = useSheetDrag(onClose);
  return (
    <div
      role="dialog"
      aria-label="Pay rent"
      data-testid="sheet"
      data-offset={drag.offset}
      data-progress={drag.progress}
      data-settling={drag.settling}
      data-leaving={drag.leaving}
    >
      <div {...drag.bind} data-testid="header">
        <button type="button" onClick={onPress}>
          Skip this one
        </button>
      </div>
      <p>The task</p>
    </div>
  );
}

function setup() {
  const onClose = vi.fn();
  const onPress = vi.fn();
  render(<Sheet onClose={onClose} onPress={onPress} />);
  vi.spyOn(screen.getByTestId("sheet"), "getBoundingClientRect").mockReturnValue(
    new DOMRect(0, 84, 390, HEIGHT),
  );
  return { onClose, onPress };
}

const sheet = () => screen.getByTestId("sheet");
const header = () => screen.getByTestId("header");
const touch = { pointerId: 1, pointerType: "touch", isPrimary: true, button: 0, clientX: 195 };

/** Down at y 100 on target, moves of 4 px 16 ms apart to 100 + dy, and lifted after rest ms still. */
async function drag(dy: number, { on = header(), rest = 150, type = "touch" } = {}) {
  const p = { ...touch, pointerType: type };
  fireEvent.pointerDown(on, { ...p, clientY: 100 });
  for (let y = 4; y <= dy; y += 4) {
    await act(() => vi.advanceTimersByTimeAsync(16));
    fireEvent.pointerMove(on, { ...p, button: -1, clientY: 100 + y });
  }
  await act(() => vi.advanceTimersByTimeAsync(rest));
  fireEvent.pointerUp(on, { ...p, clientY: 100 + dy });
}

describe("dragging the sheet's header", () => {
  it("follows the finger, the backdrop's share with it", async () => {
    setup();
    fireEvent.pointerDown(header(), { ...touch, clientY: 100 });
    fireEvent.pointerMove(header(), { ...touch, button: -1, clientY: 290 });
    expect(sheet()).toHaveAttribute("data-offset", "190");
    expect(sheet()).toHaveAttribute("data-progress", String(190 / HEIGHT));
    fireEvent.pointerMove(header(), { ...touch, button: -1, clientY: 60 });
    expect(sheet()).toHaveAttribute("data-offset", "0");
  });

  it("springs back short of the threshold, for SHEET_SETTLE_MS, and closes nothing", async () => {
    const { onClose } = setup();
    await drag(180);
    expect(sheet()).toHaveAttribute("data-offset", "0");
    expect(sheet()).toHaveAttribute("data-settling", "true");
    await act(() => vi.advanceTimersByTimeAsync(SHEET_SETTLE_MS));
    expect(sheet()).toHaveAttribute("data-settling", "false");
    expect(onClose).not.toHaveBeenCalled();
  });

  it("past it, goes on out of sight and closes once it is, once", async () => {
    const { onClose } = setup();
    await drag(200);
    expect(sheet()).toHaveAttribute("data-leaving", "true");
    expect(onClose).not.toHaveBeenCalled();
    await act(() => vi.advanceTimersByTimeAsync(SHEET_SETTLE_MS - 1));
    expect(onClose).not.toHaveBeenCalled();
    await act(() => vi.advanceTimersByTimeAsync(1));
    expect(onClose).toHaveBeenCalledTimes(1);
    // Leaving, it takes no new gesture.
    await drag(250);
    await act(() => vi.advanceTimersByTimeAsync(SHEET_SETTLE_MS));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("closes at once, out of sight, for a reader who asks for less motion", async () => {
    vi.spyOn(window, "matchMedia").mockImplementation(
      (query: string) =>
        ({ matches: query.includes("prefers-reduced-motion"), media: query }) as MediaQueryList,
    );
    const { onClose } = setup();
    await drag(200);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(sheet()).toHaveAttribute("data-leaving", "true");
  });

  it("closes on a flick, though short of the threshold", async () => {
    const { onClose } = setup();
    // 72 px in 48 ms, lifted a frame after the last move.
    fireEvent.pointerDown(header(), { ...touch, clientY: 100 });
    for (const y of [124, 148, 172]) {
      await act(() => vi.advanceTimersByTimeAsync(16));
      fireEvent.pointerMove(header(), { ...touch, button: -1, clientY: y });
    }
    await act(() => vi.advanceTimersByTimeAsync(16));
    fireEvent.pointerUp(header(), { ...touch, clientY: 172 });
    await act(() => vi.advanceTimersByTimeAsync(SHEET_SETTLE_MS));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("swallows the click of a drag that began on a button, and lets a tap's through", async () => {
    const { onPress } = setup();
    const skip = screen.getByRole("button", { name: "Skip this one" });
    await drag(60, { on: skip });
    fireEvent.click(skip);
    expect(onPress).not.toHaveBeenCalled();
    fireEvent.pointerDown(skip, { ...touch, clientY: 100 });
    fireEvent.pointerUp(skip, { ...touch, clientY: 102 });
    fireEvent.click(skip);
    expect(onPress).toHaveBeenCalledTimes(1);
  });

  it("leaves a mouse alone", async () => {
    const { onClose } = setup();
    await drag(250, { type: "mouse" });
    expect(sheet()).toHaveAttribute("data-offset", "0");
    await act(() => vi.advanceTimersByTimeAsync(SHEET_SETTLE_MS));
    expect(onClose).not.toHaveBeenCalled();
  });

  it("springs back when a second finger comes down, and its release closes nothing", async () => {
    const { onClose } = setup();
    fireEvent.pointerDown(header(), { ...touch, clientY: 100 });
    fireEvent.pointerMove(header(), { ...touch, button: -1, clientY: 400 });
    fireEvent.pointerDown(sheet(), { ...touch, pointerId: 2, isPrimary: false, clientY: 500 });
    expect(sheet()).toHaveAttribute("data-offset", "0");
    fireEvent.pointerUp(header(), { ...touch, clientY: 400 });
    await act(() => vi.advanceTimersByTimeAsync(SHEET_SETTLE_MS));
    expect(onClose).not.toHaveBeenCalled();
  });
});

describe("the header's touches", () => {
  it("never leave a fling: every touchmove's default is prevented, from the mount, while it can be", () => {
    setup();
    const cancelable = new Event("touchmove", { cancelable: true, bubbles: true });
    header().dispatchEvent(cancelable);
    expect(cancelable.defaultPrevented).toBe(true);
    const late = new Event("touchmove", { cancelable: false, bubbles: true });
    header().dispatchEvent(late);
    expect(late.defaultPrevented).toBe(false);
    // The task below is the browser's to scroll.
    const below = new Event("touchmove", { cancelable: true, bubbles: true });
    screen.getByText("The task").dispatchEvent(below);
    expect(below.defaultPrevented).toBe(false);
  });
});
