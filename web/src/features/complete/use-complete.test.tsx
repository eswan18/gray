import { useQuery } from "@tanstack/react-query";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import axe from "axe-core";
import userEvent from "@testing-library/user-event";
import { http } from "msw";

import { NOT_FOUND_MESSAGE } from "@/lib/report";
import { OCCURRENCE_GUARD } from "@/api/history";
import { keys } from "@/api/keys";
import type { RefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { Home, Task, TaskEvent } from "@/api/types.gen";
import { completionsOf } from "@/features/complete/completions";
import {
  CHECK_MS,
  COLLAPSE_MS,
  HOLD_MS,
  REDUCED_HOLD_MS,
  RING_MS,
} from "@/features/complete/timing";
import { complete, useComplete } from "@/features/complete/use-complete";
import { ADVANCED_MS, UNDO_WINDOW_MS } from "@/features/complete/undo";
import { HomeScreen } from "@/features/home/home-screen";
import { home, homeSection, task, user as makeUser } from "@/test/fixtures";
import { answers, deferred, gray, ok, timeout, until, type Reply } from "@/test/http";
import { setMedia } from "@/test/media";
import { renderApp, renderWithProviders } from "@/test/render";
import { server } from "@/test/server";
import { Toaster } from "@/ui/toast";
import { DEFAULT_DURATION_MS } from "@/ui/toast-store";
import { RoundCheck } from "@/ui/round-check";

// Completion from a row, with undo. A
// press rings first (RING_MS), sending nothing, and a second press then
// cancels; then the row is checked and the completion sent; the rows leave
// together, HOLD_MS after the last check has drawn (CHECK_MS), a one-off's
// collapsing (COLLAPSE_MS), a repeating task's as a one-off's. Undo
// is offered for UNDO_WINDOW_MS from the answer, and is sent only once the
// completion has been answered; and no task list is read again until the
// window closes or the undo is done, since reading one runs the server's
// roll-forward, after which it may refuse the undo. Every test runs on the fake clock once the home is
// shown, and counts the refetch gate's holds and releases: a hold never
// released would freeze every list.

const TODAY = "2026-12-03";
const TOMORROW = "2026-12-04";
const ANSWERED_AT = "2026-12-03T10:00:00Z";
const HOME = "/api/internal/home";

const plants = task({ title: "Water plants", due_date: TODAY, display_due_date: TODAY });
const rent = task({
  title: "Pay rent",
  due_date: TODAY,
  display_due_date: TODAY,
  is_recurring: true,
  rrule: "FREQ=DAILY",
  repeat_mode: "schedule",
});
const book = task({ title: "Read a book" }); // undated: its completion is sent once
const stamps = task({ title: "Buy stamps", due_date: TODAY, display_due_date: TODAY });
const hinge = task({ title: "Fix the hinge", due_date: TODAY, display_due_date: TODAY });

const before = (): Home =>
  home([
    homeSection({ key: "today", tasks: [plants, rent, stamps, hinge] }),
    homeSection({ key: "ready", tasks: [book] }),
  ]);
const without = (...gone: Task[]): Home =>
  home([
    homeSection({
      key: "today",
      tasks: [plants, rent, stamps, hinge].filter((t) => !gone.includes(t)),
    }),
    homeSection({ key: "ready", tasks: [book].filter((t) => !gone.includes(t)) }),
  ]);

const done = (t: Task): Task => ({ ...t, completed_at: ANSWERED_AT, updated_at: ANSWERED_AT });
const rentNext: Task = { ...rent, due_date: TOMORROW, display_due_date: TOMORROW };

const completeOf = (t: Task) => `/api/v1/tasks/${t.id}/complete`;
const reopenOf = (t: Task) => `/api/v1/tasks/${t.id}/reopen`;

type Sent = { method: string; path: string; at: number };

/**
 * The server: each route answers its requests in turn, the last answer for
 * every one after, and every request is written down in the order the
 * server sees it, with the fake clock's time.
 */
function serve() {
  const sent: Sent[] = [];
  const route = (method: "get" | "post", path: string, ...replies: Reply[]) => {
    let i = 0;
    server.use(
      http[method](path, ({ request }) => {
        sent.push({ method: request.method, path: new URL(request.url).pathname, at: Date.now() });
        return replies[Math.min(i++, replies.length - 1)]();
      }),
    );
  };
  const count = (method: string, path: string) =>
    sent.filter((s) => s.method === method && s.path === path).length;
  const homes = () => count("GET", HOME);
  return { sent, route, count, homes };
}

/** A reply held until the test gives it. */
function later<T>() {
  const d = deferred<T>();
  const reply: Reply = async () => Response.json(await d.promise);
  return { ...d, reply };
}

/** The gate each test counts, checked when it ends. */
let counted: { gate: RefetchGate; counts: { holds: number; releases: number } } | null = null;

// Whatever path a test takes, it ends with every hold released, each once:
// a hold left behind would freeze every list for good.
afterEach(() => {
  const c = counted;
  counted = null;
  if (!c) return;
  expect(c.counts.releases, "releases, as many as holds").toBe(c.counts.holds);
  expect(c.gate.held, "the gate, free").toBe(false);
});

/** gate.hold, counted: how many holds were taken and how many of their releases were called. */
function countHolds(gate: RefetchGate) {
  const counts = { holds: 0, releases: 0 };
  counted = { gate, counts };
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

/** The home and the toasts, shown; then the fake clock. */
async function open(s: ReturnType<typeof serve>, homeReplies: Reply[] = [ok(before())]) {
  answers("get", "/api/v1/me", ok(makeUser()));
  s.route("get", HOME, ...homeReplies);
  const view = renderWithProviders(
    <>
      <main aria-label="Tasks">
        <HomeScreen />
      </main>
      <Toaster />
    </>,
  );
  const counts = countHolds(view.gate);
  await screen.findByRole("link", { name: "Water plants" });
  await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
  vi.useFakeTimers();
  return { ...view, counts };
}

const step = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
const settle = (done: () => boolean) => act(() => until(done));

const box = (title: string) => screen.getByRole("checkbox", { name: `Complete “${title}”` });
const link = (title: string) => screen.queryByRole("link", { name: title });
const notifications = () => screen.getByRole("region", { name: /^Notifications/ });
const toasts = () => within(notifications()).queryAllByRole("listitem");
const toastText = () => toasts().map((li) => li.textContent ?? "");
const undoButton = (n = 0) => within(notifications()).getAllByRole("button", { name: "Undo" })[n];

/** The task as the cached home has it now. */
function cached(qc: { getQueryData<T>(key: readonly unknown[]): T | undefined }, id: string) {
  return qc
    .getQueryData<Home>(keys.home)
    ?.sections.flatMap((s) => s.tasks)
    .find((t) => t.id === id);
}

/** The task's own key: the server's answer, which a repeating task's rows show only once the window closes. */
function answered(qc: { getQueryData<T>(key: readonly unknown[]): T | undefined }, id: string) {
  return qc.getQueryData<Task>(keys.task(id));
}

/** The row of title, as it is on the page: null once it has left. */
const rowOf = (title: string) => link(title)?.closest("li") ?? null;
/** Whether title's row is collapsing now. */
const collapsing = (title: string) => rowOf(title)?.classList.contains("grid-rows-[0fr]") ?? false;
/** The ring sweeping round title's box, if drawn. */
const sweep = (title: string) => box(title).querySelector<SVGElement>("[data-sweep]");

/** The animation an element's own style gives it: its name and duration. */
const animation = (el: HTMLElement | SVGElement | null) => [
  el?.style.animationName ?? "",
  el?.style.animationDuration ?? "",
];

/** Presses the row's checkbox, and runs the clock until the completion has reached the server. */
async function press(s: ReturnType<typeof serve>, t: Task) {
  const sent = s.count("POST", completeOf(t));
  fireEvent.click(box(t.title));
  await settle(() => s.count("POST", completeOf(t)) > sent);
}

describe("completing from a row", () => {
  it("rings first, sending nothing, then checks the box, strikes the title and sends, and offers Undo", async () => {
    const s = serve();
    const answer = later<Task>();
    s.route("post", completeOf(plants), answer.reply);
    const { gate, counts } = await open(s);
    fireEvent.click(box("Water plants"));
    // The ring: the box says checked, and nothing is sent, held or said.
    expect(box("Water plants")).toBeChecked();
    expect(box("Water plants")).not.toHaveAttribute("aria-readonly");
    expect(animation(sweep("Water plants"))).toEqual(["gray-sweep", `${RING_MS}ms`]);
    expect(link("Water plants")).not.toHaveClass("line-through");
    await step(RING_MS - 1);
    expect(s.count("POST", completeOf(plants))).toBe(0);
    expect(counts.holds).toBe(0);
    expect(toasts()).toHaveLength(0);

    await step(1);
    await settle(() => s.count("POST", completeOf(plants)) === 1);
    expect(gate.held).toBe(true);
    // The check: filled, its tick drawn after the fill, the title muted and
    // struck over the same time, the box read only.
    expect(animation(sweep("Water plants"))).toEqual(["", ""]);
    expect(box("Water plants")).toBeChecked();
    expect(box("Water plants")).toHaveAttribute("aria-readonly", "true");
    const fill = box("Water plants").querySelector<SVGElement>("[data-fill]")!;
    expect(fill.style.transform).toBe("scale(1)");
    expect(fill.style.transition).toBe(`transform ${CHECK_MS * 0.45}ms ease-out`);
    const tick = box("Water plants").querySelector<SVGElement>("[data-tick]")!;
    expect(tick.style.transition).toContain(`${CHECK_MS * 0.45}ms`);
    expect(link("Water plants")).toHaveClass("line-through", "text-muted");
    expect(animation(link("Water plants"))).toEqual(["gray-strike", `${CHECK_MS}ms`]);
    expect(toastText()).toEqual([expect.stringContaining("Completed “Water plants”")]);
    expect(undoButton()).toBeVisible();
    // The checkbox keeps its name, as the end-to-end suite finds it.
    expect(box("Water plants")).toHaveAccessibleName("Complete “Water plants”");
    answer.resolve(done(plants));
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
  });

  it("cancels on a second press while the ring sweeps: nothing sent, held or said", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const { counts } = await open(s);
    fireEvent.click(box("Water plants"));
    await step(RING_MS - 100);
    fireEvent.click(box("Water plants"));
    expect(box("Water plants")).not.toBeChecked();
    expect(sweep("Water plants")).toBeNull();
    await step(60_000);
    expect(s.count("POST", completeOf(plants))).toBe(0);
    expect(counts.holds).toBe(0);
    expect(toasts()).toHaveLength(0);
    expect(link("Water plants")).not.toHaveClass("line-through");
    expect(s.homes()).toBe(1);
  });

  it("takes a one-off's row away after its check and hold, reads the lists once when the window closes, and never shows it again", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const reread = later<Home>();
    const { queryClient, gate, counts } = await open(s, [ok(before()), reread.reply]);
    fireEvent.click(box("Water plants"));
    await step(RING_MS);
    const sentAt = Date.now();
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    const answeredAt = Date.now();

    // Checked, then held: still there until the hold has passed.
    await step(sentAt + CHECK_MS + HOLD_MS - 1 - Date.now());
    expect(collapsing("Water plants")).toBe(false);
    await step(1);
    expect(collapsing("Water plants")).toBe(true);
    expect(rowOf("Water plants")).toHaveClass("opacity-0", "border-t-0");
    await step(COLLAPSE_MS - 1);
    expect(link("Water plants")).not.toBeNull();
    await step(1);
    // Gone from the screen, which the lists still hold: they are not read.
    expect(link("Water plants")).toBeNull();
    expect(cached(queryClient, plants.id)?.completed_at).toBe(ANSWERED_AT);
    expect(s.homes()).toBe(1);
    expect(gate.held).toBe(true);
    expect(undoButton()).toBeVisible();

    await step(answeredAt + UNDO_WINDOW_MS - 1 - Date.now());
    expect(s.homes()).toBe(1);
    await step(1);
    await settle(() => s.homes() === 2);
    expect(s.sent.at(-1)).toEqual({ method: "GET", path: HOME, at: answeredAt + UNDO_WINDOW_MS });
    // The read on its way: the lists' older copy does not show it again.
    await step(1_000);
    expect(link("Water plants")).toBeNull();
    expect(completionsOf(queryClient).get().gone.has(plants.id)).toBe(true);
    reread.resolve(without(plants));
    await settle(() => !completionsOf(queryClient).get().gone.has(plants.id));
    expect(link("Water plants")).toBeNull();
    expect(toastText()).toEqual([]);
    await step(60_000);
    expect(s.homes()).toBe(2);
    expect(counts).toEqual({ holds: 1, releases: 1 });
    expect(gate.held).toBe(false);
  });

  it("lets rows leave together: none while another rings or checks, all once the hold has passed since the last", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    s.route("post", completeOf(stamps), ok(done(stamps)));
    const { queryClient } = await open(s, [ok(before()), ok(without(plants, stamps))]);
    fireEvent.click(box("Water plants"));
    await step(RING_MS);
    const first = Date.now();
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    // In the first's hold, the second is pressed.
    await step(first + CHECK_MS + 300 - Date.now());
    fireEvent.click(box("Buy stamps"));
    const pressed = Date.now();
    await step(first + CHECK_MS + HOLD_MS - Date.now());
    expect(collapsing("Water plants")).toBe(false);
    await step(pressed + RING_MS - Date.now());
    await settle(() => s.count("POST", completeOf(stamps)) === 1);
    const second = pressed + RING_MS;
    await step(second + CHECK_MS + HOLD_MS - 1 - Date.now());
    expect(collapsing("Water plants")).toBe(false);
    expect(collapsing("Buy stamps")).toBe(false);
    await step(1);
    expect(collapsing("Water plants")).toBe(true);
    expect(collapsing("Buy stamps")).toBe(true);
    await step(COLLAPSE_MS);
    expect(link("Water plants")).toBeNull();
    expect(link("Buy stamps")).toBeNull();
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
  });

  it("lets the waiting rows leave at once when the ring that held them is cancelled", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const { queryClient } = await open(s, [ok(before()), ok(without(plants))]);
    fireEvent.click(box("Water plants"));
    await step(RING_MS);
    const first = Date.now();
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    await step(first + CHECK_MS + 300 - Date.now());
    fireEvent.click(box("Buy stamps"));
    // Past the first's own time to leave: the ring holds it.
    await step(first + CHECK_MS + HOLD_MS + 200 - Date.now());
    expect(collapsing("Water plants")).toBe(false);
    fireEvent.click(box("Buy stamps"));
    await step(0);
    expect(collapsing("Water plants")).toBe(true);
    expect(box("Buy stamps")).not.toBeChecked();
    expect(collapsing("Buy stamps")).toBe(false);
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
    expect(s.count("POST", completeOf(stamps))).toBe(0);
  });

  it("takes a repeating task's row away as a one-off's, never showing its next date there, and brings the next occurrence in where the read places it", async () => {
    const s = serve();
    const answer = later<Task>();
    s.route("post", completeOf(rent), answer.reply);
    // The next home lists it on its new date, under Beyond, not Today
    // (Coming up's days start closed; search-screen.test.tsx sees it
    // arrive in a list shown).
    const { queryClient, gate, counts } = await open(s, [
      ok(before()),
      ok(
        home([
          homeSection({ key: "today", tasks: [plants, stamps, hinge] }),
          homeSection({ key: "ready", tasks: [book, rentNext] }),
        ]),
      ),
    ]);
    await press(s, rent);
    const sentAt = Date.now();
    const today = () => within(screen.getByRole("region", { name: "Today" }));

    // The rows' time to leave comes before the answer: it leaves all the
    // same, as a one-off's does.
    await step(sentAt + CHECK_MS + HOLD_MS - Date.now());
    expect(collapsing("Pay rent")).toBe(true);
    await step(COLLAPSE_MS);
    expect(link("Pay rent")).toBeNull();

    // Answered with its next occurrence: the panel's key has it, the
    // screen does not; the toast says when it is due next.
    answer.resolve(rentNext);
    await settle(() => answered(queryClient, rent.id)?.due_date === TOMORROW);
    await step(0);
    const answeredAt = Date.now();
    expect(link("Pay rent")).toBeNull();
    expect(screen.getByRole("main")).not.toHaveTextContent("Fri 4 Dec");
    expect(toastText()).toEqual([expect.stringContaining("Next due")]);
    expect(gate.held).toBe(true);
    await step(ADVANCED_MS);
    expect(link("Pay rent")).toBeNull();
    expect(s.homes()).toBe(1);

    // The window closes: the home is read again, and the next occurrence
    // arrives where it places it, highlighted, never under Today.
    const store = completionsOf(queryClient);
    await step(answeredAt + UNDO_WINDOW_MS - Date.now());
    await settle(() => s.homes() === 2);
    await settle(() => !store.isGone(rent.id));
    expect(today().queryByRole("link", { name: "Pay rent" })).toBeNull();
    expect(store.get().returning.has(rent.id)).toBe(true);
    expect(store.get().advanced.has(rent.id)).toBe(true);
    await step(ADVANCED_MS);
    expect(store.get().advanced.has(rent.id)).toBe(false);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });

  it("brings nothing back for a repeating task the read no longer holds in the list", async () => {
    const s = serve();
    s.route("post", completeOf(rent), ok(rentNext));
    const { queryClient } = await open(s, [ok(before()), ok(without(rent))]);
    await press(s, rent);
    await settle(() => answered(queryClient, rent.id)?.due_date === TOMORROW);
    await step(CHECK_MS + HOLD_MS + COLLAPSE_MS);
    expect(link("Pay rent")).toBeNull();
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
    await step(ADVANCED_MS);
    expect(link("Pay rent")).toBeNull();
    // Should a later read list it again, it shows as any row does.
    expect(completionsOf(queryClient).get().advanced.has(rent.id)).toBe(false);
    expect(completionsOf(queryClient).isGone(rent.id)).toBe(false);
  });

  it("puts a repeating task's gone row back where it was, on its old date, when Undo is pressed", async () => {
    const s = serve();
    s.route("post", completeOf(rent), ok(rentNext));
    s.route("post", reopenOf(rent), ok(rent));
    const { queryClient, counts } = await open(s, [ok(before()), ok(before())]);
    await press(s, rent);
    await settle(() => answered(queryClient, rent.id)?.due_date === TOMORROW);
    await step(CHECK_MS + HOLD_MS + COLLAPSE_MS);
    expect(link("Pay rent")).toBeNull();
    fireEvent.click(undoButton());
    const today = within(screen.getByRole("region", { name: "Today" }));
    expect(today.getAllByRole("link").map((l) => l.textContent)).toEqual([
      "Water plants",
      "Pay rent",
      "Buy stamps",
      "Fix the hinge",
    ]);
    expect(animation(rowOf("Pay rent"))).toEqual(["gray-row-in", `${COLLAPSE_MS}ms`]);
    expect(rowOf("Pay rent")).not.toHaveClass("bg-chip");
    expect(within(rowOf("Pay rent")!).queryByText("Fri 4 Dec")).toBeNull();
    expect(box("Pay rent")).not.toBeChecked();
    await settle(() => toastText().some((t) => t.includes("Reopened “Pay rent”")));
    await settle(() => s.homes() === 2);
    await step(ADVANCED_MS);
    expect(rowOf("Pay rent")).not.toHaveClass("bg-chip");
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });

  it("takes a repeating task's row away again when its reopen is refused, until the read places its next occurrence", async () => {
    const s = serve();
    s.route("post", completeOf(rent), ok(rentNext));
    s.route(
      "post",
      reopenOf(rent),
      gray(409, "CONFLICT", "The task has changed since this request began; try again"),
    );
    const { queryClient } = await open(s, [
      ok(before()),
      ok(
        home([
          homeSection({ key: "today", tasks: [plants, stamps, hinge] }),
          homeSection({ key: "ready", tasks: [book, rentNext] }),
        ]),
      ),
    ]);
    await press(s, rent);
    await settle(() => answered(queryClient, rent.id)?.due_date === TOMORROW);
    fireEvent.click(undoButton());
    await settle(() => s.count("POST", reopenOf(rent)) === 1);
    await settle(() => toastText().some((t) => t.includes("Couldn't undo")));
    // Never its next date under Today: gone, until the read.
    const today = () => within(screen.getByRole("region", { name: "Today" }));
    expect(today().queryByRole("link", { name: "Pay rent" })).toBeNull();
    const store = completionsOf(queryClient);
    expect(store.isGone(rent.id)).toBe(true);
    await settle(() => s.homes() === 2);
    await settle(() => !store.isGone(rent.id));
    expect(today().queryByRole("link", { name: "Pay rent" })).toBeNull();
    expect(store.get().advanced.has(rent.id)).toBe(true);
    await step(ADVANCED_MS);
  });

  it("checks at once under reduced motion: no ring, sent at the press, gone after a short hold with no collapse", async () => {
    setMedia({ reducedMotion: true });
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const { queryClient } = await open(s, [ok(before()), ok(without(plants))]);
    fireEvent.click(box("Water plants"));
    const pressedAt = Date.now();
    expect(box("Water plants")).toHaveAttribute("aria-readonly", "true");
    expect(animation(sweep("Water plants"))).toEqual(["", ""]);
    expect(link("Water plants")).toHaveClass("line-through");
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    expect(s.count("POST", completeOf(plants))).toBe(1);
    await step(pressedAt + REDUCED_HOLD_MS - 1 - Date.now());
    expect(link("Water plants")).not.toBeNull();
    expect(collapsing("Water plants")).toBe(false);
    await step(1);
    expect(link("Water plants")).toBeNull();
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
  });

  it("completes a task whose ring was sweeping as the screen left: sent, held through its window, released once", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const { gate, counts, unmount } = await open(s, [ok(before()), ok(without(plants))]);
    fireEvent.click(box("Water plants"));
    await step(RING_MS / 2);
    unmount();
    expect(counts.holds).toBe(0);
    await settle(() => s.count("POST", completeOf(plants)) === 1);
    expect(gate.held).toBe(true);
    await step(UNDO_WINDOW_MS + 1_000);
    expect(counts).toEqual({ holds: 1, releases: 1 });
    expect(gate.held).toBe(false);
  });

  it("sends at once a completion whose ring was sweeping as the page was hidden", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    await open(s, [ok(before()), ok(without(plants))]);
    fireEvent.click(box("Water plants"));
    await step(100);
    const visibility = vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    act(() => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    const hiddenAt = Date.now();
    await settle(() => s.count("POST", completeOf(plants)) === 1);
    expect(s.sent.at(-1)?.at).toBe(hiddenAt);
    visibility.mockRestore();
    await step(UNDO_WINDOW_MS + 2_000);
    await settle(() => s.homes() === 2);
  });

  it("moves focus held in a row that leaves to the row after it, never leaving it on the collapsed row", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const { queryClient } = await open(s, [ok(before()), ok(without(plants))]);
    act(() => box("Water plants").focus());
    fireEvent.click(box("Water plants"));
    await step(RING_MS);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    await step(CHECK_MS + HOLD_MS + COLLAPSE_MS);
    expect(link("Water plants")).toBeNull();
    // The row after it, as for any row that leaves (useRowFocusKept).
    expect(link("Pay rent")).toHaveFocus();
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
  });

  it("puts a gone row back, opening out, when Undo is pressed, and reopens it", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    s.route("post", reopenOf(plants), ok(plants));
    const { queryClient, counts } = await open(s, [ok(before()), ok(before())]);
    await press(s, plants);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    await step(CHECK_MS + HOLD_MS + COLLAPSE_MS);
    expect(link("Water plants")).toBeNull();
    fireEvent.click(undoButton());
    // Back where it was, as it was before the press, at once.
    const today = within(screen.getByRole("region", { name: "Today" }));
    expect(today.getAllByRole("link").map((l) => l.textContent)).toEqual([
      "Water plants",
      "Pay rent",
      "Buy stamps",
      "Fix the hinge",
    ]);
    expect(animation(rowOf("Water plants"))).toEqual(["gray-row-in", `${COLLAPSE_MS}ms`]);
    expect(box("Water plants")).not.toBeChecked();
    expect(link("Water plants")).not.toHaveClass("line-through");
    await settle(() => toastText().some((t) => t.includes("Reopened “Water plants”")));
    expect(s.count("POST", reopenOf(plants))).toBe(1);
    await step(COLLAPSE_MS);
    expect(animation(rowOf("Water plants"))).toEqual(["", ""]);
    await settle(() => s.homes() === 2);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });

  it("puts a row that had gone back when its completion is refused, and says why", async () => {
    const s = serve();
    const answer = later<Task>();
    s.route("post", completeOf(plants), async () => {
      await answer.promise;
      return gray(409, "CONFLICT", "The task has changed since this request began; try again")();
    });
    const { counts } = await open(s, [ok(before()), ok(before())]);
    await press(s, plants);
    await step(CHECK_MS + HOLD_MS + COLLAPSE_MS);
    // A one-off leaves without waiting for its answer.
    expect(link("Water plants")).toBeNull();
    answer.resolve(done(plants));
    await settle(() => link("Water plants") !== null);
    expect(animation(rowOf("Water plants"))[0]).toBe("gray-row-in");
    expect(box("Water plants")).not.toBeChecked();
    await settle(() =>
      toastText().some((t) => t.includes("The task has changed since this request began")),
    );
    await settle(() => s.homes() === 2);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });

  it("sends nothing more for a press on a row already being completed, or completed", async () => {
    const s = serve();
    const answer = later<Task>();
    s.route("post", completeOf(plants), answer.reply);
    const { queryClient, counts } = await open(s);
    await press(s, plants);
    fireEvent.click(box("Water plants"));
    fireEvent.keyDown(box("Water plants"), { key: " " });
    answer.resolve(done(plants));
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    fireEvent.click(box("Water plants"));
    await step(1_000);
    expect(s.count("POST", completeOf(plants))).toBe(1);
    expect(toasts()).toHaveLength(1);
    expect(counts.holds).toBe(1);
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
  });
});

