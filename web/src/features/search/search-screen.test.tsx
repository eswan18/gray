import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type axe from "axe-core";

import { messages } from "@/api/errors";
import type { FilterValidation, Task } from "@/api/types.gen";
import { ADVANCED_MS, UNDO_WINDOW_MS } from "@/features/complete/undo";
import { CHECK_MS, COLLAPSE_MS, HOLD_MS } from "@/features/complete/timing";
import { CLAUSE_TOO_LONG } from "@/features/search/parse-input";
import { FILTER_BUSY, TITLE_TOO_LONG } from "@/features/search/search-screen";
import { EXAMPLE_CLAUSES, TITLE_HELP } from "@/features/search/search-help";
import { utf16Index } from "@/lib/positions";
import { runAxe } from "@/test/axe";
import { home, project, task, user as makeUser } from "@/test/fixtures";
import { http, HttpResponse } from "msw";

import { answers, busy, deferred, gray, ok, spyOnSends, until } from "@/test/http";
import { setMedia } from "@/test/media";
import { renderApp, type Layout } from "@/test/render";
import { server } from "@/test/server";
import { focusSearchField } from "@/slots/search";

const milk = task({ title: "Buy milk", project_name: "Errands" });
const oat = task({ title: "Oat milk", priority: 1 });
const done = task({ title: "Milk the cow", completed_at: "2026-12-02T09:00:00Z" });

const VALID: FilterValidation = { valid: true, error: null };

function signedIn() {
  answers("get", "/api/v1/me", ok(makeUser()));
}

/** The home, for a test that starts there. */
function atHome() {
  answers("get", "/api/internal/home", ok(home()));
}

/** What the task panel reads for t, opened from a result: the task, its comments, the projects and their labels. */
function openable(t: Task) {
  answers("get", `/api/v1/tasks/${t.id}`, ok(t));
  answers("get", `/api/v1/tasks/${t.id}/comments`, ok([]));
  answers("get", `/api/v1/tasks/${t.id}/events`, ok([]));
  answers("get", "/api/v1/projects", ok([project({ id: t.project_id })]));
  answers("get", "/api/v1/projects/:id/labels", ok([]));
  // The panel opens beside the home.
  answers("get", "/api/internal/home", ok(home()));
}

/** The app at url, signed in, once the search screen's field is there. */
async function open(url: string, layout: Layout = "desktop") {
  signedIn();
  const view = renderApp(url, { layout });
  await screen.findByRole("textbox", { name: /^(Search titles|WHERE clause)$/ });
  return view;
}

const titleField = () => screen.getByRole("textbox", { name: "Search titles" });
const clauseField = () =>
  screen.getByRole("textbox", { name: "WHERE clause" }) as HTMLTextAreaElement;
const sqlToggle = () => screen.getByRole("button", { name: "SQL" });
const status = () => within(screen.getByRole("main")).getAllByRole("status")[0];
const lists = (sends: () => string[]) => sends().filter((p) => p === "/api/v1/tasks");
const checks = (sends: () => string[]) => sends().filter((p) => p === "/api/v1/filters/validate");

/**
 * Fake timers from here on, and a user whose waits run on them. Testing
 * Library ends each event with a setTimeout(0), which it moves on itself
 * only when it sees Jest's fake timers: the stub lets it see Vitest's.
 */
function fakeClock() {
  vi.useFakeTimers();
  vi.stubGlobal("jest", { advanceTimersByTime: (ms: number) => vi.advanceTimersByTime(ms) });
  return userEvent.setup({ advanceTimers: (ms) => vi.advanceTimersByTime(ms) });
}

/** The window scrolled to y, as the browser tells the virtualiser; jsdom has no layout, so the page is made tall enough. */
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
  vi.unstubAllGlobals();
  Object.defineProperty(window, "scrollY", { configurable: true, writable: true, value: 0 });
  delete (document.documentElement as { scrollHeight?: number }).scrollHeight;
});

