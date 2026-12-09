import { ApiError, messages, type RetriedAfter } from "@/api/errors";
import { MAX_IN_FLIGHT, RequestQueue } from "@/api/queue";
import { DEFAULT_RETRY_MS, retryAfterMs, shouldRetry, type Kind } from "@/api/retry";
import { reachability, signalSignedOut } from "@/api/session";
import type { ErrorCode } from "@/api/types.gen";
import { browser } from "@/lib/browser";
import { isAccountTag, pageTag, stopSnapshots } from "@/lib/snapshot";

/**
 * The one place the app makes requests (ESLint refuses fetch anywhere
 * else). Every request goes to this page's own origin, under the server's
 * /api, with the browser's session cookie and nothing else that
 * authenticates; it holds a slot of the request cap only while an attempt
 * is in flight; and it is sent again at most once, by the CLI's rules
 * (api/internal/cli/client):
 *
 *   - 429 BUSY, for any request, after Retry-After: the server refused it
 *     before doing anything.
 *   - 503 TIMEOUT, no answer (a network failure, or none in 30 s), or an
 *     edge's 502, 503 or 504 that is not Gray's: only for a read or a
 *     repeatable write, after Retry-After or 1 s. Any other write is then
 *     outcome-unknown: it may or may not have been made.
 *
 * Session renewal is separate from application work. Gray can defer a request
 * before execution (428), or ask it to retry after a sign-in outage (503).
 *
 * A page holds one account: an answer whose
 * Gray-Account header names another account than the page's tag is never
 * handed on. The snapshot is removed, and the page loads afresh, with the
 * new account's tag; a second such answer within ACCOUNT_RELOAD_MS of a
 * reload is the session's end instead (the sign-in screen), never a loop.
 *
 * A repeatable write whose first attempt may have landed (TIMEOUT or no
 * answer) and whose second is not a success is outcome-unknown too, as the
 * CLI's uncertain says, except that a complete or skip naming its
 * occurrence (guarded) passes on Gray's refusal, which history.ts reads.
 */

export interface Call {
  method: "GET" | "POST" | "PATCH" | "PUT" | "DELETE";
  /** "/api/v1/…" or "/api/internal/…", path segments already encoded. */
  path: string;
  query?: Record<string, string | number | undefined>;
  body?: unknown;
  kind: Kind;
  /** Answered 204 with no body: a delete, sign-out. Any other success must be JSON. */
  empty?: boolean;
  /**
   * A complete or skip that names its occurrence: the server's occurrence
   * guard refuses a second attempt that would act again, so a refusal of
   * the second attempt is an answer, not an unknown.
   */
  guarded?: boolean;
  signal?: AbortSignal;
}

/**
 * How long one attempt may take, its answer's body included, before it is
 * given up as no answer: the CLI's attempt timeout. The server ends its own
 * work in 9 s and waits at most 2 s for a slot, so only a lost connection
 * takes this long, and it would otherwise hold its slot for as long as the
 * browser keeps it open.
 */
export const ATTEMPT_TIMEOUT_MS = 30_000;

const queue = new RequestQueue(MAX_IN_FLIGHT);

/** The app's one queue, for tests that count requests in flight. */
export function queueForTests(): RequestQueue {
  return queue;
}

/** An attempt's answer, its body read whole. */
type Answer = {
  answered: true;
  status: number;
  headers: Headers;
  /** The body is JSON (by its Content-Type) and parsed. */
  parsed: boolean;
  body: unknown;
};

/** No answer: fetch failed, the body could not be read, or the attempt ran out of time. The request may have been sent. */
type Attempt = { answered: false } | Answer;

/** Gray's error envelope, {"error":{"code","message","fields"?}}. */
type Envelope = {
  /** null for a code this build does not know. */
  code: ErrorCode | null;
  message: string;
  fields: Record<string, string[]>;
};

// The check has no application side effects. Failures use the read error
// rules, and only this exact success allows a deferred operation to resume.
const sessionCheck: Call = {
  method: "POST",
  path: "/api/internal/session/renew",
  kind: "read",
  empty: true,
};
let renewal: Promise<Attempt> | undefined;
const localSessionLock = new RequestQueue(1);

