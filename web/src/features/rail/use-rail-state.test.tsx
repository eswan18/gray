import { act, fireEvent, render, screen } from "@testing-library/react";

import { CLOSE_AFTER_MS, OPEN_AFTER_MS, useRailState } from "@/features/rail/use-rail-state";
import { setRailPinned } from "@/lib/rail-pin";

// When the rail opens over the page and closes (phase 2 design 5.3),
// under the fake clock: hover intent for a mouse or a pen, never a
// finger; keyboard focus at once, a press's focus not; Escape; the pin.

function Harness() {
  const rail = useRailState();
  return (
    <>
      <button type="button">Before</button>
      <nav aria-label="Go to" data-open={rail.open} data-shown={rail.shown} {...rail.bind}>
        <a href="/today">Today</a>
        <a href="/upcoming">Upcoming</a>
      </nav>
      <button type="button" onClick={rail.close}>
        Escape
      </button>
      <button type="button" onClick={rail.openNow}>
        Open
      </button>
      <span data-testid="pinned">{String(rail.pinned)}</span>
    </>
  );
}

const nav = () => screen.getByRole("navigation", { name: "Go to" });
const isOpen = () => nav().dataset.open === "true";
const isShown = () => nav().dataset.shown === "true";
const tick = (ms: number) => act(() => vi.advanceTimersByTime(ms));

const enter = (pointerType = "mouse") => fireEvent.pointerEnter(nav(), { pointerType });
const leave = (pointerType = "mouse") => fireEvent.pointerLeave(nav(), { pointerType });

/** Focus moved by the keyboard: no press before it. */
function keyboardFocus(el: HTMLElement) {
  act(() => el.focus());
}

/** Focus given by a press: the pointer goes down on it, then it takes focus, then the pointer goes up. */
function pressFocus(el: HTMLElement, pointerType = "mouse") {
  fireEvent.pointerDown(el, { pointerType });
  act(() => el.focus());
  fireEvent.pointerUp(el, { pointerType });
}

beforeEach(() => {
  vi.useFakeTimers();
  render(<Harness />);
});

// In act: this hook runs before setup.ts's cleanup, with the harness still
// mounted, and a test that ends pinned re-renders it.
afterEach(() => act(() => setRailPinned(false)));

describe("a mouse or a pen", () => {
  it.each(["mouse", "pen"])("resting on it for 150 ms opens it (%s)", (pointerType) => {
    enter(pointerType);
    tick(OPEN_AFTER_MS - 1);
    expect(isOpen()).toBe(false);
    tick(1);
    expect(isOpen()).toBe(true);
    expect(OPEN_AFTER_MS).toBe(150);
  });

  it("crossing it in less than 150 ms opens nothing", () => {
    enter();
    tick(100);
    leave();
    tick(1_000);
    expect(isOpen()).toBe(false);
  });

  it("leaving closes it 300 ms later, and coming back meanwhile keeps it open", () => {
    enter();
    tick(OPEN_AFTER_MS);
    leave();
    tick(CLOSE_AFTER_MS - 1);
    expect(isOpen()).toBe(true);
    enter();
    tick(1_000);
    expect(isOpen()).toBe(true);
    leave();
    tick(CLOSE_AFTER_MS);
    expect(isOpen()).toBe(false);
    expect(CLOSE_AFTER_MS).toBe(300);
  });

  it("leaving while the keyboard's focus is in it leaves it open until focus goes too", () => {
    enter();
    tick(OPEN_AFTER_MS);
    keyboardFocus(screen.getByRole("link", { name: "Today" }));
    leave();
    tick(1_000);
    expect(isOpen()).toBe(true);
    keyboardFocus(screen.getByRole("button", { name: "Before" }));
    expect(isOpen()).toBe(false);
  });

  it("leaving after a press gave focus in it closes it all the same", () => {
    enter();
    tick(OPEN_AFTER_MS);
    pressFocus(screen.getByRole("link", { name: "Today" }));
    leave();
    tick(CLOSE_AFTER_MS);
    expect(isOpen()).toBe(false);
    // The keyboard then moving focus within it opens it again.
    keyboardFocus(screen.getByRole("link", { name: "Upcoming" }));
    expect(isOpen()).toBe(true);
  });

  it("a link followed from it leaves it open while the pointer is over it", () => {
    enter();
    tick(OPEN_AFTER_MS);
    const today = screen.getByRole("link", { name: "Today" });
    pressFocus(today);
    // The new screen's heading takes focus, outside the rail.
    keyboardFocus(screen.getByRole("button", { name: "Before" }));
    expect(isOpen()).toBe(true);
    leave();
    tick(CLOSE_AFTER_MS);
    expect(isOpen()).toBe(false);
  });
});