describe("what the toast says of the answer", () => {
  const vitamin = task({
    title: "Take vitamin",
    due_date: TODAY,
    display_due_date: TODAY,
    due_time: "09:00",
    is_recurring: true,
    rrule: "FREQ=DAILY",
    repeat_mode: "schedule",
  });
  const vitaminNext: Task = { ...vitamin, due_date: TOMORROW, display_due_date: TOMORROW };
  const withVitamin = (): Home =>
    home([homeSection({ key: "today", tasks: [plants, vitamin, rent] })]);
  const toastOf = (title: string) =>
    toasts().find((li) => li.textContent?.includes(`Completed “${title}”`)) ?? null;
  /** The words the Toaster says alone, and Radix's announcements, now. */
  const saidAlone = () =>
    [...document.querySelectorAll('[aria-live="polite"]:not([role])')]
      .map((e) => e.textContent ?? "")
      .join("|");
  const radixSays = () =>
    [...document.querySelectorAll("[role=status]")].map((e) => e.textContent ?? "").join("|");

  it("says when a repeating task is due next, which the row does not show yet, and says it once", async () => {
    const s = serve();
    const answer = later<Task>();
    s.route("post", completeOf(vitamin), answer.reply);
    const { queryClient } = await open(s, [ok(withVitamin()), ok(withVitamin())]);
    await press(s, vitamin);
    await step(50); // Radix writes its announcement a frame later
    expect(radixSays()).toContain("Completed “Take vitamin”");
    // Before the answer, nothing is said of a next date: it is the server's.
    expect(toastOf("Take vitamin")?.textContent).not.toContain("Next");
    await step(1_000); // Radix's announcement has gone

    answer.resolve(vitaminNext);
    await settle(() => answered(queryClient, vitamin.id)?.due_date === TOMORROW);
    await step(0);
    const shown = within(toastOf("Take vitamin")!);
    expect(shown.getByText("Completed “Take vitamin”")).toHaveClass("line-clamp-1");
    expect(shown.getByText("Next due Fri 4 Dec, 09:00")).toBeVisible();
    // The row keeps the task as pressed, completed, until the window closes.
    const row = link("Take vitamin")!.closest("li")!;
    expect(within(row).queryByText("Fri 4 Dec")).toBeNull();
    expect(box("Take vitamin")).toBeChecked();
    // Said alone, politely; the title is not announced a second time.
    expect(saidAlone()).toBe("Next due Fri 4 Dec, 09:00");
    expect(radixSays()).not.toContain("Take vitamin");
    expect(undoButton()).toBeVisible();
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
  });

  it("says a repeating task whose rule has no more dates repeats no more", async () => {
    const s = serve();
    const ended: Task = { ...rent, rrule: "FREQ=DAILY;UNTIL=20261203", completed_at: ANSWERED_AT };
    s.route("post", completeOf(rent), ok(ended));
    const { queryClient } = await open(s, [ok(before()), ok(without(rent))]);
    await press(s, rent);
    await settle(() => cached(queryClient, rent.id)?.completed_at === ANSWERED_AT);
    await step(0);
    const shown = within(toastOf("Pay rent")!);
    expect(shown.getByText("Repeats no more")).toBeVisible();
    expect(saidAlone()).toBe("Repeats no more");
    expect(box("Pay rent")).toBeChecked();
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
  });

  it("says nothing more of a one-off, whose title keeps its three lines", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const { queryClient } = await open(s, [ok(before()), ok(without(plants))]);
    await press(s, plants);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    await step(0);
    const li = toastOf("Water plants")!;
    expect(within(li).getByText("Completed “Water plants”")).toHaveClass("line-clamp-3");
    expect(li.textContent).toBe("Completed “Water plants”Undo");
    expect(saidAlone()).toBe("");
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
  });

  it("cuts a long title to one line, never the next date, which is said whole", async () => {
    const s = serve();
    const long = {
      ...vitamin,
      title: "Take the vitamin D with breakfast, and the iron with lunch, as the doctor said",
    };
    s.route(
      "post",
      completeOf(long),
      ok({ ...long, due_date: TOMORROW, display_due_date: TOMORROW }),
    );
    const { queryClient } = await open(s, [
      ok(home([homeSection({ key: "today", tasks: [plants, long] })])),
      ok(home([homeSection({ key: "today", tasks: [plants, long] })])),
    ]);
    await press(s, long);
    await settle(() => answered(queryClient, long.id)?.due_date === TOMORROW);
    await step(0);
    const li = toastOf(long.title)!;
    const title = within(li).getByText(`Completed “${long.title}”`);
    expect(title).toHaveClass("line-clamp-1");
    expect(title.textContent).toBe(`Completed “${long.title}”`);
    expect(within(li).getByText("Next due Fri 4 Dec, 09:00").className).not.toMatch(
      /line-clamp|truncate/,
    );
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
  });

  it("says, on Undo, the date a repeating task is due on again", async () => {
    const s = serve();
    s.route("post", completeOf(vitamin), ok(vitaminNext));
    s.route("post", reopenOf(vitamin), ok(vitamin));
    const { queryClient, counts } = await open(s, [ok(withVitamin()), ok(withVitamin())]);
    await press(s, vitamin);
    await settle(() => answered(queryClient, vitamin.id)?.due_date === TOMORROW);
    fireEvent.click(undoButton());
    await settle(() => toastText().some((t) => t.includes("Reopened “Take vitamin”")));
    const shownAt = Date.now();
    const li = toasts().find((x) => x.textContent?.includes("Reopened “Take vitamin”"))!;
    expect(within(li).getByText("Due today, 09:00")).toBeVisible();
    expect(within(li).getByText("Reopened “Take vitamin”")).toHaveClass("line-clamp-1");
    expect(within(li).queryByText(/Next due/)).toBeNull();
    // A new title: announced whole, once, the date with it.
    await step(50);
    expect(radixSays()).toMatch(/Reopened “Take vitamin”\s*Due today, 09:00/);
    await settle(() => s.homes() === 2);
    // As long as the panel's Reopen's toast, the same words.
    await step(shownAt + DEFAULT_DURATION_MS - 100 - Date.now());
    expect(toastText()).toEqual([expect.stringContaining("Reopened “Take vitamin”")]);
    await step(100);
    expect(toastText()).toEqual([]);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });

  it("says no next date when Undo was pressed before the answer: the toast says it is reopening", async () => {
    const s = serve();
    const answer = later<Task>();
    s.route("post", completeOf(vitamin), answer.reply);
    s.route("post", reopenOf(vitamin), ok(vitamin));
    await open(s, [ok(withVitamin()), ok(withVitamin())]);
    await press(s, vitamin);
    fireEvent.click(undoButton());
    answer.resolve(vitaminNext);
    await settle(() => s.count("POST", reopenOf(vitamin)) === 1);
    await settle(() => toastText().some((t) => t.includes("Reopened “Take vitamin”")));
    expect(toastText().join()).not.toContain("Next due");
    expect(saidAlone()).toBe("");
    await settle(() => s.homes() === 2);
  });
});

