import type { ErrorCode } from "@/api/types.gen";

/** What went wrong, as the app tells it apart. */
export type FailureKind =
  | "signed-out" // 401
  | "forbidden" // 403: the server's message; never starts a sign-in
  | "not-found" // 404
  | "conflict" // 409
  | "validation" // 400 and 405, with fields
  | "busy" // 429, still, after its one retry
  | "outcome-unknown" // a write that may or may not have been made
  | "unavailable" // a read failed to get an answer or sign-in could not be checked
  | "server"; // 500, or an answer that is not Gray's

/**
 * Why a request the app sent again was sent again: the first answer's code
 * (BUSY or TIMEOUT), or "network" when the first attempt got no answer, or
 * only an edge's page instead of Gray's. "session" means Gray could not check
 * sign-in and refused the request before executing it.
 */
export type RetriedAfter = ErrorCode | "network" | "session" | null;

/**
 * A request's failure. The message is safe to show as text: the server's
 * own message for a refusal (403, 404, 409, 400, 405, 429), and otherwise
 * one of messages below, never text from an answer that is not Gray's.
 */
export class ApiError extends Error {
  constructor(
    readonly kind: FailureKind,
    message: string,
    /** 0 when nothing answered. */
    readonly status: number,
    readonly code: ErrorCode | null,
    readonly fields: Readonly<Record<string, readonly string[]>> = {},
    readonly retriedAfter: RetriedAfter = null,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

export const isApiError = (e: unknown): e is ApiError => e instanceof ApiError;

/** The app's own messages, for kinds whose answer carries none fit to show. */
export const messages = {
  outcomeUnknown: "Gray didn't confirm it, so it may or may not have been made.",
  unavailable: "Gray can't be reached right now.",
  server: "Something went wrong on Gray's side.",
  busy: "Gray is busy; try again in a moment.",
  sessionUnavailable: "Gray couldn’t check your sign-in. Try again shortly.",
  signedOut: "You're signed out of Gray.",
} as const;
