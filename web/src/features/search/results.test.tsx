import { act, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";

import type { Task } from "@/api/types.gen";
import { Results, type ResultsProps } from "@/features/search/results";
import { task } from "@/test/fixtures";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";

const TODAY = "2026-12-03";
const RECT = { width: 800, height: 600 };

function tasks(n: number, from = 0): Task[] {
  return Array.from({ length: n }, (_, i) => task({ title: `Task ${from + i + 1}` }));
}

function show(
  list: readonly Task[],
  props: Partial<ResultsProps> = {},
  layout: Layout = "desktop",
) {
  const onComplete = vi.fn();
  const onNearEnd = vi.fn();
  const all: ResultsProps = {
    tasks: list,
    today: TODAY,
    layout,
    selectedId: null,
    completing: new Set(),
    advanced: new Set(),
    onComplete,
    complete: true,
    onNearEnd,
    label: "Results",
    initialRect: RECT,
    ...props,
  };
  // In main, as the shell puts every screen.
  const ui = (p: ResultsProps) => (
    <main aria-label="Tasks">
      <Results {...p} />
    </main>
  );
  const view = renderWithProviders(ui(all), { layout });
  const rerender = (next: Partial<ResultsProps>) => view.rerender(ui({ ...all, ...next }));
  return { ...view, onComplete, onNearEnd, rerender };
}

/**
 * The window scrolled to y, as the browser tells the virtualiser. jsdom
 * has no layout, so the page is made tall enough to scroll that far.
 */
function scrollWindowTo(y: number) {
  Object.defineProperty(document.documentElement, "scrollHeight", {
    configurable: true,
    value: 1_000_000,
  });
  Object.defineProperty(window, "scrollY", { configurable: true, writable: true, value: y });
  act(() => {
    window.dispatchEvent(new Event("scroll"));
  });
}

afterEach(() => {
  Object.defineProperty(window, "scrollY", { configurable: true, writable: true, value: 0 });
  delete (document.documentElement as { scrollHeight?: number }).scrollHeight;
});

const items = () => within(screen.getByRole("list", { name: "Results" })).getAllByRole("listitem");
const posinsets = () => items().map((li) => Number(li.getAttribute("aria-posinset")));

describe("the results", () => {
  it("renders the first rows as the home's rows, and not all 1,000", () => {
    const list = tasks(1000);
    list[1] = { ...list[1], completed_at: "2026-12-02T09:00:00Z" };
    const { onComplete } = show(list);
    const first = screen.getByRole("link", { name: "Task 1" });
    expect(first).toHaveAttribute("href", "/task/" + list[0].id);
    expect(screen.getByRole("checkbox", { name: "Complete “Task 1”" })).not.toBeChecked();
    // A completed task is shown checked and struck through.
    expect(screen.getByRole("checkbox", { name: "Complete “Task 2”" })).toBeChecked();
    expect(screen.getByRole("link", { name: "Task 2" })).toHaveClass("line-through");
    const rendered = items().length;
    expect(rendered).toBeGreaterThan(10);
    expect(rendered).toBeLessThan(100);
    expect(screen.queryByRole("link", { name: "Task 1000" })).toBeNull();
    screen.getByRole("checkbox", { name: "Complete “Task 1”" }).click();
    expect(onComplete).toHaveBeenCalledWith(list[0]);
  });

  it("stays a list for assistive technology: each row says where it is in the whole list", () => {
    show(tasks(1000));
    const list = screen.getByRole("list", { name: "Results" });
    expect(list.tagName).toBe("UL");
    const lis = items();
    expect(lis.every((li) => li.tagName === "LI" && li.parentElement === list)).toBe(true);
    expect(posinsets()).toEqual(lis.map((_, i) => i + 1));
    for (const li of lis) expect(li).toHaveAttribute("aria-setsize", "1000");
    expect(list).not.toHaveAttribute("aria-hidden");
  });

  it("says the size is not yet known while more may come", () => {
    show(tasks(1000), { complete: false });
    for (const li of items()) expect(li).toHaveAttribute("aria-setsize", "-1");
  });

  it("mounts the rows near the window as it scrolls, each still saying its place", () => {
    show(tasks(1000));
    scrollWindowTo(49 * 500);
    expect(screen.queryByRole("link", { name: "Task 1" })).toBeNull();
    expect(screen.getByRole("link", { name: "Task 501" })).toBeInTheDocument();
    const at = posinsets();
    expect(at).toContain(501);
    // Consecutive, in the order they are read.
    expect(at).toEqual(at.map((_, i) => at[0] + i));
    const li = screen.getByRole("link", { name: "Task 501" }).closest("li")!;
    expect(li).toHaveAttribute("aria-posinset", "501");
    expect(li.style.position).toBe("absolute");
    expect(li.style.transform).toContain(`${49 * 500}px`);
  });

  it("is as tall as all of its rows, a phone's taller", () => {
    const { unmount } = show(tasks(100));
    expect(screen.getByRole("list", { name: "Results" }).style.height).toBe(`${49 * 100}px`);
    unmount();
    show(tasks(100), {}, "phone");
    expect(screen.getByRole("list", { name: "Results" }).style.height).toBe(`${61 * 100}px`);
  });

  it("keeps the focused row, and the rows either side of it, when it scrolls away, so Tab goes on from it", async () => {
    const user = userEvent.setup();
    show(tasks(1000));
    const box = screen.getByRole("checkbox", { name: "Complete “Task 3”" });
    act(() => box.focus());
    scrollWindowTo(49 * 500);
    expect(box).toBeInTheDocument();
    expect(box).toHaveFocus();
    expect(screen.getByRole("link", { name: "Task 2" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Task 4" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Task 10" })).toBeNull();
    // The kept rows are still in the list's order, where they belong.
    expect(posinsets().slice(0, 3)).toEqual([2, 3, 4]);
    await user.tab();
    expect(screen.getByRole("link", { name: "Task 3" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("checkbox", { name: "Complete “Task 4”" })).toHaveFocus();
  });

  it("lets a row go once focus has left the list", () => {
    show(tasks(1000));
    const box = screen.getByRole("checkbox", { name: "Complete “Task 3”" });
    act(() => box.focus());
    const outside = document.createElement("button");
    document.body.append(outside);
    act(() => outside.focus());
    scrollWindowTo(49 * 500);
    expect(screen.queryByRole("link", { name: "Task 3" })).toBeNull();
    outside.remove();
  });

  it("moves focus to the row that takes the place of a focused row the server no longer lists", () => {
    const list = tasks(50);
    const { rerender } = show(list);
    act(() => screen.getByRole("checkbox", { name: "Complete “Task 5”" }).focus());
    rerender({ tasks: list.filter((_, i) => i !== 4) });
    expect(screen.queryByRole("link", { name: "Task 5" })).toBeNull();
    expect(screen.getByRole("checkbox", { name: "Complete “Task 6”" })).toHaveFocus();
  });

  it("leaves focus alone when the person has moved it elsewhere", () => {
    const list = tasks(50);
    const { rerender } = show(list);
    act(() => screen.getByRole("checkbox", { name: "Complete “Task 5”" }).focus());
    const outside = document.createElement("button");
    document.body.append(outside);
    act(() => outside.focus());
    rerender({ tasks: list.filter((_, i) => i !== 4) });
    expect(outside).toHaveFocus();
    outside.remove();
  });

  it("asks for more as the rows near the end of those it has, and not before", () => {
    const first = tasks(1000);
    const { onNearEnd, rerender } = show(first, { complete: false });
    expect(onNearEnd).not.toHaveBeenCalled();
    scrollWindowTo(49 * 975);
    expect(onNearEnd).toHaveBeenCalled();
    // The next page arrives: every row already here stays where it was, and
    // the list grows below it.
    const box = screen.getByRole("checkbox", { name: "Complete “Task 990”" });
    act(() => box.focus());
    const before = box.closest("li")!.style.transform;
    rerender({ tasks: [...first, ...tasks(1000, 1000)], complete: false });
    expect(box).toHaveFocus();
    expect(box.closest("li")!.style.transform).toBe(before);
    expect(screen.getByRole("list", { name: "Results" }).style.height).toBe(`${49 * 2000}px`);
    expect(screen.getByRole("link", { name: "Task 1001" })).toHaveAttribute(
      "href",
      expect.stringMatching(/^\/task\//),
    );
  });

  it("asks for nothing more when every result is here", () => {
    const { onNearEnd } = show(tasks(40));
    scrollWindowTo(49 * 30);
    expect(onNearEnd).not.toHaveBeenCalled();
  });

  it("marks the keyboard's selection and what is being completed", () => {
    const list = tasks(10);
    show(list, { selectedId: list[2].id, completing: new Set([list[3].id]) });
    expect(screen.getByRole("link", { name: "Task 3" }).closest("li")).toHaveClass("bg-chip");
    expect(screen.getByRole("checkbox", { name: "Complete “Task 4”" })).toBeChecked();
  });

  it("renders titles that look like markup as text", () => {
    show([task({ title: "<img src=x onerror=alert(1)>" })]);
    expect(screen.getByRole("link", { name: "<img src=x onerror=alert(1)>" })).toBeInTheDocument();
    expect(document.querySelector("li img")).toBeNull();
  });

  for (const theme of ["light", "dark"] as const) {
    for (const layout of ["desktop", "phone"] as const) {
      it(`has no violations axe can find (${theme}, ${layout})`, async () => {
        setMedia({ dark: theme === "dark" });
        show(tasks(200), { complete: false }, layout);
        expect(
          (await axe.run(document.body, { rules: { "color-contrast": { enabled: false } } }))
            .violations,
        ).toEqual([]);
      });
    }
  }
});
