import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";

import { messages } from "@/api/errors";
import type { Home, Task } from "@/api/types.gen";
import { upcomingCountWords } from "@/features/rail/rail-model";
import { UpcomingScreen } from "@/features/views/upcoming-screen";
import { home, homeSection, task, user as makeUser } from "@/test/fixtures";
import { answers, deferred, gray, ok, type Reply } from "@/test/http";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";
import { Toaster } from "@/ui/toast";

// Upcoming: Coming up, open, from the Overview's
// data: each day of the next seven that has tasks a level-two heading,
// then its rows.

const CLAUSE = "due_date BETWEEN CURRENT_DATE + 1 AND CURRENT_DATE + 7 AND completed_at IS NULL";

const due = (date: string, title: string, overrides: Partial<Task> = {}) =>
  task({ title, due_date: date, display_due_date: date, ...overrides });

const week = (): Home =>
  home([
    homeSection({ key: "today", tasks: [due("2026-12-03", "Water plants")] }),
    homeSection({
      key: "coming_up",
      tasks: [
        due("2026-12-05", "Haircut", { due_time: "10:30" }),
        due("2026-12-05", "Buy stamps"),
        due("2026-12-08", "Dentist"),
      ],
    }),
  ]);

function show(layout: Layout = "desktop") {
  answers("get", "/api/v1/me", ok(makeUser()));
  const user = userEvent.setup();
  const view = renderWithProviders(
    <>
      <main aria-label="Tasks">
        <UpcomingScreen />
      </main>
      <Toaster />
    </>,
    { layout, url: "/upcoming" },
  );
  return { user, ...view };
}

