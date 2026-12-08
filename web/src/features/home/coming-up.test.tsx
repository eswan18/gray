import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";

import type { HomeSection, Task } from "@/api/types.gen";
import { ComingUp } from "@/features/home/coming-up";
import type { SectionScope } from "@/features/home/section";
import { sectionRowIds } from "@/features/home/sections";
import { homeSection, task } from "@/test/fixtures";
import { renderWithProviders, type Layout } from "@/test/render";

const TODAY = "2026-12-03";

const due = (date: string, title: string, overrides: Partial<Task> = {}) =>
  task({ title, due_date: date, display_due_date: date, ...overrides });

/**
 * Coming up with its open days held as a screen holds them, and, when
 * beyond is given, Beyond's open state too; narrowed to a project by scope.
 */
function Harness({
  section,
  layout,
  beyond,
  scope,
}: {
  section: HomeSection;
  layout: Layout;
  beyond?: HomeSection;
  scope?: SectionScope;
}) {
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const [beyondOpen, setBeyondOpen] = useState(false);
  return (
    <ComingUp
      beyond={
        beyond
          ? { section: beyond, open: beyondOpen, onToggle: () => setBeyondOpen((o) => !o) }
          : undefined
      }
      section={section}
      scope={scope}
      today={TODAY}
      layout={layout}
      selectedId={null}
      completing={new Set()}
      advanced={new Set()}
      onComplete={() => {}}
      openDays={open}
      onToggleDay={(date) =>
        setOpen((prev) => {
          const next = new Set(prev);
          if (!next.delete(date)) next.add(date);
          return next;
        })
      }
    />
  );
}

function show(
  section: HomeSection,
  layout: Layout = "desktop",
  beyond?: HomeSection,
  scope?: SectionScope,
) {
  const user = userEvent.setup();
  const view = renderWithProviders(
    <Harness section={section} layout={layout} beyond={beyond} scope={scope} />,
    { layout },
  );
  return { user, ...view };
}

const threeDays = () =>
  homeSection({
    key: "coming_up",
    tasks: [
      due("2026-12-04", "Buy stamps"),
      due("2026-12-04", "Post the card", { due_time: "11:00" }),
      due("2026-12-05", "Haircut"),
      due("2026-12-08", "Dentist"),
      due("2026-12-08", "Return the books"),
      due("2026-12-08", "Renew the car tax"),
    ],
  });

const day = (name: RegExp | string) => screen.getByRole("button", { name });