// Reading cookies and installing a rotated pair must finish before another tab
// renews or signs out. On plain HTTP Web Locks may be unavailable.
function withSessionLock<T>(operation: () => Promise<T>): Promise<T> {
  return navigator.locks
    ? navigator.locks.request("gray-session-renewal", operation)
    : localSessionLock.run(operation);
}

function renewSession(): Promise<Attempt> {
  if (!renewal) {
    // No caller's AbortSignal: leaving a screen must not discard a successful
    // rotation. keepalive lets the browser receive cookies through navigation.
    renewal = withSessionLock(() =>
      queue.run(() => attempt(sessionCheck, url(sessionCheck), true)),
    ).finally(() => {
      renewal = undefined;
    });
  }
  return renewal;
}

/** Sends call under the request cap and the retry rules. */
export async function send<T>(call: Call): Promise<T> {
  const target = url(call);
  const request = () => queue.run(() => attempt(call, target), call.signal);
  let retriedAfter: RetriedAfter = null;
  let renewed = false;
  for (;;) {
    // Logout also writes session cookies. Order it after any renewal already in flight.
    let a = call.path === "/api/v1/logout" ? await withSessionLock(request) : await request();
    let checking = false;
    if (a.answered && a.status === 428 && a.headers.get("Gray-Session") === "renew") {
      if (renewed) throw new ApiError("unavailable", messages.sessionUnavailable, a.status, null);
      a = await renewSession();
      call.signal?.throwIfAborted();
      if (a.answered && foreign(a.headers)) return anotherAccount<T>(a, retriedAfter);
      if (a.answered && a.status === 204) {
        renewed = true;
        continue; // The 428 was issued before the handler ran, including for a POST.
      }
      if (a.answered && a.status >= 200 && a.status < 300) {
        throw new ApiError("unavailable", messages.sessionUnavailable, a.status, null);
      }
      checking = true;
    }
    const env = a.answered ? envelopeOf(a) : null;
    const sessionUnavailable =
      a.answered && a.status === 503 && a.headers.get("Gray-Session") === "unavailable";
    const again = sessionUnavailable ? "session" : checking ? null : retryAfter(a, env, call.kind);
    if (again !== null && retriedAfter === null) {
      retriedAfter = again;
      const delay = a.answered
        ? retryAfterMs(
            a.headers.get("Retry-After"),
            Date.now(),
            sessionUnavailable ? 30_000 : undefined,
          )
        : DEFAULT_RETRY_MS;
      await sleep(delay, call.signal);
      continue;
    }
    reachability.report(a.answered && !(env === null && isEdgeFailure(a.status)));
    if (a.answered && foreign(a.headers)) return anotherAccount<T>(a, retriedAfter);
    const uncertain =
      call.kind !== "read" && (retriedAfter === "TIMEOUT" || retriedAfter === "network");
    if (sessionUnavailable && !uncertain) {
      throw new ApiError(
        "unavailable",
        messages.sessionUnavailable,
        503,
        env?.code ?? null,
        {},
        retriedAfter,
      );
    }
    // If only the session check failed, the business request was refused
    // before execution. A previous ambiguous write still keeps its normal rules.
    return finish<T>(a, env, checking && !uncertain ? sessionCheck : call, retriedAfter);
  }
}

/** The sessionStorage key holding when the page last reloaded for another account's answer. */
export const ACCOUNT_RELOAD_KEY = "gray:account-reload";
/** A second answer of another account within this long of a reload is not reloaded for. */
export const ACCOUNT_RELOAD_MS = 10_000;

// Older sessions can open a document with no account cookie. Bind that
// document to the first account Gray identifies, in memory for this page only.
let observedAccount = "";

function expectedAccount(): string {
  return pageTag() || observedAccount;
}

/** Whether this response belongs to another account than the page. */
function foreign(headers: Headers): boolean {
  const theirs = headers.get("Gray-Account");
  if (!theirs) return false;
  const ours = expectedAccount();
  if (ours) return theirs !== ours;
  if (isAccountTag(theirs)) observedAccount = theirs;
  return false;
}

/**
 * Another account's answer: never used. The snapshot goes and the page
 * reloads, the caller's promise never settling; within ACCOUNT_RELOAD_MS
 * of the last such reload, the session counts as ended instead.
 */
