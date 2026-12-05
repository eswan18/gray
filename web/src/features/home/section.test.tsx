import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";

import type { HomeSection } from "@/api/types.gen";
import { Section, type SectionProps } from "@/features/home/section";
import { homeSection, task } from "@/test/fixtures";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";

const TODAY = "2026-12-03";

function show(section: HomeSection, layout: Layout = "desktop", props: Partial<SectionProps> = {}) {
  return renderWithProviders(
    <Section
      section={section}
      today={TODAY}
      layout={layout}
      selectedId={null}
      completing={new Set()}
      advanced={new Set()}
      onComplete={() => {}}
      openDays={new Set()}
      onToggleDay={() => {}}
      {...props}
    />,
    { layout },
  );
}

const region = (name: string) => screen.getByRole("region", { name });

describe("a section", () => {
  it("has its name as a heading, its count, its SQL exactly, and its rows in order", () => {
    const tasks = [
      task({ title: "Water plants", due_date: TODAY, display_due_date: TODAY }),
      task({ title: "Call the bank", due_date: TODAY, display_due_date: TODAY, due_time: "16:00" }),
    ];
    const section = homeSection({ key: "today", tasks });
    show(section);

    const today = region("Today");
    const heading = within(today).getByRole("heading", { level: 2, name: "Today" });
    expect(heading).toHaveClass("uppercase", "font-semibold", "text-small");
    expect(heading).not.toHaveClass("text-warn");
    // The count reads as "2 tasks"; the eye sees "2".
    expect(within(today).getByText("2 tasks")).toBeInTheDocument();

    // The rule, exactly as the server sent it, on one line, a button.
    const rule = within(today).getByRole("button", {
      name: `Show the SQL for Today: ${section.sql}`,
    });
    expect(rule.querySelector("code")!.textContent).toBe(section.sql);
    expect(rule.querySelector("code")).toHaveClass(
      "font-mono",
      "text-sql",
      "text-muted",
      "truncate",
    );

    const list = within(today).getByRole("list");
    const items = within(list).getAllByRole("listitem");
    expect(items.map((li) => within(li).getByRole("link").textContent)).toEqual([
      "Water plants",
      "Call the bank",
    ]);
  });

  it("says one task in the singular", () => {
    show(homeSection({ key: "ready", tasks: [task({ title: "Read a book" })] }));
    expect(within(region("Ready")).getByText("1 task")).toBeInTheDocument();
  });

  it("puts Overdue's heading in the warning colour", () => {
    show(
      homeSection({
        key: "overdue",
        tasks: [task({ due_date: "2026-11-27", display_due_date: "2026-11-27", is_overdue: true })],
      }),
    );
    expect(screen.getByRole("heading", { level: 2, name: "Overdue" })).toHaveClass("text-warn");
  });

  it("says so in one quiet line when Today or Ready is empty", () => {
    const today = show(homeSection({ key: "today" }));
    const t = region("Today");
    expect(within(t).getByText("Nothing due today.")).toHaveClass("text-muted");
    expect(within(t).getByText("0 tasks")).toBeInTheDocument();
    expect(within(t).queryByRole("list")).toBeNull();
    // The rule still shows: it is what the section is.
    expect(
      within(t).getByRole("button", { name: /^Show the SQL for Today: / }),
    ).toBeInTheDocument();
    today.unmount();

    show(homeSection({ key: "ready" }));
    expect(within(region("Ready")).getByText("Nothing ready.")).toHaveClass("text-muted");
  });

  it("is not there at all when it hides when empty and is empty", () => {
    const { container } = show(homeSection({ key: "overdue" }));
    expect(container).toBeEmptyDOMElement();
    expect(screen.queryByRole("heading", { name: "Overdue" })).toBeNull();
  });

  it.each([
    ["overdue", "Overdue"],
    ["today", "Today"],
    ["ready", "Ready"],
  ])("%s links to all of its tasks when it holds fewer than its count", (key, name) => {
    const tasks = Array.from({ length: 50 }, (_, i) => task({ title: `Task ${i + 1}` }));
    const section = homeSection({ key, tasks, count: 51 });
    show(section);
    const listed = region(name);
    expect(within(listed).getAllByRole("listitem")).toHaveLength(50);
    expect(within(listed).getByText("51 tasks")).toBeInTheDocument();
    const all = within(listed).getByRole("link", { name: "Show all 51" });
    expect(all).toHaveAttribute("href", "/search?where=" + encodeURIComponent(section.sql));
    // The clause survives the trip, its "<" and "=" too: the search screen
    // reads it back exactly.
    const where = new URL(all.getAttribute("href")!, "http://x").searchParams.get("where");
    expect(where).toBe(section.sql);
  });

  it("has no such link when it holds every task", () => {
    show(homeSection({ key: "ready", tasks: [task()], count: 1 }));
    expect(screen.queryByRole("link", { name: /Show all/ })).toBeNull();
  });

  it("lays out 100 rows as 100 list items", () => {
    const tasks = Array.from({ length: 100 }, (_, i) => task({ title: `Task ${i + 1}` }));
    show(homeSection({ key: "ready", tasks }));
    expect(within(region("Ready")).getAllByRole("listitem")).toHaveLength(100);
  });

  it("passes the selection, completing and advanced rows down to them", () => {
    const [a, b, c] = [task({ title: "A" }), task({ title: "B" }), task({ title: "C" })];
    show(homeSection({ key: "ready", tasks: [a, b, c] }), "desktop", {
      selectedId: a.id,
      completing: new Set([b.id]),
      advanced: new Set([c.id]),
    });
    expect(document.getElementById("row-" + a.id)).toHaveClass("bg-chip");
    expect(screen.getByRole("checkbox", { name: "Complete “B”" })).toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Complete “A”" })).not.toBeChecked();
    expect(document.getElementById("row-" + c.id)).toHaveClass("bg-chip");
  });

  it("uses the phone's sizes on a phone", () => {
    show(homeSection({ key: "today" }), "phone");
    const sql = region("Today").querySelector("code")!;
    expect(sql).toHaveClass("text-[11px]");
    expect(sql).not.toHaveClass("text-sql");
  });

  it("renders a hostile name and SQL as text", () => {
    show(
      homeSection({
        key: "ready",
        name: "<img src=x onerror=alert(1)>",
        sql: "title = '<script>alert(1)</script>'",
      }),
    );
    expect(document.querySelector("img, script")).toBeNull();
    expect(
      screen.getByRole("heading", { level: 2, name: "<img src=x onerror=alert(1)>" }),
    ).toBeInTheDocument();
    expect(document.querySelector("code")!.textContent).toBe("title = '<script>alert(1)</script>'");
  });
});