describe("searching titles", () => {
  it("asks for q 250 ms after the last key, once, as typed but trimmed, and never with where", async () => {
    const seen = answers("get", "/api/v1/tasks", ok([milk, oat]));
    const sends = spyOnSends();
    const { router } = await open("/search");
    const user = fakeClock();
    // Quotes, LIKE's wildcards, a backslash and a comment: the server's to
    // read, never the browser's to escape or turn into SQL.
    await user.type(titleField(), "  it's 100%_done\\ ;-- ");
    await act(() => vi.advanceTimersByTimeAsync(249));
    expect(lists(sends)).toEqual([]);
    await act(() => vi.advanceTimersByTimeAsync(1));
    await act(() => until(() => seen.length === 1));
    const params = seen[0].url.searchParams;
    expect([...params.keys()].sort()).toEqual(["limit", "q"]);
    expect(params.get("q")).toBe("it's 100%_done\\ ;--");
    expect(params.get("limit")).toBe("1000");
    expect(router.state.location.pathname).toBe("/search");
    expect(new URLSearchParams(router.state.location.search).get("q")).toBe("it's 100%_done\\ ;--");
    await act(() => until(() => screen.queryByRole("link", { name: "Buy milk" }) !== null));
    expect(status()).toHaveTextContent("2 tasks");
    await act(() => vi.advanceTimersByTimeAsync(5_000));
    expect(seen).toHaveLength(1);
    expect(lists(sends)).toHaveLength(1);
  });

  it("waits for the person to stop: keys 200 ms apart ask once, for the whole text", async () => {
    const seen = answers("get", "/api/v1/tasks", ok([milk]));
    await open("/search");
    const user = fakeClock();
    for (const ch of "milk") {
      await user.type(titleField(), ch);
      await act(() => vi.advanceTimersByTimeAsync(200));
    }
    expect(seen).toHaveLength(0);
    await act(() => vi.advanceTimersByTimeAsync(50));
    await act(() => until(() => seen.length === 1));
    expect(seen[0].url.searchParams.get("q")).toBe("milk");
  });

  it("asks at once on Enter", async () => {
    answers("get", "/api/v1/tasks", ok([milk]));
    const sends = spyOnSends();
    await open("/search");
    const user = fakeClock();
    await user.type(titleField(), "milk{Enter}");
    await act(() => vi.advanceTimersByTimeAsync(10));
    expect(lists(sends)).toHaveLength(1);
  });

  it("asks for nothing while the field is blank, and shows help with examples, never an error", async () => {
    const sends = spyOnSends();
    await open("/search");
    expect(screen.getByText(TITLE_HELP)).toBeInTheDocument();
    for (const clause of EXAMPLE_CLAUSES) {
      expect(screen.getByText("WHERE " + clause)).toBeInTheDocument();
    }
    const user = fakeClock();
    await user.type(titleField(), "   ");
    await act(() => vi.advanceTimersByTimeAsync(1_000));
    expect(lists(sends)).toEqual([]);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByText(TITLE_HELP)).toBeInTheDocument();
  });

  it("refuses a title search over 100 characters without asking", async () => {
    const sends = spyOnSends();
    await open("/search?q=" + "é".repeat(101));
    expect(screen.getByRole("alert")).toHaveTextContent(TITLE_TOO_LONG);
    expect(titleField()).toHaveAttribute("aria-invalid", "true");
    expect(lists(sends)).toEqual([]);
  });

  it("says when no title matches, quoting the search as text", async () => {
    answers("get", "/api/v1/tasks", ok([]));
    await open("/search?q=" + encodeURIComponent("<b>zebra</b>"));
    await waitFor(() => expect(status()).toHaveTextContent("No titles contain “<b>zebra</b>”."));
    expect(document.querySelector("main b")).toBeNull();
    expect(screen.queryByRole("list", { name: "Results" })).toBeNull();
  });

  it("switches to a clause when WHERE and a space begin the field, keeping the rest, and runs nothing", async () => {
    const sends = spyOnSends();
    const { router } = await open("/search");
    const user = fakeClock();
    await user.type(titleField(), "Wherever");
    expect(titleField()).toHaveValue("Wherever");
    await user.clear(titleField());
    await user.type(titleField(), "where is_ready");
    expect(screen.queryByRole("textbox", { name: "Search titles" })).toBeNull();
    expect(clauseField()).toHaveValue("is_ready");
    expect(clauseField()).toHaveFocus();
    expect(sqlToggle()).toHaveAttribute("aria-pressed", "true");
    await act(() => vi.advanceTimersByTimeAsync(10_000));
    expect(checks(sends)).toEqual([]);
    expect(lists(sends)).toEqual([]);
    expect(router.state.location.search).toBe("?where=");
  });
});