function anotherAccount<T>(a: Answer, retriedAfter: RetriedAfter): Promise<T> {
  stopSnapshots();
  let reload = false;
  try {
    const last = Number(window.sessionStorage.getItem(ACCOUNT_RELOAD_KEY));
    const now = Date.now();
    if (!(last > 0 && now - last < ACCOUNT_RELOAD_MS)) {
      window.sessionStorage.setItem(ACCOUNT_RELOAD_KEY, String(now));
      reload = true;
    }
  } catch {
    // No storage, no guard against a loop: the session ends instead.
  }
  if (reload) {
    browser.reload();
    return new Promise<T>(() => {});
  }
  signalSignedOut();
  return Promise.reject(
    new ApiError("signed-out", messages.signedOut, a.status, null, {}, retriedAfter),
  );
}

/** Why a is sent again, if the rules allow it: its code, or "network" when nothing of Gray's answered. */
function retryAfter(a: Attempt, env: Envelope | null, kind: Kind): RetriedAfter {
  if (!a.answered) return kind === "once" ? null : "network";
  if (!shouldRetry(a.status, env?.code ?? null, env !== null, kind)) return null;
  return env?.code ?? "network";
}

/** A gateway's answer that the server gave none: 502, 503 or 504. */
function isEdgeFailure(status: number): boolean {
  return status === 502 || status === 503 || status === 504;
}

/** The paths requests may go to: the server's API, never /oauth or another origin. */
const API_PATH = /^\/api\/(?:v1|internal)\/./;

/** call's URL, on this page's origin, with each query value that is set. */
function url(call: Call): URL {
  const u = new URL(call.path, window.location.origin);
  if (
    !API_PATH.test(call.path) ||
    u.origin !== window.location.origin ||
    !API_PATH.test(u.pathname)
  ) {
    throw new Error("client: a request's path is not a path of the server's API");
  }
  for (const [name, value] of Object.entries(call.query ?? {})) {
    if (value !== undefined) u.searchParams.set(name, String(value));
  }
  return u;
}

/** Sends call once, to target, and reads its answer whole. */
async function attempt(call: Call, target: URL, renewing = false): Promise<Attempt> {
  const caller = call.signal;
  caller?.throwIfAborted();
  const headers: Record<string, string> = { Accept: "application/json" };
  if (!renewing) headers["Gray-Session"] = "defer-renewal";
  // Every request that is not a GET says it is JSON, body or no body: the
  // server's cross-site rule refuses a write without it (httpx.CrossSite).
  if (call.method !== "GET") {
    headers["Content-Type"] = "application/json";
    const account = expectedAccount();
    if (account) headers["Gray-Account"] = account;
  }

  const controller = new AbortController();
  const onAbort = () => controller.abort(caller?.reason);
  caller?.addEventListener("abort", onAbort, { once: true });
  const timer = setTimeout(
    () => controller.abort(new DOMException("No answer in time", "TimeoutError")),
    ATTEMPT_TIMEOUT_MS,
  );
  try {
    let res: Response;
    let text: string;
    try {
      res = await fetch(target, {
        method: call.method,
        headers,
        body: call.body === undefined ? undefined : JSON.stringify(call.body),
        credentials: "same-origin",
        keepalive: renewing,
        cache: "no-store",
        // A redirect is never the API's; following one could leave the origin.
        redirect: "manual",
        signal: controller.signal,
      });
      text = await res.text();
    } catch {
      if (caller?.aborted) throw caller.reason; // the caller's own cancellation
      // The request may have been sent; its answer was lost, or never came.
      return { answered: false };
    }
    let parsed = false;
    let body: unknown;
    if (isJSON(res.headers.get("Content-Type")) && text.trim() !== "") {
      try {
        body = JSON.parse(text);
        parsed = true;
      } catch {
        // Not JSON though it says so: an answer, but not one to read.
      }
    }
    return { answered: true, status: res.status, headers: res.headers, parsed, body };
  } finally {
    clearTimeout(timer);
    caller?.removeEventListener("abort", onAbort);
  }
}

function isJSON(contentType: string | null): boolean {
  return /^application\/json\s*(?:;|$)/i.test((contentType ?? "").trim());
}

