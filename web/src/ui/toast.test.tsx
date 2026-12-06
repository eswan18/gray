import { act, fireEvent, render, renderHook, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";

import { setMedia } from "@/test/media";
import { Toaster } from "@/ui/toast";
import {
  DEFAULT_DURATION_MS,
  MAX_TOASTS,
  resetToasts,
  subscribeToPause,
  toast,
  toastsPaused,
  useToast,
  type ToastInput,
} from "@/ui/toast-store";

const region = () => screen.getByRole("region", { name: /^Notifications/ });
/** The list the toasts are in: what is hovered and focused. */
const viewport = () => region().querySelector("ol")!;
const items = () => within(region()).queryAllByRole("listitem");
const show = (t: ToastInput) => {
  let id = "";
  act(() => {
    id = toast.show(t);
  });
  return id;
};

it("shows, updates and dismisses a toast", () => {
  render(<Toaster />);
  const id = show({ title: "Added “Buy milk”", description: "To Personal" });
  expect(within(region()).getByText("Added “Buy milk”")).toBeInTheDocument();
  expect(within(region()).getByText("To Personal")).toBeInTheDocument();

  act(() => toast.update(id, { title: "Moved “Buy milk”", description: undefined }));
  expect(within(region()).getByText("Moved “Buy milk”")).toBeInTheDocument();
  expect(within(region()).queryByText("To Personal")).toBeNull();
  expect(items()).toHaveLength(1);

  act(() => toast.dismiss(id));
  expect(items()).toHaveLength(0);
});

it("does nothing for an id it does not hold", () => {
  render(<Toaster />);
  show({ title: "One" });
  act(() => {
    toast.update("nope", { title: "Two" });
    toast.dismiss("nope");
  });
  expect(items()).toHaveLength(1);
  expect(within(region()).getByText("One")).toBeInTheDocument();
});

it("is a region labelled Notifications that F8 reaches", async () => {
  const user = userEvent.setup();
  render(<Toaster />);
  show({ title: "Saved" });
  expect(region()).toHaveAccessibleName("Notifications (F8)");
  await user.keyboard("[F8]");
  expect(region().contains(document.activeElement)).toBe(true);
});

it("never takes focus from what the person is doing", () => {
  render(
    <>
      <input aria-label="Add a task" />
      <Toaster />
    </>,
  );
  const field = screen.getByRole("textbox", { name: "Add a task" });
  field.focus();
  show({
    title: "Completed “Pay rent”",
    action: { label: "Undo", altText: "Undo completing “Pay rent”", onClick: () => {} },
  });
  expect(field).toHaveFocus();
});

it("renders the server's text as text, never as HTML", () => {
  render(<Toaster />);
  show({ title: "<img src=x onerror=alert(1)>", description: "<b>bold</b><script>x()</script>" });
  expect(within(region()).getByText("<img src=x onerror=alert(1)>")).toBeInTheDocument();
  expect(within(region()).getByText("<b>bold</b><script>x()</script>")).toBeInTheDocument();
  expect(document.querySelector("img, b, script")).toBeNull();
});

describe("how long a toast stays", () => {
  beforeEach(() => vi.useFakeTimers());

  it(`closes itself after ${DEFAULT_DURATION_MS} ms by default`, () => {
    render(<Toaster />);
    show({ title: "Saved" });
    act(() => vi.advanceTimersByTime(DEFAULT_DURATION_MS - 1));
    expect(items()).toHaveLength(1);
    act(() => vi.advanceTimersByTime(1));
    expect(items()).toHaveLength(0);
  });

  it("stays with a duration of Infinity until it is dismissed", () => {
    render(<Toaster />);
    const id = show({ title: "Completed", duration: Infinity });
    act(() => vi.advanceTimersByTime(60_000));
    expect(items()).toHaveLength(1);
    // The caller's window closed: a finite duration now ends it.
    act(() => toast.update(id, { title: "Reopened", duration: 3_000 }));
    act(() => vi.advanceTimersByTime(3_000));
    expect(items()).toHaveLength(0);
  });
});

describe("the action", () => {
  const undo = () => within(region()).getByRole("button", { name: "Undo" });

  it("is a button named by its label that calls onClick and leaves the toast to the caller", async () => {
    const user = userEvent.setup();
    const onClick = vi.fn();
    render(<Toaster />);
    show({
      title: "Completed “Pay rent”",
      action: { label: "Undo", altText: "Undo completing “Pay rent”", onClick },
      duration: Infinity,
    });
    await user.click(undo());
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(items()).toHaveLength(1);
  });

  it("is reached and pressed with the keyboard", async () => {
    const user = userEvent.setup();
    const onClick = vi.fn();
    render(<Toaster />);
    show({ title: "Completed", action: { label: "Undo", altText: "Undo", onClick } });
    await user.keyboard("[F8]");
    await user.tab();
    await user.tab();
    expect(undo()).toHaveFocus();
    await user.keyboard("{Enter}");
    await user.keyboard(" ");
    expect(onClick).toHaveBeenCalledTimes(2);
  });

  it("keeps focus in the notifications when the focused action goes away", () => {
    render(<Toaster />);
    const id = show({
      title: "Completed",
      action: { label: "Undo", altText: "Undo", onClick: () => {} },
      duration: Infinity,
    });
    act(() => undo().focus());
    act(() => toast.update(id, { title: "Reopened", action: undefined }));
    expect(within(region()).queryByRole("button", { name: "Undo" })).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
    expect(region().contains(document.activeElement)).toBe(true);
  });
});

describe("a touch on a toast", () => {
  /** A touchmove on target: whether its default was prevented, and how often preventDefault was called. */
  function touchMove(target: Element, cancelable = true) {
    const e = new TouchEvent("touchmove", { bubbles: true, cancelable });
    const prevent = vi.spyOn(e, "preventDefault");
    target.dispatchEvent(e);
    return { prevented: e.defaultPrevented, calls: prevent.mock.calls.length };
  }

  it("leaves no fling: its moves' default is prevented, by a listener that is not passive", () => {
    const added = vi.spyOn(EventTarget.prototype, "addEventListener");
    const removed = vi.spyOn(EventTarget.prototype, "removeEventListener");
    const { unmount } = render(<Toaster />);
    show({
      title: "Completed “Pay rent”",
      duration: Infinity,
      action: { label: "Undo", altText: "Undo completing “Pay rent”", onClick() {} },
    });
    const li = items()[0];
    // Radix's own: no touch on a toast scrolls.
    expect(li.style.touchAction).toBe("none");
    const own = (spy: typeof added) =>
      spy.mock.calls.filter(([type], i) => spy.mock.contexts[i] === li && type === "touchmove");
    expect(own(added).map(([, , options]) => options)).toEqual([{ passive: false }]);
    expect(touchMove(li).prevented).toBe(true);
    expect(touchMove(within(li).getByRole("button", { name: "Undo" })).prevented).toBe(true);
    // One the browser has made uncancellable is left alone.
    expect(touchMove(li, false)).toEqual({ prevented: false, calls: 0 });

    unmount();
    expect(own(removed).map(([, fn]) => fn)).toEqual(own(added).map(([, fn]) => fn));
  });

  it("leaves the page's own touches alone", () => {
    render(
      <>
        <p>Page</p>
        <Toaster />
      </>,
    );
    show({ title: "Saved", duration: Infinity });
    expect(touchMove(screen.getByText("Page")).prevented).toBe(false);
  });
});

describe("dismissing", () => {
  it("closes on its Dismiss button", async () => {
    const user = userEvent.setup();
    render(<Toaster />);
    show({ title: "Saved", duration: Infinity });
    await user.click(within(region()).getByRole("button", { name: "Dismiss" }));
    expect(items()).toHaveLength(0);
  });

  it("closes on Escape when it has focus, or focus is on its action", async () => {
    const user = userEvent.setup();
    render(<Toaster />);
    show({ title: "Saved", duration: Infinity });
    act(() => items()[0].focus());
    await user.keyboard("{Escape}");
    expect(items()).toHaveLength(0);
    show({
      title: "Completed",
      duration: Infinity,
      action: { label: "Undo", altText: "Undo it", onClick() {} },
    });
    act(() => within(region()).getByRole("button", { name: "Undo" }).focus());
    await user.keyboard("{Escape}");
    expect(items()).toHaveLength(0);
  });

  it("stays on an Escape pressed elsewhere on the page, which goes on to do its own job", async () => {
    const user = userEvent.setup();
    const onPageEscape = vi.fn((e: KeyboardEvent) => e.defaultPrevented);
    render(
      <>
        <button type="button">Elsewhere</button>
        <Toaster />
      </>,
    );
    window.addEventListener("keydown", onPageEscape);
    try {
      const closed = vi.fn();
      show({ title: "Older", duration: Infinity });
      show({ title: "Completed", duration: Infinity, onClose: closed });
      screen.getByRole("button", { name: "Elsewhere" }).focus();
      await user.keyboard("{Escape}");
      await user.keyboard("{Escape}");
      expect(items()).toHaveLength(2);
      expect(closed).not.toHaveBeenCalled();
      // The key reached the page, not handled by the toasts.
      expect(onPageEscape).toHaveBeenCalledTimes(2);
      expect(onPageEscape.mock.results.map((r) => r.value)).toEqual([false, false]);
      // Nor does it leave one closing later: its Dismiss still works, once.
      await user.click(within(items()[1]).getByRole("button", { name: "Dismiss" }));
      expect(items()).toHaveLength(1);
      expect(closed).toHaveBeenCalledTimes(1);
    } finally {
      window.removeEventListener("keydown", onPageEscape);
    }
  });
});

it(`shows at most ${MAX_TOASTS}, the newest last`, () => {
  render(<Toaster />);
  const first = show({ title: "First", duration: Infinity });
  show({ title: "Second", duration: Infinity });
  show({ title: "Third", duration: Infinity });
  show({ title: "Fourth", duration: Infinity });
  expect(items().map((li) => li.textContent)).toEqual([
    expect.stringContaining("Second"),
    expect.stringContaining("Third"),
    expect.stringContaining("Fourth"),
  ]);
  // The one let go is gone for its caller too.
  act(() => toast.update(first, { title: "First again" }));
  expect(within(region()).queryByText("First again")).toBeNull();
});

it("announces a toast, and again when its title changes", async () => {
  render(<Toaster />);
  const id = show({ title: "Completed “Pay rent”", duration: Infinity });
  expect(
    await screen.findByText(/Completed “Pay rent”/, { selector: "[role=status] *, [role=status]" }),
  ).toBeInTheDocument();
  act(() => toast.update(id, { title: "Reopened “Pay rent”" }));
  expect(
    await screen.findByText(/Reopened “Pay rent”/, { selector: "[role=status] *, [role=status]" }),
  ).toBeInTheDocument();
});

describe("a description given to a toast already shown", () => {
  beforeEach(() => vi.useFakeTimers());

  /** What Radix's announcements say now, and what the Toaster says alone. */
  const radixSays = () =>
    [...document.querySelectorAll("[role=status]")].map((e) => e.textContent ?? "").join("|");
  const saidAlone = () =>
    [...document.querySelectorAll('[aria-live="polite"]:not([role])')]
      .map((e) => e.textContent ?? "")
      .join("|");

  it("is said alone and politely, the title not again, and goes from the live region after a second", () => {
    render(<Toaster />);
    const id = show({
      title: "Completed “Take vitamin”",
      duration: Infinity,
      action: { label: "Undo", altText: "Undo completing “Take vitamin”", onClick() {} },
    });
    act(() => vi.advanceTimersByTime(50)); // Radix writes its announcement a frame later
    expect(radixSays()).toContain("Completed “Take vitamin”");
    act(() => vi.advanceTimersByTime(1_000)); // and takes it away after a second
    expect(radixSays()).not.toContain("Completed");
    expect(saidAlone()).toBe("");

    act(() => toast.update(id, { description: "Next due Fri 4 Dec, 09:00", titleLines: 1 }));
    act(() => vi.advanceTimersByTime(50));
    // Shown under the title, said alone: Radix announces nothing again.
    expect(within(region()).getByText("Next due Fri 4 Dec, 09:00")).toBeVisible();
    expect(radixSays()).not.toContain("Completed");
    expect(saidAlone()).toBe("Next due Fri 4 Dec, 09:00");
    act(() => vi.advanceTimersByTime(1_000));
    expect(saidAlone()).toBe("");
    // The toast keeps its node: the same item, its Undo still there.
    expect(items()).toHaveLength(1);
    expect(within(region()).getByRole("button", { name: "Undo" })).toBeInTheDocument();
  });

  it("is said again when it changes, and a new title is announced whole, the description with it", () => {
    render(<Toaster />);
    const id = show({ title: "Completed “Take vitamin”", duration: Infinity });
    act(() => toast.update(id, { description: "Next due Fri 4 Dec" }));
    act(() => toast.update(id, { description: "Next due Sat 5 Dec" }));
    expect(saidAlone()).toBe("Next due Sat 5 Dec");
    act(() => vi.advanceTimersByTime(1_000));
    act(() => toast.update(id, { title: "Reopened “Take vitamin”", description: "Due today" }));
    act(() => vi.advanceTimersByTime(50));
    expect(radixSays()).toContain("Reopened “Take vitamin”");
    expect(radixSays()).toContain("Due today");
    expect(saidAlone()).toBe("");
  });

  it("are said in a region there before them, by aria-live (which a modal never hides), with no role of a page's status", () => {
    render(<Toaster />);
    expect(document.querySelectorAll('[aria-live="polite"]:not([role])')).toHaveLength(1);
    expect(screen.queryAllByRole("status")).toEqual([]);
  });
});

it("keeps a title to one line over a description that must not be cut, and whole to assistive technology", async () => {
  render(<Toaster />);
  const title = `Completed “${"Call the bank about the mortgage ".repeat(6).trim()}”`;
  show({
    title,
    description: "Next due Fri 4 Dec, 09:00",
    titleLines: 1,
    duration: Infinity,
  });
  const shown = within(region()).getByText(title);
  expect(shown).toHaveClass("line-clamp-1");
  expect(shown).not.toHaveClass("line-clamp-3");
  expect(shown.textContent).toBe(title);
  // The description is never clamped: it is what the toast is for.
  const description = within(region()).getByText("Next due Fri 4 Dec, 09:00");
  expect(description.className).not.toMatch(/line-clamp|truncate/);
  expect(
    await screen.findByText(title, { selector: "[role=status] *, [role=status]", exact: false }),
  ).toBeInTheDocument();
});

describe("the countdown", () => {
  it("drains a bar over the given time, hidden from assistive technology", () => {
    const animate = vi.fn(() => ({ cancel: vi.fn() }));
    Object.defineProperty(Element.prototype, "animate", { configurable: true, value: animate });
    try {
      vi.useFakeTimers({ toFake: ["Date"] });
      vi.setSystemTime(10_000);
      render(<Toaster />);
      const id = show({ title: "Completed", duration: Infinity });
      expect(animate).not.toHaveBeenCalled();
      act(() => toast.update(id, { countdown: 6_000 }));
      expect(animate).toHaveBeenCalledTimes(1);
      const [keyframes, options] = animate.mock.calls[0] as unknown as [
        Keyframe[],
        KeyframeAnimationOptions,
      ];
      expect(keyframes.at(-1)).toEqual({ transform: "scaleX(0)" });
      expect(options).toMatchObject({ duration: 6_000, fill: "forwards" });
      const bar = animate.mock.contexts[0] as unknown as HTMLElement;
      expect(bar.closest('[aria-hidden="true"]')).not.toBeNull();
      // Scaled by its transform alone: a scale-x utility sets the separate
      // scale property, which multiplies with it (scale-x-0 hid the bar).
      expect(bar.className).not.toMatch(/(^|\s)scale-/);
      expect(bar.style.transform).toBe("scaleX(1)");
      // An update that changes no words leaves the running bar alone.
      act(() => toast.update(id, { duration: 60_000 }));
      expect(animate).toHaveBeenCalledTimes(1);
      // A new title is a new toast to Radix, whose bar goes on from what is left.
      vi.setSystemTime(12_000);
      act(() => toast.update(id, { title: "Completed “Pay rent”" }));
      expect(animate).toHaveBeenCalledTimes(2);
      const [again, againOptions] = animate.mock.calls[1] as unknown as [
        Keyframe[],
        KeyframeAnimationOptions,
      ];
      expect(again[0]).toEqual({ transform: `scaleX(${4_000 / 6_000})` });
      expect(againOptions).toMatchObject({ duration: 4_000 });
    } finally {
      delete (Element.prototype as { animate?: unknown }).animate;
    }
  });

  it("steps down once a second, rather than sliding, for a reader who asks for less motion", () => {
    const animate = vi.fn(() => ({ cancel: vi.fn() }));
    Object.defineProperty(Element.prototype, "animate", { configurable: true, value: animate });
    const real = window.matchMedia;
    vi.spyOn(window, "matchMedia").mockImplementation((query: string) =>
      query.includes("prefers-reduced-motion")
        ? ({ ...real(query), matches: true, media: query } as MediaQueryList)
        : real(query),
    );
    try {
      vi.useFakeTimers({ toFake: ["Date"] });
      render(<Toaster />);
      show({ title: "Completed", duration: Infinity, countdown: 6_000 });
      expect(animate).toHaveBeenCalledTimes(1);
      const [, options] = animate.mock.calls[0] as unknown as [
        Keyframe[],
        KeyframeAnimationOptions,
      ];
      // Still a countdown the reader can see, in six jumps, none of them a slide.
      expect(options).toMatchObject({ duration: 6_000, easing: "steps(6, end)" });
    } finally {
      delete (Element.prototype as { animate?: unknown }).animate;
    }
  });

  it("stops while the notifications are paused, as a still bar at what is left, and goes on from there", () => {
    const animate = vi.fn(() => ({ cancel: vi.fn() }));
    Object.defineProperty(Element.prototype, "animate", { configurable: true, value: animate });
    try {
      vi.useFakeTimers({ toFake: ["Date"] });
      vi.setSystemTime(10_000);
      render(<Toaster />);
      show({ title: "Completed", duration: Infinity, countdown: 6_000 });
      expect(animate).toHaveBeenCalledTimes(1);
      const first = animate.mock.results[0].value as { cancel: ReturnType<typeof vi.fn> };
      const bar = animate.mock.contexts[0] as unknown as HTMLElement;

      vi.setSystemTime(12_000);
      fireEvent.pointerEnter(viewport());
      expect(first.cancel).toHaveBeenCalled();
      const still = /^scaleX\(([\d.]+)\)$/.exec(bar.style.transform);
      expect(Number(still?.[1])).toBeCloseTo(4_000 / 6_000, 5);
      vi.setSystemTime(40_000);
      fireEvent.pointerLeave(viewport());
      expect(animate).toHaveBeenCalledTimes(2);
      const [again, options] = animate.mock.calls[1] as unknown as [
        Keyframe[],
        KeyframeAnimationOptions,
      ];
      expect(again[0]).toEqual({ transform: `scaleX(${4_000 / 6_000})` });
      expect(options).toMatchObject({ duration: 4_000 });
    } finally {
      delete (Element.prototype as { animate?: unknown }).animate;
    }
  });
});

describe("pausing (WCAG 2.2.1)", () => {
  it("pauses while the pointer is over the notifications, and goes on when it leaves", () => {
    const heard = vi.fn();
    const stop = subscribeToPause(heard);
    render(<Toaster />);
    show({ title: "Completed", duration: Infinity });
    expect(toastsPaused()).toBe(false);
    fireEvent.pointerEnter(viewport());
    expect(toastsPaused()).toBe(true);
    fireEvent.pointerLeave(viewport());
    expect(toastsPaused()).toBe(false);
    expect(heard.mock.calls).toEqual([[true], [false]]);
    stop();
  });

  it("pauses while focus is in the notifications, F8 included, and goes on once it has left them", async () => {
    const user = userEvent.setup();
    render(
      <>
        <button type="button">Elsewhere</button>
        <Toaster />
      </>,
    );
    show({
      title: "Completed",
      duration: Infinity,
      action: { label: "Undo", altText: "Undo", onClick: () => {} },
    });
    await user.keyboard("[F8]");
    expect(toastsPaused()).toBe(true);
    // Moving within them is still in them.
    act(() => within(region()).getByRole("button", { name: "Undo" }).focus());
    expect(toastsPaused()).toBe(true);
    act(() => screen.getByRole("button", { name: "Elsewhere" }).focus());
    expect(toastsPaused()).toBe(false);
  });

  it("stays paused while either the pointer or focus is still there", () => {
    render(<Toaster />);
    show({
      title: "Completed",
      duration: Infinity,
      action: { label: "Undo", altText: "Undo", onClick: () => {} },
    });
    fireEvent.pointerEnter(viewport());
    act(() => within(region()).getByRole("button", { name: "Undo" }).focus());
    fireEvent.pointerLeave(viewport());
    expect(toastsPaused()).toBe(true);
    act(() => (document.activeElement as HTMLElement).blur());
    expect(toastsPaused()).toBe(false);
  });

  it("forgets a hover once no toast is left, so a new toast's time runs", () => {
    render(<Toaster />);
    const id = show({ title: "Completed", duration: Infinity });
    fireEvent.pointerEnter(viewport());
    act(() => toast.dismiss(id));
    expect(toastsPaused()).toBe(false);
  });

  it("goes on when the Toaster goes, so nothing waits on a pause no one can end", () => {
    const { unmount } = render(<Toaster />);
    show({ title: "Completed", duration: Infinity });
    fireEvent.pointerEnter(viewport());
    expect(toastsPaused()).toBe(true);
    unmount();
    expect(toastsPaused()).toBe(false);
  });
});

describe("onClose", () => {
  it("tells the caller once when its toast goes: dismissed by the person, by its time, or by the caller", async () => {
    vi.useFakeTimers();
    render(<Toaster />);
    const byPerson = vi.fn();
    show({ title: "One", duration: Infinity, onClose: byPerson });
    const byTime = vi.fn();
    show({ title: "Two", duration: 3_000, onClose: byTime });
    const byCaller = vi.fn();
    const id = show({ title: "Three", duration: Infinity, onClose: byCaller });

    act(() => toast.update(id, { title: "Three again" }));
    expect(byCaller).not.toHaveBeenCalled();

    fireEvent.click(within(region()).getAllByRole("button", { name: "Dismiss" })[0]);
    expect(byPerson).toHaveBeenCalledTimes(1);
    act(() => vi.advanceTimersByTime(3_000));
    expect(byTime).toHaveBeenCalledTimes(1);
    act(() => toast.dismiss(id));
    act(() => toast.dismiss(id));
    expect(byCaller).toHaveBeenCalledTimes(1);
    expect(byPerson).toHaveBeenCalledTimes(1);
  });

  it(`tells the oldest when it is let go for a newer one, the ${MAX_TOASTS + 1}th`, () => {
    const oldest = vi.fn();
    show({ title: "First", duration: Infinity, onClose: oldest });
    show({ title: "Second", duration: Infinity });
    show({ title: "Third", duration: Infinity });
    expect(oldest).not.toHaveBeenCalled();
    show({ title: "Fourth", duration: Infinity });
    expect(oldest).toHaveBeenCalledTimes(1);
  });

  it("tells every one when the toasts are forgotten", () => {
    const a = vi.fn();
    const b = vi.fn();
    show({ title: "First", onClose: a });
    show({ title: "Second", onClose: b });
    resetToasts();
    expect(a).toHaveBeenCalledTimes(1);
    expect(b).toHaveBeenCalledTimes(1);
  });
});

// Where the toasts lie, by layout (web design 9, "Toasts"): on desktop at
// the bottom left; on a phone at the top, where the add button in the
// bottom corner leaves them, under the header and the open sheet's header.
describe("where the toasts lie", () => {
  const undo = { label: "Undo", altText: "Undo completing “Pay rent”", onClick: () => {} };

  it("lie at the bottom left on desktop, 360 px wide, swiped away to the right", () => {
    render(<Toaster />);
    show({ title: "Completed “Pay rent”", action: undo });
    expect(viewport()).toHaveClass("fixed", "bottom-6", "left-6", "w-[360px]", "z-50");
    expect(viewport().className).not.toMatch(/(^|\s)top-/);
    expect(items()[0]).toHaveAttribute("data-swipe-direction", "right");
    // Nothing of the phone's: no header followed.
    expect(viewport().style.getPropertyValue("--header-bottom")).toBe("");
  });

  it("lie at the top on a phone, the width inside the gutters, above every sheet, swiped away upward", () => {
    setMedia({ phone: true });
    render(<Toaster />);
    show({ title: "Completed “Pay rent”", action: undo });
    const ol = viewport();
    expect(ol).toHaveClass("fixed", "inset-x-4", "z-[60]");
    // Its place moves at once, never by a transition (under reduced motion
    // a 0.01 ms one, whose first frame shows the place before).
    expect(ol).toHaveClass("transition-none");
    expect(ol.className).not.toMatch(/(^|\s)(bottom|left)-/);
    expect(ol.className).not.toContain("w-[360px]");
    // Under the header, or at the top gutter once it has scrolled away,
    // inside the safe area; under the highest a sheet's header reaches
    // while a phone's sheet is open.
    expect(ol.className).toContain(
      "top-[max(calc(var(--visual-top,0px)+env(safe-area-inset-top)+8px),calc(var(--header-bottom,0px)+8px))]",
    );
    expect(ol.className).toContain(
      "[body:has([data-phone-sheet])_&]:top-[calc(var(--visual-top,0px)+env(safe-area-inset-top)+117px)]",
    );
    expect(items()[0]).toHaveAttribute("data-swipe-direction", "up");
  });

  it("follows the header's foot on a phone while a toast shows, as the page scrolls", () => {
    setMedia({ phone: true });
    render(
      <>
        <header data-page-header="" />
        <Toaster />
      </>,
    );
    const header = document.querySelector("header")!;
    let bottom = 65;
    header.getBoundingClientRect = () =>
      DOMRect.fromRect({ x: 0, y: bottom - 65, width: 390, height: 65 });
    const id = show({ title: "Completed “Pay rent”", action: undo });
    expect(viewport().style.getPropertyValue("--header-bottom")).toBe("65px");
    // Scrolled: the header goes up, and the toasts with it, to the gutter.
    bottom = 20;
    act(() => {
      window.dispatchEvent(new Event("scroll"));
    });
    expect(viewport().style.getPropertyValue("--header-bottom")).toBe("20px");
    bottom = -300;
    act(() => {
      window.dispatchEvent(new Event("scroll"));
    });
    expect(viewport().style.getPropertyValue("--header-bottom")).toBe("0px");
    // No toast: nothing followed.
    act(() => toast.dismiss(id));
    bottom = 65;
    act(() => {
      window.dispatchEvent(new Event("scroll"));
    });
    expect(viewport().style.getPropertyValue("--header-bottom")).toBe("0px");
    // A toast again: read afresh.
    show({ title: "Saved" });
    expect(viewport().style.getPropertyValue("--header-bottom")).toBe("65px");
  });

  it("stack downward from the top on a phone, the newest last, at most three", () => {
    setMedia({ phone: true });
    render(<Toaster />);
    for (const title of ["One", "Two", "Three", "Four"]) show({ title });
    expect(items().map((li) => li.textContent)).toEqual(["Two", "Three", "Four"]);
    expect(viewport()).toHaveClass("flex-col");
  });

  it("enter on a phone from the top, unless the reader asks for less motion, and follow a finger", () => {
    setMedia({ phone: true });
    render(<Toaster />);
    show({ title: "Saved" });
    const li = items()[0];
    expect(li).toHaveClass(
      "motion-safe:starting:-translate-y-3",
      "motion-safe:starting:opacity-0",
      "motion-safe:transition-[translate,opacity]",
      "data-[swipe=move]:transition-none",
      "data-[swipe=move]:translate-y-[var(--radix-toast-swipe-move-y)]",
      "data-[swipe=end]:translate-y-[var(--radix-toast-swipe-end-y)]",
    );
  });

  it("change place when the window changes layout", () => {
    render(<Toaster />);
    show({ title: "Saved" });
    expect(viewport()).toHaveClass("bottom-6");
    act(() => setMedia({ phone: true }));
    expect(viewport()).toHaveClass("inset-x-4");
    expect(viewport()).not.toHaveClass("bottom-6");
  });
});

it("gives a phone 44 px targets", () => {
  render(<Toaster />);
  show({ title: "Completed", action: { label: "Undo", altText: "Undo", onClick: () => {} } });
  expect(within(region()).getByRole("button", { name: "Undo" })).toHaveClass(
    "max-md:min-h-11",
    "max-md:min-w-11",
  );
  expect(within(region()).getByRole("button", { name: "Dismiss" })).toHaveClass("max-md:size-11");
});

it("is the same toast through useToast", () => {
  const { result } = renderHook(() => useToast());
  expect(result.current).toBe(toast);
});

it.each(["light", "dark"] as const)(
  "has no violations axe can find, with an action and a description (%s)",
  async (theme) => {
    document.documentElement.setAttribute("data-theme", theme);
    render(<Toaster />);
    show({
      title: "Couldn't undo",
      description: "This task was edited after it was completed",
      action: { label: "Open", altText: "Open the task", onClick: () => {} },
      countdown: 6_000,
    });
    const results = await axe.run(document.body, {
      rules: { "color-contrast": { enabled: false } },
    });
    expect(results.violations).toEqual([]);
  },
);

it("shows a long title in at most three lines, and the whole of it to assistive technology", async () => {
  render(<Toaster />);
  const long = `Completed “${"A very long title ".repeat(30).trim()}”`;
  show({ title: long, duration: Infinity });
  const title = within(region()).getByText(long);
  expect(title).toHaveClass("line-clamp-3");
  // Clamped by style alone: the text is whole, and announced whole.
  expect(title.textContent).toBe(long);
  expect(
    await screen.findByText(long, { selector: "[role=status] *, [role=status]", exact: false }),
  ).toBeInTheDocument();
});
