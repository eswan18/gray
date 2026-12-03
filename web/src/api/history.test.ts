import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { isApiError, messages, type ApiError } from "@/api/errors";
import { actOnOccurrence, historyShows, OCCURRENCE_GUARD } from "@/api/history";
import type { TaskEvent } from "@/api/types.gen";
import { task } from "@/test/fixtures";
import { answers, busy, failure, gray, noAnswer, ok, outcome, timeout } from "@/test/http";

// After a complete or skip was sent again because the first attempt's
// outcome was unknown, a refusal by the server's occurrence guard may mean
// the first attempt did it. The CLI then reads the task's history
// (historyShows, api/internal/cli/task_actions.go); so does the web app.

const ID = "a3f9c2e0-0000-4000-8000-000000000001";
const DUE = "2026-11-30";
const AT = "2026-12-03T14:05:06.123456Z";

const sent = task({ id: ID, due_date: DUE, display_due_date: "2026-12-03", is_recurring: true });
const after = task({
  ...sent,
  due_date: "2026-12-07",
  display_due_date: "2026-12-07",
  updated_at: AT,
});

function event(overrides: Partial<TaskEvent> = {}): TaskEvent {
  return {
    id: "e1",
    task_id: ID,
    actor_id: "u1",
    kind: "completed",
    occurrence_date: DUE,
    occurred_at: AT,
    ...overrides,
  };
}

const guard = gray(400, "VALIDATION_ERROR", OCCURRENCE_GUARD);

beforeEach(() => {
  vi.useFakeTimers();
});

function apiError(e: unknown): ApiError {
  if (!isApiError(e)) throw new Error(`expected an ApiError, got ${String(e)}`);
  return e;
}

it("knows the server's occurrence guard word for word", () => {
  // As the CLI's TestTheOccurrenceGuardIsTheServers does: ops' msgChanged,
  // which no code of its own tells apart from other validation errors.
  const here = path.dirname(fileURLToPath(import.meta.url));
  const source = readFileSync(
    path.resolve(here, "../../../api/internal/ops/task_actions.go"),
    "utf8",
  );
  expect(source).toContain(`msgChanged = "${OCCURRENCE_GUARD}"`);
});

