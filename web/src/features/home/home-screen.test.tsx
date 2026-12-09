import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type axe from "axe-core";
import { HttpResponse } from "msw";

import { messages } from "@/api/errors";
import type { Home, Task } from "@/api/types.gen";
import { HomeScreen } from "@/features/home/home-screen";
import { runAxe } from "@/test/axe";
import { home, homeSection, task, user as makeUser } from "@/test/fixtures";
import { answers, deferred, gray, noAnswer, ok, spyOnSends, until, type Reply } from "@/test/http";
import { setMedia } from "@/test/media";
import { renderApp, renderWithProviders, type Layout } from "@/test/render";
import { Toaster } from "@/ui/toast";

const TODAY = "2026-12-03";
const HELP =
  "Nothing yet. Add a task above: tasks due this week appear under Today and Coming up, the rest under Beyond, at the end.";
const PHONE_HELP =
  "Nothing yet. Add one with the “Add a task” button: tasks due this week appear under Today and Coming up, the rest under Beyond, at the end.";
const OLD_HINT = "j / k move · x complete · Enter open · n add · / search · ? all keys";

function show(layout: Layout = "desktop") {
  // Quick add, first in the column, is made for the signed-in user.
  answers("get", "/api/v1/me", ok(makeUser()));
  const user = userEvent.setup();
  const view = renderWithProviders(
    <>
      <main aria-label="Tasks">
        <HomeScreen />
      </main>
      <Toaster />
    </>,
    { layout },
  );
  return { user, ...view };
}

const overdue = task({
  title: "Renew passport",
  due_date: "2026-11-27",
  display_due_date: "2026-11-27",
  is_overdue: true,
  priority: 1,
});
const today = task({ title: "Water plants", due_date: TODAY, display_due_date: TODAY });
const ready = task({ title: "Read a book" });
const soon = task({ title: "Dentist", due_date: "2026-12-05", display_due_date: "2026-12-05" });

const full = (): Home =>
  home([
    homeSection({ key: "overdue", tasks: [overdue] }),
    homeSection({ key: "today", tasks: [today] }),
    homeSection({ key: "ready", tasks: [ready] }),
    homeSection({ key: "coming_up", tasks: [soon] }),
  ]);

const h2s = () => screen.queryAllByRole("heading", { level: 2 }).map((h) => h.textContent);
const beyond = () => screen.getByRole("button", { name: /^Beyond\b/ });

