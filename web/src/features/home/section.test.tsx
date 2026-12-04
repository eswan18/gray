import { screen, within } from "@testing-library/react";

import type { HomeSection } from "@/api/types.gen";
import { Section, type SectionProps } from "@/features/home/section";
import { homeSection, task } from "@/test/fixtures";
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

    const code = today.querySelector("code")!;
    expect(code.textContent).toBe(section.sql);
    expect(code).toHaveClass("font-mono", "text-sql", "text-muted");
    expect(code.parentElement).toHaveTextContent(`Rule: ${section.sql}`);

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
    expect(t.querySelector("code")).not.toBeNull();
    today.unmount();

    show(homeSection({ key: "ready" }));
    expect(within(region("Ready")).getByText("Nothing ready.")).toHaveClass("text-muted");
  });

  it("is not there at all when it hides when empty and is empty", () => {
    const { container } = show(homeSection({ key: "overdue" }));
    expect(container).toBeEmptyDOMElement();
    expect(screen.queryByRole("heading", { name: "Overdue" })).toBeNull();
  });

  it("links to all of its tasks when it holds fewer than its count", () => {
    const tasks = Array.from({ length: 50 }, (_, i) => task({ title: `Task ${i + 1}` }));
    const section = homeSection({ key: "ready", tasks, count: 51 });
    show(section);
    const ready = region("Ready");
    expect(within(ready).getAllByRole("listitem")).toHaveLength(50);
    expect(within(ready).getByText("51 tasks")).toBeInTheDocument();
    const all = within(ready).getByRole("link", { name: "Show all 51" });
    expect(all).toHaveAttribute("href", "/search?where=" + encodeURIComponent(section.sql));
    // The clause survives the trip: the search screen reads it back exactly.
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
