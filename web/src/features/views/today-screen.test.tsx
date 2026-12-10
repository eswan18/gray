import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { useState } from "react";

import { messages } from "@/api/errors";
import { keys } from "@/api/keys";
import type { Home } from "@/api/types.gen";
import { todayCountWords } from "@/features/rail/rail-model";
import { TodayScreen } from "@/features/views/today-screen";
import { home, homeSection, task, user as makeUser } from "@/test/fixtures";
import { answers, deferred, gray, ok, type Reply } from "@/test/http";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";
import { Toaster } from "@/ui/toast";

// Today: the Overview's Overdue and Today sections,
// from the Overview's own data (no new request), under the heading
// "Today" and the count of both.

const TODAY = "2026-12-03";

const late = (title: string) =>
  task({ title, due_date: "2026-11-27", display_due_date: "2026-11-27", is_overdue: true });
const due = (title: string) => task({ title, due_date: TODAY, display_due_date: TODAY });

const full = (): Home =>
  home([
    homeSection({ key: "overdue", tasks: [late("Renew passport"), late("Pay the plumber")] }),
    homeSection({
      key: "today",
      tasks: [due("Water plants"), due("Call the bank"), due("Post the card")],
    }),
    homeSection({ key: "ready", tasks: [task({ title: "Read a book" })] }),
    homeSection({
      key: "coming_up",
      tasks: [task({ title: "Dentist", due_date: "2026-12-05", display_due_date: "2026-12-05" })],
    }),
  ]);

function show({ layout = "desktop", url = "/today" }: { layout?: Layout; url?: string } = {}) {
  answers("get", "/api/v1/me", ok(makeUser()));
  const user = userEvent.setup();
  const view = renderWithProviders(
    <>
      <main aria-label="Tasks">
        <TodayScreen />
      </main>
      <Toaster />
    </>,
    { layout, url },
  );
  return { user, ...view };
}

const h2s = () => screen.queryAllByRole("heading", { level: 2 }).map((h) => h.textContent);