describe("Coming up", () => {
  it("shows each day collapsed, with the count from days, and no rows", () => {
    show(threeDays());
    const buttons = screen.getAllByRole("button");
    // The words shown, apart, so the name holds them (WCAG 2.5.3).
    expect(buttons.map((b) => b.textContent)).toEqual([
      "Fri 4 Dec 2 tasks",
      "Sat 5 Dec 1 task",
      "Tue 8 Dec 3 tasks",
    ]);
    expect(buttons.map((b) => b.getAttribute("aria-label"))).toEqual([
      "Fri 4 Dec, 2 tasks",
      "Sat 5 Dec, 1 task",
      "Tue 8 Dec, 3 tasks",
    ]);
    for (const b of buttons) expect(b).toHaveAttribute("aria-expanded", "false");
    // A list of the days, each holding none of its rows yet.
    expect(screen.getByRole("list", { name: "Coming up, by day" })).toBeInTheDocument();
    expect(screen.getAllByRole("listitem")).toHaveLength(3);
    expect(screen.queryByRole("link")).toBeNull();
    expect(screen.queryByRole("checkbox")).toBeNull();
  });

  it("names each day's button starting with the day as the app writes it", () => {
    show(threeDays());
    // The end-to-end suite finds a day by the start of its name.
    expect(day(/^Fri 4 Dec\b/)).toHaveAccessibleName("Fri 4 Dec, 2 tasks");
    expect(day(/^Sat 5 Dec\b/)).toHaveAccessibleName("Sat 5 Dec, 1 task");
  });

  it("makes each day a heading under the section's, holding its button", () => {
    show(threeDays());
    const headings = screen.getAllByRole("heading", { level: 3 });
    expect(headings.map((h) => within(h).getByRole("button").getAttribute("aria-label"))).toEqual([
      "Fri 4 Dec, 2 tasks",
      "Sat 5 Dec, 1 task",
      "Tue 8 Dec, 3 tasks",
    ]);
    expect(within(headings[0]).getByRole("button")).toBe(day(/^Fri 4 Dec/));
  });

  it("opens a day to show its rows only, and closes it again", async () => {
    const { user } = show(threeDays());
    const fri = day(/^Fri 4 Dec/);
    await user.click(fri);
    expect(fri).toHaveAttribute("aria-expanded", "true");
    const list = document.getElementById(fri.getAttribute("aria-controls")!)!;
    expect(list).toBeVisible();
    expect(
      within(list)
        .getAllByRole("link")
        .map((a) => a.textContent),
    ).toEqual(["Buy stamps", "Post the card"]);
    // Only that day's.
    expect(screen.getAllByRole("link")).toHaveLength(2);
    expect(day(/^Sat 5 Dec/)).toHaveAttribute("aria-expanded", "false");

    await user.click(fri);
    expect(fri).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("link")).toBeNull();
  });

  it.each(["desktop", "phone"] as const)(
    "does not repeat the day's date in its rows: a time, or nothing (%s)",
    async (layout) => {
      const { user } = show(threeDays(), layout);
      await user.click(day(/^Fri 4 Dec/));
      const row = (title: string) => screen.getByRole("link", { name: title }).closest("li")!;
      // "Post the card" is due at 11:00 that day; "Buy stamps" has no time.
      expect(row("Post the card").querySelector("time")).toHaveTextContent(/^11:00$/);
      expect(row("Post the card").querySelector("time")).toHaveAttribute("dateTime", "2026-12-04");
      expect(row("Buy stamps").querySelector("time")).toBeNull();
      expect(row("Buy stamps")).not.toHaveTextContent("Fri 4 Dec");
      expect(row("Post the card")).not.toHaveTextContent("Fri 4 Dec");
    },
  );

  it("keeps each day's list in the page, hidden and empty, while it is closed", () => {
    show(threeDays());
    for (const b of screen.getAllByRole("button")) {
      const list = document.getElementById(b.getAttribute("aria-controls")!);
      expect(list).not.toBeNull();
      expect(list).not.toBeVisible();
      expect(list).toBeEmptyDOMElement();
    }
  });

  it("opens with the keyboard", async () => {
    const { user } = show(threeDays());
    day(/^Tue 8 Dec/).focus();
    await user.keyboard("{Enter}");
    expect(day(/^Tue 8 Dec/)).toHaveAttribute("aria-expanded", "true");
    expect(screen.getAllByRole("link")).toHaveLength(3);
    await user.keyboard(" ");
    expect(day(/^Tue 8 Dec/)).toHaveAttribute("aria-expanded", "false");
  });

  it("counts a day from days, not from the tasks the answer holds", async () => {
    // 60 tasks on the 4th, of which the section's 50 are all the answer has;
    // 7 more on the 5th, none of them sent.
    const tasks = Array.from({ length: 50 }, (_, i) => due("2026-12-04", `Task ${i + 1}`));
    const section = homeSection({
      key: "coming_up",
      tasks,
      count: 67,
      days: [
        { date: "2026-12-04", count: 60 },
        { date: "2026-12-05", count: 7 },
      ],
    });
    const { user } = show(section);
    expect(day(/^Fri 4 Dec/)).toHaveTextContent("60 tasks");
    expect(day(/^Sat 5 Dec/)).toHaveTextContent("7 tasks");
    expect(screen.queryByRole("link", { name: /Show all/ })).toBeNull();

    await user.click(day(/^Fri 4 Dec/));
    expect(screen.getAllByRole("checkbox")).toHaveLength(50);
    const all = screen.getByRole("link", { name: "Show all 67" });
    expect(all).toHaveAttribute("href", "/search?where=" + encodeURIComponent(section.sql));

    // A day the answer holds none of still opens, to say there are more.
    await user.click(day(/^Fri 4 Dec/));
    await user.click(day(/^Sat 5 Dec/));
    expect(screen.queryAllByRole("checkbox")).toEqual([]);
    expect(screen.getByRole("link", { name: "Show all 67" })).toBeInTheDocument();
  });

  it("has no Show all under a day whose tasks are all there", async () => {
    const { user } = show(threeDays());
    await user.click(day(/^Tue 8 Dec/));
    expect(screen.queryByRole("link", { name: /Show all/ })).toBeNull();
  });

  it("gives a phone's day rows a 52 px height", () => {
    show(threeDays(), "phone");
    expect(day(/^Fri 4 Dec/)).toHaveClass("min-h-[52px]");
  });

  it("gives a desktop's day rows a 38 px height and a 12 px chevron that turns when open", async () => {
    const { user } = show(threeDays());
    const fri = day(/^Fri 4 Dec/);
    expect(fri).toHaveClass("min-h-[38px]");
    const chevron = fri.querySelector("svg")!;
    expect(chevron).toHaveAttribute("aria-hidden", "true");
    expect(chevron).toHaveAttribute("width", "12");
    expect(chevron).not.toHaveClass("rotate-90");
    await user.click(fri);
    expect(fri.querySelector("svg")).toHaveClass("rotate-90");
  });
});