describe("a finger", () => {
  it("never opens it, resting or tapping", () => {
    enter("touch");
    tick(1_000);
    expect(isOpen()).toBe(false);
    pressFocus(screen.getByRole("link", { name: "Today" }), "touch");
    leave("touch");
    tick(1_000);
    expect(isOpen()).toBe(false);
  });
});

describe("keyboard focus", () => {
  it("entering it opens it at once, moving within it keeps it open, and leaving it closes it at once", () => {
    keyboardFocus(screen.getByRole("link", { name: "Today" }));
    expect(isOpen()).toBe(true);
    keyboardFocus(screen.getByRole("link", { name: "Upcoming" }));
    expect(isOpen()).toBe(true);
    keyboardFocus(screen.getByRole("button", { name: "Before" }));
    expect(isOpen()).toBe(false);
  });

  it("given by a click does not open it", () => {
    pressFocus(screen.getByRole("link", { name: "Today" }));
    expect(isOpen()).toBe(false);
    // The keyboard then moving focus within it does.
    keyboardFocus(screen.getByRole("link", { name: "Upcoming" }));
    expect(isOpen()).toBe(true);
  });

  it("leaving it while the pointer is over it leaves it to the pointer", () => {
    enter();
    keyboardFocus(screen.getByRole("link", { name: "Today" }));
    expect(isOpen()).toBe(true);
    keyboardFocus(screen.getByRole("button", { name: "Before" }));
    expect(isOpen()).toBe(true);
    leave();
    tick(CLOSE_AFTER_MS);
    expect(isOpen()).toBe(false);
  });

  it("stops a pending close", () => {
    enter();
    tick(OPEN_AFTER_MS);
    leave();
    tick(100);
    keyboardFocus(screen.getByRole("link", { name: "Today" }));
    tick(1_000);
    expect(isOpen()).toBe(true);
  });
});

describe("Escape and the g keys", () => {
  it("close it at once, and open it at once", () => {
    fireEvent.click(screen.getByRole("button", { name: "Open" }));
    expect(isOpen()).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Escape" }));
    expect(isOpen()).toBe(false);
  });

  it("closing forgets a pending open", () => {
    enter();
    tick(100);
    fireEvent.click(screen.getByRole("button", { name: "Escape" }));
    tick(1_000);
    expect(isOpen()).toBe(false);
  });
});

describe("the pin", () => {
  it("shows it whatever the pointer and focus do, and is read from the device", () => {
    expect(screen.getByTestId("pinned")).toHaveTextContent("false");
    act(() => setRailPinned(true));
    expect(screen.getByTestId("pinned")).toHaveTextContent("true");
    expect(isShown()).toBe(true);
    expect(isOpen()).toBe(false);
    enter();
    tick(OPEN_AFTER_MS);
    leave();
    tick(1_000);
    expect(isShown()).toBe(true);
  });

  it("taken away under the pointer leaves it open until the pointer leaves", () => {
    act(() => setRailPinned(true));
    enter();
    tick(OPEN_AFTER_MS);
    act(() => setRailPinned(false));
    expect(isShown()).toBe(true);
    leave();
    tick(CLOSE_AFTER_MS);
    expect(isShown()).toBe(false);
  });
});
