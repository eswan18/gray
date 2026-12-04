import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";

import { keys } from "@/api/keys";
import type { Home, Task } from "@/api/types.gen";
import { UNDO_WINDOW_MS } from "@/features/complete/undo";
import { home, homeSection, project, task, user as makeUser } from "@/test/fixtures";
import { answers, deferred, gray, ok, type Reply } from "@/test/http";
import { renderApp, type Layout } from "@/test/render";
import { server } from "@/test/server";

// The real task panel in the real shell (slots/task-panel.tsx): its host
// is the app's toaster, report, completion and Task 13's pieces. What the
// panel's own tests reach through a stand-in host is checked here against
// the app as it is put together: the panel's checkbox is a row's
// completion (the same toast, Undo, window and hold), a delete leaves
// focus on a row that stays, and a move answered 404 for a task that is
// gone is told once. And on a phone, one row completes once however many
// times it is swiped and pressed.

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
    http.post("/api/v1/tasks/:id/complete", async ({ params }) => {
      const id = String(params.id);
      seen(`POST complete ${id}`);
      const wait = deferred<void>();
      completions.set(id, wait);
      await wait.promise;
      const t = done(tasks.get(id)!);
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
  };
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
  it("completes the task at once, as its row does: the panel and the row checked, one toast with Undo, the lists held", async () => {
    const s = serve();
    const view = renderApp(`/task/${rent.id}`);
    await waitFor(() => expect(panelLoaded()).toBe(true));
    await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
    vi.useFakeTimers();

    fireEvent.click(boxIn(panel(), "Pay rent"));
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

    // Pay rent's panel, opened meanwhile; its box completes it at once.
    fireEvent.click(within(main()).getByRole("link", { name: "Pay rent" }));
    await settle(panelLoaded);
    fireEvent.click(boxIn(panel(), "Pay rent"));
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

describe("a delete from the panel, in the shell", () => {
  it("leaves focus on the next row, which keeps it once the lists are read again without the task", async () => {
    const s = serve([ok(homeOf(all)), ok(homeOf([plants, stamps]))]);
    const user = userEvent.setup();
    renderApp("/");
    await user.click(await screen.findByRole("link", { name: "Pay rent" }));
    await waitFor(() => expect(panelLoaded()).toBe(true));
    await user.click(within(panel()).getByRole("button", { name: "Delete" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Delete this task?" });
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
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
    const select = within(panel()).getByRole<HTMLSelectElement>("combobox", { name: "Project" });
    await waitFor(() => expect(within(select).getAllByRole("option")).toHaveLength(2));
    s.tasks.delete(rent.id); // deleted elsewhere
    await user.selectOptions(select, "Work");
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
    await waitFor(() => expect(s.homes()).toBeGreaterThanOrEqual(2));
    // Long enough for a second toast to have come, were there one.
    await new Promise((r) => setTimeout(r, 50));
    expect(toastText()).toEqual(["That task was deleted, or the link is out of date."]);
    expect(s.count("POST move")).toBe(1);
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
    // While it is on its way: a second swipe, and a press of the box.
    await swipe(160);
    await step(1_000);
    fireEvent.click(boxIn(main(), "Pay rent"));
    await step(100);
    expect(s.count(`POST complete ${rent.id}`)).toBe(1);
    expect(toastText()).toHaveLength(1);

    s.answer(rent);
    await settle(
      () => view.queryClient.getQueryData<Task>(keys.task(rent.id))?.completed_at === ANSWERED_AT,
    );
    // Answered and completed: neither completes it again.
    await swipe(160);
    await step(1_000);
    fireEvent.click(boxIn(main(), "Pay rent"));
    await step(100);
    expect(s.count(`POST complete ${rent.id}`)).toBe(1);
    expect(toastText()).toHaveLength(1);
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
  });
});
