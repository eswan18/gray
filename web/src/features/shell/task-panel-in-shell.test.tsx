import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";

import { OCCURRENCE_GUARD } from "@/api/history";
import { keys } from "@/api/keys";
import type { RefetchGate } from "@/api/refetch-gate";
import type { Home, Task } from "@/api/types.gen";
import { UNDO_WINDOW_MS } from "@/features/complete/undo";
import { RING_MS } from "@/features/complete/timing";
import { HOME_NAME } from "@/features/home/home-screen";
import { home, homeSection, project, task, user as makeUser } from "@/test/fixtures";
import { answers, deferred, gray, ok, type Reply } from "@/test/http";
import { loadLazyRoutes, renderApp, type Layout } from "@/test/render";
import { server } from "@/test/server";

// The real task panel in the real shell (slots/task-panel.tsx): its host
// is the app's toaster, report, completion and the panel's pieces. What the
// panel's own tests reach through a stand-in host is checked here against
// the app as it is put together: the panel's checkbox is a row's
// completion (the same toast, Undo, window and hold), a delete leaves
// focus on a row that stays, and a move answered 404 for a task that is
// gone is told once. And on a phone, one row completes once however many
// times it is swiped and pressed.

// The search's code, loaded before any test opens a task over it.
beforeAll(loadLazyRoutes);

const TODAY = "2026-12-03";
const ANSWERED_AT = "2026-12-03T10:00:00Z";
const FINANCE = project({ name: "Finance" });
const WORK = project({ name: "Work" });

const at = (title: string) =>
  task({
    title,
    project_id: FINANCE.id,
    project_name: "Finance",
    due_date: TODAY,
    display_due_date: TODAY,
  });
const rent = at("Pay rent");
const plants = at("Water plants");
const stamps = at("Buy stamps");
const all = [rent, plants, stamps];

const homeOf = (tasks: Task[]): Home => home([homeSection({ key: "today", tasks })]);
const done = (t: Task): Task => ({ ...t, completed_at: ANSWERED_AT, updated_at: ANSWERED_AT });

/**
 * The server: the signed-in user, the home (each answer in turn), every
 * task by id (404 once deleted), its comments, the projects and their
 * labels. completes holds each completion's answer until the test gives
 * it; every request is counted.
 */
function serve(homes: Reply[] = [ok(homeOf(all))], layout: Layout = "desktop") {
  const tasks = new Map(all.map((t) => [t.id, t]));
  const count = new Map<string, number>();
  const seen = (key: string) => count.set(key, (count.get(key) ?? 0) + 1);
  const completions = new Map<string, ReturnType<typeof deferred<void>>>();
  const patches = new Map<string, ReturnType<typeof deferred<void>>>();
  /** The occurrence each completion named, in the order sent. */
  const occurrences: (string | null)[] = [];
  let homeAt = 0;
  answers("get", "/api/v1/me", ok(makeUser({ today: TODAY })));
  server.use(
    http.get("/api/internal/home", () => {
      seen("GET home");
      return homes[Math.min(homeAt++, homes.length - 1)]();
    }),
    http.get("/api/v1/tasks/:id", ({ params }) => {
      seen(`GET ${String(params.id)}`);
      const t = tasks.get(String(params.id));
      return t ? HttpResponse.json(t) : gray(404, "NOT_FOUND", "task not found")();
    }),
    http.get("/api/v1/tasks/:id/comments", () => HttpResponse.json([])),
    http.get("/api/v1/tasks/:id/events", () => HttpResponse.json([])),
    http.get("/api/v1/projects", () => HttpResponse.json([FINANCE, WORK])),
    http.get("/api/v1/projects/:id/labels", () => HttpResponse.json([])),
    http.post("/api/v1/tasks/:id/complete", async ({ params, request }) => {
      const id = String(params.id);
      seen(`POST complete ${id}`);
      const body = (await request.json()) as { occurrence_date?: string };
      occurrences.push(body.occurrence_date ?? null);
      const wait = deferred<void>();
      completions.set(id, wait);
      await wait.promise;
      // The server's occurrence guard (ops.CompleteTask): the date named
      // must be the one it holds.
      if ((body.occurrence_date ?? null) !== tasks.get(id)!.due_date) {
        return gray(400, "VALIDATION_ERROR", OCCURRENCE_GUARD)();
      }
      const t = done(tasks.get(id)!);
      tasks.set(id, t);
      return HttpResponse.json(t);
    }),
    http.patch("/api/v1/tasks/:id", async ({ params, request }) => {
      const id = String(params.id);
      seen(`PATCH ${id}`);
      const patch = (await request.json()) as Partial<Task>;
      const wait = deferred<void>();
      patches.set(id, wait);
      await wait.promise;
      const t: Task = { ...tasks.get(id)!, ...patch, updated_at: ANSWERED_AT };
      if (patch.due_date !== undefined) t.display_due_date = patch.due_date;
      tasks.set(id, t);
      return HttpResponse.json(t);
    }),
    http.post("/api/v1/tasks/:id/reopen", ({ params }) => {
      const id = String(params.id);
      seen(`POST reopen ${id}`);
      const t = { ...tasks.get(id)!, completed_at: null };
      tasks.set(id, t);
      return HttpResponse.json(t);
    }),
    http.delete("/api/v1/tasks/:id", ({ params }) => {
      seen("DELETE");
      tasks.delete(String(params.id));
      return new HttpResponse(null, { status: 204 });
    }),
    http.post("/api/v1/tasks/:id/move", ({ params }) => {
      seen("POST move");
      return tasks.has(String(params.id))
        ? gray(409, "CONFLICT", "unexpected")()
        : gray(404, "NOT_FOUND", "task not found")();
    }),
  );
  return {
    tasks,
    layout,
    count: (key: string) => count.get(key) ?? 0,
    homes: () => count.get("GET home") ?? 0,
    /** Answers the completion of t, sent and held. */
    answer: (t: Task) => completions.get(t.id)!.resolve(),
    /** Answers the edit of t, sent and held. */
    answerEdit: (t: Task) => patches.get(t.id)!.resolve(),
    occurrences,
  };
}

