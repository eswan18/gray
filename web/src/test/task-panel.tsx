import { useQuery } from "@tanstack/react-query";
import { act, configure, fireEvent, getConfig } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";

import { send } from "@/api/client";
import { keys } from "@/api/keys";
import type { Task, TaskPatch, User } from "@/api/types.gen";
import { applyPatch } from "@/features/task/use-task-edit";
import { deferred, outcome, type Deferred, type Reply, type Seen, until } from "@/test/http";
import { server } from "@/test/server";

/**
 * Helpers for the task panel's tests, which run screens against MSW under
 * Vitest's fake timers, so that no test waits on the clock.
 *
 * Testing Library's own async wrapper ends every user-event call by
 * waiting on a setTimeout it advances only under Jest's fake timers, so
 * under Vitest's it would wait for ever. fakeClockForScreens swaps it for one
 * that just runs the call (each event is still wrapped in act by its event
 * wrapper), and puts it back after each test.
 */
export function fakeClockForScreens(): void {
  let original: ReturnType<typeof getConfig>["asyncWrapper"];
  beforeEach(() => {
    original = getConfig().asyncWrapper;
    configure({ asyncWrapper: (cb) => cb() });
    vi.useFakeTimers();
  });
  afterEach(() => {
    configure({ asyncWrapper: original });
  });
}

/** A user-event instance for a test under fakeClockForScreens: no delays between events, so no timers. */
export function screenUser() {
  return userEvent.setup({ delay: null });
}

/**
 * Runs the fake clock until done() holds, as until does: what needs no
 * timer, then the check, then the next timer, never past one. Each step is
 * its own act, because act does the work React queued in a transition (a
 * navigation: the router's setState is one) only as the act ends, so a
 * single act around the whole wait would never see a navigation land.
 */
export async function settle(done: () => boolean): Promise<void> {
  for (let i = 0; ; i++) {
    await act(() => until(() => true));
    if (done()) return;
    if (i === 10_000) throw new Error("settle: the condition never held");
    await act(() => vi.advanceTimersToNextTimerAsync());
  }
}

/**
 * Runs the fake clock for steps of settle's steps, whatever happens: long
 * enough for anything already on its way to arrive and be shown, so that a
 * test can say what did not happen. Use it with nothing held that a long
 * timer (a request's 30-second attempt timeout) would end.
 */
export async function settleSteps(steps = 25): Promise<void> {
  let n = 0;
  await settle(() => ++n >= steps);
}

/**
 * An arrow key on a closed native select, as Chrome on Windows and Linux
 * handles one: the key goes down, and its default action, before the key
 * comes up and in the same turn, selects the next option (or the one
 * before) and fires change. On macOS the key opens the list instead (see
 * the open-list tests). Nothing moves when the key's down is prevented,
 * or at either end of the options.
 */
export function arrowOnClosedSelect(select: HTMLSelectElement, key: "ArrowDown" | "ArrowUp") {
  const options = [...select.options];
  const at = options.findIndex((o) => o.selected);
  const to =
    options[Math.min(Math.max(at + (key === "ArrowDown" ? 1 : -1), 0), options.length - 1)];
  if (fireEvent.keyDown(select, { key }) && to.value !== select.value) {
    fireEvent.change(select, { target: { value: to.value } });
  }
  fireEvent.keyUp(select, { key });
}

/** Runs the fake clock until p settles (outcome), inside act. */
export function settled<T>(p: Promise<T>) {
  return act(() => outcome(p));
}

/** A request a held handler has received, and what answers it. */
export type Held = { seen: Seen; answer(reply: Reply): void };

/**
 * Holds every method request to path until the test answers it: the list
 * gains each request as it arrives, with its body.
 */
export function held(method: "get" | "patch" | "post" | "put" | "delete", path: string): Held[] {
  const calls: Held[] = [];
  server.use(
    http[method](path, async ({ request }) => {
      const reply: Deferred<Reply> = deferred();
      const seen: Seen = {
        method: request.method,
        url: new URL(request.url),
        headers: request.headers,
        body: await request.text(),
      };
      calls.push({ seen, answer: reply.resolve });
      return (await reply.promise)();
    }),
  );
  return calls;
}

/**
 * A server that holds one task and the signed-in user: GET /api/v1/me,
 * GET /api/v1/tasks/:id (404 for any other id, or once the task is
 * deleted), and PATCH /api/v1/tasks/:id, which applies the patch, stamps a
 * later updated_at and answers the task. Every read and patch is recorded;
 * pause() holds every PATCH's answer until resume(); refuseNext(reply)
 * answers the next PATCH with reply instead.
 */
export function fakeTaskServer(initial: Task, me: User) {
  let task: Task | null = initial;
  let edits = 0;
  let paused: Deferred | null = null;
  const refusals: Reply[] = [];
  const reads: Seen[] = [];
  const patches: Seen[] = [];
  const seen = async (request: Request): Promise<Seen> => ({
    method: request.method,
    url: new URL(request.url),
    headers: request.headers,
    body: await request.text(),
  });
  server.use(
    http.get("/api/v1/me", () => HttpResponse.json(me)),
    http.get("/api/v1/tasks/:id", async ({ request, params }) => {
      reads.push(await seen(request));
      if (task === null || params.id !== task.id) {
        return HttpResponse.json(
          { error: { code: "NOT_FOUND", message: "task not found" } },
          { status: 404 },
        );
      }
      return HttpResponse.json(task);
    }),
    http.patch("/api/v1/tasks/:id", async ({ request }) => {
      const s = await seen(request);
      patches.push(s);
      if (paused) await paused.promise;
      const refusal = refusals.shift();
      if (refusal) return refusal();
      if (task === null) {
        return HttpResponse.json(
          { error: { code: "NOT_FOUND", message: "task not found" } },
          { status: 404 },
        );
      }
      edits += 1;
      const at = new Date(Date.UTC(2026, 11, 3, 9, 0, edits)).toISOString().replace(".000", "");
      task = { ...applyPatch(task, JSON.parse(s.body) as TaskPatch), updated_at: at };
      return HttpResponse.json(task);
    }),
  );
  return {
    /** The task as the server holds it now; null once deleted. */
    get task(): Task | null {
      return task;
    },
    /** Changes the task elsewhere (the CLI, another tab), or deletes it with null. */
    set task(t: Task | null) {
      task = t;
    },
    reads,
    patches,
    /** The bodies of the PATCHes, in the order they arrived. */
    bodies: () => patches.map((p) => p.body),
    pause() {
      paused = deferred();
    },
    resume() {
      paused?.resolve();
      paused = null;
    },
    refuseNext(reply: Reply) {
      refusals.push(reply);
    },
  };
}

/**
 * Watches the home screen's query, as the home screen will (Task 8), so
 * that invalidating it refetches GET /api/internal/home, which the test
 * answers.
 */
export function HomeProbe() {
  const home = useQuery({
    queryKey: keys.home,
    queryFn: ({ signal }) =>
      send<unknown>({ method: "GET", path: "/api/internal/home", kind: "read", signal }),
  });
  return <p data-testid="home">{home.isSuccess ? "home" : "no home"}</p>;
}