describe("a section's SQL", () => {
  const today = () =>
    homeSection({
      key: "today",
      tasks: [task({ title: "Water plants", due_date: TODAY, display_due_date: TODAY })],
    });
  const ruleButton = (name = "Today") =>
    screen.getByRole("button", { name: new RegExp(`^Show the SQL for ${name}: `) });

  it.each(["desktop", "phone"] as const)(
    "is one line, cut with an ellipsis, a button that says what it shows (%s)",
    (layout) => {
      const section = today();
      show(section, layout);
      const rule = ruleButton();
      // One line: the code does not wrap, and what does not fit is cut.
      expect(rule.querySelector("code")).toHaveClass("truncate", "block");
      expect(rule).toHaveAttribute("aria-haspopup", "dialog");
      expect(rule).toHaveAttribute("aria-expanded", "false");
      // The whole clause is its name, after what it does, even when cut.
      expect(rule).toHaveAccessibleName(`Show the SQL for Today: ${section.sql}`);
      if (layout === "phone") {
        // A 44 px target that keeps the line's height: an ::after over the
        // heading's line above it and the gap below it (24 + 15 + 6 px;
        // measured in a browser by webtest's TestPhone).
        expect(rule).toHaveClass("relative", "after:absolute", "after:-top-6", "after:-bottom-1.5");
      }
    },
  );

  it.each(["desktop", "phone"] as const)(
    "shows the section's name and its whole SQL, as text, and Escape closes it, focus back on the line (%s)",
    async (layout) => {
      const sql = "due_date = CURRENT_DATE AND title <> '<b>x</b>' AND completed_at IS NULL";
      const section = homeSection({ key: "today", sql });
      show(section, layout);
      const user = userEvent.setup();
      await user.click(ruleButton());
      const surface = await screen.findByRole("dialog", { name: "Today" });
      expect(ruleButton()).toHaveAttribute("aria-expanded", "true");
      const whole = within(surface).getByText(sql);
      expect(whole.tagName).toBe("PRE");
      expect(whole).toHaveClass("font-mono", "whitespace-pre-wrap", "select-text");
      // Text, never HTML.
      expect(surface.querySelector("b")).toBeNull();
      // Read only: nothing in it takes text.
      expect(within(surface).queryByRole("textbox")).toBeNull();
      expect(surface).toContainElement(document.activeElement as HTMLElement);
      await user.keyboard("{Escape}");
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      expect(ruleButton()).toHaveFocus();
    },
  );

  it("opens from the keyboard, and closes with its Close button", async () => {
    show(today());
    const user = userEvent.setup();
    ruleButton().focus();
    await user.keyboard("{Enter}");
    const surface = await screen.findByRole("dialog", { name: "Today" });
    await user.click(within(surface).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(ruleButton()).toHaveFocus();
  });

  it("selects the whole clause as it opens, ready to copy", async () => {
    const section = today();
    show(section);
    await userEvent.setup().click(ruleButton());
    await screen.findByRole("dialog", { name: "Today" });
    await waitFor(() => expect(window.getSelection()?.toString()).toBe(section.sql));
  });

  for (const theme of ["light", "dark"] as const) {
    for (const layout of ["desktop", "phone"] as const) {
      it(`has no violations axe can find, closed and open (${theme}, ${layout})`, async () => {
        setMedia({ dark: theme === "dark", phone: layout === "phone" });
        show(today(), layout);
        const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
        expect((await axe.run(document.body, options)).violations).toEqual([]);
        await userEvent.setup().click(ruleButton());
        await screen.findByRole("dialog", { name: "Today" });
        expect((await axe.run(document.body, options)).violations).toEqual([]);
      });
    }
  }
});

// On a project's screen each section is the Overview's rule within the
// project, which the screen states in words, never as SQL (phase 2 design
// 4 and 6.5).
describe("a section scoped to a project", () => {
  const WORK = { projectId: "0a0b0c0d-0000-4000-8000-000000000001", projectName: "Work" };

  it("shows its clause unchanged, and says in its popover that it is the project's alone", async () => {
    const user = userEvent.setup();
    const section = homeSection({ key: "ready", tasks: [task({ title: "Draft the plan" })] });
    show(section, "desktop", { scope: WORK });
    const rule = within(region("Ready")).getByRole("button", {
      name: `Show the SQL for Ready: ${section.sql}`,
    });
    expect(rule).toHaveTextContent(section.sql);
    await user.click(rule);
    const surface = await screen.findByRole("dialog", { name: "Ready" });
    expect(within(surface).getByText(section.sql)).toBeInTheDocument();
    const scope = within(surface).getByText(
      (_, el) => el?.tagName === "P" && el.textContent === "Only the tasks of the project “Work”.",
    );
    expect(scope.querySelector("bdi")).toHaveTextContent("Work");
  });

  it("links to all of its tasks narrowed to the project, by its id", () => {
    const tasks = Array.from({ length: 50 }, (_, i) => task({ title: `Task ${i + 1}` }));
    const section = homeSection({ key: "later", tasks, count: 51 });
    show(section, "desktop", { scope: WORK });
    const all = within(region("Later")).getByRole("link", { name: "Show all 51" });
    const params = new URL(all.getAttribute("href")!, "http://x").searchParams;
    expect(new URL(all.getAttribute("href")!, "http://x").pathname).toBe("/search");
    expect(params.get("where")).toBe(section.sql);
    expect(params.get("project")).toBe(WORK.projectId);
  });

  it("shows its rows' labels where the Overview's show their project", () => {
    const section = homeSection({
      key: "ready",
      tasks: [task({ title: "Draft the plan", project_name: "Work", labels: ["finance"] })],
    });
    show(section, "desktop", { scope: WORK });
    const row = within(region("Ready")).getByRole("listitem");
    expect(row).toHaveTextContent("#finance");
    expect(row).not.toHaveTextContent(/Work/);
  });

  it("scopes a Coming up day's rows and its Show all too", () => {
    const day = "2026-12-05";
    const tasks = [task({ title: "Dentist", due_date: day, display_due_date: day, labels: ["x"] })];
    const section = homeSection({
      key: "coming_up",
      tasks,
      count: 3,
      days: [{ date: day, count: 3 }],
    });
    show(section, "desktop", { scope: WORK, openDays: new Set([day]) });
    const list = region("Coming up");
    expect(within(list).getByRole("link", { name: "Dentist" }).closest("li")).toHaveTextContent(
      "#x",
    );
    const all = within(list).getByRole("link", { name: "Show all 3" });
    expect(new URL(all.getAttribute("href")!, "http://x").searchParams.get("project")).toBe(
      WORK.projectId,
    );
  });
});