describe("Beyond, at the end of Coming up", () => {
  const someday = () =>
    homeSection({
      key: "ready",
      tasks: [
        task({ title: "Read a book" }),
        task({ title: "Paint the fence" }),
        due("2026-12-20", "Book the flights"),
      ],
    });
  const beyondButton = () => screen.getByRole("button", { name: /^Beyond\b/ });

  it("is one more toggle after the days, closed, saying its name and its count, then its query", () => {
    const beyond = someday();
    show(threeDays(), "desktop", beyond);
    const buttons = screen.getAllByRole("button");
    expect(buttons.map((b) => b.getAttribute("aria-label"))).toEqual([
      "Fri 4 Dec, 2 tasks",
      "Sat 5 Dec, 1 task",
      "Tue 8 Dec, 3 tasks",
      "Beyond, 3 tasks",
      `Show the query for Beyond: ${beyond.sql}`,
    ]);
    expect(beyondButton()).toHaveTextContent(/^Beyond 3 tasks$/);
    expect(beyondButton()).toHaveAttribute("aria-expanded", "false");
    // A heading under the section's, as each day is, but not a day.
    expect(beyondButton().closest("h3")).not.toBeNull();
    expect(
      within(screen.getByRole("list", { name: "Coming up, by day" })).queryByRole("button", {
        name: /^Beyond/,
      }),
    ).toBeNull();
    // Closed: no rows; its query is there all the same, its count standing
    // by that clause whether the rows show or not.
    expect(screen.queryByRole("link")).toBeNull();
    const query = screen.getByRole("button", { name: /^Show the query for Beyond: / });
    // The toggle's sibling, never inside it (a button in a button), right
    // after its words on the toggle's row.
    expect(beyondButton()).not.toContainElement(query);
    expect(query.previousElementSibling).toBe(beyondButton().closest("h3"));
    const panel = document.getElementById(beyondButton().getAttribute("aria-controls")!);
    expect(panel).not.toBeVisible();
    expect(panel).toBeEmptyDOMElement();
  });

  it("opens to show its rows, and closes again, its query staying on its row", async () => {
    const beyond = someday();
    const { user } = show(threeDays(), "desktop", beyond);
    await user.click(beyondButton());
    expect(beyondButton()).toHaveAttribute("aria-expanded", "true");
    const panel = document.getElementById(beyondButton().getAttribute("aria-controls")!)!;
    expect(panel).toBeVisible();
    // No line of SQL under the toggle: the query stays behind its icon.
    expect(panel.querySelector("code")).toBeNull();
    expect(within(panel).queryByRole("button", { name: /^Show the query/ })).toBeNull();
    expect(
      screen.getByRole("button", { name: `Show the query for Beyond: ${beyond.sql}` }),
    ).toBeInTheDocument();
    expect(
      within(panel)
        .getAllByRole("link")
        .map((a) => a.textContent),
    ).toEqual(["Read a book", "Paint the fence", "Book the flights"]);
    // A row beyond the week says its date: no day's heading says it.
    const flights = screen.getByRole("link", { name: "Book the flights" }).closest("li")!;
    expect(flights.querySelector("time")).toHaveTextContent("Sun 20 Dec");
    // The days stay as they were.
    expect(screen.getByRole("button", { name: /^Fri 4 Dec/ })).toHaveAttribute(
      "aria-expanded",
      "false",
    );

    await user.click(beyondButton());
    expect(screen.queryByRole("link")).toBeNull();
  });

  it("opens its query's popover, named Beyond, closed or open, and leaves Beyond as it was", async () => {
    const beyond = someday();
    const { user } = show(threeDays(), "desktop", beyond);
    const query = () => screen.getByRole("button", { name: /^Show the query for Beyond: / });
    await user.click(query());
    const popover = await screen.findByRole("dialog", { name: "Beyond" });
    expect(within(popover).getByText("Query")).toBeInTheDocument();
    expect(within(popover).getByText(beyond.sql)).toBeInTheDocument();
    // Pressing the icon is not pressing the toggle under it.
    expect(beyondButton()).toHaveAttribute("aria-expanded", "false");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(query()).toHaveFocus();

    await user.click(beyondButton());
    await user.click(query());
    await screen.findByRole("dialog", { name: "Beyond" });
    expect(beyondButton()).toHaveAttribute("aria-expanded", "true");
  });

  it("opens with the keyboard", async () => {
    const { user } = show(threeDays(), "desktop", someday());
    beyondButton().focus();
    await user.keyboard("{Enter}");
    expect(screen.getAllByRole("link")).toHaveLength(3);
    await user.keyboard(" ");
    expect(screen.queryByRole("link")).toBeNull();
  });

  it("links to all of its tasks when it holds fewer than its count", async () => {
    const tasks = Array.from({ length: 50 }, (_, i) => task({ title: `Task ${i + 1}` }));
    const beyond = homeSection({ key: "ready", tasks, count: 51 });
    const { user } = show(threeDays(), "desktop", beyond);
    expect(beyondButton()).toHaveAccessibleName("Beyond, 51 tasks");
    expect(screen.queryByRole("link", { name: /Show all/ })).toBeNull();
    await user.click(beyondButton());
    expect(screen.getAllByRole("checkbox")).toHaveLength(50);
    expect(screen.getByRole("link", { name: "Show all 51" })).toHaveAttribute(
      "href",
      "/search?where=" + encodeURIComponent(beyond.sql),
    );
  });

  it("is not there when it is empty", () => {
    show(threeDays(), "desktop", homeSection({ key: "ready" }));
    expect(screen.queryByRole("button", { name: /^Beyond/ })).toBeNull();
  });

  it("follows a line saying the week is empty, when no day has a task", () => {
    show(homeSection({ key: "coming_up" }), "desktop", someday());
    const line = screen.getByText("Nothing due in the next seven days.");
    expect(line).toHaveClass("text-muted");
    expect(
      line.compareDocumentPosition(beyondButton()) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(screen.queryByRole("list", { name: "Coming up, by day" })).toBeNull();
  });

  it("leaves the line alone when nothing is beyond the week either", () => {
    show(homeSection({ key: "coming_up" }), "desktop", homeSection({ key: "ready" }));
    expect(screen.getByText("Nothing due in the next seven days.")).toBeInTheDocument();
    expect(screen.queryAllByRole("button")).toEqual([]);
  });

  it("says the week is empty with no Beyond given at all", () => {
    show(homeSection({ key: "coming_up" }));
    expect(screen.getByText("Nothing due in the next seven days.")).toBeInTheDocument();
    expect(screen.queryAllByRole("button")).toEqual([]);
  });

  it("is named as the server names it", () => {
    show(threeDays(), "desktop", homeSection({ key: "ready", name: "Elsewhere", tasks: [task()] }));
    expect(screen.getByRole("button", { name: "Elsewhere, 1 task" })).toHaveTextContent(
      /^Elsewhere 1 task$/,
    );
    expect(
      screen.getByRole("button", { name: /^Show the query for Elsewhere: / }),
    ).toBeInTheDocument();
  });

  it("on a project's screen: its popover says it is the project's alone, its rows show their labels, its Show all keeps the project", async () => {
    const WORK = { projectId: "0a0b0c0d-0000-4000-8000-000000000001", projectName: "Work" };
    const tasks = Array.from({ length: 50 }, (_, i) =>
      task({ title: `Task ${i + 1}`, project_name: "Work", labels: ["finance"] }),
    );
    const beyond = homeSection({ key: "ready", tasks, count: 51 });
    const { user } = show(threeDays(), "desktop", beyond, WORK);
    await user.click(beyondButton());
    const row = screen.getByRole("link", { name: "Task 1" }).closest("li")!;
    expect(row).toHaveTextContent("#finance");
    expect(row).not.toHaveTextContent(/Work/);
    const all = new URL(
      screen.getByRole("link", { name: "Show all 51" }).getAttribute("href")!,
      "http://x",
    );
    expect(all.searchParams.get("where")).toBe(beyond.sql);
    expect(all.searchParams.get("project")).toBe(WORK.projectId);
    await user.click(screen.getByRole("button", { name: /^Show the query for Beyond: / }));
    const popover = await screen.findByRole("dialog", { name: "Beyond" });
    expect(popover).toHaveTextContent("Only the tasks of the project “Work”.");
  });

  it.each([
    ["desktop", "min-h-[38px]", "after:size-6"],
    ["phone", "min-h-[52px]", "after:size-11"],
  ] as const)(
    "gives Beyond a day's toggle, its target the row's width, and its query a target of its own above it (%s)",
    (layout, height, target) => {
      show(threeDays(), layout, someday());
      expect(beyondButton()).toHaveClass(height);
      // The toggle is as wide as its words; its ::after spans the row, as a
      // day's whole row is its toggle.
      expect(beyondButton()).toHaveClass("after:absolute", "after:inset-0");
      expect(beyondButton()).not.toHaveClass("relative");
      expect(beyondButton().closest("h3")!.parentElement).toHaveClass("relative");
      // The query's icon lies above that target, with its own, centred on it.
      const query = screen.getByRole("button", { name: /^Show the query for Beyond: / });
      expect(query).toHaveClass("relative", "z-[1]", target);
      // In the size of the count it follows, "3 tasks".
      expect(query).toHaveClass("text-meta");
    },
  );
});

describe("the keyboard's order over Coming up and Beyond", () => {
  const soon = due("2026-12-04", "Buy stamps");
  const later = task({ title: "Read a book" });
  const sections = [homeSection({ key: "coming_up", tasks: [soon] })];
  const beyond = homeSection({ key: "ready", tasks: [later] });

  it("reads Beyond's rows after the open days', and only while it is open", () => {
    const open = new Set(["2026-12-04"]);
    expect(sectionRowIds(sections, open, { section: beyond, open: false })).toEqual([soon.id]);
    expect(sectionRowIds(sections, open, { section: beyond, open: true })).toEqual([
      soon.id,
      later.id,
    ]);
    expect(sectionRowIds(sections, new Set(), { section: beyond, open: true })).toEqual([later.id]);
  });
});