describe("Today", () => {
  it("shows Overdue and Today from the Overview's data, and nothing else of it", async () => {
    const seen = answers("get", "/api/internal/home", ok(full()));
    show();
    expect(await screen.findByRole("region", { name: "Overdue" })).toBeInTheDocument();
    expect(h2s()).toEqual(["Overdue", "Today"]);
    const today = screen.getByRole("region", { name: "Today" });
    expect(within(today).getByRole("link", { name: "Water plants" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Read a book" })).toBeNull();
    expect(screen.queryByRole("region", { name: "Beyond" })).toBeNull();
    expect(screen.queryByRole("button", { name: /^Beyond/ })).toBeNull();
    expect(screen.queryByRole("region", { name: "Coming up" })).toBeNull();
    // Each section is the Overview's: its query on its heading's line.
    expect(
      within(today).getByRole("button", {
        name: "Show the query for Today: due_date = CURRENT_DATE AND completed_at IS NULL",
      }),
    ).toBeInTheDocument();
    // The screen's own heading has none: each section has its own.
    expect(
      within(screen.getByRole("heading", { level: 1 }).parentElement!).queryByRole("button"),
    ).toBeNull();
    expect(seen).toHaveLength(1);
    expect(seen[0].url.pathname).toBe("/api/internal/home");
  });

  it("is headed Today, the page's name, with the count of both sections, overdue said in words", async () => {
    answers("get", "/api/internal/home", ok(full()));
    show();
    const h1 = await screen.findByRole("heading", { level: 1, name: "Today" });
    expect(h1).toBeVisible();
    await waitFor(() => expect(document.title).toBe("Today · Gray"));
    // The count in the slab's line under the heading: the eye sees its
    // words, and a screen reader hears them as the rail says them.
    const count = h1.closest("[data-slab]")!.querySelector<HTMLElement>("[data-slab-line]")!;
    expect(within(count).getByText("5 to do today, 2 late")).toHaveAttribute("aria-hidden", "true");
    expect(within(count).getByText("5 tasks, 2 overdue")).toHaveClass("sr-only");
  });

  it("writes its count as the rail does, past a thousand too", async () => {
    answers(
      "get",
      "/api/internal/home",
      ok(
        home([
          homeSection({ key: "overdue", tasks: [late("Renew passport")], count: 1001 }),
          homeSection({ key: "today", tasks: [due("Water plants")], count: 199 }),
        ]),
      ),
    );
    show();
    const h1 = await screen.findByRole("heading", { level: 1, name: "Today" });
    // The heading is there at once; its count comes under it with the Overview's data.
    const line = () => h1.closest("[data-slab]")!.querySelector<HTMLElement>("[data-slab-line]");
    await waitFor(() => expect(line()).not.toBeNull());
    const count = line()!;
    expect(within(count).getByText("1,200 to do today, 1,001 late")).toHaveAttribute(
      "aria-hidden",
      "true",
    );
    expect(within(count).getByText(todayCountWords(1200, 1001))).toBeInTheDocument();
    expect(todayCountWords(1200, 1001)).toBe("1,200 tasks, 1,001 overdue");
  });

  it("counts without overdue words when nothing is overdue, and hides Overdue", async () => {
    answers(
      "get",
      "/api/internal/home",
      ok(home([homeSection({ key: "today", tasks: [due("Water plants")] })])),
    );
    show();
    const h1 = await screen.findByRole("heading", { level: 1, name: "Today" });
    await screen.findByRole("region", { name: "Today" });
    expect(h2s()).toEqual(["Today"]);
    expect(within(h1.nextElementSibling as HTMLElement).getByText("1 task")).toBeInTheDocument();
  });

  it("says only “Nothing due today.” under quick add when both are empty", async () => {
    answers(
      "get",
      "/api/internal/home",
      ok(home([homeSection({ key: "ready", tasks: [task({ title: "Read a book" })] })])),
    );
    show();
    const line = await screen.findByText("Nothing due today.");
    expect(screen.queryByRole("region", { name: "Today" })).toBeNull();
    expect(screen.queryByRole("region", { name: "Overdue" })).toBeNull();
    expect(h2s()).toEqual([]);
    const field = await screen.findByRole("textbox", { name: "Add a task" });
    expect(field.compareDocumentPosition(line) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const h1 = screen.getByRole("heading", { level: 1, name: "Today" });
    expect(within(h1.nextElementSibling as HTMLElement).getByText("0 tasks")).toBeInTheDocument();
  });

  it("puts quick add after the heading and before the sections", async () => {
    answers("get", "/api/internal/home", ok(full()));
    show();
    const field = await screen.findByRole("textbox", { name: "Add a task" });
    // Today's quick add dates a task today (quick-add-screen.test.tsx).
    expect(field).toHaveAttribute("placeholder", "Add a task for today");
    const h1 = screen.getByRole("heading", { level: 1, name: "Today" });
    const first = await screen.findByRole("heading", { level: 2, name: "Overdue" });
    expect(h1.compareDocumentPosition(field) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(field.compareDocumentPosition(first) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("shows the placeholder bars while the Overview's data is first read", async () => {
    const answer = deferred<Home>();
    answers("get", "/api/internal/home", async () => Response.json(await answer.promise));
    show();
    expect(screen.getByTestId("home-loading")).toHaveAttribute("aria-busy", "true");
    expect(screen.getByRole("heading", { level: 1, name: "Today" })).toBeInTheDocument();
    answer.resolve(full());
    await screen.findByRole("region", { name: "Overdue" });
    expect(screen.queryByTestId("home-loading")).toBeNull();
  });

  it("says what went wrong, and asks again when told to", async () => {
    const seen = answers(
      "get",
      "/api/internal/home",
      gray(500, "DATABASE_ERROR", "never shown"),
      ok(full()),
    );
    const { user } = show();
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(messages.server);
    await user.click(within(alert).getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("region", { name: "Overdue" })).toBeInTheDocument();
    expect(seen).toHaveLength(2);
  });

  it.each([
    ["/task/0123abcd", 0],
    ["/today", 1],
  ])(
    "at %s, reads a stale copy of the Overview's data again as it mounts %i times: never behind an open task",
    async (url, reads) => {
      const seen = answers("get", "/api/internal/home", ok(full()));
      answers("get", "/api/v1/me", ok(makeUser()));
      const user = userEvent.setup();
      const { queryClient } = renderWithProviders(
        <main aria-label="Tasks">
          <Later />
        </main>,
        { url },
      );
      // A stale copy, as the list a task was opened from has.
      queryClient.setQueryData(keys.home, full(), { updatedAt: Date.now() - 60_000 });
      await user.click(screen.getByRole("button", { name: "Show" }));
      await screen.findByRole("region", { name: "Overdue" });
      await act(() => new Promise((r) => setTimeout(r, 30)));
      expect(seen).toHaveLength(reads);
    },
  );
});

/** Today, mounted only once Show is pressed: after a test has filled the cache. */
function Later() {
  const [shown, setShown] = useState(false);
  return shown ? (
    <TodayScreen />
  ) : (
    <button type="button" onClick={() => setShown(true)}>
      Show
    </button>
  );
}

describe("accessibility", () => {
  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
  const states: Array<[string, Reply]> = [
    ["empty", ok(home())],
    ["failed", gray(500, "DATABASE_ERROR", "no")],
    ["full", ok(full())],
  ];
  for (const theme of ["light", "dark"] as const) {
    for (const layout of ["desktop", "phone"] as const) {
      for (const [state, reply] of states) {
        it(`has no violations axe can find (${state}, ${theme}, ${layout})`, async () => {
          setMedia({ dark: theme === "dark" });
          answers("get", "/api/internal/home", reply);
          show({ layout });
          if (state === "empty") await screen.findByText("Nothing due today.");
          if (state === "failed") await screen.findByRole("alert");
          if (state === "full") await screen.findByRole("region", { name: "Overdue" });
          expect((await axe.run(document.body, options)).violations).toEqual([]);
        });
      }
    }
  }
});