/** gate.hold, counted: every hold taken, and every release called. */
function countHolds(gate: RefetchGate) {
  const counts = { holds: 0, releases: 0 };
  const hold = gate.hold.bind(gate);
  vi.spyOn(gate, "hold").mockImplementation(() => {
    counts.holds += 1;
    const release = hold();
    return () => {
      counts.releases += 1;
      release();
    };
  });
  return counts;
}

const main = () => screen.getByRole("main");
const panel = () => screen.getByRole("complementary", { name: "Pay rent" });
const panelLoaded = () =>
  screen.queryByRole("complementary", { name: "Pay rent" }) !== null &&
  screen.queryByRole("heading", { name: "Comments" }) !== null;
const notifications = () => screen.getByRole("region", { name: /^Notifications/ });
const toastText = () =>
  within(notifications())
    .queryAllByRole("listitem")
    .map((li) => li.textContent ?? "");
const undoFor = (title: string) => {
  const item = within(notifications())
    .getAllByRole("listitem")
    .find((li) => li.textContent?.includes(`“${title}”`));
  if (!item) throw new Error(`no toast for ${title}`);
  return within(item).getByRole("button", { name: "Undo" });
};
const boxIn = (where: HTMLElement, title: string) =>
  within(where).getByRole("checkbox", { name: `Complete “${title}”` });

/** Each step its own act, so a navigation (a transition) lands, under the fake clock. */
async function settle(cond: () => boolean) {
  for (let i = 0; ; i++) {
    await act(() => vi.advanceTimersByTimeAsync(0));
    if (cond()) return;
    if (i === 10_000) throw new Error("settle: the condition never held");
    await act(() => vi.advanceTimersToNextTimerAsync());
  }
}
const step = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