describe("asked twice for one task", () => {
  it("completes it once: a second call while the first is on its way, or after it, sends nothing", async () => {
    // Every caller (a row's box, the panel's, x, a menu, a swipe) may ask again for
    // a task already being completed, with the task as it was when it
    // asked; useComplete itself sends the one completion.
    const s = serve();
    const answer = later<Task>();
    s.route("post", completeOf(plants), answer.reply);
    const { queryClient, gate, counts } = await open(s);
    // In act: a call shows the row completed and its toast at once.
    // A row's menu's Complete asks for nothing more while the ring sweeps;
    // a press would cancel it.
    act(() => {
      void complete(queryClient, gate, plants, "menu");
      void complete(queryClient, gate, plants, "menu");
    });
    await settle(() => s.count("POST", completeOf(plants)) === 1);
    answer.resolve(done(plants));
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    act(() => {
      void complete(queryClient, gate, plants); // the task as it was, before the answer
      void complete(queryClient, gate, done(plants));
    });
    await step(1_000);
    expect(s.count("POST", completeOf(plants))).toBe(1);
    expect(toasts()).toHaveLength(1);
    expect(counts.holds).toBe(1);
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
  });
});

describe("undo", () => {
  it("waits for the completion's answer before it sends the reopen, then shows the task reopened", async () => {
    const s = serve();
    const answer = later<Task>();
    s.route("post", completeOf(plants), answer.reply);
    s.route("post", reopenOf(plants), ok(plants));
    const { queryClient, gate, counts } = await open(s, [ok(before()), ok(before())]);
    await press(s, plants);
    fireEvent.click(undoButton());
    expect(toastText()).toEqual([expect.stringContaining("Reopening “Water plants”…")]);
    expect(within(notifications()).queryByRole("button", { name: "Undo" })).toBeNull();

    // However long the completion takes, the reopen waits for it.
    await step(10_000);
    expect(s.count("POST", reopenOf(plants))).toBe(0);
    expect(s.homes()).toBe(1);

    answer.resolve(done(plants));
    await settle(() => s.count("POST", reopenOf(plants)) === 1);
    await settle(() => toastText().some((t) => t.includes("Reopened “Water plants”")));
    expect(cached(queryClient, plants.id)?.completed_at).toBeNull();
    expect(box("Water plants")).not.toBeChecked();
    await settle(() => s.homes() === 2);
    expect(s.sent.map((r) => `${r.method} ${r.path}`)).toEqual([
      `GET ${HOME}`,
      `POST ${completeOf(plants)}`,
      `POST ${reopenOf(plants)}`,
      `GET ${HOME}`,
    ]);
    await step(UNDO_WINDOW_MS * 2);
    expect(s.homes()).toBe(2);
    expect(counts).toEqual({ holds: 1, releases: 1 });
    expect(gate.held).toBe(false);
  });

  it("sends the reopen at once inside the window, and the window's timer then asks for nothing", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const reopened = later<Task>();
    s.route("post", reopenOf(plants), reopened.reply);
    const { queryClient, gate, counts } = await open(s, [ok(before()), ok(before())]);
    await press(s, plants);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    await step(1_000);
    fireEvent.click(undoButton());
    await settle(() => s.count("POST", reopenOf(plants)) === 1);
    // Until the reopen is answered the lists still wait.
    await step(UNDO_WINDOW_MS);
    expect(s.homes()).toBe(1);
    expect(gate.held).toBe(true);
    reopened.resolve(plants);
    await settle(() => s.homes() === 2);
    expect(toastText()).toEqual([expect.stringContaining("Reopened “Water plants”")]);
    await step(UNDO_WINDOW_MS * 2);
    expect(s.homes()).toBe(2);
    expect(toastText()).toEqual([]);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });

  it.each([
    [
      "a conflict",
      gray(
        409,
        "CONFLICT",
        "This task was edited after it was completed; reopen is no longer possible",
      ),
      "This task was edited after it was completed; reopen is no longer possible",
    ],
    [
      "nothing to undo",
      gray(
        400,
        "VALIDATION_ERROR",
        "Nothing to undo: the task's most recent change was not a completion",
      ),
      "Nothing to undo: the task's most recent change was not a completion",
    ],
  ])(
    "says the server's words when the reopen is refused (%s), and leaves the task completed",
    async (_name, reply, words) => {
      const s = serve();
      s.route("post", completeOf(plants), ok(done(plants)));
      s.route("post", reopenOf(plants), reply);
      const refetched = later<Home>();
      const { queryClient, counts } = await open(s, [ok(before()), refetched.reply]);
      await press(s, plants);
      await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
      fireEvent.click(undoButton());
      await settle(() => s.homes() === 2);
      expect(toastText()).toEqual([expect.stringContaining("Couldn't undo")]);
      expect(toastText()).toEqual([expect.stringContaining(words)]);
      // Still completed on screen until the server's home says otherwise.
      expect(cached(queryClient, plants.id)?.completed_at).toBe(ANSWERED_AT);
      expect(box("Water plants")).toBeChecked();
      refetched.resolve(without(plants));
      await settle(() => link("Water plants") === null);
      expect(s.count("POST", reopenOf(plants))).toBe(1);
      expect(counts).toEqual({ holds: 1, releases: 1 });
    },
  );

  it("says a reopen with no answer may or may not have been made, sends it once, and reads the lists", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    s.route("post", reopenOf(plants), timeout);
    const { queryClient, counts } = await open(s, [ok(before()), ok(before())]);
    await press(s, plants);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    fireEvent.click(undoButton());
    await settle(() => toastText().some((t) => t.includes("may or may not")));
    expect(toastText()).toEqual([
      expect.stringContaining(
        "Gray didn't confirm it; the task may or may not have been reopened.",
      ),
    ]);
    await settle(() => s.homes() === 2);
    await step(5_000);
    expect(s.count("POST", reopenOf(plants))).toBe(1);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });
});

