import { act, render, renderHook, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";

import { Toaster } from "@/ui/toast";
import {
  DEFAULT_DURATION_MS,
  MAX_TOASTS,
  toast,
  useToast,
  type ToastInput,
} from "@/ui/toast-store";

const region = () => screen.getByRole("region", { name: /^Notifications/ });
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
    undo().focus();
    act(() => toast.update(id, { title: "Reopened", action: undefined }));
    expect(within(region()).queryByRole("button", { name: "Undo" })).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
    expect(region().contains(document.activeElement)).toBe(true);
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

  it("closes on Escape when it has focus", async () => {
    const user = userEvent.setup();
    render(<Toaster />);
    show({ title: "Saved", duration: Infinity });
    items()[0].focus();
    await user.keyboard("{Escape}");
    expect(items()).toHaveLength(0);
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

it("announces a toast, and again when its words change", async () => {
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
      expect(bar).toHaveAttribute("aria-hidden", "true");
      // An update that changes no words leaves the running bar alone.
      act(() => toast.update(id, { duration: 60_000 }));
      expect(animate).toHaveBeenCalledTimes(1);
      // New words are a new toast to Radix, whose bar goes on from what is left.
      vi.setSystemTime(12_000);
      act(() => toast.update(id, { description: "Pay rent" }));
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

  it("does not move for a reader who asks for less motion", () => {
    const animate = vi.fn(() => ({ cancel: vi.fn() }));
    Object.defineProperty(Element.prototype, "animate", { configurable: true, value: animate });
    const real = window.matchMedia;
    vi.spyOn(window, "matchMedia").mockImplementation((query: string) =>
      query.includes("prefers-reduced-motion")
        ? ({ ...real(query), matches: true, media: query } as MediaQueryList)
        : real(query),
    );
    try {
      render(<Toaster />);
      show({ title: "Completed", duration: Infinity, countdown: 6_000 });
      expect(animate).not.toHaveBeenCalled();
    } finally {
      delete (Element.prototype as { animate?: unknown }).animate;
    }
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