/** Every code of the server's envelope, so that an unknown one is told apart. */
const CODES = {
  BUSY: true,
  CONFLICT: true,
  DATABASE_ERROR: true,
  NOT_FOUND: true,
  TIMEOUT: true,
  UNAUTHORIZED: true,
  UNKNOWN_ERROR: true,
  VALIDATION_ERROR: true,
} satisfies Record<ErrorCode, true>;

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

/** a's envelope, or null when a is not an error in Gray's envelope. */
function envelopeOf(a: Answer): Envelope | null {
  if (a.status < 400 || !a.parsed || !isObject(a.body)) return null;
  const e = a.body.error;
  if (
    !isObject(e) ||
    typeof e.code !== "string" ||
    e.code === "" ||
    typeof e.message !== "string"
  ) {
    return null;
  }
  const code = Object.hasOwn(CODES, e.code) ? (e.code as ErrorCode) : null;
  return { code, message: e.message, fields: readFields(e.fields) };
}

/** An envelope's fields, each a list of messages; anything else is left out. */
function readFields(v: unknown): Record<string, string[]> {
  if (!isObject(v)) return {};
  return Object.fromEntries(
    Object.entries(v)
      .map(([name, msgs]): [string, string[]] => [
        name,
        Array.isArray(msgs) ? msgs.filter((m): m is string => typeof m === "string") : [],
      ])
      .filter(([, msgs]) => msgs.length > 0),
  );
}

/** Turns the answer that ends a request into its value or its ApiError, never retrying again. */
function finish<T>(a: Attempt, env: Envelope | null, call: Call, retriedAfter: RetriedAfter): T {
  const read = call.kind === "read";
  const status = a.answered ? a.status : 0;
  const code = env?.code ?? null;
  const fail = (kind: ApiError["kind"], message: string, fields: Envelope["fields"] = {}) =>
    new ApiError(kind, message, status, code, fields, retriedAfter);
  // No clear answer: a read got nothing; a write may or may not have been made.
  const unclear = () =>
    read
      ? fail("unavailable", messages.unavailable)
      : fail("outcome-unknown", messages.outcomeUnknown);

  if (!a.answered) throw unclear();

  if (status >= 200 && status < 300) {
    if (call.empty || a.parsed) return (call.empty ? undefined : a.body) as T;
    // A success that cannot be read: for a write, it may have been made.
    throw read ? fail("server", messages.server) : unclear();
  }

  if (status === 401) {
    signalSignedOut();
    throw fail("signed-out", messages.signedOut);
  }

  // The first attempt may have landed, and this one did not succeed: nobody
  // knows what the write did, unless the server's occurrence guard says.
  const firstMayHaveLanded = !read && (retriedAfter === "TIMEOUT" || retriedAfter === "network");
  const refusal = env !== null && status >= 400 && status < 500 && code !== "BUSY";
  if (firstMayHaveLanded && !(call.guarded && refusal)) throw unclear();

  if (env !== null) {
    switch (status) {
      case 400:
      case 405:
        throw fail("validation", env.message, env.fields);
      case 403:
        throw fail("forbidden", env.message);
      case 404:
        throw fail("not-found", env.message);
      case 409:
        throw fail("conflict", env.message);
      case 429:
        throw fail("busy", env.message || messages.busy);
    }
    if (status === 503 && code === "TIMEOUT") throw unclear();
    // 500 and anything else: the envelope's code is kept, its message not shown.
    throw fail("server", messages.server);
  }

  // Not Gray's: a proxy's or a gateway's page, an empty or unreadable body,
  // or a redirect. Its text is never shown.
  if (status === 429) throw fail("busy", messages.busy);
  if (status >= 500) {
    // A gateway's failure may hide a write that was made.
    if (!read) throw unclear();
    throw isEdgeFailure(status) ? unclear() : fail("server", messages.server);
  }
  // A refusal in front of the server, or a redirect: it never reached Gray.
  throw fail("server", messages.server);
}

/** Waits ms, or rejects with signal's reason when it aborts first. */
function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    if (signal?.aborted) {
      reject(signal.reason);
      return;
    }
    const onAbort = () => {
      clearTimeout(timer);
      reject(signal?.reason);
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}