describe("a refused completion", () => {
  it.each([
    ["the occurrence guard", gray(400, "VALIDATION_ERROR", OCCURRENCE_GUARD), OCCURRENCE_GUARD],
    [
      "a conflict",
      gray(409, "CONFLICT", "The task has changed since this request began; try again"),
      "The task has changed since this request began; try again",
    ],
    ["not found", gray(404, "NOT_FOUND", "task not found"), NOT_FOUND_MESSAGE],
  ])(
    "puts the row back, says why, and reads the lists at once (%s)",
    async (_name, reply, words) => {
      const s = serve();
      s.route("post", completeOf(plants), reply);
      // The lists' read after the refusal is asked for and held: what the
      // row shows meanwhile is the completion's own rollback, not a new home.
      const reread = later<Home>();
      const { gate, counts, queryClient } = await open(s, [ok(before()), reread.reply]);
      await press(s, plants);
      await settle(() => s.homes() === 2);
      expect(cached(queryClient, plants.id)?.completed_at).toBeNull();
      expect(box("Water plants")).not.toBeChecked();
      expect(link("Water plants")).not.toHaveClass("line-through");
      expect(toastText()).toEqual([expect.stringContaining(words)]);
      expect(within(notifications()).queryByRole("button", { name: "Undo" })).toBeNull();
      // Sent once: a refusal is not retried.
      expect(s.count("POST", completeOf(plants))).toBe(1);
      expect(counts).toEqual({ holds: 1, releases: 1 });
      expect(gate.held).toBe(false);
      reread.resolve(before());
      await settle(() => queryClient.isFetching() === 0);
    },
  );

  it("says an undated one-off's completion with no answer may or may not have been made, sent once", async () => {
    const s = serve();
    s.route("post", completeOf(book), timeout);
    const { counts } = await open(s, [ok(before()), ok(before())]);
    // Undated: in Beyond, at the end of Coming up, opened to reach it.
    fireEvent.click(screen.getByRole("button", { name: /^Beyond/ }));
    await press(s, book);
    await settle(() => s.homes() === 2);
    expect(toastText()).toEqual([
      expect.stringContaining(
        "Gray didn't confirm it; the task may or may not have been completed.",
      ),
    ]);
    await step(5_000);
    expect(s.count("POST", completeOf(book))).toBe(1);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });

  it("takes a dated task's TIMEOUT then the guard, with the history showing the completion, as done", async () => {
    const s = serve();
    s.route("post", completeOf(plants), timeout, gray(400, "VALIDATION_ERROR", OCCURRENCE_GUARD));
    const event: TaskEvent = {
      id: "e1",
      task_id: plants.id,
      actor_id: makeUser().id,
      kind: "completed",
      occurrence_date: TODAY,
      occurred_at: ANSWERED_AT,
    };
    s.route("get", `/api/v1/tasks/${plants.id}/events`, ok([event]));
    s.route("get", `/api/v1/tasks/${plants.id}`, ok(done(plants)));
    const { queryClient, counts } = await open(s, [ok(before()), ok(without(plants))]);
    await press(s, plants);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    expect(s.count("POST", completeOf(plants))).toBe(2);
    expect(toastText()).toEqual([expect.stringContaining("Completed “Water plants”")]);
    expect(undoButton()).toBeVisible();
    expect(s.homes()).toBe(1);
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });

  it("shows no toast when the session has ended, and lets the lists go", async () => {
    const s = serve();
    s.route("post", completeOf(plants), gray(401, "UNAUTHORIZED", "Sign in to continue"));
    const { gate, counts } = await open(s, [ok(before()), ok(before())]);
    await press(s, plants);
    await settle(() => counts.releases === 1);
    expect(toastText()).toEqual([]);
    expect(box("Water plants")).not.toBeChecked();
    expect(gate.held).toBe(false);
  });
});

