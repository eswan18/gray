/*
 * STAND-IN, to be deleted at merge in favour of web/src/lib/report.ts.
 *
 * How a failed action is told landed on the web branch after this branch
 * was cut. This file is a verbatim copy of its code (git show
 * web:web/src/lib/report.ts) but for the path of the toast store, the
 * stand-in beside it. Its only importer is notices.ts: at merge, that
 * import becomes "@/lib/report", and this file and toast-store.ts go.
 */
import { isApiError, messages } from "@/api/errors";
import type { RefetchGate } from "@/api/refetch-gate";
import { toast } from "@/features/task/toast-store";

/**
 * How a failed action is told (web design 7): one toast, by the kind of
 * failure the client found (api/errors.ts). Refusals the server explains
 * (validation, conflict, forbidden) are its own words; everything else is
 * the app's, so no text of an answer that is not Gray's, and no message of
 * a server error, ever reaches the screen. A signed-out failure shows no
 * toast: the session gate changes the screen to sign-in instead.
 *
 * A field on screen shows its own validation message beside it (the
 * caller reads err.fields); report is for everything else.
 */

/** A 404: the task was deleted elsewhere, or the link is stale (web design 7). */
export const NOT_FOUND_MESSAGE = "That task was deleted, or the link is out of date.";
/** Anything that is not the client's ApiError: a bug of the app's, never shown as its text. */
export const UNEXPECTED_MESSAGE = "Something went wrong.";

export type FailureToast = { title: string; description?: string };

function isAbort(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

/** A validation's field messages, "<field>: <message>; <message>." each. */
function fieldText(fields: Readonly<Record<string, readonly string[]>>): string | undefined {
  const parts = Object.entries(fields)
    .filter(([, msgs]) => msgs.length > 0)
    .map(([field, msgs]) => `${field.replaceAll("_", " ")}: ${msgs.join("; ")}.`);
  return parts.length > 0 ? parts.join(" ") : undefined;
}

/**
 * The toast for a failed action, by kind: the server's message for
 * validation, conflict and forbidden; the app's own otherwise. verbed
 * names the action in "<subject> may or may not have been <verbed>"
 * ("completed", "added", "moved"); subject is "the task" unless given
 * ("the comment", "the time zone"). signed-out, and the caller's own
 * cancellation, give none.
 */
export function describeFailure(
  err: unknown,
  verbed: string,
  subject = "the task",
): FailureToast | null {
  if (isAbort(err)) return null;
  if (!isApiError(err)) return { title: UNEXPECTED_MESSAGE };
  switch (err.kind) {
    case "signed-out":
      return null;
    case "validation": {
      const description = fieldText(err.fields);
      return description ? { title: err.message, description } : { title: err.message };
    }
    case "conflict":
    case "forbidden":
      return { title: err.message };
    case "not-found":
      return { title: NOT_FOUND_MESSAGE };
    case "busy":
      return { title: messages.busy };
    case "outcome-unknown":
      return { title: `Gray didn't confirm it; ${subject} may or may not have been ${verbed}.` };
    case "unavailable":
      return { title: messages.unavailable };
    case "server":
      return { title: messages.server };
  }
}

/**
 * describeFailure, shown as a toast; after outcome-unknown, not-found or
 * server, every task list is refetched through the gate (held while an
 * undo window is open), since what the server holds is not what the
 * screen shows. Returns the toast's id, or null when none was shown.
 */
export function report(
  err: unknown,
  verbed: string,
  gate: Pick<RefetchGate, "invalidateLists">,
  subject?: string,
): string | null {
  const t = describeFailure(err, verbed, subject);
  const id = t ? toast.show(t) : null;
  if (
    isApiError(err) &&
    (err.kind === "outcome-unknown" || err.kind === "not-found" || err.kind === "server")
  ) {
    gate.invalidateLists();
  }
  return id;
}

/** One line saying what went wrong, for a toast's description or beside a control ("Couldn't undo"). */
export function messageOf(err: unknown): string {
  if (!isApiError(err)) return UNEXPECTED_MESSAGE;
  switch (err.kind) {
    case "validation":
      return Object.values(err.fields).find((msgs) => msgs.length > 0)?.[0] ?? err.message;
    case "conflict":
    case "forbidden":
      return err.message;
    case "not-found":
      return NOT_FOUND_MESSAGE;
    case "busy":
      return messages.busy;
    case "outcome-unknown":
      return messages.outcomeUnknown;
    case "unavailable":
      return messages.unavailable;
    case "server":
      return messages.server;
    case "signed-out":
      return messages.signedOut;
  }
}