describe("the panel's checkbox, in the shell", () => {
  it("completes the task after its ring, as its row does: the panel and the row checked, one toast with Undo, the lists held", async () => {
    const s = serve();
    const view = renderApp(`/task/${rent.id}`);
    await waitFor(() => expect(panelLoaded()).toBe(true));
    await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
    vi.useFakeTimers();

    fireEvent.click(boxIn(panel(), "Pay rent"));
    await step(RING_MS); // its ring goes round; then it is sent
    await step(0);
    // Before the server answers: the panel's box and the row's, both.
    expect(boxIn(panel(), "Pay rent")).toBeChecked();
    expect(boxIn(main(), "Pay rent")).toBeChecked();
    expect(toastText()).toEqual([expect.stringContaining("Completed “Pay rent”")]);
    expect(view.gate.held).toBe(true);
    await settle(() => s.count(`POST complete ${rent.id}`) === 1);

    s.answer(rent);
    await settle(
      () => view.queryClient.getQueryData<Task>(keys.task(rent.id))?.completed_at === ANSWERED_AT,
    );
    expect(boxIn(panel(), "Pay rent")).toBeChecked();
    // A press on the panel's box again sends nothing more.
    fireEvent.click(boxIn(panel(), "Pay rent"));
    await step(UNDO_WINDOW_MS + 1_000);
    await settle(() => s.homes() === 2);
    expect(s.count(`POST complete ${rent.id}`)).toBe(1);
    expect(view.gate.held).toBe(false);
  });

  it("completes while another task's undo window is open: each its own toast and Undo, the lists read once both close", async () => {
    const s = serve();
    const view = renderApp("/");
    await screen.findByRole("link", { name: "Water plants" });
    await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
    vi.useFakeTimers();

    // Water plants, from its row: answered, its window open.
    fireEvent.click(boxIn(main(), "Water plants"));
    await settle(() => s.count(`POST complete ${plants.id}`) === 1);
    s.answer(plants);
    await settle(() => toastText().some((t) => t.includes("Completed “Water plants”")));

    // Pay rent's panel, opened meanwhile; its box completes it after its ring.
    fireEvent.click(within(main()).getByRole("link", { name: "Pay rent" }));
    await settle(panelLoaded);
    fireEvent.click(boxIn(panel(), "Pay rent"));
    await step(RING_MS); // its ring goes round; then it is sent
    await step(0);
    expect(boxIn(panel(), "Pay rent")).toBeChecked();
    expect(boxIn(main(), "Water plants")).toBeChecked();
    await settle(() => s.count(`POST complete ${rent.id}`) === 1);
    s.answer(rent);
    await settle(() => toastText().length === 2);
    expect(undoFor("Water plants")).toBeInTheDocument();

    // Undo Pay rent's: reopened in the panel; Water plants' window still holds the lists.
    fireEvent.click(undoFor("Pay rent"));
    await settle(() => s.count(`POST reopen ${rent.id}`) === 1);
    await settle(() => boxIn(panel(), "Pay rent").getAttribute("aria-checked") === "false");
    expect(s.homes()).toBe(1);
    expect(view.gate.held).toBe(true);

    // Water plants' window closes: the lists are read once, the hold let go.
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
    await step(1_000);
    expect(s.homes()).toBe(2);
    expect(view.gate.held).toBe(false);
    expect(s.count(`POST reopen ${plants.id}`)).toBe(0);
  });
});