describe("the lists while a window is open", () => {
  it("are not read on focus nor when another change asks, and are read once when it closes", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const { queryClient, gate, counts } = await open(s, [ok(before()), ok(without(plants))]);
    await press(s, plants);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    act(() => {
      window.dispatchEvent(new Event("focus"));
      document.dispatchEvent(new Event("visibilitychange"));
      gate.invalidateLists();
      gate.taskChanged(plants.id);
    });
    await step(UNDO_WINDOW_MS - 1);
    expect(s.homes()).toBe(1);
    await step(1);
    await settle(() => s.homes() === 2);
    await step(60_000);
    expect(s.homes()).toBe(2);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });

  it("stop a read already under way when the box is pressed, so its older answer cannot put the row back", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const stale = later<Home>();
    const { queryClient } = await open(s, [ok(before()), stale.reply, ok(without(plants))]);
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    await settle(() => s.homes() === 2);
    await press(s, plants);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    stale.resolve(before());
    await step(100);
    expect(cached(queryClient, plants.id)?.completed_at).toBe(ANSWERED_AT);
    expect(box("Water plants")).toBeChecked();
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 3);
    await settle(() => link("Water plants") === null);
  });

  it("give each of two completions its own toast and window, and are read once, after the later closes", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    s.route("post", completeOf(rent), ok(rentNext));
    const { queryClient, gate, counts } = await open(s, [ok(before()), ok(without(plants))]);
    // Asked of the cache, not only of the server: a second invalidation
    // would cancel the first read and send another, which may reach Gray.
    const invalidate = vi.spyOn(queryClient, "invalidateQueries");
    const listReads = () =>
      invalidate.mock.calls.filter(([f]) => f?.queryKey?.[0] === keys.taskLists[0]).length;
    await press(s, plants);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    const first = Date.now();
    await step(2_000);
    await press(s, rent);
    await settle(() => answered(queryClient, rent.id)?.due_date === TOMORROW);
    const second = Date.now();
    expect(toastText()).toEqual([
      expect.stringContaining("Completed “Water plants”"),
      expect.stringContaining("Completed “Pay rent”"),
    ]);
    await step(first + UNDO_WINDOW_MS - Date.now());
    // The first window has closed, the second holds the lists.
    expect(toastText()).toEqual([expect.stringContaining("Completed “Pay rent”")]);
    expect(counts).toEqual({ holds: 2, releases: 1 });
    expect(gate.held).toBe(true);
    await step(second + UNDO_WINDOW_MS - Date.now() - 1);
    expect(s.homes()).toBe(1);
    expect(listReads()).toBe(0);
    await step(1);
    await settle(() => s.homes() === 2);
    await step(60_000);
    expect(s.homes()).toBe(2);
    expect(listReads()).toBe(1);
    expect(counts).toEqual({ holds: 2, releases: 2 });
  });

  it("show at most three toasts: a fourth lets the oldest's window close, and the rest hold the lists", async () => {
    const s = serve();
    for (const t of [plants, stamps, hinge]) s.route("post", completeOf(t), ok(done(t)));
    s.route("post", completeOf(rent), ok(rentNext));
    const { queryClient, gate, counts } = await open(s, [ok(before()), ok(before())]);
    for (const t of [plants, stamps, hinge]) {
      await press(s, t);
      await settle(() => cached(queryClient, t.id)?.completed_at === ANSWERED_AT);
    }
    expect(toasts()).toHaveLength(3);
    expect(counts).toEqual({ holds: 3, releases: 0 });
    await press(s, rent);
    await settle(() => counts.releases === 1);
    expect(toastText()).toEqual([
      expect.stringContaining("Completed “Buy stamps”"),
      expect.stringContaining("Completed “Fix the hinge”"),
      expect.stringContaining("Completed “Pay rent”"),
    ]);
    expect(gate.held).toBe(true);
    expect(s.homes()).toBe(1);
    await step(UNDO_WINDOW_MS);
    await settle(() => s.homes() === 2);
    await step(60_000);
    expect(s.homes()).toBe(2);
    expect(counts).toEqual({ holds: 4, releases: 4 });
    expect(gate.held).toBe(false);
  });

  it("close the window at once when its toast is dismissed: no reopen, the lists read once", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const { queryClient, gate, counts } = await open(s, [ok(before()), ok(without(plants))]);
    await press(s, plants);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    await step(1_000);
    fireEvent.click(within(notifications()).getByRole("button", { name: "Dismiss" }));
    await settle(() => s.homes() === 2);
    expect(counts).toEqual({ holds: 1, releases: 1 });
    expect(gate.held).toBe(false);
    await step(UNDO_WINDOW_MS * 2);
    expect(s.homes()).toBe(2);
    expect(s.count("POST", reopenOf(plants))).toBe(0);
  });

  it("outlast the screen: unmounted mid-window, the window still closes and lets the lists go, once", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const { queryClient, gate, counts, unmount } = await open(s, [ok(before()), ok(before())]);
    await press(s, plants);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    unmount();
    await step(UNDO_WINDOW_MS - 1);
    expect(gate.held).toBe(true);
    await step(1);
    expect(counts).toEqual({ holds: 1, releases: 1 });
    expect(gate.held).toBe(false);
    // Nothing shows the home now; it is marked to be read when something does.
    expect(queryClient.getQueryState(keys.home)?.isInvalidated).toBe(true);
    expect(s.homes()).toBe(1);
  });
});