describe("a WHERE clause", () => {
  it("is a mode of its own, which SQL turns on and off, keeping the text", async () => {
    answers("get", "/api/v1/tasks", ok([milk]));
    await open("/search?q=milk");
    await screen.findByRole("link", { name: "Buy milk" });
    const user = userEvent.setup();
    expect(sqlToggle()).toHaveAttribute("aria-pressed", "false");
    await user.click(sqlToggle());
    expect(sqlToggle()).toHaveAttribute("aria-pressed", "true");
    expect(clauseField().tagName).toBe("TEXTAREA");
    expect(clauseField()).toHaveValue("milk");
    expect(clauseField()).toHaveClass("font-mono");
    expect(clauseField()).toHaveFocus();
    expect(screen.getByRole("button", { name: "Run" })).toBeInTheDocument();
    // A title search's results never stand under the clause.
    expect(screen.queryByRole("list", { name: "Results" })).toBeNull();
    await user.click(sqlToggle());
    expect(titleField()).toHaveValue("milk");
    expect(screen.queryByRole("button", { name: "Run" })).toBeNull();
  });

  it("runs nothing while it is typed, however long the wait", async () => {
    const sends = spyOnSends();
    await open("/search?where=");
    const user = fakeClock();
    await user.type(clauseField(), "is_ready AND priority = 1");
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(checks(sends)).toEqual([]);
    expect(lists(sends)).toEqual([]);
  });

  it("is checked first on Run, then listed, sent exactly as typed", async () => {
    const clause = "title ILIKE '%a&b+c%' -- 😀 #x\n  OR priority = 1 ";
    const validated = answers("post", "/api/v1/filters/validate", ok(VALID));
    const listed = answers("get", "/api/v1/tasks", ok([milk]));
    const sends = spyOnSends();
    const { router } = await open("/search?where=");
    const user = userEvent.setup();
    await user.click(clauseField());
    await user.paste(clause);
    await user.click(screen.getByRole("button", { name: "Run" }));
    await screen.findByRole("link", { name: "Buy milk" });
    // The check, then the list, in that order, and nothing else of search's.
    expect(
      sends().filter((p) => p === "/api/v1/filters/validate" || p === "/api/v1/tasks"),
    ).toEqual(["/api/v1/filters/validate", "/api/v1/tasks"]);
    expect(JSON.parse(validated[0].body)).toEqual({ where: clause });
    expect(validated[0].headers.get("Content-Type")).toBe("application/json");
    const params = listed[0].url.searchParams;
    expect([...params.keys()].sort()).toEqual(["limit", "where"]);
    expect(params.get("where")).toBe(clause);
    expect(new URLSearchParams(router.state.location.search).get("where")).toBe(clause);
    expect(status()).toHaveTextContent("1 task");
    expect(clauseField()).toHaveValue(clause);
  });

  it("runs on ⌘ Enter and Ctrl+Enter; Enter alone starts a new line", async () => {
    answers("post", "/api/v1/filters/validate", ok(VALID));
    const listed = answers("get", "/api/v1/tasks", ok([milk]));
    await open("/search?where=");
    const user = userEvent.setup();
    await user.type(clauseField(), "is_ready{Enter}AND priority = 1");
    expect(clauseField()).toHaveValue("is_ready\nAND priority = 1");
    expect(listed).toHaveLength(0);
    await user.keyboard("{Meta>}{Enter}{/Meta}");
    await waitFor(() => expect(listed).toHaveLength(1));
    expect(listed[0].url.searchParams.get("where")).toBe("is_ready\nAND priority = 1");
    await user.type(clauseField(), " OR is_overdue");
    await user.keyboard("{Control>}{Enter}{/Control}");
    await waitFor(() => expect(listed).toHaveLength(2));
    expect(listed[1].url.searchParams.get("where")).toBe(
      "is_ready\nAND priority = 1 OR is_overdue",
    );
  });

  it("shows a refused clause's message with a caret, runs nothing, and selects the mistake past an emoji", async () => {
    const clause = "is_ready AND 😀 = bogus";
    const position = 16; // "=", after the emoji's two UTF-16 units
    answers(
      "post",
      "/api/v1/filters/validate",
      ok({ valid: false, error: { kind: "syntax", message: "syntax error", position } }),
    );
    const sends = spyOnSends();
    await open("/search?where=");
    const user = userEvent.setup();
    await user.click(clauseField());
    await user.paste(clause);
    await user.click(screen.getByRole("button", { name: "Run" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("syntax error");
    expect(alert.querySelector("[data-before]")?.textContent).toBe("is_ready AND 😀 ");
    expect(lists(sends)).toEqual([]);
    const field = clauseField();
    expect(field).toHaveAttribute("aria-invalid", "true");
    expect(field).toHaveAttribute("aria-describedby", alert.id);
    expect(field).toHaveFocus();
    expect(field.selectionStart).toBe(utf16Index(clause, position));
    expect(field.selectionStart).toBe(16);
    expect(field.selectionEnd).toBe(17);
    expect(clause.slice(field.selectionStart!, field.selectionEnd!)).toBe("=");
  });

  it("selects the whole of an astral character the server points at", async () => {
    const clause = "is_ready AND 😀";
    answers(
      "post",
      "/api/v1/filters/validate",
      ok({ valid: false, error: { kind: "syntax", message: "syntax error", position: 14 } }),
    );
    await open("/search?where=");
    const user = userEvent.setup();
    await user.click(clauseField());
    await user.paste(clause);
    await user.click(screen.getByRole("button", { name: "Run" }));
    await screen.findByRole("alert");
    expect(clauseField().selectionStart).toBe(13);
    expect(clauseField().selectionEnd).toBe(15);
  });

  it("refuses a clause over 2,000 bytes without asking, though it is under 2,000 characters", async () => {
    const sends = spyOnSends();
    await open("/search?where=");
    const user = userEvent.setup();
    await user.click(clauseField());
    await user.paste("€".repeat(667));
    expect(clauseField().value.length).toBe(667);
    await user.click(screen.getByRole("button", { name: "Run" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(CLAUSE_TOO_LONG);
    expect(clauseField()).toHaveAttribute("aria-invalid", "true");
    expect(checks(sends)).toEqual([]);
    expect(lists(sends)).toEqual([]);
  });

  it("is checked and run once on arriving from a section's Show all, and keeps focus where it was", async () => {
    const clause = "due_date < CURRENT_DATE AND completed_at IS NULL";
    const validated = answers("post", "/api/v1/filters/validate", ok(VALID));
    const listed = answers("get", "/api/v1/tasks", ok([milk, oat]));
    await open("/search?where=due_date%20%3C%20CURRENT_DATE%20AND%20completed_at%20IS%20NULL");
    await screen.findByRole("link", { name: "Buy milk" });
    expect(clauseField()).toHaveValue(clause);
    expect(clauseField()).not.toHaveFocus();
    expect(JSON.parse(validated[0].body)).toEqual({ where: clause });
    expect(listed[0].url.searchParams.get("where")).toBe(clause);
    expect(validated).toHaveLength(1);
    expect(listed).toHaveLength(1);
  });

  it("never sends q and where together", async () => {
    answers("post", "/api/v1/filters/validate", ok(VALID));
    const listed = answers("get", "/api/v1/tasks", ok([milk]));
    await open("/search?q=milk&where=is_ready");
    await screen.findByRole("link", { name: "Buy milk" });
    expect(listed).toHaveLength(1);
    expect([...listed[0].url.searchParams.keys()].sort()).toEqual(["limit", "where"]);
  });

  it("says plainly when another filter holds the turn, after the client's one retry, and runs again when asked", async () => {
    answers("post", "/api/v1/filters/validate", ok(VALID));
    const first = deferred();
    const listed = answers(
      "get",
      "/api/v1/tasks",
      async () => {
        await first.promise;
        return busy()();
      },
      busy(),
      ok([milk]),
    );
    await open("/search?where=is_ready");
    await waitFor(() => expect(listed).toHaveLength(1));
    vi.useFakeTimers();
    first.resolve();
    await act(() => until(() => screen.queryByRole("alert") !== null));
    expect(screen.getByRole("alert")).toHaveTextContent(FILTER_BUSY);
    expect(listed).toHaveLength(2);
    vi.useRealTimers();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    await screen.findByRole("link", { name: "Buy milk" });
    expect(listed).toHaveLength(3);
  });

  it("runs the same clause again on Run", async () => {
    answers("post", "/api/v1/filters/validate", ok(VALID));
    const listed = answers("get", "/api/v1/tasks", ok([milk]));
    await open("/search?where=is_ready");
    await screen.findByRole("link", { name: "Buy milk" });
    await userEvent.setup().click(screen.getByRole("button", { name: "Run" }));
    await waitFor(() => expect(listed).toHaveLength(2));
  });

  for (const [what, words] of [
    ["matches too many tasks", "This filter matches too many tasks; narrow it"],
    ["takes too long", "This filter took too long"],
  ] as const) {
    it(`shows the server's words when the clause ${what}`, async () => {
      answers("post", "/api/v1/filters/validate", ok(VALID));
      answers(
        "get",
        "/api/v1/tasks",
        gray(400, "VALIDATION_ERROR", "Invalid filter", { fields: { where: [words] } }),
      );
      await open("/search?where=true");
      const alert = await screen.findByRole("alert");
      expect(alert).toHaveTextContent(words);
      expect(clauseField()).toHaveAttribute("aria-describedby", alert.id);
    });
  }

  it("shows the server's words, and no caret, for a clause too costly to run", async () => {
    const message = "the filter would do too much work on long text";
    answers(
      "post",
      "/api/v1/filters/validate",
      ok({ valid: false, error: { kind: "too_large", message, position: null } }),
    );
    await open("/search?where=description%20LIKE%20'%25a%25'");
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(message);
    expect(alert.querySelector("[data-caret]")).toBeNull();
  });
});

describe("the results", () => {
  it("are the home's rows, opening the task, with a completed task shown done", async () => {
    answers("get", "/api/v1/tasks", ok([milk, done]));
    openable(milk);
    const { router } = await open("/search?q=milk");
    const link = await screen.findByRole("link", { name: "Buy milk" });
    expect(link).toHaveAttribute("href", "/task/" + milk.id);
    expect(screen.getByRole("checkbox", { name: "Complete “Milk the cow”" })).toBeChecked();
    await userEvent.setup().click(link);
    expect(router.state.location.pathname).toBe("/task/" + milk.id);
    await screen.findByRole("complementary", { name: "Buy milk" });
  });

  it("offer nothing to press on a task already completed: its box is read only and sends nothing", async () => {
    answers("get", "/api/v1/tasks", ok([milk, done]));
    const sends = spyOnSends();
    await open("/search?q=milk");
    const box = await screen.findByRole("checkbox", { name: "Complete “Milk the cow”" });
    expect(box).toBeChecked();
    expect(box).toHaveAttribute("aria-readonly", "true");
    const user = userEvent.setup();
    await user.click(box);
    box.focus();
    await user.keyboard(" {Enter}");
    await act(() => new Promise<void>((r) => setTimeout(r, 20)));
    expect(sends().filter((p) => p.endsWith("/complete"))).toEqual([]);
    const notifications = screen.getByRole("region", { name: /^Notifications/ });
    expect(within(notifications).queryAllByRole("listitem")).toEqual([]);
  });

  it("say more may come at 1,000, and ask for the next page as the list nears its end", async () => {
    const firstPage = Array.from({ length: 1000 }, (_, i) => task({ title: `Task ${i + 1}` }));
    const nextPage = Array.from({ length: 250 }, (_, i) => task({ title: `Task ${i + 1001}` }));
    const listed = answers("get", "/api/v1/tasks", ok(firstPage), ok(nextPage));
    await open("/search?q=task");
    await screen.findByRole("link", { name: "Task 1" });
    expect(status()).toHaveTextContent("1,000 tasks so far; more load as you scroll.");
    expect(listed).toHaveLength(1);
    expect(listed[0].url.searchParams.get("offset")).toBeNull();
    scrollWindowTo(39 * 975);
    const box = screen.getByRole("checkbox", { name: "Complete “Task 990”" });
    act(() => box.focus());
    const place = box.closest("li")!.style.transform;
    await waitFor(() => expect(listed).toHaveLength(2));
    expect(listed[1].url.searchParams.get("offset")).toBe("1000");
    expect(listed[1].url.searchParams.get("limit")).toBe("1000");
    expect(listed[1].url.searchParams.get("q")).toBe("task");
    await waitFor(() => expect(status()).toHaveTextContent("1,250 tasks"));
    expect(box).toHaveFocus();
    expect(box.closest("li")!.style.transform).toBe(place);
    expect(box.closest("li")).toHaveAttribute("aria-setsize", "1250");
    expect(listed).toHaveLength(2);
  });

  it("show placeholders, keeping the list's place, while first asked for", async () => {
    const answer = deferred<Task[]>();
    answers("get", "/api/v1/tasks", async () => Response.json(await answer.promise));
    await open("/search?q=milk");
    expect(await screen.findByTestId("search-loading")).toBeInTheDocument();
    expect(status()).toHaveTextContent("Searching…");
    answer.resolve([milk]);
    await screen.findByRole("link", { name: "Buy milk" });
    expect(screen.queryByTestId("search-loading")).toBeNull();
  });

  it("say what went wrong, and ask again when told to", async () => {
    const listed = answers(
      "get",
      "/api/v1/tasks",
      gray(500, "DATABASE_ERROR", "a server's words, never shown"),
      ok([milk]),
    );
    await open("/search?q=milk");
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(messages.server);
    expect(alert).not.toHaveTextContent("never shown");
    await userEvent.setup().click(within(alert).getByRole("button", { name: "Try again" }));
    await screen.findByRole("link", { name: "Buy milk" });
    expect(listed).toHaveLength(2);
  });

  it("complete a task as the home's rows do: its ring, then with Undo, the row leaving, the lists held until its window closes", async () => {
    const listed = answers("get", "/api/v1/tasks", ok([milk, oat]), ok([oat]));
    const posts = answers(
      "post",
      `/api/v1/tasks/${milk.id}/complete`,
      ok({ ...milk, completed_at: "2026-12-03T10:00:00Z" }),
    );
    const sends = spyOnSends();
    const { gate } = await open("/search?q=milk");
    const box = await screen.findByRole("checkbox", { name: "Complete “Buy milk”" });
    vi.useFakeTimers();
    act(() => box.click());
    expect(box).toBeChecked();
    await act(() => until(() => posts.length === 1));
    expect(posts[0].headers.get("Content-Type")).toBe("application/json");
    const notifications = screen.getByRole("region", { name: /^Notifications/ });
    await act(() =>
      until(() => within(notifications).queryByRole("button", { name: "Undo" }) !== null),
    );
    expect(within(notifications).getByRole("listitem")).toHaveTextContent("Completed “Buy milk”");
    expect(gate.held).toBe(true);
    expect(status()).toHaveTextContent("2 tasks");
    // Checked, held, then gone from the virtualised list, its place freed
    // and the count with it, though the results are not read again.
    await act(() => vi.advanceTimersByTimeAsync(CHECK_MS + HOLD_MS + COLLAPSE_MS));
    expect(screen.queryByRole("link", { name: "Buy milk" })).toBeNull();
    expect(screen.getByRole("link", { name: "Oat milk" }).closest("li")).toHaveAttribute(
      "aria-posinset",
      "1",
    );
    expect(status()).toHaveTextContent("1 task");
    await act(() => vi.advanceTimersByTimeAsync(UNDO_WINDOW_MS - 3_000));
    expect(listed).toHaveLength(1);
    await act(() => vi.advanceTimersByTimeAsync(1_000));
    await act(() => until(() => listed.length === 2));
    await act(() => until(() => screen.queryByRole("link", { name: "Buy milk" }) === null));
    expect(gate.held).toBe(false);
    // The search's own lists only: the home is never asked for here.
    expect(sends()).not.toContain("/api/internal/home");
  });

  it("bring a repeating task's next occurrence back in where it was completed, once its window closes, opening out, highlighted", async () => {
    const rent = task({
      title: "Pay rent",
      due_date: "2026-12-03",
      display_due_date: "2026-12-03",
      is_recurring: true,
      rrule: "FREQ=DAILY",
      repeat_mode: "schedule",
    });
    const next = { ...rent, due_date: "2026-12-04", display_due_date: "2026-12-04" };
    const listed = answers("get", "/api/v1/tasks", ok([rent, oat]), ok([oat, next]));
    answers("post", `/api/v1/tasks/${rent.id}/complete`, ok(next));
    await open("/search?q=pay");
    const box = await screen.findByRole("checkbox", { name: "Complete “Pay rent”" });
    const shown = () => screen.queryByRole("link", { name: "Pay rent" });
    vi.useFakeTimers();
    act(() => box.click());
    const notifications = screen.getByRole("region", { name: /^Notifications/ });
    await act(() => until(() => within(notifications).queryByText(/Next due/) !== null));
    // Gone with its check and hold, as a one-off's row: never its next
    // date where it was completed, while the toast says it.
    await act(() => vi.advanceTimersByTimeAsync(CHECK_MS + HOLD_MS + COLLAPSE_MS));
    expect(shown()).toBeNull();
    expect(status()).toHaveTextContent("1 task");
    await act(() => vi.advanceTimersByTimeAsync(UNDO_WINDOW_MS));
    await act(() => until(() => listed.length === 2));
    await act(() => until(() => shown() !== null));
    const row = shown()!.closest("li")!;
    expect(row).toHaveAttribute("aria-posinset", "2");
    expect(row).toHaveClass("bg-chip");
    expect(screen.getByRole("checkbox", { name: "Complete “Pay rent”" })).not.toBeChecked();
    await act(() => vi.advanceTimersByTimeAsync(ADVANCED_MS));
    expect(shown()!.closest("li")).not.toHaveClass("bg-chip");
    expect(shown()!.closest("li")!.style.animationName).toBe("");
  });

  it("never ask for the home", async () => {
    answers("get", "/api/v1/tasks", ok([milk, oat]));
    const sends = spyOnSends();
    await open("/search?q=milk");
    await screen.findByRole("link", { name: "Buy milk" });
    await act(() => new Promise<void>((r) => setTimeout(r, 20)));
    expect(sends()).not.toContain("/api/internal/home");
  });

  it("are asked for again when the window regains focus, unless the refetch gate is held", async () => {
    const sends = spyOnSends();
    const turn = () => act(() => new Promise<void>((r) => setTimeout(r, 0)));
    const listed = answers("get", "/api/v1/tasks", ok([milk]));
    const { gate } = await open("/search?q=milk");
    await screen.findByRole("link", { name: "Buy milk" });
    const release = gate.hold();
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    act(() => gate.invalidateLists());
    await turn();
    expect(lists(sends)).toHaveLength(1);
    act(() => release());
    await turn();
    expect(lists(sends)).toHaveLength(2);
    await waitFor(() => expect(listed).toHaveLength(2));
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    await waitFor(() => expect(listed).toHaveLength(3));
  });

  it("are a clause's too: the gate holds a clause's rerun", async () => {
    const sends = spyOnSends();
    const turn = () => act(() => new Promise<void>((r) => setTimeout(r, 0)));
    answers("post", "/api/v1/filters/validate", ok(VALID));
    answers("get", "/api/v1/tasks", ok([milk]));
    const { gate } = await open("/search?where=is_ready");
    await screen.findByRole("link", { name: "Buy milk" });
    const release = gate.hold();
    act(() => gate.invalidateLists());
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    await turn();
    expect(lists(sends)).toHaveLength(1);
    act(() => release());
    await waitFor(() => expect(lists(sends)).toHaveLength(2));
  });
});

describe("the address", () => {
  it("keeps each run clause, so Back and Forward bring back the clause and its results", async () => {
    answers("post", "/api/v1/filters/validate", ok(VALID));
    server.use(
      http.get("/api/v1/tasks", ({ request }) =>
        HttpResponse.json(
          new URL(request.url).searchParams.get("where") === "priority = 1" ? [oat] : [milk],
        ),
      ),
    );
    const { router } = await open("/search?where=is_ready");
    await screen.findByRole("link", { name: "Buy milk" });
    const user = userEvent.setup();
    await user.clear(clauseField());
    await user.type(clauseField(), "priority = 1");
    await user.click(screen.getByRole("button", { name: "Run" }));
    await screen.findByRole("link", { name: "Oat milk" });

    await act(() => router.navigate(-1));
    await screen.findByRole("link", { name: "Buy milk" });
    expect(clauseField()).toHaveValue("is_ready");
    expect(screen.queryByRole("link", { name: "Oat milk" })).toBeNull();

    await act(() => router.navigate(1));
    await screen.findByRole("link", { name: "Oat milk" });
    expect(clauseField()).toHaveValue("priority = 1");
  });

  it("brings a title search and its results back after opening a task", async () => {
    answers("get", "/api/v1/tasks", ok([milk]));
    openable(milk);
    const { router } = await open("/search?q=milk");
    await userEvent.setup().click(await screen.findByRole("link", { name: "Buy milk" }));
    expect(router.state.location.pathname).toBe("/task/" + milk.id);
    await screen.findByRole("complementary", { name: "Buy milk" });
    await act(() => router.navigate(-1));
    expect(await screen.findByRole("textbox", { name: "Search titles" })).toHaveValue("milk");
    expect(await screen.findByRole("link", { name: "Buy milk" })).toBeInTheDocument();
  });

  it("brings back the window's place in the results after Back from a task, and only after Back", async () => {
    const many = Array.from({ length: 300 }, (_, i) => task({ title: `Milk ${i + 1}` }));
    answers("get", "/api/v1/tasks", ok(many));
    const target = many[120];
    openable(target);
    // The virtualiser puts the window where the list starts as it mounts.
    const scrolls = vi.spyOn(window, "scrollTo").mockImplementation(() => {});
    const tops = () => scrolls.mock.calls.map(([to]) => (to as ScrollToOptions).top);
    const { router } = await open("/search?q=milk");
    await screen.findByRole("link", { name: "Milk 1" });
    expect(tops()).toEqual([0]);
    scrollWindowTo(39 * 110);
    const link = await screen.findByRole("link", { name: target.title });
    await userEvent.setup().click(link);
    await screen.findByRole("complementary", { name: target.title });
    // The search stays beside the panel, at its place.
    expect(tops()).toEqual([0, 39 * 110]);
    scrolls.mockClear();
    await act(() => router.navigate(-1));
    await screen.findByRole("link", { name: target.title });
    expect(tops()).toEqual([39 * 110]);
    // A search reached afresh, by a link, starts at the top.
    scrolls.mockClear();
    await act(() => router.navigate("/"));
    await act(() => router.navigate("/search?q=milk"));
    await screen.findByRole("link", { name: "Milk 1" });
    expect(tops()).toEqual([0]);
  });
});

describe("the header's search", () => {
  it("goes to /search?q=… on Enter, then gives way to the screen's own field, focused", async () => {
    signedIn();
    atHome();
    answers("get", "/api/v1/tasks", ok([milk]));
    const { router } = renderApp("/");
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: "Search" }), "milk{Enter}");
    const field = await screen.findByRole("textbox", { name: "Search titles" });
    expect(router.state.location.pathname).toBe("/search");
    expect(router.state.location.search).toBe("?q=milk");
    expect(within(screen.getByRole("banner")).queryByRole("textbox")).toBeNull();
    expect(field).toHaveValue("milk");
    expect(field).toHaveFocus();
    await screen.findByRole("link", { name: "Buy milk" });
  });

  it("goes to a clause when what it holds begins with WHERE", async () => {
    signedIn();
    atHome();
    answers("post", "/api/v1/filters/validate", ok(VALID));
    const listed = answers("get", "/api/v1/tasks", ok([milk]));
    const { router } = renderApp("/");
    await userEvent
      .setup()
      .type(await screen.findByRole("textbox", { name: "Search" }), "WHERE is_ready{Enter}");
    await screen.findByRole("link", { name: "Buy milk" });
    expect(new URLSearchParams(router.state.location.search).get("where")).toBe("is_ready");
    expect(listed[0].url.searchParams.get("where")).toBe("is_ready");
  });

  it("is a 44 px button on a phone that opens the search, its field focused", async () => {
    signedIn();
    atHome();
    const { router } = renderApp("/", { layout: "phone" });
    const button = await screen.findByRole("button", { name: "Search" });
    expect(screen.getByRole("banner")).toContainElement(button);
    expect(button).toHaveClass("size-11");
    await userEvent.setup().click(button);
    expect(await screen.findByRole("textbox", { name: "Search titles" })).toHaveFocus();
    expect(router.state.location.pathname).toBe("/search");
  });

  it("is what / focuses: the header's field, or the screen's own on /search", async () => {
    signedIn();
    atHome();
    const { router } = renderApp("/");
    const header = await screen.findByRole("textbox", { name: "Search" });
    act(() => {
      expect(focusSearchField()).toBe(true);
    });
    expect(header).toHaveFocus();
    await act(() => router.navigate("/search"));
    const field = await screen.findByRole("textbox", { name: "Search titles" });
    act(() => {
      expect(focusSearchField()).toBe(true);
    });
    expect(field).toHaveFocus();
  });
});

describe("what is typed", () => {
  it("never reaches the console", async () => {
    const calls = (["log", "info", "warn", "error", "debug"] as const).map((m) =>
      vi.spyOn(console, m),
    );
    answers(
      "post",
      "/api/v1/filters/validate",
      ok({ valid: false, error: { kind: "syntax", message: "syntax error", position: 3 } }),
    );
    answers("get", "/api/v1/tasks", ok([milk]));
    await open("/search");
    const user = userEvent.setup();
    await user.type(titleField(), "secretquery{Enter}");
    await screen.findByRole("link", { name: "Buy milk" });
    await user.click(sqlToggle());
    await user.clear(clauseField());
    await user.type(clauseField(), "secretclause");
    await user.click(screen.getByRole("button", { name: "Run" }));
    await screen.findByRole("alert");
    for (const spy of calls) {
      for (const args of spy.mock.calls) {
        expect(JSON.stringify(args.map(String))).not.toMatch(/secretquery|secretclause/);
      }
    }
  });
});

describe("accessibility", () => {
  it("has one heading, Search, seen by everyone", async () => {
    await open("/search");
    const h1 = screen.getAllByRole("heading", { level: 1 });
    expect(h1).toHaveLength(1);
    expect(h1[0]).toHaveTextContent("Search");
    expect(h1[0]).not.toHaveClass("sr-only");
    expect(screen.getByRole("search", { name: "Search" })).toContainElement(titleField());
  });

  it("is used by keyboard alone, from the field to Run to the rows", async () => {
    answers("post", "/api/v1/filters/validate", ok(VALID));
    answers("get", "/api/v1/tasks", ok([milk, oat]));
    // The rail's counts, read as Tab opens it.
    answers("get", "/api/internal/home", ok(home()));
    await open("/search?where=");
    const user = userEvent.setup();
    const rail = screen.getByRole("navigation", { name: "Go to" });
    const expected = [
      screen.getByRole("link", { name: "Skip to tasks" }),
      screen.getByRole("link", { name: "Gray" }),
      screen.getByRole("button", { name: "Account" }),
      // The rail, after the header and before main.
      ...within(rail).getAllByRole("link"),
      within(rail).getByRole("button", { name: "Keep open" }),
      clauseField(),
      sqlToggle(),
      screen.getByRole("button", { name: "Run" }),
    ];
    for (const el of expected) {
      await user.tab();
      expect(el).toHaveFocus();
    }
    await user.tab({ shift: true });
    await user.tab({ shift: true });
    await user.keyboard("is_ready");
    await user.keyboard("{Control>}{Enter}{/Control}");
    await screen.findByRole("link", { name: "Buy milk" });
    await user.tab();
    await user.tab();
    expect(screen.getByRole("button", { name: "Run" })).toHaveFocus();
    // The clause ran and was accepted: Save as filter… beside Run.
    await user.tab();
    expect(screen.getByRole("button", { name: "Save as filter…" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("checkbox", { name: "Complete “Buy milk”" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("link", { name: "Buy milk" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "More actions for “Buy milk”" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("checkbox", { name: "Complete “Oat milk”" })).toHaveFocus();
  });

  it("has 44 px targets on a phone", async () => {
    answers("get", "/api/v1/tasks", ok([milk]));
    await open("/search?q=milk", "phone");
    await screen.findByRole("link", { name: "Buy milk" });
    expect(titleField()).toHaveClass("min-h-11");
    expect(sqlToggle()).toHaveClass("min-h-11");
    expect(screen.getByRole("checkbox", { name: "Complete “Buy milk”" })).toHaveClass("size-11");
    await userEvent.setup().click(sqlToggle());
    expect(screen.getByRole("button", { name: "Run" })).toHaveClass("min-h-11");
    expect(clauseField()).toHaveClass("min-h-11");
  });

  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
  let never = deferred<Task[]>();
  beforeEach(() => {
    never = deferred<Task[]>();
  });
  const states: Array<[string, string, () => void, () => Promise<unknown>]> = [
    ["help", "/search", () => {}, () => screen.findByText(TITLE_HELP)],
    [
      "loading",
      "/search?q=milk",
      () => answers("get", "/api/v1/tasks", async () => Response.json(await never.promise)),
      () => screen.findByTestId("search-loading"),
    ],
    [
      "results",
      "/search?q=milk",
      () => answers("get", "/api/v1/tasks", ok([milk, oat, done])),
      () => screen.findByRole("link", { name: "Buy milk" }),
    ],
    [
      "none",
      "/search?q=zebra",
      () => answers("get", "/api/v1/tasks", ok([])),
      () => screen.findByText("No titles contain “zebra”."),
    ],
    [
      "refused clause",
      "/search?where=is_ready%20AND%20%F0%9F%98%80",
      () =>
        answers(
          "post",
          "/api/v1/filters/validate",
          ok({ valid: false, error: { kind: "syntax", message: "syntax error", position: 14 } }),
        ),
      () => screen.findByRole("alert"),
    ],
    [
      "failed",
      "/search?where=is_ready",
      () => {
        answers("post", "/api/v1/filters/validate", ok(VALID));
        answers(
          "get",
          "/api/v1/tasks",
          gray(400, "VALIDATION_ERROR", "Invalid filter", {
            fields: { where: ["This filter took too long"] },
          }),
        );
      },
      () => screen.findByRole("alert"),
    ],
  ];
  for (const theme of ["light", "dark"] as const) {
    for (const layout of ["desktop", "phone"] as const) {
      for (const [state, url, arrange, ready] of states) {
        it(`has no violations axe can find (${state}, ${theme}, ${layout})`, async () => {
          setMedia({ dark: theme === "dark" });
          arrange();
          await open(url, layout);
          await ready();
          expect(document.documentElement).toHaveAttribute("data-theme", theme);
          expect((await runAxe(document.body, options)).violations).toEqual([]);
          never.resolve([]);
        });
      }
    }
  }
});