describe("the home screen", () => {
  it("asks for the home once, and shows its sections in the server's order, Beyond in Coming up", async () => {
    const seen = answers("get", "/api/internal/home", ok(full()));
    show();
    expect(await screen.findByRole("heading", { level: 2, name: "Overdue" })).toBeInTheDocument();
    expect(h2s()).toEqual(["Overdue", "Today", "Coming up"]);
    expect(screen.queryByRole("region", { name: "Beyond" })).toBeNull();
    // Beyond is the last group of Coming up, after its days.
    const comingUp = screen.getByRole("region", { name: "Coming up" });
    const groups = within(comingUp).getAllByRole("heading", { level: 3 });
    expect(groups.map((g) => within(g).getByRole("button").getAttribute("aria-label"))).toEqual([
      "Sat 5 Dec, 1 task",
      "Beyond, 1 task",
    ]);
    expect(seen).toHaveLength(1);
  });

  it("follows whatever order the server sends", async () => {
    const h = full();
    h.sections.reverse();
    answers("get", "/api/internal/home", ok(h));
    show();
    await screen.findByRole("heading", { level: 2, name: "Overdue" });
    expect(h2s()).toEqual(["Coming up", "Today", "Overdue"]);
    expect(
      within(screen.getByRole("region", { name: "Coming up" })).getByRole("button", {
        name: "Beyond, 1 task",
      }),
    ).toBeInTheDocument();
  });

  it("keeps Beyond closed until opened, its count its own and Coming up's the days' alone", async () => {
    const fence = task({ title: "Paint the fence" });
    answers(
      "get",
      "/api/internal/home",
      ok(
        home([
          homeSection({ key: "ready", tasks: [ready, fence] }),
          homeSection({ key: "coming_up", tasks: [soon] }),
        ]),
      ),
    );
    const { user } = show();
    const comingUp = await screen.findByRole("region", { name: "Coming up" });
    // The heading's count is the days', as its query says.
    const heading = within(comingUp).getByRole("heading", { level: 2 });
    expect(heading.nextElementSibling).toHaveTextContent(/^1\s*1 task$/);
    expect(beyond()).toHaveAccessibleName("Beyond, 2 tasks");
    expect(beyond()).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("link", { name: "Read a book" })).toBeNull();
    await user.click(beyond());
    expect(within(comingUp).getByRole("link", { name: "Read a book" })).toBeInTheDocument();
    expect(within(comingUp).getByRole("link", { name: "Paint the fence" })).toBeInTheDocument();
    expect(
      within(comingUp).getByRole("button", {
        name: `Show the query for Beyond: ${homeSection({ key: "ready" }).sql}`,
      }),
    ).toBeInTheDocument();
  });

  it("moves the keyboard's selection through Beyond only while it is open", async () => {
    answers("get", "/api/v1/me", ok(makeUser()));
    answers("get", "/api/internal/home", ok(full()));
    const user = userEvent.setup();
    renderApp("/");
    await screen.findByRole("link", { name: "Water plants" });
    // Overdue's row, Today's; the closed day and Beyond hold none to reach.
    await user.keyboard("jjj");
    expect(screen.getByRole("link", { name: "Water plants" })).toHaveFocus();
    await user.click(beyond());
    await user.keyboard("j");
    expect(screen.getByRole("link", { name: "Read a book" })).toHaveFocus();
  });

  it("keeps Beyond open, and the days, when the home is read again", async () => {
    const replies: Reply[] = [ok(full()), ok(full())];
    const seen = answers("get", "/api/internal/home", ...replies);
    const { user, gate } = show();
    await screen.findByRole("region", { name: "Coming up" });
    await user.click(beyond());
    await user.click(screen.getByRole("button", { name: /^Sat 5 Dec/ }));
    act(() => gate.invalidateLists());
    await waitFor(() => expect(seen).toHaveLength(2));
    await waitFor(() =>
      expect(screen.getByTestId("home-sections")).not.toHaveAttribute("aria-busy"),
    );
    expect(beyond()).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("link", { name: "Read a book" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Dentist" })).toBeInTheDocument();
  });

  it("has one h1, Overview, seen only by assistive technology, above the sections, and names the page by it", async () => {
    answers("get", "/api/internal/home", ok(full()));
    show();
    await screen.findByRole("heading", { level: 2, name: "Overdue" });
    const h1 = screen.getAllByRole("heading", { level: 1 });
    expect(h1).toHaveLength(1);
    expect(h1[0]).toHaveTextContent("Overview");
    await waitFor(() => expect(document.title).toBe("Overview · Gray"));
    // sr-only: clipped to a 1 px box, still read.
    expect(h1[0]).toHaveClass("sr-only");
    const first = screen.getAllByRole("heading", { level: 2 })[0];
    expect(h1[0].compareDocumentPosition(first) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("names each section by its heading, and holds its rows in a list", async () => {
    answers("get", "/api/internal/home", ok(full()));
    show();
    const section = await screen.findByRole("region", { name: "Today" });
    expect(section.tagName).toBe("SECTION");
    expect(section).toHaveAttribute(
      "aria-labelledby",
      within(section).getByRole("heading", { level: 2 }).id,
    );
    const li = within(within(section).getByRole("list")).getByRole("listitem");
    expect(within(li).getByRole("link", { name: "Water plants" })).toHaveAttribute(
      "href",
      "/task/" + today.id,
    );
    expect(within(li).getByRole("checkbox", { name: "Complete “Water plants”" })).not.toBeChecked();
  });

  it("hides Overdue when it is empty, says Today is empty, and leaves out an empty Beyond", async () => {
    answers(
      "get",
      "/api/internal/home",
      ok(home([homeSection({ key: "coming_up", tasks: [soon] })])),
    );
    show();
    await screen.findByRole("heading", { level: 2, name: "Today" });
    expect(h2s()).toEqual(["Today", "Coming up"]);
    expect(screen.getByText("Nothing due today.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Beyond/ })).toBeNull();
    expect(screen.queryByText("Nothing due in the next seven days.")).toBeNull();
  });

  it("says the week is empty above Beyond when only Beyond holds tasks", async () => {
    answers("get", "/api/internal/home", ok(home([homeSection({ key: "ready", tasks: [ready] })])));
    show();
    const comingUp = await screen.findByRole("region", { name: "Coming up" });
    expect(within(comingUp).getByText("Nothing due in the next seven days.")).toBeInTheDocument();
    expect(within(comingUp).getByRole("button", { name: "Beyond, 1 task" })).toBeInTheDocument();
  });

  it("gives a new account quick add and one line of help in place of the sections", async () => {
    answers("get", "/api/internal/home", ok(home()));
    show();
    expect(await screen.findByText(HELP)).toBeInTheDocument();
    expect(h2s()).toEqual([]);
    expect(document.querySelector("section")).toBeNull();
    expect(screen.getByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    const field = await screen.findByRole("textbox", { name: "Add a task" });
    expect(
      field.compareDocumentPosition(screen.getByText(HELP)) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("words the help for a phone, where the add button opens quick add, not a field above", async () => {
    answers("get", "/api/internal/home", ok(home()));
    show("phone");
    expect(await screen.findByText(PHONE_HELP)).toBeInTheDocument();
    expect(screen.queryByText(HELP)).toBeNull();
  });

  it("puts quick add in the slab on desktop, after the h1 and before the sections", async () => {
    answers("get", "/api/internal/home", ok(full()));
    show();
    const field = await screen.findByRole("textbox", { name: "Add a task" });
    const h1 = screen.getByRole("heading", { level: 1, name: "Overview" });
    const first = await screen.findByRole("heading", { level: 2, name: "Overdue" });
    expect(h1.compareDocumentPosition(field) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(field.compareDocumentPosition(first) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // In the slab with the hidden h1, and nothing that takes focus between them.
    expect(h1.closest("[data-slab]")).toContainElement(field);
    expect(field).toHaveAttribute("aria-keyshortcuts", "n");
  });

  it("shows no inline field on a phone, whose add button opens quick add in a sheet", async () => {
    answers("get", "/api/internal/home", ok(full()));
    show("phone");
    await screen.findByRole("heading", { level: 2, name: "Overdue" });
    expect(screen.queryByRole("textbox", { name: "Add a task" })).toBeNull();
    // A phone turned into a desktop's width gains it.
    act(() => setMedia({ phone: false }));
    expect(await screen.findByRole("textbox", { name: "Add a task" })).toBeInTheDocument();
  });

  it("shows the sections' skeleton, busy, while the home is first asked for", async () => {
    const answer = deferred<Home>();
    answers("get", "/api/internal/home", async () => Response.json(await answer.promise));
    show();
    const busy = screen.getByTestId("home-loading");
    expect(busy).toHaveAttribute("aria-busy", "true");
    // Two sections' headings and rules, and their rows.
    expect(busy.querySelectorAll("li")).toHaveLength(7);
    // One status for the region, said once the blink has passed.
    expect(await within(busy).findByText("Loading your tasks…")).toBeInTheDocument();
    expect(within(busy).getAllByRole("status")).toHaveLength(1);
    expect(screen.getByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    answer.resolve(full());
    await screen.findByRole("heading", { level: 2, name: "Overdue" });
    expect(screen.queryByTestId("home-loading")).toBeNull();
  });

  it("says what went wrong, and asks again when told to try again", async () => {
    const seen = answers(
      "get",
      "/api/internal/home",
      gray(500, "DATABASE_ERROR", "a server's words, never shown"),
      ok(full()),
    );
    const { user } = show();
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(messages.server);
    expect(alert).not.toHaveTextContent("never shown");
    expect(seen).toHaveLength(1);
    await user.click(within(alert).getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("heading", { level: 2, name: "Overdue" })).toBeInTheDocument();
    expect(seen).toHaveLength(2);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("says Gray can't be reached when the home gets no answer, after the client's one retry", async () => {
    // The first request is held until the clock is fake, so the client's
    // wait before its retry runs on the fake clock, not the wall's.
    const first = deferred();
    const seen = answers(
      "get",
      "/api/internal/home",
      async () => {
        await first.promise;
        return HttpResponse.error();
      },
      noAnswer,
    );
    show();
    await waitFor(() => expect(seen).toHaveLength(1));
    vi.useFakeTimers();
    first.resolve();
    await act(() => until(() => screen.queryByRole("alert") !== null));
    expect(screen.getByRole("alert")).toHaveTextContent(messages.unavailable);
    expect(seen).toHaveLength(2);
  });

  it("asks again when the window regains focus, keeping the rows shown meanwhile", async () => {
    const second = deferred<Home>();
    const replies: Reply[] = [ok(full()), async () => Response.json(await second.promise)];
    const seen = answers("get", "/api/internal/home", ...replies);
    show();
    await screen.findByRole("heading", { level: 2, name: "Overdue" });
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    await waitFor(() => expect(seen).toHaveLength(2));
    // Refetching: the same rows, no placeholder, the region marked busy.
    expect(screen.queryByTestId("home-loading")).toBeNull();
    expect(screen.getByRole("link", { name: "Water plants" })).toBeInTheDocument();
    expect(screen.getByTestId("home-sections")).toHaveAttribute("aria-busy", "true");
    second.resolve(home([homeSection({ key: "coming_up", tasks: [soon] })]));
    await waitFor(() => expect(screen.queryByRole("link", { name: "Water plants" })).toBeNull());
    expect(screen.getByTestId("home-sections")).not.toHaveAttribute("aria-busy");
  });

  it("does not ask again on focus while the refetch gate is held", async () => {
    const sends = spyOnSends();
    const sent = () => sends().filter((p) => p === "/api/internal/home");
    const turn = () => act(() => new Promise<void>((r) => setTimeout(r, 0)));
    const seen = answers("get", "/api/internal/home", ok(full()));
    const { gate } = show();
    await screen.findByRole("heading", { level: 2, name: "Overdue" });
    const release = gate.hold();
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    act(() => gate.invalidateLists());
    // A request asked for leaves within one turn of the event loop; the
    // same turn after the release shows that it would have been seen.
    await turn();
    expect(sent()).toHaveLength(1);
    act(() => release());
    await turn();
    expect(sent()).toHaveLength(2);
    await waitFor(() => expect(seen).toHaveLength(2));
  });

  it("keeps the rows when a later refresh fails, and says so in a toast", async () => {
    answers(
      "get",
      "/api/internal/home",
      ok(full()),
      gray(500, "DATABASE_ERROR", "a server's words, never shown"),
    );
    const { gate } = show();
    await screen.findByRole("heading", { level: 2, name: "Overdue" });
    act(() => gate.invalidateLists());
    const note = await screen.findByText("Couldn't refresh your tasks.");
    expect(note.closest("li")).toHaveTextContent(messages.server);
    expect(screen.getByRole("link", { name: "Water plants" })).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("lists no keys at its foot: the list of shortcuts (the shell's ?) is their one place", async () => {
    answers("get", "/api/internal/home", ok(full()));
    show();
    await screen.findByRole("heading", { level: 2, name: "Overdue" });
    expect(screen.queryByText(OLD_HINT)).toBeNull();
    expect(screen.queryByText(/j \/ k/)).toBeNull();
    // Outside the shell, which owns the list, nothing offers to open it.
    expect(screen.queryByRole("button", { name: /keyboard shortcuts/ })).toBeNull();
  });

  it("lays the rows out for a phone on a phone, and follows a change of width", async () => {
    answers("get", "/api/internal/home", ok(full()));
    show("phone");
    await screen.findByRole("heading", { level: 2, name: "Overdue" });
    expect(screen.getByRole("checkbox", { name: "Complete “Water plants”" })).toHaveClass(
      "size-11",
    );
    act(() => setMedia({ phone: false }));
    expect(screen.getByRole("checkbox", { name: "Complete “Water plants”" })).not.toHaveClass(
      "size-11",
    );
  });
});

describe("completing from a row (the whole of it: features/complete/use-complete.test.tsx)", () => {
  const completeOf = (t: Task) => `/api/v1/tasks/${t.id}/complete`;

  it("sends the completion of the occurrence shown after the ring, checks the box, and offers Undo", async () => {
    const homes = answers("get", "/api/internal/home", ok(full()));
    const answer = deferred<Reply>();
    const posts = answers("post", completeOf(today), async () => (await answer.promise)());
    const { user } = show();
    const box = await screen.findByRole("checkbox", { name: "Complete “Water plants”" });

    await user.click(box);
    // The ring sweeps first; then the check, and the completion is sent.
    expect(box).toBeChecked();
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(screen.getByRole("link", { name: "Water plants" })).toHaveClass("line-through");
    expect(JSON.parse(posts[0].body)).toEqual({ occurrence_date: TODAY });
    expect(posts[0].headers.get("Content-Type")).toBe("application/json");
    expect(await screen.findByRole("button", { name: "Undo" })).toBeInTheDocument();
    expect(screen.getByText("Completed “Water plants”")).toBeInTheDocument();

    // A second press while it is being completed sends nothing more.
    await user.click(box);
    expect(posts).toHaveLength(1);
    // Refused, so that no window is left open when the test ends.
    answer.resolve(gray(409, "CONFLICT", "This task was changed while you were completing it"));
    await waitFor(() => expect(homes).toHaveLength(2));
  });

  it("puts a refused completion back, says why, and asks for the home again", async () => {
    const homes = answers("get", "/api/internal/home", ok(full()));
    answers(
      "post",
      completeOf(today),
      gray(409, "CONFLICT", "This task was changed while you were completing it"),
    );
    const { user } = show();
    const box = await screen.findByRole("checkbox", { name: "Complete “Water plants”" });
    await user.click(box);
    expect(
      await screen.findByText("This task was changed while you were completing it"),
    ).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByRole("checkbox", { name: "Complete “Water plants”" })).not.toBeChecked(),
    );
    await waitFor(() => expect(homes).toHaveLength(2));
  });

  it("asks for the home again after a server error, which may hide a change", async () => {
    const homes = answers("get", "/api/internal/home", ok(full()));
    answers("post", completeOf(today), gray(500, "DATABASE_ERROR", "no"));
    const { user } = show();
    await user.click(await screen.findByRole("checkbox", { name: "Complete “Water plants”" }));
    expect(await screen.findByText(messages.server)).toBeInTheDocument();
    await waitFor(() => expect(homes).toHaveLength(2));
  });
});

describe("accessibility", () => {
  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };

  const states: Array<[string, Reply | null]> = [
    ["loading", null],
    ["empty", ok(home())],
    ["failed", gray(500, "DATABASE_ERROR", "no")],
    ["full", ok(full())],
  ];

  for (const theme of ["light", "dark"] as const) {
    for (const layout of ["desktop", "phone"] as const) {
      for (const [state, reply] of states) {
        it(`has no violations axe can find (${state}, ${theme}, ${layout})`, async () => {
          setMedia({ dark: theme === "dark" });
          const never = deferred<Home>();
          answers(
            "get",
            "/api/internal/home",
            reply ?? (async () => Response.json(await never.promise)),
          );
          const { user } = show(layout);
          if (state === "loading") screen.getByTestId("home-loading");
          if (state === "empty") await screen.findByText(layout === "phone" ? PHONE_HELP : HELP);
          if (state === "failed") await screen.findByRole("alert");
          if (state === "full") {
            await screen.findByRole("heading", { level: 2, name: "Overdue" });
            // With a day of Coming up open too, and Beyond.
            await user.click(screen.getByRole("button", { name: /^Sat 5 Dec/ }));
            expect(screen.getByRole("link", { name: "Dentist" })).toBeInTheDocument();
            await user.click(beyond());
            expect(screen.getByRole("link", { name: "Read a book" })).toBeInTheDocument();
          }
          expect(document.documentElement).toHaveAttribute("data-theme", theme);
          expect((await runAxe(document.body, options)).violations).toEqual([]);
          never.resolve(home());
        });
      }
    }
  }
});

describe("focus, when the focused row leaves the home", () => {
  const A = task({ title: "Alpha task" });
  const B = task({ title: "Bravo task" });
  const C = task({ title: "Charlie task" });
  const notifications = () => screen.getByRole("region", { name: /^Notifications/ });

  /**
   * The app with rows, then the home read again without the first of
   * gone: j until the row of focusTitle has focus, x completes it, and its
   * window is closed without moving focus (as its expiry would).
   */
  async function completeFocused(
    rows: Task[],
    focusTitle: string,
    after: Task[],
    moveFocus?: () => void,
  ) {
    const user = userEvent.setup();
    answers("get", "/api/v1/me", ok(makeUser()));
    answers(
      "get",
      "/api/internal/home",
      ok(home([homeSection({ key: "today", tasks: rows })])),
      ok(home([homeSection({ key: "today", tasks: after })])),
    );
    const t = rows.find((r) => r.title === focusTitle)!;
    answers(
      "post",
      `/api/v1/tasks/${t.id}/complete`,
      ok({ ...t, completed_at: "2026-12-03T10:00:00Z" }),
    );
    answers("get", `/api/v1/tasks/${t.id}`, ok({ ...t, completed_at: "2026-12-03T10:00:00Z" }));
    renderApp("/");
    await screen.findByRole("link", { name: focusTitle });
    for (let i = 0; i <= rows.indexOf(t); i++) await user.keyboard("j");
    expect(screen.getByRole("link", { name: focusTitle })).toHaveFocus();
    await user.keyboard("x");
    const dismiss = await within(notifications()).findByRole("button", { name: "Dismiss" });
    moveFocus?.();
    act(() => dismiss.click());
    await waitFor(() => expect(screen.queryByRole("link", { name: focusTitle })).toBeNull());
  }

  it("goes to the next row", async () => {
    await completeFocused([A, B, C], "Alpha task", [B, C]);
    await waitFor(() => expect(screen.getByRole("link", { name: "Bravo task" })).toHaveFocus());
  });

  it("goes to the row before when it was the last", async () => {
    await completeFocused([A, B, C], "Charlie task", [A, B]);
    await waitFor(() => expect(screen.getByRole("link", { name: "Bravo task" })).toHaveFocus());
  });

  it("goes to main when no row is left", async () => {
    await completeFocused([A], "Alpha task", []);
    await waitFor(() => expect(screen.getByRole("main")).toHaveFocus());
  });

  it("stays on the row when a read of the home moves it to another section", async () => {
    // As after a row menu's change of its due date: the row is mounted
    // anew in its new section, and focus, left on the old one, would be
    // nowhere.
    const user = userEvent.setup();
    answers("get", "/api/v1/me", ok(makeUser()));
    answers(
      "get",
      "/api/internal/home",
      ok(
        home([
          homeSection({ key: "overdue", tasks: [A] }),
          homeSection({ key: "today", tasks: [B] }),
        ]),
      ),
      ok(home([homeSection({ key: "today", tasks: [A, B] })])),
    );
    const { gate } = renderApp("/");
    await screen.findByRole("link", { name: "Alpha task" });
    await user.keyboard("j");
    const before = screen.getByRole("link", { name: "Alpha task" });
    expect(before).toHaveFocus();
    act(() => gate.invalidateLists());
    await waitFor(() => expect(screen.getByRole("link", { name: "Alpha task" })).not.toBe(before));
    await waitFor(() => expect(screen.getByRole("link", { name: "Alpha task" })).toHaveFocus());
  });

  it("stays where the person moved it meanwhile", async () => {
    await completeFocused([A, B], "Alpha task", [B], () =>
      act(() => screen.getByRole("textbox", { name: "Add a task" }).focus()),
    );
    await act(() => new Promise((r) => setTimeout(r, 50)));
    expect(screen.getByRole("textbox", { name: "Add a task" })).toHaveFocus();
  });
});