describe("actOnOccurrence", () => {
  it("returns the server's answer when the first attempt is answered", async () => {
    const seen = answers("post", "/api/v1/tasks/:id/complete", ok(after));
    await expect(outcome(actOnOccurrence(sent, "completed"))).resolves.toEqual({
      ok: true,
      value: after,
    });
    expect(seen.map((s) => JSON.parse(s.body))).toEqual([{ occurrence_date: DUE }]);
  });

  it("takes a guard refusal after TIMEOUT as the first attempt's success when the history shows it", async () => {
    const completes = answers("post", "/api/v1/tasks/:id/complete", timeout, guard);
    const events = answers("get", "/api/v1/tasks/:id/events", ok([event()]));
    const reads = answers("get", "/api/v1/tasks/:id", ok(after));
    await expect(outcome(actOnOccurrence(sent, "completed"))).resolves.toEqual({
      ok: true,
      value: after,
    });
    expect(completes).toHaveLength(2);
    expect([...events[0].url.searchParams]).toEqual([["limit", "1"]]);
    expect(reads).toHaveLength(1);
  });

  it("does the same for a skip, and after an attempt that got no answer", async () => {
    answers("post", "/api/v1/tasks/:id/skip", noAnswer, guard);
    answers("get", "/api/v1/tasks/:id/events", ok([event({ kind: "skipped" })]));
    answers("get", "/api/v1/tasks/:id", ok(after));
    await expect(outcome(actOnOccurrence(sent, "skipped"))).resolves.toEqual({
      ok: true,
      value: after,
    });
  });

  it("compares the times as instants, to the microsecond", async () => {
    const same = { ...after, updated_at: "2026-12-03T14:05:06.123456000Z" };
    answers("post", "/api/v1/tasks/:id/complete", timeout, guard);
    answers(
      "get",
      "/api/v1/tasks/:id/events",
      ok([event({ occurred_at: "2026-12-03T08:05:06.123456-06:00" })]),
    );
    answers("get", "/api/v1/tasks/:id", ok(same));
    await expect(outcome(actOnOccurrence(sent, "completed"))).resolves.toEqual({
      ok: true,
      value: same,
    });
  });

  describe("passes the guard's refusal on when the history does not show the first attempt", () => {
    it.each([
      ["another occurrence's completion", [event({ occurrence_date: "2026-11-23" })], after],
      ["a skip, not a completion", [event({ kind: "skipped" })], after],
      ["another task's event", [event({ task_id: "other" })], after],
      ["an event with no occurrence", [event({ occurrence_date: null })], after],
      ["no events at all", [], after],
      [
        "a change since the event",
        [event()],
        { ...after, updated_at: "2026-12-03T14:05:06.123457Z" },
      ],
    ] as const)("%s", async (_name, history, now) => {
      answers("post", "/api/v1/tasks/:id/complete", timeout, guard);
      answers("get", "/api/v1/tasks/:id/events", ok(history));
      answers("get", "/api/v1/tasks/:id", ok(now));
      const e = apiError(await failure(actOnOccurrence(sent, "completed")));
      expect(e).toMatchObject({
        kind: "validation",
        status: 400,
        message: OCCURRENCE_GUARD,
        retriedAfter: "TIMEOUT",
      });
    });
  });

  it("is outcome-unknown when the history cannot be read", async () => {
    for (const [events, read] of [
      [gray(500, "DATABASE_ERROR", "x"), ok(after)],
      [timeout, ok(after)],
      [ok([event()]), noAnswer],
    ] as const) {
      answers("post", "/api/v1/tasks/:id/complete", timeout, guard);
      answers("get", "/api/v1/tasks/:id/events", events);
      answers("get", "/api/v1/tasks/:id", read);
      const e = apiError(await failure(actOnOccurrence(sent, "completed")));
      expect(e).toMatchObject({ kind: "outcome-unknown", message: messages.outcomeUnknown });
    }
  });

  it("reads no history for a guard refusal with no retry before it", async () => {
    // Any request for the history would fail the test (src/test/setup.ts).
    const seen = answers("post", "/api/v1/tasks/:id/complete", guard);
    const e = apiError(await failure(actOnOccurrence(sent, "completed")));
    expect(e).toMatchObject({ kind: "validation", message: OCCURRENCE_GUARD, retriedAfter: null });
    expect(seen).toHaveLength(1);
  });

  it("reads no history after BUSY, which the server refused before doing anything", async () => {
    answers("post", "/api/v1/tasks/:id/complete", busy(), guard);
    const e = apiError(await failure(actOnOccurrence(sent, "completed")));
    expect(e).toMatchObject({
      kind: "validation",
      message: OCCURRENCE_GUARD,
      retriedAfter: "BUSY",
    });
  });

  it("passes on any other refusal of the second attempt, which an applied first attempt would have met as the guard", async () => {
    for (const [refusal, kind] of [
      [gray(404, "NOT_FOUND", "Task not found"), "not-found"],
      [gray(400, "VALIDATION_ERROR", "This task's rule has no later occurrence"), "validation"],
      [
        gray(400, "VALIDATION_ERROR", OCCURRENCE_GUARD, { fields: { occurrence_date: ["x"] } }),
        "validation",
      ],
      [gray(409, "CONFLICT", "Conflict"), "conflict"],
    ] as const) {
      answers("post", "/api/v1/tasks/:id/complete", timeout, refusal);
      const e = apiError(await failure(actOnOccurrence(sent, "completed")));
      expect(e.kind).toBe(kind);
      expect(e.retriedAfter).toBe("TIMEOUT");
    }
  });

  it("is outcome-unknown when the second attempt gets no clear answer either", async () => {
    for (const second of [timeout, noAnswer, busy(), gray(500, "DATABASE_ERROR", "x")]) {
      const seen = answers("post", "/api/v1/tasks/:id/complete", timeout, second);
      const e = apiError(await failure(actOnOccurrence(sent, "completed")));
      expect(e.kind).toBe("outcome-unknown");
      expect(seen).toHaveLength(2);
    }
  });

  it("sends an undated one-off's completion once, with no occurrence, and never reads its history", async () => {
    const oneOff = task({ id: ID });
    const seen = answers("post", "/api/v1/tasks/:id/complete", timeout, ok(after));
    const e = apiError(await failure(actOnOccurrence(oneOff, "completed")));
    expect(e.kind).toBe("outcome-unknown");
    expect(seen.map((s) => JSON.parse(s.body))).toEqual([{}]);
  });
});

describe("historyShows", () => {
  it("shows nothing for a task with no due date, reading nothing", async () => {
    await expect(historyShows(task({ id: ID }), "completed")).resolves.toBeNull();
  });

  it("returns the task as read now when the history shows the action", async () => {
    answers("get", "/api/v1/tasks/:id/events", ok([event()]));
    answers("get", "/api/v1/tasks/:id", ok(after));
    await expect(outcome(historyShows(sent, "completed"))).resolves.toEqual({
      ok: true,
      value: after,
    });
  });

  it("rejects when the history cannot be read", async () => {
    answers("get", "/api/v1/tasks/:id/events", gray(404, "NOT_FOUND", "Task not found"));
    expect(apiError(await failure(historyShows(sent, "completed"))).kind).toBe("not-found");
  });
});