describe("navigating while a window is open", () => {
  it("holds the home back when it is shown again, and reads it once the window closes", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    answers("get", "/api/v1/me", ok(makeUser()));
    s.route("get", HOME, ok(before()), ok(without(plants)));
    const app = renderApp("/");
    const counts = countHolds(app.gate);
    await screen.findByRole("link", { name: "Water plants" });
    await waitFor(() => expect(app.queryClient.isFetching()).toBe(0));
    vi.useFakeTimers();
    await press(s, plants);
    await settle(() => cached(app.queryClient, plants.id)?.completed_at === ANSWERED_AT);
    const answeredAt = Date.now();

    await act(() => app.router.navigate("/search"));
    await step(5_500); // past the 5 s the home stays fresh
    await act(() => app.router.navigate("/"));
    await step(0);
    // Its row has left, and the home cached is shown without it, unread.
    expect(screen.getByRole("link", { name: "Buy stamps" })).toBeInTheDocument();
    expect(link("Water plants")).toBeNull();
    expect(s.homes()).toBe(1);

    await step(answeredAt + UNDO_WINDOW_MS - Date.now());
    await settle(() => s.homes() === 2);
    await settle(() => link("Water plants") === null);
    expect(counts).toEqual({ holds: 1, releases: 1 });
    expect(app.gate.held).toBe(false);
  });
});

