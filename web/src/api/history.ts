import { ApiError, isApiError, messages } from "@/api/errors";
import { api } from "@/api/routes";
import type { Task } from "@/api/types.gen";

/** The server's occurrence guard (ops' msgChanged); a test compares it with the server's source, as the CLI's does. */
export const OCCURRENCE_GUARD = "This occurrence was already completed or the task has changed";

/**
 * After a complete or skip was sent again (it timed out, or got no answer)
 * and the second attempt was refused by the occurrence guard, whether the
 * first attempt did it: the task's newest event is that action for the
 * occurrence sent, and nothing has changed the task since (its updated_at
 * is the event's occurred_at; the server stamps both with the
 * transaction's time). The CLI's historyShows (api/internal/cli/task_actions.go).
 * It returns the task as it is now when it does, null when it does not;
 * a failure to read either is thrown: then nobody knows.
 */
export async function historyShows(
  sent: Task,
  kind: "completed" | "skipped",
): Promise<Task | null> {
  if (!sent.due_date) return null;
  const [newest] = await api.events(sent.id, 1);
  if (
    !newest ||
    newest.task_id !== sent.id ||
    newest.kind !== kind ||
    newest.occurrence_date === null ||
    newest.occurrence_date !== sent.due_date
  ) {
    return null;
  }
  const now = await api.task(sent.id);
  return now.id === sent.id && sameInstant(now.updated_at, newest.occurred_at) ? now : null;
}

/**
 * completeTask or skipTask with the CLI's after-a-retry rule
 * (occurrenceError): a guard refusal of a second attempt sent because the
 * first one's outcome was unknown is the first attempt's success when the
 * history shows the action, and outcome-unknown when the history cannot be
 * read; any other refusal is passed on as it is, since an applied first
 * attempt would have met the guard.
 */
export async function actOnOccurrence(sent: Task, kind: "completed" | "skipped"): Promise<Task> {
  try {
    return kind === "completed" ? await api.completeTask(sent) : await api.skipTask(sent);
  } catch (err) {
    if (!isGuardAfterUnknown(err)) throw err;
    let shown: Task | null;
    try {
      shown = await historyShows(sent, kind);
    } catch {
      // The first attempt may have done it, and nobody can tell: never the
      // bare refusal, which would have the user act on the next occurrence.
      throw new ApiError(
        "outcome-unknown",
        messages.outcomeUnknown,
        err.status,
        err.code,
        {},
        err.retriedAfter,
      );
    }
    if (shown) return shown;
    throw err;
  }
}

/** Whether err is the guard's refusal of an attempt sent again after TIMEOUT or no answer. */
function isGuardAfterUnknown(err: unknown): err is ApiError {
  return (
    isApiError(err) &&
    (err.retriedAfter === "TIMEOUT" || err.retriedAfter === "network") &&
    err.status === 400 &&
    err.code === "VALIDATION_ERROR" &&
    Object.keys(err.fields).length === 0 &&
    err.message === OCCURRENCE_GUARD
  );
}

/** An RFC 3339 timestamp as nanoseconds since 1970, or null; exact to the nanosecond, as Go's time.Equal and Postgres compare. */
function instant(s: string): bigint | null {
  const m = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})$/i.exec(s);
  if (!m) return null;
  const seconds = Date.parse(`${m[1]}${m[3].toUpperCase()}`);
  if (Number.isNaN(seconds)) return null;
  return BigInt(seconds) * 1_000_000n + BigInt((m[2] ?? "").padEnd(9, "0"));
}

/**
 * Whether two RFC 3339 timestamps are the same instant, to the nanosecond,
 * whatever their offsets: false when either is not one. A task's
 * updated_at and its event's occurred_at are the same transaction's time
 * when nothing has changed the task since the event (api/CLAUDE.md, "Traps").
 */
export function sameInstant(a: string, b: string): boolean {
  const x = instant(a);
  return x !== null && x === instant(b);
}
