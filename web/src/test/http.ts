import { http, HttpResponse } from "msw";
import { vi } from "vitest";

import type { ErrorCode } from "@/api/types.gen";
import { server } from "@/test/server";

/**
 * Helpers for the tests of src/api: answers in Gray's error envelope, a
 * handler that answers its requests in turn and records them, and ways to
 * run the client under Vitest's fake timers, which hold back MSW's answers
 * until the timers move.
 */

/** One answer a handler gives: a fresh Response each time it is called. */
export type Reply = () => Response | Promise<Response>;

/** Gray's error envelope, {"error":{"code","message","fields"?}}. */
export function gray(
  status: number,
  code: ErrorCode,
  message: string,
  options: { fields?: Record<string, string[]>; headers?: Record<string, string> } = {},
): Reply {
  const error = options.fields ? { code, message, fields: options.fields } : { code, message };
  return () => HttpResponse.json({ error }, { status, headers: options.headers });
}

/** The server's 503 TIMEOUT, as httpx writes it. */
export const timeout: Reply = gray(503, "TIMEOUT", "The request took too long", {
  headers: { "Retry-After": "1" },
});

/** The server's 429 BUSY, with the given Retry-After. */
export function busy(retryAfter = "1"): Reply {
  return gray(429, "BUSY", "Too many requests at once; try again", {
    headers: { "Retry-After": retryAfter },
  });
}

/** No answer at all: the connection failed. */
export const noAnswer: Reply = () => HttpResponse.error();

/** A JSON success. */
export function ok(body: unknown, status = 200): Reply {
  return () => HttpResponse.json(body as never, { status });
}

/** 204 with no body. */
export const noContent: Reply = () => new HttpResponse(null, { status: 204 });

/** A page from something in front of the server: HTML, never Gray's JSON. */
export function page(status: number, html: string): Reply {
  return () => new HttpResponse(html, { status, headers: { "Content-Type": "text/html" } });
}

/** A request as a handler saw it. */
export type Seen = {
  method: string;
  url: URL;
  headers: Headers;
  /** The body as sent; "" when there was none. */
  body: string;
};

type Method = "get" | "post" | "patch" | "put" | "delete";

/**
 * Answers method requests to path with replies in turn, the last for every
 * request after, and returns the list each request is added to.
 */
export function answers(method: Method, path: string, ...replies: Reply[]): Seen[] {
  const seen: Seen[] = [];
  server.use(
    http[method](path, async ({ request }) => {
      const i = seen.length;
      seen.push({
        method: request.method,
        url: new URL(request.url),
        headers: request.headers,
        body: await request.text(),
      });
      return replies[Math.min(i, replies.length - 1)]();
    }),
  );
  return seen;
}

/** A promise and the functions that settle it. */
export type Deferred<T = void> = {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (reason: unknown) => void;
};

export function deferred<T = void>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

/**
 * Moves the fake clock from one timer to the next, never past one, until
 * done() holds. MSW's answers pass through fetch's own timers, so they
 * arrive only as the clock moves; stepping timer by timer keeps every wait
 * the client starts exact to the millisecond.
 */
export async function until(done: () => boolean): Promise<void> {
  for (let i = 0; ; i++) {
    // What needs no timer (a refused connection, a promise) runs first, so
    // that a condition it meets is seen before the next timer fires.
    await vi.advanceTimersByTimeAsync(0);
    if (done()) return;
    if (i === 10_000) throw new Error("until: the condition never held");
    await vi.advanceTimersToNextTimerAsync();
  }
}

/** The paths fetch is called with, in order: the order requests leave the client. */
export function spyOnSends(): () => string[] {
  const spy = vi.spyOn(globalThis, "fetch");
  return () => spy.mock.calls.map(([input]) => new URL(String(input)).pathname);
}

/**
 * p, left running while the test moves the clock itself (outcome and
 * failure move it on their own, so they come last). Its rejection is
 * handled here, so that it is not reported before the test reads it.
 */
export function started<T>(p: Promise<T>): Promise<T> {
  p.catch(() => {});
  return p;
}

export type Settled<T> = { ok: true; value: T } | { ok: false; error: unknown };

/** Runs the fake clock, timer by timer, until p settles, and says how. */
export async function outcome<T>(p: Promise<T>): Promise<Settled<T>> {
  let result: Settled<T> | undefined;
  p.then(
    (value) => (result = { ok: true, value }),
    (error: unknown) => (result = { ok: false, error }),
  );
  await until(() => result !== undefined);
  return result!;
}

/** The error p rejects with, running the fake clock as outcome does. */
export async function failure(p: Promise<unknown>): Promise<unknown> {
  const r = await outcome(p);
  if (r.ok) throw new Error(`expected a failure, got ${JSON.stringify(r.value)}`);
  return r.error;
}