describe("pausing (WCAG 2.2.1)", () => {
  const viewport = () => notifications().querySelector("ol")!;

  it("stops the window while the pointer is over the notifications, and goes on when it leaves", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const { queryClient, counts } = await open(s, [ok(before()), ok(without(plants))]);
    await press(s, plants);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    await step(2_000);
    fireEvent.pointerEnter(viewport());
    await step(60_000);
    expect(s.homes()).toBe(1);
    expect(undoButton()).toBeVisible();
    fireEvent.pointerLeave(viewport());
    await step(UNDO_WINDOW_MS - 2_000 - 1);
    expect(s.homes()).toBe(1);
    await step(1);
    await settle(() => s.homes() === 2);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });

  it("stops it while focus is in the notifications (F8), and goes on when focus leaves", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    const { queryClient, counts } = await open(s, [ok(before()), ok(without(plants))]);
    await press(s, plants);
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    fireEvent.keyDown(document, { key: "F8", code: "F8" });
    expect(notifications().contains(document.activeElement)).toBe(true);
    // Undo is reached by the keyboard from there.
    undoButton().focus();
    await step(60_000);
    expect(s.homes()).toBe(1);
    // Back to the rows (its own has left meanwhile).
    act(() => box("Buy stamps").focus());
    await step(UNDO_WINDOW_MS - 1);
    expect(s.homes()).toBe(1);
    await step(1);
    await settle(() => s.homes() === 2);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });
});