describe("Upcoming", () => {
  it("is headed Upcoming, the page's name, with Coming up's count and its query's icon after it", async () => {
    const seen = answers("get", "/api/internal/home", ok(week()));
    const { user } = show();
    const h1 = await screen.findByRole("heading", { level: 1, name: "Upcoming" });
    await waitFor(() => expect(document.title).toBe("Upcoming · Gray"));
    // The count in the slab's line under the heading, shown and said.
    const count = h1.closest("[data-slab]")!.querySelector<HTMLElement>("[data-slab-line]")!;
    const [shown, said] = within(count).getAllByText("3 tasks");
    expect(shown).toHaveAttribute("aria-hidden", "true");
    expect(said).toHaveClass("sr-only");
    const query = await screen.findByRole("button", {
      name: `Show the query for Upcoming: ${CLAUSE}`,
    });
    // Kept with the count, after it, in the count's own size.
    expect(shown.parentElement!.nextElementSibling).toBe(query);
    expect(query).not.toHaveClass("text-small");
    expect(query.querySelector("svg")).toHaveClass("size-[0.95em]");
    // No line of SQL on the page.
    expect(screen.queryByText(CLAUSE)).toBeNull();
    await user.click(query);
    const surface = await screen.findByRole("dialog", { name: "Upcoming" });
    expect(surface).toHaveTextContent(`Query${CLAUSE}`);
    expect(seen).toHaveLength(1);
  });

  it("heads each day with its date and its count, its rows under it, open", async () => {
    answers("get", "/api/internal/home", ok(week()));
    show();
    const days = await screen.findAllByRole("heading", { level: 2 });
    expect(days.map((d) => d.textContent)).toEqual(["Sat 5 Dec · 2 tasks", "Tue 8 Dec · 1 task"]);
    // No disclosure: the days are what the screen is for.
    expect(screen.queryByRole("button", { name: /^Sat 5 Dec/ })).toBeNull();
    const sat = screen.getByRole("region", { name: "Sat 5 Dec · 2 tasks" });
    const rows = within(within(sat).getByRole("list")).getAllByRole("listitem");
    expect(rows.map((r) => within(r).getByRole("link").textContent)).toEqual([
      "Haircut",
      "Buy stamps",
    ]);
    // Within its day, a row says its time, or nothing.
    expect(within(rows[0]).getByText("10:30")).toBeInTheDocument();
    expect(rows[1].querySelector("time")).toBeNull();
    expect(screen.queryByRole("link", { name: "Water plants" })).toBeNull();
  });

  it("shows a day's whole count with the rows it has, and ends in Show all when the count passes them", async () => {
    const shown = Array.from({ length: 50 }, (_, i) => due("2026-12-04", `Task ${i + 1}`));
    answers(
      "get",
      "/api/internal/home",
      ok(
        home([
          homeSection({
            key: "coming_up",
            tasks: shown,
            count: 53,
            days: [
              { date: "2026-12-04", count: 50 },
              { date: "2026-12-09", count: 3 },
            ],
          }),
        ]),
      ),
    );
    show();
    const wed = await screen.findByRole("region", { name: "Wed 9 Dec · 3 tasks" });
    expect(within(wed).queryByRole("listitem")).toBeNull();
    const all = screen.getByRole("link", { name: "Show all 53" });
    expect(all).toHaveAttribute("href", "/search?where=" + encodeURIComponent(CLAUSE));
    expect(wed.compareDocumentPosition(all) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("writes its count as the rail does, past a thousand too", async () => {
    answers(
      "get",
      "/api/internal/home",
      ok(
        home([
          homeSection({ key: "coming_up", tasks: [due("2026-12-05", "Haircut")], count: 1200 }),
        ]),
      ),
    );
    show();
    const h1 = await screen.findByRole("heading", { level: 1, name: "Upcoming" });
    // The heading is there at once; its count comes under it with the Overview's data.
    const line = () => h1.closest("[data-slab]")!.querySelector<HTMLElement>("[data-slab-line]");
    await waitFor(() => expect(line()).not.toBeNull());
    expect(within(line()!).getAllByText(upcomingCountWords(1200))).toHaveLength(2);
    expect(upcomingCountWords(1200)).toBe("1,200 tasks");
  });

  it("has no Show all when every task is shown", async () => {
    answers("get", "/api/internal/home", ok(week()));
    show();
    await screen.findByRole("region", { name: "Sat 5 Dec · 2 tasks" });
    expect(screen.queryByRole("link", { name: /^Show all/ })).toBeNull();
  });

  it("says “Nothing due in the next seven days.” when Coming up is empty", async () => {
    answers("get", "/api/internal/home", ok(home()));
    show();
    expect(await screen.findByText("Nothing due in the next seven days.")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 2 })).toBeNull();
  });

  it("puts quick add after the heading and its query, and before the days", async () => {
    answers("get", "/api/internal/home", ok(week()));
    show();
    const field = await screen.findByRole("textbox", { name: "Add a task" });
    const query = await screen.findByRole("button", { name: /^Show the query for Upcoming/ });
    const first = screen.getAllByRole("heading", { level: 2 })[0];
    expect(query.compareDocumentPosition(field) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(field.compareDocumentPosition(first) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("shows the placeholder bars while first read, and what went wrong when it fails", async () => {
    const answer = deferred<Reply>();
    answers("get", "/api/internal/home", async () => (await answer.promise)(), ok(week()));
    const { user } = show();
    expect(screen.getByTestId("home-loading")).toBeInTheDocument();
    answer.resolve(gray(500, "DATABASE_ERROR", "never shown"));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(messages.server);
    await user.click(within(alert).getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("region", { name: "Sat 5 Dec · 2 tasks" })).toBeInTheDocument();
  });

  it("lays its rows out for a phone on a phone", async () => {
    answers("get", "/api/internal/home", ok(week()));
    show("phone");
    expect(await screen.findByRole("checkbox", { name: "Complete “Haircut”" })).toHaveClass(
      "size-11",
    );
  });
});

describe("accessibility", () => {
  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
  const states: Array<[string, Reply]> = [
    ["empty", ok(home())],
    ["full", ok(week())],
  ];
  for (const theme of ["light", "dark"] as const) {
    for (const layout of ["desktop", "phone"] as const) {
      for (const [state, reply] of states) {
        it(`has no violations axe can find (${state}, ${theme}, ${layout})`, async () => {
          setMedia({ dark: theme === "dark" });
          answers("get", "/api/internal/home", reply);
          show(layout);
          if (state === "empty") await screen.findByText("Nothing due in the next seven days.");
          else await screen.findByRole("region", { name: "Sat 5 Dec · 2 tasks" });
          expect((await axe.run(document.body, options)).violations).toEqual([]);
        });
      }
    }
  }
});
