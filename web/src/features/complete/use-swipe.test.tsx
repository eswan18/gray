import { act, cleanup, fireEvent, isInaccessible, screen, within } from "@testing-library/react";
import axe from "axe-core";
import { useLocation } from "react-router";

import type { Task } from "@/api/types.gen";
import { CLICK_WINDOW_MS, EDGE_PX, LONG_PRESS_MS, SLOP_PX } from "@/features/complete/swipe";
import { SETTLE_MS } from "@/features/complete/use-swipe";
import { RowSwipe } from "@/features/phone/swipe-row";
import { task } from "@/test/fixtures";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";
import { TaskRow } from "@/ui/task-row";

// Rows 300 px wide, so the threshold is 105 px; jsdom's window is 1024 px.
const WIDTH = 300;
const TODAY = "2026-12-03";
// Where a finger lands: well inside the row and away from either edge.
const X = 100;
const Y = 300;

// Every event's timeStamp is jsdom's Date.now(): held still, so a test's
// events share one instant (no speed can be told, so no flick) unless it
// moves the clock on with vi.advanceTimersByTime. Timers stay real, but
// for the tests that fake them too.
beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
});

function Where() {
  return <p data-testid="where">{useLocation().pathname}</p>;
}

function List({
  tasks,
  layout,
  onComplete,
}: {
  tasks: Task[];
  layout: Layout;
  onComplete(t: Task): void;
}) {
  return (
    <main>
      <ul>
        {tasks.map((t) => (
          <TaskRow key={t.id} task={t} today={TODAY} layout={layout} onComplete={onComplete} />
        ))}
      </ul>
      <Where />
    </main>
  );
}

/** Rows of these titles, each 300 px wide, at layout. */
function setup(titles: string[] = ["Pay rent"], layout: Layout = "phone") {
  const onComplete = vi.fn();
  const tasks = titles.map((title) => task({ title }));
  const view = renderWithProviders(<List tasks={tasks} layout={layout} onComplete={onComplete} />, {
    layout,
  });
  for (const el of view.container.querySelectorAll("[data-swipe-row]")) {
    vi.spyOn(el, "getBoundingClientRect").mockReturnValue(new DOMRect(16, 0, WIDTH, 52));
  }
  return { ...view, onComplete, tasks };
}

const rowOf = (title: string) =>
  screen.getByRole("link", { name: title }).closest("li") as HTMLElement;
const linkOf = (title: string) => screen.getByRole("link", { name: title });
const checkOf = (title: string) => screen.getByRole("checkbox", { name: `Complete “${title}”` });
const lineOf = (title: string) =>
  rowOf(title).querySelector<HTMLElement>("[data-swipe-line]") as HTMLElement;
const bandOf = (title: string) => rowOf(title).querySelector<HTMLElement>("[data-swipe-band]");
const where = () => screen.getByTestId("where").textContent;

/**
 * A pointer on target: down at (x, y), then moves and the release relative
 * to there. Every event goes to target, as a touch's do (implicit capture).
 */
function pointer(
  target: Element,
  {
    id = 1,
    type = "touch",
    primary = true,
  }: { id?: number; type?: string; primary?: boolean } = {},
) {
  let x0 = X;
  let y0 = Y;
  // Where the pointer last was, which a pointercancel reports.
  let last = { dx: 0, dy: 0 };
  const init = (dx: number, dy: number) => ({
    pointerId: id,
    pointerType: type,
    isPrimary: primary,
    button: 0,
    clientX: x0 + dx,
    clientY: y0 + dy,
  });
  return {
    down(x = X, y = Y) {
      x0 = x;
      y0 = y;
      last = { dx: 0, dy: 0 };
      fireEvent.pointerDown(target, init(0, 0));
    },
    move(dx: number, dy = 0) {
      last = { dx, dy };
      fireEvent.pointerMove(target, { ...init(dx, dy), button: -1 });
    },
    /** Moves right to dx in 10 px steps. */
    slide(dx: number, dy = 0) {
      for (let at = 10; at < dx; at += 10) this.move(at, (dy * at) / dx);
      this.move(dx, dy);
    },
    up(dx: number, dy = 0) {
      fireEvent.pointerUp(target, init(dx, dy));
    },
    cancel() {
      fireEvent.pointerCancel(target, init(last.dx, last.dy));
    },
    /** down, slide to dx, release there. */
    swipe(dx: number, x = X) {
      this.down(x);
      this.slide(dx);
      this.up(dx);
    },
  };
}