describe("from the task panel (useComplete)", () => {
  /** A stand-in for the panel's checkbox: the task from its own key, completed through the hook. */
  function Panel({ id }: { id: string }) {
    const { data } = useQuery({
      queryKey: keys.task(id),
      queryFn: ({ signal }) => api.task(id, signal),
    });
    const complete = useComplete();
    if (!data) return null;
    return (
      <RoundCheck
        size="panel"
        label={`Complete “${data.title}”`}
        checked={data.completed_at !== null}
        onChange={() => void complete(data)}
      />
    );
  }

  it("completes the task shown in the panel after its ring, with the same undo", async () => {
    const s = serve();
    s.route("get", `/api/v1/tasks/${plants.id}`, ok(plants));
    const answer = later<Task>();
    s.route("post", completeOf(plants), answer.reply);
    s.route("post", reopenOf(plants), ok(plants));
    answers("get", "/api/v1/me", ok(makeUser()));
    s.route("get", HOME, ok(before()), ok(before()));
    const view = renderWithProviders(
      <>
        <main aria-label="Tasks">
          <HomeScreen />
        </main>
        <aside aria-label="Task">
          <Panel id={plants.id} />
        </aside>
        <Toaster />
      </>,
    );
    const counts = countHolds(view.gate);
    const panel = () => within(screen.getByRole("complementary", { name: "Task" }));
    await waitFor(() => panel().getByRole("checkbox", { name: "Complete “Water plants”" }));
    await screen.findByRole("link", { name: "Water plants" });
    await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
    vi.useFakeTimers();

    fireEvent.click(panel().getByRole("checkbox", { name: "Complete “Water plants”" }));
    await step(RING_MS);
    // TanStack tells its observers on a later turn.
    await settle(() =>
      panel()
        .getByRole("checkbox", { name: "Complete “Water plants”" })
        .matches("[aria-checked=true]"),
    );
    // The panel and the row alike, before the answer.
    const row = () =>
      within(screen.getByRole("main")).getByRole("checkbox", { name: "Complete “Water plants”" });
    expect(panel().getByRole("checkbox", { name: "Complete “Water plants”" })).toBeChecked();
    expect(row()).toBeChecked();
    await settle(() => s.count("POST", completeOf(plants)) === 1);
    answer.resolve(done(plants));
    await settle(() => cached(view.queryClient, plants.id)?.completed_at === ANSWERED_AT);
    expect(view.queryClient.getQueryData<Task>(keys.task(plants.id))?.completed_at).toBe(
      ANSWERED_AT,
    );
    fireEvent.click(undoButton());
    await settle(() => toastText().some((t) => t.includes("Reopened “Water plants”")));
    expect(panel().getByRole("checkbox", { name: "Complete “Water plants”" })).not.toBeChecked();
    await settle(() => s.homes() === 2);
    // The task's own key is read again too, once the lists may be.
    await settle(() => s.count("GET", `/api/v1/tasks/${plants.id}`) === 2);
    expect(counts).toEqual({ holds: 1, releases: 1 });
  });
});

describe("accessibility", () => {
  it("announces the completion, and Undo is reached and pressed by the keyboard: F8, Tab, Enter", async () => {
    const s = serve();
    s.route("post", completeOf(plants), ok(done(plants)));
    s.route("post", reopenOf(plants), ok(plants));
    const { queryClient } = await open(s, [ok(before()), ok(before())]);
    await press(s, plants);
    await step(50); // Radix writes its announcement two frames later
    // Radix's live region, at once rather than politely: Undo is waiting.
    const live = [...document.querySelectorAll('[role=status][aria-live="assertive"]')]
      .map((e) => e.textContent)
      .join();
    expect(live).toContain("Completed “Water plants”");
    await settle(() => cached(queryClient, plants.id)?.completed_at === ANSWERED_AT);
    // The row leaves first, on the fake clock that timed it.
    await step(CHECK_MS + HOLD_MS + COLLAPSE_MS);
    // The keyboard on the wall clock: Testing Library's user events wait on
    // timers only Jest's fake clock would run. Pressing Undo ends the window,
    // so nothing below waits on its time.
    vi.useRealTimers();
    const user = userEvent.setup();
    await user.keyboard("[F8]");
    await user.tab();
    await user.tab();
    expect(undoButton()).toHaveFocus();
    expect(undoButton()).toHaveAccessibleName("Undo");
    await user.keyboard("{Enter}");
    await waitFor(() => expect(s.homes()).toBe(2));
    expect(s.count("POST", reopenOf(plants))).toBe(1);
    await screen.findByText("Reopened “Water plants”");
  });

  it.each(["light", "dark"] as const)(
    "has no violations axe can find with an Undo toast showing (%s)",
    async (theme) => {
      document.documentElement.setAttribute("data-theme", theme);
      const s = serve();
      s.route("post", completeOf(rent), ok(rentNext));
      const { queryClient } = await open(s, [ok(before()), ok(before())]);
      await press(s, rent);
      await settle(() => answered(queryClient, rent.id)?.due_date === TOMORROW);
      // Its row leaves first, on the fake clock that timed it.
      await step(CHECK_MS + HOLD_MS + COLLAPSE_MS);
      vi.useRealTimers();
      const results = await axe.run(document.body, {
        rules: { "color-contrast": { enabled: false } },
      });
      expect(results.violations).toEqual([]);
      // Leave nothing to fire after the test: dismissed, the window closes.
      act(() => fireEvent.click(within(notifications()).getByRole("button", { name: "Dismiss" })));
      await waitFor(() => expect(s.homes()).toBe(2));
      expect(toasts()).toHaveLength(0);
    },
  );
});