describe("a completion while the panel's edit of the task is on its way", () => {
  const TOMORROW = "2026-12-04";

  /**
   * Pay rent's panel open, its due date changed to tomorrow and saved: the
   * edit is sent and held, so the server still holds today. Then the fake
   * clock, and the gate's holds counted.
   */
  async function editing(homes?: Reply[]) {
    const s = serve(homes);
    const view = renderApp(`/task/${rent.id}`);
    await waitFor(() => expect(panelLoaded()).toBe(true));
    await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
    const user = userEvent.setup();
    await user.click(within(panel()).getByRole("button", { name: /^Due: .*, change$/ }));
    const due = screen.getByRole("dialog", { name: "Due" });
    await user.click(within(due).getByRole("button", { name: /^Tomorrow / }));
    await waitFor(() => expect(s.count(`PATCH ${rent.id}`)).toBe(1));
    await user.click(within(due).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Due" })).toBeNull());
    const counts = countHolds(view.gate);
    vi.useFakeTimers();
    return { s, view, counts };
  }

  /** Waits its turn, then names the occurrence the server answered with, and completes; one hold, released once. */
  async function completesInTurn(where: () => HTMLElement) {
    const { s, view, counts } = await editing();

    fireEvent.click(boxIn(where(), "Pay rent"));
    await step(RING_MS); // its ring goes round; then it is sent
    await step(0);
    // Once the ring has gone round, as always: both boxes checked, the toast, the lists held.
    expect(boxIn(panel(), "Pay rent")).toBeChecked();
    expect(boxIn(main(), "Pay rent")).toBeChecked();
    expect(toastText()).toEqual([expect.stringContaining("Completed “Pay rent”")]);
    expect(view.gate.held).toBe(true);
    // But the completion waits for the edit's answer.
    await step(1_000);
    expect(s.count(`POST complete ${rent.id}`)).toBe(0);

    s.answerEdit(rent);
    await settle(() => s.count(`POST complete ${rent.id}`) === 1);
    // The edit answered with the task open: still shown completed.
    expect(boxIn(panel(), "Pay rent")).toBeChecked();
    expect(boxIn(main(), "Pay rent")).toBeChecked();
    // The occurrence named is the one the server now holds.
    expect(s.occurrences).toEqual([TOMORROW]);

    s.answer(rent);
    await settle(
      () => view.queryClient.getQueryData<Task>(keys.task(rent.id))?.completed_at === ANSWERED_AT,
    );
    expect(toastText()).toEqual([expect.stringContaining("Completed “Pay rent”")]);
    expect(undoFor("Pay rent")).toBeInTheDocument();
    expect(s.tasks.get(rent.id)?.completed_at).toBe(ANSWERED_AT);
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
    expect(view.gate.held).toBe(false);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  }

  it("from the panel's checkbox, waits for the edit and names the date it saved", async () => {
    await completesInTurn(panel);
  });

  it("from the task's row beside the panel, waits for the edit and names the date it saved", async () => {
    await completesInTurn(main);
  });

  it("is put back as the server has it when refused after the wait, the edit kept, the hold released once", async () => {
    // The lists' read after the refusal is held, so the row can be seen before it.
    const reread = deferred<void>();
    const { s, view, counts } = await editing([
      ok(homeOf(all)),
      async () => {
        await reread.promise;
        return ok(homeOf(all))();
      },
    ]);
    fireEvent.click(boxIn(panel(), "Pay rent"));
    await step(RING_MS); // its ring goes round; then it is sent
    await step(0);
    s.answerEdit(rent);
    await settle(() => s.count(`POST complete ${rent.id}`) === 1);
    // Someone else completed today's occurrence and the next is already set: refused.
    s.tasks.set(rent.id, { ...s.tasks.get(rent.id)!, due_date: "2026-12-05" });
    s.answer(rent);
    await settle(() => toastText().some((t) => t.includes(OCCURRENCE_GUARD)));
    expect(boxIn(panel(), "Pay rent")).not.toBeChecked();
    expect(boxIn(main(), "Pay rent")).not.toBeChecked();
    // The row shows the server's answer to the edit, not the task as it
    // was when the box was pressed (an edit then still unanswered).
    const row = view.queryClient
      .getQueryData<Home>(keys.home)
      ?.sections.flatMap((sec) => sec.tasks)
      .find((t) => t.id === rent.id);
    expect(row).toMatchObject({ due_date: TOMORROW, completed_at: null, updated_at: ANSWERED_AT });
    await settle(() => s.homes() === 2);
    reread.resolve();
    await settle(() => view.queryClient.isFetching() === 0);
    expect(view.gate.held).toBe(false);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });
});

describe("a task opened by a short reference, as the CLI prints it", () => {
  /** The server's GET /tasks/{ref}: a whole id, or a prefix of one. */
  function resolveRefs(s: ReturnType<typeof serve>) {
    server.use(
      http.get("/api/v1/tasks/:ref", ({ params }) => {
        const ref = String(params.ref);
        const t = [...s.tasks.values()].find((x) => x.id.startsWith(ref));
        return t ? HttpResponse.json(t) : gray(404, "NOT_FOUND", "task not found")();
      }),
    );
  }

  it("moves the address to the task's whole id, so the panel shows every edit once answered", async () => {
    const s = serve();
    resolveRefs(s);
    const short = rent.id.slice(0, 8);
    const view = renderApp(`/task/${short}`);
    await waitFor(() => expect(view.router.state.location.pathname).toBe(`/task/${rent.id}`));
    // Replaced, not pushed: Back does not come back to the short address.
    expect(view.router.state.historyAction).toBe("REPLACE");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Title: Pay rent, change" }));
    const input = within(panel()).getByRole("textbox", { name: "Title" });
    await user.clear(input);
    await user.type(input, "Pay rent now{Enter}");
    await waitFor(() => expect(s.count(`PATCH ${rent.id}`)).toBe(1));
    s.answerEdit(rent);
    await waitFor(() =>
      expect(view.queryClient.getQueryData<Task>(keys.task(rent.id))?.title).toBe("Pay rent now"),
    );
    // The panel shows the server's answer, and still does once every read is done.
    await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
    expect(screen.getByRole("complementary", { name: "Pay rent now" })).toBeInTheDocument();
    expect(
      within(panel2("Pay rent now")).getByRole("button", { name: "Title: Pay rent now, change" }),
    ).toBeInTheDocument();
  });

  it.each(["desktop", "phone"] as const)(
    "closes to the home in the address's place when the short address was where it started (%s)",
    async (layout) => {
      const s = serve([ok(homeOf(all))], layout);
      resolveRefs(s);
      const view = renderApp(`/task/${rent.id.slice(0, 8)}`, { layout });
      await waitFor(() => expect(view.router.state.location.pathname).toBe(`/task/${rent.id}`));
      await screen.findByRole("button", { name: "Title: Pay rent, change" });
      const user = userEvent.setup();
      await user.click(screen.getByRole("button", { name: "Close" }));
      await waitFor(() => expect(view.router.state.location.pathname).toBe("/"));
      // In the app, and in the task's place: Back has no task to bring back.
      expect(view.router.state.historyAction).toBe("REPLACE");
      await act(() => view.router.navigate(-1));
      expect(view.router.state.location.pathname).toBe("/");
    },
  );
});

const panel2 = (title: string) => screen.getByRole("complementary", { name: title });

describe("an edit in a panel opened by its address, while the home is first read", () => {
  it("leaves that first read alone, so the home shows once it is answered", async () => {
    const first = deferred<void>();
    const s = serve([
      async () => {
        await first.promise;
        return ok(homeOf(all))();
      },
    ]);
    const view = renderApp(`/task/${rent.id}`);
    await waitFor(() => expect(panelLoaded()).toBe(true));
    expect(s.homes()).toBe(1);
    // Another task's undo window, as it were: no list is read again after
    // the edit, so only the first read can show the home.
    const release = view.gate.hold();
    const user = userEvent.setup();
    await user.click(within(panel()).getByRole("button", { name: "Title: Pay rent, change" }));
    const input = within(panel()).getByRole("textbox", { name: "Title" });
    await user.clear(input);
    await user.type(input, "Pay rent now{Enter}");
    await waitFor(() => expect(s.count(`PATCH ${rent.id}`)).toBe(1));
    s.answerEdit(rent);
    first.resolve();
    // The home's rows, the edited one among them, not its loading bars for good.
    expect(await within(main()).findByRole("link", { name: "Water plants" })).toBeInTheDocument();
    expect(screen.queryByTestId("home-loading")).toBeNull();
    expect(s.homes()).toBe(1);
    release();
    await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
  });
});

describe("a delete from the panel, in the shell", () => {
  it("leaves focus on the next row, which keeps it once the lists are read again without the task", async () => {
    const s = serve([ok(homeOf(all)), ok(homeOf([plants, stamps]))]);
    const user = userEvent.setup();
    const view = renderApp("/");
    await user.click(await screen.findByRole("link", { name: "Pay rent" }));
    await waitFor(() => expect(panelLoaded()).toBe(true));
    await user.click(within(panel()).getByRole("button", { name: "Delete" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Delete this task?" });
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
    // Closed as Close closes it: back to the list, no entry left for the
    // deleted task.
    expect(view.router.state.location.pathname).toBe("/");
    expect(view.router.state.historyAction).toBe("POP");
    const next = screen.getByRole("link", { name: "Water plants" });
    await waitFor(() => expect(document.activeElement?.outerHTML).toBe(next.outerHTML));
    // The lists, read again, no longer hold the task: focus stays put.
    await waitFor(() => expect(screen.queryByRole("link", { name: "Pay rent" })).toBeNull());
    expect(s.homes()).toBe(2);
    expect(next).toHaveFocus();
    expect(next.isConnected).toBe(true);
    expect(toastText()).toEqual([expect.stringContaining("Deleted “Pay rent”")]);
  });
});

describe("a move answered 404, in the shell", () => {
  it("says only that the task is gone, once, when it was the task that went", async () => {
    const s = serve([ok(homeOf(all)), ok(homeOf([plants, stamps]))]);
    const user = userEvent.setup();
    renderApp(`/task/${rent.id}`);
    await waitFor(() => expect(panelLoaded()).toBe(true));
    await user.click(within(panel()).getByRole("button", { name: /^Project: .*, change$/ }));
    const list = () => screen.getByRole("listbox", { name: "Project" });
    // The two projects, and "New project…".
    await waitFor(() => expect(within(list()).getAllByRole("option")).toHaveLength(3));
    s.tasks.delete(rent.id); // deleted elsewhere
    await user.click(within(list()).getByRole("option", { name: "Work" }));
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
    await waitFor(() => expect(s.homes()).toBeGreaterThanOrEqual(2));
    // Long enough for a second toast to have come, were there one.
    await new Promise((r) => setTimeout(r, 50));
    expect(toastText()).toEqual(["That task was deleted, or the link is out of date."]);
    expect(s.count("POST move")).toBe(1);
  });
});

describe("a repeating task completed from its panel", () => {
  it("shows its next occurrence in the panel once answered, open, its box waiting until the window closes, while its row has gone", async () => {
    const gas = {
      ...at("Pay the gas bill"),
      is_recurring: true,
      rrule: "FREQ=WEEKLY",
      repeat_mode: "schedule" as const,
    };
    const next: Task = { ...gas, due_date: "2026-12-10", display_due_date: "2026-12-10" };
    const s = serve([ok(homeOf([...all, gas]))]);
    s.tasks.set(gas.id, gas);
    server.use(http.post(`/api/v1/tasks/${gas.id}/complete`, () => HttpResponse.json(next)));
    const view = renderApp(`/task/${gas.id}`);
    const gasPanel = () => screen.getByRole("complementary", { name: "Pay the gas bill" });
    await waitFor(() =>
      expect(within(gasPanel()).getByRole("heading", { name: "Comments" })).toBeVisible(),
    );
    await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
    vi.useFakeTimers();

    fireEvent.click(boxIn(gasPanel(), "Pay the gas bill"));
    await step(RING_MS);
    await settle(
      () => view.queryClient.getQueryData<Task>(keys.task(gas.id))?.due_date === next.due_date,
    );
    await step(0);
    // The series goes on: the panel is the task as the server now has it,
    // open, due on its next date, its box waiting while Undo is offered.
    expect(boxIn(gasPanel(), "Pay the gas bill")).not.toBeChecked();
    expect(boxIn(gasPanel(), "Pay the gas bill")).toBeDisabled();
    expect(gasPanel()).toHaveTextContent("10 Dec");
    expect(toastText()).toEqual([expect.stringContaining("Next due")]);
    // Its row leaves as a one-off's, never showing that date in Today.
    await step(2_000);
    expect(within(main()).queryByRole("link", { name: "Pay the gas bill" })).toBeNull();
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
    expect(boxIn(gasPanel(), "Pay the gas bill")).toBeEnabled();
    await step(3_000);
  });
});

describe("on a phone, a row already completing", () => {
  it("is completed once, however often it is swiped and pressed", async () => {
    const s = serve([ok(homeOf(all))], "phone");
    const view = renderApp("/", { layout: "phone" });
    const link = await screen.findByRole("link", { name: "Pay rent" });
    await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
    const row = link.closest<HTMLElement>("[data-swipe-row]")!;
    vi.spyOn(row, "getBoundingClientRect").mockReturnValue(new DOMRect(16, 100, 300, 52));
    vi.useFakeTimers();

    /** A touch swipe right of dx, in 4 px steps 16 ms apart: a drag, never a flick. */
    const swipe = async (dx: number) => {
      const p = { pointerId: 1, pointerType: "touch", isPrimary: true, button: 0, clientY: 120 };
      fireEvent.pointerDown(row, { ...p, clientX: 100 });
      for (let x = 4; x <= dx; x += 4) {
        await step(16);
        fireEvent.pointerMove(row, { ...p, button: -1, clientX: 100 + x });
      }
      fireEvent.pointerUp(row, { ...p, clientX: 100 + dx });
      await step(0);
    };

    await swipe(160);
    await settle(() => s.count(`POST complete ${rent.id}`) === 1);
    expect(boxIn(main(), "Pay rent")).toBeChecked();
    // While it is on its way, its row still checked before it leaves: a
    // second swipe, and a press of the box.
    await swipe(160);
    await step(300);
    fireEvent.click(boxIn(main(), "Pay rent"));
    await step(100);
    expect(s.count(`POST complete ${rent.id}`)).toBe(1);
    expect(toastText()).toHaveLength(1);

    s.answer(rent);
    await settle(
      () => view.queryClient.getQueryData<Task>(keys.task(rent.id))?.completed_at === ANSWERED_AT,
    );
    // Answered and completed, and its row gone with its check and hold:
    // nothing is left to swipe or press.
    await step(1_000);
    expect(within(main()).queryByRole("link", { name: "Pay rent" })).toBeNull();
    expect(s.count(`POST complete ${rent.id}`)).toBe(1);
    expect(toastText()).toHaveLength(1);
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
  });
});

describe("a task the panel cannot show", () => {
  // A task the server sent malformed (labels null): the panel's render
  // throws. React reports it on the console; the test keeps that quiet.
  const broken = { ...rent, labels: null, label_ids: null } as unknown as Task;

  it.each(["desktop", "phone"] as const)(
    "says so in the task's place and leaves the home (%s)",
    async (layout) => {
      vi.spyOn(console, "error").mockImplementation(() => {});
      const s = serve([ok(homeOf(all))], layout);
      s.tasks.set(rent.id, broken);
      const view = renderApp(`/task/${rent.id}`, { layout });
      expect(await screen.findByRole("heading", { name: "Couldn't show this task" })).toBeVisible();
      if (layout === "desktop") {
        // The home is still there beside it, its rows in reach.
        expect(await within(main()).findByRole("link", { name: "Water plants" })).toBeVisible();
        expect(screen.queryByRole("heading", { name: "Something went wrong" })).toBeNull();
      }
      const user = userEvent.setup();
      await user.click(screen.getByRole("button", { name: "Close" }));
      await waitFor(() => expect(view.router.state.location.pathname).toBe("/"));
      expect(await within(main()).findByRole("link", { name: "Water plants" })).toBeVisible();
    },
  );
});

describe("on a phone, the task's sheet in the shell", () => {
  const sheetOf = (title: string) => screen.getByRole("dialog", { name: title });
  const sheetLoaded = (title: string) =>
    screen.queryByRole("dialog", { name: title }) !== null &&
    screen.queryByRole("heading", { name: "Comments" }) !== null;

  it("opens over the home from a row, which is behind it and out of reach, and closes back to it", async () => {
    serve([ok(homeOf(all))], "phone");
    const view = renderApp("/", { layout: "phone" });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Pay rent" }));
    expect(view.router.state.location.pathname).toBe(`/task/${rent.id}`);
    await waitFor(() => expect(sheetLoaded("Pay rent")).toBe(true));
    // The home is behind it, out of reach, the header too.
    expect(screen.getByRole("link", { name: "Water plants", hidden: true })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Water plants" })).toBeNull();
    expect(screen.queryByRole("banner")).toBeNull();
    expect(document.title).toBe("Pay rent · Gray");

    await user.click(within(sheetOf("Pay rent")).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(view.router.state.location.pathname).toBe("/"));
    expect(screen.getByRole("link", { name: "Water plants" })).toBeInTheDocument();
    expect(document.title).toBe(`${HOME_NAME} · Gray`);
  });

  it("opens from the search over the search, as it was, and Back brings back the search with focus on the row", async () => {
    serve([ok(homeOf(all))], "phone");
    const lists = answers("get", "/api/v1/tasks", ok([rent, plants]));
    const view = renderApp("/search?q=a", { layout: "phone" });
    const user = userEvent.setup();
    const row = await screen.findByRole("link", { name: "Pay rent" });
    // The results grown old, as a minute's reading leaves them.
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.now() + 60_000);
    await user.click(row);
    await waitFor(() => expect(sheetLoaded("Pay rent")).toBe(true));
    // Nobody looks at them behind the sheet: they are not read again.
    expect(lists).toHaveLength(1);
    // Behind it the search, its words and its results, not the home.
    expect(screen.getByRole("textbox", { name: "Search titles", hidden: true })).toHaveValue("a");
    expect(screen.getByRole("link", { name: "Water plants", hidden: true })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: HOME_NAME, hidden: true })).toBeNull();
    // The task names the page; the search behind it does not.
    expect(document.title).toBe("Pay rent · Gray");

    await act(() => view.router.navigate(-1));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(view.router.state.location.search).toBe("?q=a");
    expect(screen.getByRole("textbox", { name: "Search titles" })).toHaveValue("a");
    // The search itself, shown again, reads them as ever.
    await waitFor(() => expect(lists).toHaveLength(2));
    await waitFor(() => expect(screen.getByRole("link", { name: "Pay rent" })).toHaveFocus());
    expect(document.title).toBe("Search · Gray");
  });

  it("shows the home behind a task whose address the app was opened at", async () => {
    serve([ok(homeOf(all))], "phone");
    renderApp(`/task/${rent.id}`, { layout: "phone" });
    await waitFor(() => expect(sheetLoaded("Pay rent")).toBe(true));
    expect(
      await screen.findByRole("heading", { name: HOME_NAME, hidden: true }),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Water plants", hidden: true })).toBeInTheDocument();
  });

  it("completes from its checkbox with the toast's Undo in reach above it, a press there leaving it open", async () => {
    const s = serve([ok(homeOf(all))], "phone");
    const view = renderApp(`/task/${rent.id}`, { layout: "phone" });
    await waitFor(() => expect(sheetLoaded("Pay rent")).toBe(true));
    await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
    vi.useFakeTimers();

    fireEvent.click(boxIn(sheetOf("Pay rent"), "Pay rent"));
    await settle(() => s.count(`POST complete ${rent.id}`) === 1);
    s.answer(rent);
    await settle(
      () => view.queryClient.getQueryData<Task>(keys.task(rent.id))?.completed_at === ANSWERED_AT,
    );
    // The notifications are not hidden by the sheet, as the page behind it is.
    const undo = undoFor("Pay rent");
    fireEvent.pointerDown(undo, { pointerType: "touch", isPrimary: true, button: 0 });
    fireEvent.pointerUp(undo, { pointerType: "touch", isPrimary: true, button: 0 });
    fireEvent.click(undo);
    await settle(() => s.count(`POST reopen ${rent.id}`) === 1);
    await step(100);
    expect(sheetOf("Pay rent")).toBeInTheDocument();
    expect(view.router.state.location.pathname).toBe(`/task/${rent.id}`);
    await step(UNDO_WINDOW_MS);
  });
});

// One close for both layouts (task-route.tsx): the desktop's panel as the
// phone's sheet goes back to the list it was opened from, leaving history
// as it was before the task opened.
describe.each(["desktop", "phone"] as const)("closing a task in the shell (%s)", (layout) => {
  /** The panel, or the sheet, named by the task's title. */
  const role = layout === "phone" ? "dialog" : "complementary";
  const theTask = (title: string) => screen.getByRole(role, { name: title });
  const loaded = (title: string) =>
    screen.queryByRole(role, { name: title }) !== null &&
    screen.queryByRole("heading", { name: "Comments" }) !== null;

  it("goes back to the list from a row, leaving no entry for Back to open it again; Forward opens it, Back closes it", async () => {
    serve([ok(homeOf(all))], layout);
    const view = renderApp("/", { layout });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Pay rent" }));
    await waitFor(() => expect(loaded("Pay rent")).toBe(true));
    await user.click(within(theTask("Pay rent")).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(view.router.state.location.pathname).toBe("/"));
    // Gone back, not on to a new "/": Back from here leaves the home.
    expect(view.router.state.historyAction).toBe("POP");
    await waitFor(() => expect(screen.getByRole("link", { name: "Pay rent" })).toHaveFocus());
    // Forward opens it again, and Back closes it.
    await act(() => view.router.navigate(1));
    expect(view.router.state.location.pathname).toBe(`/task/${rent.id}`);
    await waitFor(() => expect(loaded("Pay rent")).toBe(true));
    await act(() => view.router.navigate(-1));
    await waitFor(() => expect(screen.queryByRole(role)).toBeNull());
    expect(view.router.state.location.pathname).toBe("/");
  });

  it("goes back to the search it was opened from, as it was, with focus on the task's row", async () => {
    serve([ok(homeOf(all))], layout);
    answers("get", "/api/v1/tasks", ok([rent, plants]));
    const view = renderApp("/search?q=a", { layout });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Pay rent" }));
    await waitFor(() => expect(loaded("Pay rent")).toBe(true));
    await user.click(within(theTask("Pay rent")).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(view.router.state.location.search).toBe("?q=a"));
    expect(view.router.state.location.pathname).toBe("/search");
    expect(view.router.state.historyAction).toBe("POP");
    expect(screen.getByRole("textbox", { name: "Search titles" })).toHaveValue("a");
    await waitFor(() => expect(screen.getByRole("link", { name: "Pay rent" })).toHaveFocus());
    expect(document.title).toBe("Search · Gray");
  });
});

// On desktop the rows stay in reach beside the panel (from 1,100 px): a
// row opens its task in the open one's place, so that one Close, or one
// Back, returns to the list, never to the task opened before it.
describe("on desktop, a task opened while another is open", () => {
  const loadedIn = (title: string) =>
    screen.queryByRole("complementary", { name: title }) !== null &&
    screen.queryByRole("heading", { name: "Comments" }) !== null;

  it("takes the open one's place in history: Close returns to the list, and Forward to the task last open", async () => {
    serve();
    const view = renderApp("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Pay rent" }));
    await waitFor(() => expect(loadedIn("Pay rent")).toBe(true));
    await user.click(within(main()).getByRole("link", { name: "Water plants" }));
    await waitFor(() => expect(view.router.state.location.pathname).toBe(`/task/${plants.id}`));
    expect(view.router.state.historyAction).toBe("REPLACE");
    await waitFor(() => expect(loadedIn("Water plants")).toBe(true));

    await user.click(within(panel2("Water plants")).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(view.router.state.location.pathname).toBe("/"));
    expect(view.router.state.historyAction).toBe("POP");
    await waitFor(() =>
      expect(within(main()).getByRole("link", { name: "Water plants" })).toHaveFocus(),
    );
    await act(() => view.router.navigate(1));
    expect(view.router.state.location.pathname).toBe(`/task/${plants.id}`);
    await waitFor(() => expect(loadedIn("Water plants")).toBe(true));
  });

  it("keeps where the app started: one opened over the task the app was opened at closes to the home in its place", async () => {
    serve();
    const view = renderApp(`/task/${rent.id}`);
    await waitFor(() => expect(loadedIn("Pay rent")).toBe(true));
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Water plants" }));
    await waitFor(() => expect(view.router.state.location.pathname).toBe(`/task/${plants.id}`));
    expect(view.router.state.historyAction).toBe("REPLACE");
    await waitFor(() => expect(loadedIn("Water plants")).toBe(true));
    await user.click(within(panel2("Water plants")).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(view.router.state.location.pathname).toBe("/"));
    // Not back out of the app: the home took the task's place.
    expect(view.router.state.historyAction).toBe("REPLACE");
  });
});