/** The line's offset as its transform says, 0 with none. */
function offset(title: string): number {
  const m = /translateX\((-?[\d.]+)px\)/.exec(lineOf(title).style.transform);
  return m ? Number(m[1]) : 0;
}

describe("swiping a row right on a phone", () => {
  it("completes it once, released past the threshold", () => {
    const { onComplete, tasks } = setup();
    pointer(linkOf("Pay rent")).swipe(110);
    expect(onComplete).toHaveBeenCalledTimes(1);
    // A gesture of its own already: it completes with no ring.
    expect(onComplete).toHaveBeenCalledWith(tasks[0], "swipe");
  });

  it("does not complete it released short, and the row returns to 0", () => {
    vi.useFakeTimers();
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(100);
    expect(offset("Pay rent")).toBe(100);
    p.up(100);
    expect(onComplete).not.toHaveBeenCalled();
    expect(offset("Pay rent")).toBe(0);
    act(() => vi.advanceTimersByTime(SETTLE_MS));
    expect(lineOf("Pay rent").style.transform).toBe("");
    expect(bandOf("Pay rent")).toBeNull();
  });

  it("follows the finger while swiping, and never goes negative", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.move(5);
    expect(offset("Pay rent")).toBe(0); // within the slop: nothing yet
    p.move(30, 4);
    expect(offset("Pay rent")).toBe(30);
    p.move(72, 12);
    expect(offset("Pay rent")).toBe(72);
    p.move(-40, 12);
    expect(offset("Pay rent")).toBe(0);
    p.move(20, 12);
    expect(offset("Pay rent")).toBe(20);
    p.up(20, 12);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("is a pen's too", () => {
    const { onComplete } = setup();
    pointer(linkOf("Pay rent"), { type: "pen" }).swipe(150);
    expect(onComplete).toHaveBeenCalledTimes(1);
  });

  it("completes a fast flick short of the threshold", () => {
    vi.useFakeTimers();
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    for (const dx of [20, 40, 60]) {
      act(() => vi.advanceTimersByTime(16));
      p.move(dx);
    }
    act(() => vi.advanceTimersByTime(4));
    p.up(60);
    expect(onComplete).toHaveBeenCalledTimes(1);
  });

  it("does not complete the same distance dragged slowly", () => {
    vi.useFakeTimers();
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    for (let dx = 4; dx <= 60; dx += 4) {
      act(() => vi.advanceTimersByTime(16));
      p.move(dx);
    }
    act(() => vi.advanceTimersByTime(16));
    p.up(60);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("calls the onComplete of the latest render", () => {
    const first = vi.fn();
    const second = vi.fn();
    const t = task({ title: "Pay rent" });
    const view = renderWithProviders(<List tasks={[t]} layout="phone" onComplete={first} />, {
      layout: "phone",
    });
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(150);
    view.rerender(<List tasks={[t]} layout="phone" onComplete={second} />);
    p.up(150);
    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenCalledTimes(1);
  });

  it("completes a row whose title reads right to left by the same rightward swipe", () => {
    const { onComplete } = setup(["לשלם שכירות"]);
    expect(linkOf("לשלם שכירות")).toHaveAttribute("dir", "auto");
    pointer(linkOf("לשלם שכירות")).swipe(150);
    expect(onComplete).toHaveBeenCalledTimes(1);
  });
});

describe("what is never a swipe", () => {
  it("a move that goes down first, however far right it goes after (the page's scroll)", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.move(0, 20);
    p.move(150, 20);
    expect(offset("Pay rent")).toBe(0);
    p.up(150, 20);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("a mostly vertical move, a little sideways", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(150, 160);
    expect(offset("Pay rent")).toBe(0);
    p.up(150, 160);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("a leftward drag", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down(300);
    p.move(-20);
    p.move(-150);
    expect(offset("Pay rent")).toBe(0);
    p.up(-150);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("a mouse drag, however far", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"), { type: "mouse" });
    p.down();
    p.slide(200);
    expect(offset("Pay rent")).toBe(0);
    p.up(200);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("a drag that starts in the left edge zone, the browser's back swipe", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down(EDGE_PX - 1);
    p.slide(200);
    expect(offset("Pay rent")).toBe(0);
    p.up(200);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("a drag that starts in the right edge zone", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down(window.innerWidth - EDGE_PX + 1);
    p.slide(150);
    p.up(150);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("anything on desktop, where the row is its line alone", () => {
    const { onComplete } = setup(["Pay rent"], "desktop");
    expect(rowOf("Pay rent").querySelector("[data-swipe-row]")).toBeNull();
    pointer(linkOf("Pay rent")).swipe(200);
    expect(onComplete).not.toHaveBeenCalled();
  });
});

describe("ending without completing", () => {
  it("pointercancel past the threshold sends nothing, and the row returns", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(200);
    expect(offset("Pay rent")).toBe(200);
    p.cancel();
    expect(offset("Pay rent")).toBe(0);
    p.up(200);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("a second finger anywhere ends it, and neither finger completes", () => {
    const { onComplete } = setup(["Pay rent", "Read a book"]);
    const first = pointer(linkOf("Pay rent"));
    first.down();
    first.slide(120);
    const second = pointer(linkOf("Read a book"), { id: 2, primary: false });
    second.down();
    expect(offset("Pay rent")).toBe(0);
    second.slide(150);
    first.move(200);
    expect(offset("Pay rent")).toBe(0);
    expect(offset("Read a book")).toBe(0);
    second.up(150);
    first.up(200);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("the pointer leaving the window ends it", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"), { type: "pen" });
    p.down();
    p.slide(150);
    fireEvent.pointerOut(linkOf("Pay rent"), {
      pointerId: 1,
      pointerType: "pen",
      relatedTarget: null,
    });
    expect(offset("Pay rent")).toBe(0);
    p.up(150);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("moving from one element to another inside the window does not", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(150);
    fireEvent.pointerOut(linkOf("Pay rent"), {
      pointerId: 1,
      pointerType: "touch",
      relatedTarget: checkOf("Pay rent"),
    });
    p.up(150);
    expect(onComplete).toHaveBeenCalledTimes(1);
  });

  it("losing pointer capture ends it", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(150);
    fireEvent(
      rowOf("Pay rent").querySelector("[data-swipe-row]")!,
      new PointerEvent("lostpointercapture", { pointerId: 1, bubbles: true }),
    );
    expect(offset("Pay rent")).toBe(0);
    p.up(150);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("does not end when the row takes the pointer from the element first pressed", () => {
    // A touch is captured by the element it lands on; when the row
    // captures it instead, that element hears lostpointercapture.
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(30);
    fireEvent(
      linkOf("Pay rent"),
      new PointerEvent("lostpointercapture", { pointerId: 1, bubbles: true }),
    );
    p.slide(150);
    expect(offset("Pay rent")).toBe(150);
    p.up(150);
    expect(onComplete).toHaveBeenCalledTimes(1);
  });

  it("the window losing focus ends it", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(150);
    fireEvent.blur(window);
    expect(offset("Pay rent")).toBe(0);
    p.up(150);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("the page being hidden ends it", () => {
    const { onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(150);
    vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    fireEvent(document, new Event("visibilitychange"));
    expect(offset("Pay rent")).toBe(0);
    p.up(150);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("the row unmounting mid-drag sends nothing, stops listening and lets another row swipe", () => {
    const added = vi.spyOn(window, "addEventListener");
    const removed = vi.spyOn(window, "removeEventListener");
    const first = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(150);
    const link = linkOf("Pay rent");
    first.unmount();
    // Its release, wherever it lands, finds nothing listening.
    fireEvent.pointerUp(document.body, {
      pointerId: 1,
      pointerType: "touch",
      isPrimary: true,
      clientX: X + 150,
      clientY: Y,
    });
    fireEvent.pointerUp(link, { pointerId: 1, pointerType: "touch", clientX: X + 150 });
    expect(first.onComplete).not.toHaveBeenCalled();
    const kinds = (spy: typeof added) =>
      spy.mock.calls.filter(([, , o]) => o === true).map(([type]) => type);
    expect(kinds(removed).sort()).toEqual(kinds(added).sort());
    expect(kinds(added)).toContain("pointerup");

    const second = setup(["Read a book"]);
    pointer(linkOf("Read a book"), { id: 3 }).swipe(150);
    expect(second.onComplete).toHaveBeenCalledTimes(1);
  });
});

describe("one row at a time", () => {
  it("a pen on another row while a finger swipes is not a swipe, and ends the finger's", () => {
    const { onComplete } = setup(["Pay rent", "Read a book"]);
    const finger = pointer(linkOf("Pay rent"));
    finger.down();
    finger.slide(60);
    const pen = pointer(linkOf("Read a book"), { id: 5, type: "pen" });
    pen.down();
    pen.slide(200);
    expect(offset("Read a book")).toBe(0);
    expect(offset("Pay rent")).toBe(0);
    pen.up(200);
    finger.up(200);
    expect(onComplete).not.toHaveBeenCalled();

    // Once both are up, either row swipes again.
    pointer(linkOf("Read a book"), { id: 6 }).swipe(150);
    expect(onComplete).toHaveBeenCalledTimes(1);
  });

  it("a finger whose release was never seen does not stop the next swipe", () => {
    const { onComplete } = setup(["Pay rent", "Read a book"]);
    const lost = pointer(linkOf("Pay rent"));
    lost.down();
    lost.slide(150);
    fireEvent.blur(window); // and its release never comes
    pointer(linkOf("Read a book"), { id: 2 }).swipe(150);
    expect(onComplete).toHaveBeenCalledTimes(1);
  });
});

describe("the click that follows", () => {
  it("is swallowed after a swipe that began on the title: the task does not open", () => {
    const { onComplete } = setup();
    pointer(linkOf("Pay rent")).swipe(150);
    fireEvent.click(linkOf("Pay rent"));
    expect(where()).toBe("/");
    expect(onComplete).toHaveBeenCalledTimes(1);
  });

  it("is swallowed after a swipe that began on the checkbox: completed once, not twice", () => {
    const { onComplete } = setup();
    pointer(checkOf("Pay rent")).swipe(150);
    fireEvent.click(checkOf("Pay rent"));
    expect(onComplete).toHaveBeenCalledTimes(1);
  });

  it("is swallowed after a swipe released short: the task does not open", () => {
    const { onComplete } = setup();
    pointer(linkOf("Pay rent")).swipe(60);
    fireEvent.click(linkOf("Pay rent"));
    expect(where()).toBe("/");
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("is swallowed when it lands on the row itself, as a captured pointer's does", () => {
    const { onComplete } = setup();
    pointer(linkOf("Pay rent")).swipe(150);
    fireEvent.click(rowOf("Pay rent").querySelector("[data-swipe-row]")!);
    fireEvent.click(checkOf("Pay rent"));
    // The first click was the drag's; the second is a press of its own.
    expect(onComplete).toHaveBeenCalledTimes(2);
  });

  it("goes through after a tap: the task opens", () => {
    const { tasks, onComplete } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.move(4, 3);
    p.up(4, 3);
    fireEvent.click(linkOf("Pay rent"));
    expect(where()).toBe("/task/" + tasks[0].id);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("goes through on the checkbox after a tap: it completes", () => {
    const { onComplete } = setup();
    const p = pointer(checkOf("Pay rent"));
    p.down();
    p.up(0);
    fireEvent.click(checkOf("Pay rent"));
    expect(onComplete).toHaveBeenCalledTimes(1);
  });

  it("goes through when it comes later than a drag's click can", () => {
    vi.useFakeTimers();
    const { tasks } = setup();
    pointer(linkOf("Pay rent")).swipe(60);
    act(() => vi.advanceTimersByTime(CLICK_WINDOW_MS + 1));
    fireEvent.click(linkOf("Pay rent"));
    expect(where()).toBe("/task/" + tasks[0].id);
  });

  it("is not swallowed after a cancelled gesture, whose click never comes", () => {
    const { tasks } = setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(80);
    p.cancel();
    fireEvent.click(linkOf("Pay rent"));
    expect(where()).toBe("/task/" + tasks[0].id);
  });
});

describe("the row while it moves", () => {
  it("lets the page scroll and zoom: touch-action pan-y pinch-zoom", () => {
    setup();
    const wrapper = rowOf("Pay rent").querySelector("[data-swipe-row]")!;
    expect(wrapper).toHaveClass("touch-pan-y", "touch-pinch-zoom");
    expect(wrapper).not.toHaveClass("overflow-hidden");
  });

  it("uncovers a decorative band saying Complete, a check once letting go would complete", () => {
    setup();
    expect(bandOf("Pay rent")).toBeNull();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(42);
    const band = bandOf("Pay rent")!;
    expect(band).toHaveAttribute("aria-hidden", "true");
    expect(band).toHaveTextContent("Complete");
    expect(band.style.width).toBe("42px");
    expect(Number(band.style.opacity)).toBeCloseTo(42 / 105);
    expect(band.querySelector("svg")).toHaveClass("lucide-circle");
    expect(rowOf("Pay rent").querySelector("[data-swipe-row]")).toHaveClass("overflow-hidden");
    p.slide(105);
    expect(Number(bandOf("Pay rent")!.style.opacity)).toBe(1);
    expect(bandOf("Pay rent")!.querySelector("svg")).toHaveClass("lucide-circle-check");
    p.up(105);
  });

  it("adds nothing to the accessibility tree and no focus stop", () => {
    setup();
    const li = rowOf("Pay rent");
    const ROLES = ["checkbox", "link", "button", "img", "group", "status", "alert"] as const;
    const roles = () =>
      ROLES.flatMap((role) =>
        within(li)
          .queryAllByRole(role)
          .map((el) => `${role}: ${el.getAttribute("aria-label") ?? el.textContent}`),
      );
    const before = roles();
    expect(before).toEqual(["checkbox: Complete “Pay rent”", "link: Pay rent"]);
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(120);
    expect(roles()).toEqual(before);
    expect(isInaccessible(within(li).getByText("Complete"))).toBe(true);
    expect(isInaccessible(bandOf("Pay rent")!)).toBe(true);
    const focusable = li.querySelectorAll("a[href], button, input, select, textarea, [tabindex]");
    expect([...focusable].map((el) => el.tagName)).toEqual(["BUTTON", "A"]);
    p.up(120);
  });

  it("returns by a transition only where motion is welcome", () => {
    setup();
    const p = pointer(linkOf("Pay rent"));
    p.down();
    p.slide(60);
    // Following the finger is never animated.
    expect(lineOf("Pay rent").className).not.toMatch(/transition/);
    p.up(60);
    const line = lineOf("Pay rent");
    const transitions = line.className.split(/\s+/).filter((c) => c.includes("transition"));
    expect(transitions).toEqual(["motion-safe:transition-transform"]);
    const band = bandOf("Pay rent")!;
    expect(band.className.split(/\s+/).filter((c) => c.includes("transition"))).toEqual([
      "motion-safe:transition-[width,opacity]",
    ]);
  });

  for (const theme of ["light", "dark"] as const) {
    it(`has no violations axe can find mid-swipe (${theme})`, async () => {
      setMedia({ dark: theme === "dark" });
      setup(["Pay rent", "Read a book"]);
      const p = pointer(linkOf("Pay rent"));
      p.down();
      p.slide(120);
      expect(document.documentElement).toHaveAttribute("data-theme", theme);
      expect(
        (await axe.run(document.body, { rules: { "color-contrast": { enabled: false } } }))
          .violations,
      ).toEqual([]);
      p.up(120);
    });
  }
});

describe("the browser's fling after a sideways touch", () => {
  const wrapperOf = (title: string) =>
    rowOf(title).querySelector<HTMLElement>("[data-swipe-row]") as HTMLElement;

  /**
   * A touchmove on target, as the browser sends it after the pointer's
   * own pointermove: whether its default was prevented, and how many
   * times preventDefault was called (for one that cannot be cancelled).
   */
  function touchMove(target: Element, cancelable = true) {
    const e = new TouchEvent("touchmove", { bubbles: true, cancelable });
    const prevent = vi.spyOn(e, "preventDefault");
    act(() => {
      target.dispatchEvent(e);
    });
    return { prevented: e.defaultPrevented, calls: prevent.mock.calls.length };
  }

  /** The row's own touchmove listeners, as added to its element, and their options. */
  function touchListeners(spy: { mock: { calls: unknown[][]; contexts: unknown[] } }, el: Element) {
    return spy.mock.calls
      .map((args, i) => ({ args, on: spy.mock.contexts[i] }))
      .filter(({ args, on }) => on === el && args[0] === "touchmove")
      .map(({ args }) => ({ fn: args[1], options: args[2] }));
  }

  it("listens to the row's touch moves from its mount, and not passively", () => {
    const added = vi.spyOn(EventTarget.prototype, "addEventListener");
    setup();
    const listeners = touchListeners(added, wrapperOf("Pay rent"));
    expect(listeners).toHaveLength(1);
    expect(listeners[0]?.options).toEqual({ passive: false });
  });

  it("prevents a swipe's moves once it is decided, and never before", () => {
    const { onComplete } = setup();
    const link = linkOf("Pay rent");
    const p = pointer(link);
    p.down();
    expect(touchMove(link).prevented).toBe(false);
    p.move(6, 2);
    expect(touchMove(link).prevented).toBe(false); // within the slop: undecided
    p.move(30, 4);
    expect(touchMove(link).prevented).toBe(true);
    p.move(150, 40);
    expect(touchMove(link).prevented).toBe(true);
    p.up(150, 40);
    expect(onComplete).toHaveBeenCalledTimes(1);
    // The gesture is over: the next touch's moves are the browser's again.
    expect(touchMove(link).prevented).toBe(false);
  });

  it("leaves a move that cannot be cancelled alone (the browser is scrolling)", () => {
    setup();
    const link = linkOf("Pay rent");
    const p = pointer(link);
    p.down();
    p.move(30);
    expect(touchMove(link, false)).toEqual({ prevented: false, calls: 0 });
    expect(touchMove(link, true)).toEqual({ prevented: true, calls: 1 });
    p.up(30);
  });

  it("never prevents a vertical touch's moves, however far across it goes after", () => {
    setup();
    const link = linkOf("Pay rent");
    const p = pointer(link);
    p.down();
    p.move(2, 20);
    expect(touchMove(link).prevented).toBe(false);
    p.move(150, 20);
    expect(touchMove(link).prevented).toBe(false);
    p.up(150, 20);
  });

  it("prevents a drag to the left's moves too: declined, but sideways", () => {
    const { onComplete } = setup();
    const link = linkOf("Pay rent");
    const p = pointer(link);
    p.down(300);
    p.move(-20);
    expect(touchMove(link).prevented).toBe(true);
    p.up(-150);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("never prevents a pen's moves", () => {
    const { onComplete } = setup();
    const link = linkOf("Pay rent");
    const p = pointer(link, { type: "pen" });
    p.down();
    p.slide(150);
    expect(touchMove(link).prevented).toBe(false);
    p.up(150);
    expect(onComplete).toHaveBeenCalledTimes(1);
  });

  it("stops preventing once a second finger is down: a pinch is the browser's", () => {
    setup(["Pay rent", "Read a book"]);
    const link = linkOf("Pay rent");
    const first = pointer(link);
    first.down();
    first.slide(60);
    expect(touchMove(link).prevented).toBe(true);
    pointer(linkOf("Read a book"), { id: 2, primary: false }).down();
    expect(touchMove(link).prevented).toBe(false);
    expect(touchMove(linkOf("Read a book")).prevented).toBe(false);
  });

  it("decides at the browser's first touchmove when its slop is under the row's, and prevents it", () => {
    // As Chrome on Android: pointermoves within its slop (8 dp), and the
    // first touchmove once the touch has left it, still within SLOP_PX.
    setup();
    const link = linkOf("Pay rent");
    const p = pointer(link);
    p.down();
    p.move(3);
    p.move(6, 1);
    p.move(9, 1);
    expect(offset("Pay rent")).toBe(0);
    expect(touchMove(link).prevented).toBe(true);
    expect(offset("Pay rent")).toBe(9);
    p.move(40, 2);
    expect(touchMove(link).prevented).toBe(true);
    p.up(40, 2);
  });

  it("leaves a vertical touch to the browser at its first touchmove", () => {
    const { onComplete } = setup();
    const link = linkOf("Pay rent");
    const p = pointer(link);
    p.down();
    p.move(1, 3);
    p.move(2, 9);
    expect(touchMove(link).prevented).toBe(false);
    p.move(150, 9);
    expect(touchMove(link).prevented).toBe(false);
    expect(offset("Pay rent")).toBe(0);
    p.up(150, 9);
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("lets only the touch's first touchmove decide; after it, the slop does", () => {
    setup();
    const link = linkOf("Pay rent");
    const p = pointer(link);
    p.down();
    p.move(1);
    expect(touchMove(link).prevented).toBe(false); // a touchmove with every move: no slop shown
    p.move(4);
    p.move(9, 1);
    expect(touchMove(link).prevented).toBe(false);
    expect(offset("Pay rent")).toBe(0);
    p.move(12, 1);
    expect(touchMove(link).prevented).toBe(true);
    p.up(12, 1);
    // The next touch has a first touchmove of its own.
    p.down();
    p.move(3);
    p.move(8);
    expect(touchMove(link).prevented).toBe(true);
    p.up(8);
  });

  it("removes its listener when the row unmounts", () => {
    const added = vi.spyOn(EventTarget.prototype, "addEventListener");
    const removed = vi.spyOn(EventTarget.prototype, "removeEventListener");
    const view = setup();
    const wrapper = wrapperOf("Pay rent");
    const [listener] = touchListeners(added, wrapper);
    expect(listener).toBeDefined();
    expect(touchListeners(removed, wrapper)).toEqual([]);
    view.unmount();
    expect(touchListeners(removed, wrapper).map((l) => l.fn)).toEqual([listener?.fn]);
  });
});

describe("while the page is pinch-zoomed", () => {
  function zoom(scale: number) {
    const vv = Object.assign(new EventTarget(), {
      scale,
      height: 768 / scale,
      width: 1024 / scale,
      offsetTop: 0,
      offsetLeft: 0,
      pageTop: 0,
      pageLeft: 0,
      onresize: null,
      onscroll: null,
      onscrollend: null,
    });
    Object.defineProperty(window, "visualViewport", { configurable: true, value: vv });
    return vv;
  }
  afterEach(() => {
    Object.defineProperty(window, "visualViewport", { configurable: true, value: undefined });
  });

  it("leaves a sideways drag to pan the page, and swipes again once it is not", () => {
    const vv = zoom(2);
    const { onComplete } = setup();
    const wrapper = () => rowOf("Pay rent").querySelector("[data-swipe-row]")!;
    expect(wrapper()).not.toHaveClass("touch-pan-y");
    pointer(linkOf("Pay rent")).swipe(200);
    expect(onComplete).not.toHaveBeenCalled();
    expect(offset("Pay rent")).toBe(0);

    act(() => {
      vv.scale = 1;
      vv.dispatchEvent(new Event("resize"));
    });
    expect(wrapper()).toHaveClass("touch-pan-y", "touch-pinch-zoom");
    pointer(linkOf("Pay rent"), { id: 2 }).swipe(200);
    expect(onComplete).toHaveBeenCalledTimes(1);
  });

  it("has no touchmove listener of its own while zoomed, so the browser's pans never wait on it", () => {
    const added = vi.spyOn(EventTarget.prototype, "addEventListener");
    const removed = vi.spyOn(EventTarget.prototype, "removeEventListener");
    const vv = zoom(2);
    setup();
    const wrapper = rowOf("Pay rent").querySelector("[data-swipe-row]")!;
    const listeners = (spy: typeof added) =>
      spy.mock.calls.filter(
        ([type], i) => spy.mock.contexts[i] === wrapper && type === "touchmove",
      );
    expect(listeners(added)).toEqual([]);

    act(() => {
      vv.scale = 1;
      vv.dispatchEvent(new Event("resize"));
    });
    expect(listeners(added)).toHaveLength(1);
    act(() => {
      vv.scale = 2;
      vv.dispatchEvent(new Event("resize"));
    });
    expect(listeners(removed).map(([, fn]) => fn)).toEqual(listeners(added).map(([, fn]) => fn));
  });
});

describe("a finger held on a row (a long press)", () => {
  /** A row of RowSwipe alone, phone layout, with onLongPress and onComplete spied. */
  function held() {
    vi.useFakeTimers();
    const onLongPress = vi.fn();
    const onComplete = vi.fn();
    const onClick = vi.fn();
    const view = renderWithProviders(
      <RowSwipe layout="phone" onComplete={onComplete} onLongPress={onLongPress}>
        <button type="button" onClick={onClick}>
          Pay rent
        </button>
      </RowSwipe>,
      { layout: "phone" },
    );
    const row = view.container.querySelector<HTMLElement>("[data-swipe-row]")!;
    vi.spyOn(row, "getBoundingClientRect").mockReturnValue(new DOMRect(16, 0, WIDTH, 52));
    const button = screen.getByRole("button", { name: "Pay rent" });
    return { onLongPress, onComplete, onClick, row, button };
  }

  it("opens the row's actions once the finger has been still for LONG_PRESS_MS", () => {
    const { onLongPress, onComplete, button } = held();
    const finger = pointer(button);
    finger.down();
    act(() => vi.advanceTimersByTime(LONG_PRESS_MS - 1));
    expect(onLongPress).not.toHaveBeenCalled();
    finger.move(4, 3);
    act(() => vi.advanceTimersByTime(1));
    expect(onLongPress).toHaveBeenCalledTimes(1);
    // The finger slides on: it never becomes a swipe, and completes nothing.
    finger.slide(200);
    finger.up(200);
    expect(onComplete).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(LONG_PRESS_MS * 2));
    expect(onLongPress).toHaveBeenCalledTimes(1);
  });

  it("swallows the click of the lift, so the row's tap does nothing", () => {
    const { onLongPress, onClick, button } = held();
    const finger = pointer(button);
    finger.down();
    act(() => vi.advanceTimersByTime(LONG_PRESS_MS));
    expect(onLongPress).toHaveBeenCalledTimes(1);
    finger.up(0);
    fireEvent.click(button);
    expect(onClick).not.toHaveBeenCalled();
  });

  it("is never one once the finger leaves the slop: a swipe, a drag left, a scroll", () => {
    for (const [dx, dy] of [
      [SLOP_PX + 1, 0],
      [-(SLOP_PX + 1), 0],
      [0, SLOP_PX + 1],
    ]) {
      const { onLongPress, button } = held();
      const finger = pointer(button);
      finger.down();
      finger.move(dx, dy);
      act(() => vi.advanceTimersByTime(LONG_PRESS_MS * 2));
      expect(onLongPress).not.toHaveBeenCalled();
      finger.up(dx, dy);
      cleanup();
    }
  });

  it("is never one for a tap, a cancelled touch, a pen or a mouse", () => {
    const { onLongPress, onClick, button } = held();
    const tap = pointer(button);
    tap.down();
    tap.up(0);
    fireEvent.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);
    const scrolled = pointer(button, { id: 2 });
    scrolled.down();
    scrolled.cancel();
    for (const type of ["pen", "mouse"]) {
      pointer(button, { id: 3, type }).down();
    }
    act(() => vi.advanceTimersByTime(LONG_PRESS_MS * 2));
    expect(onLongPress).not.toHaveBeenCalled();
  });

  it("stops its timer when the row goes", () => {
    const { onLongPress, button } = held();
    pointer(button).down();
    cleanup();
    act(() => vi.advanceTimersByTime(LONG_PRESS_MS * 2));
    expect(onLongPress).not.toHaveBeenCalled();
  });
});
