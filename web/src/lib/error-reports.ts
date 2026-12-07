import type { QueryClient } from "@tanstack/react-query";

import { isApiError } from "@/api/errors";
import { configQuery } from "@/api/hooks";
import { api } from "@/api/routes";
import type { ErrorReport } from "@/api/types.gen";
import { screenOf } from "@/lib/screen";
import { currentLayout } from "@/lib/use-layout";

/**
 * The errors the app meets, told to Gray's server (feedback and errors
 * design 7.2), which scrubs each and sends it on to Sentry: what reaches
 * the window uncaught (an error, a promise's rejection) and what the two
 * error boundaries catch (RouteError, TaskBoundary).
 *
 * Of an Error only its name, its message and its stack are read: never
 * cause, never another property, which may hold anything. A rejection with
 * a value that is not an Error says so in fixed words, never the value.
 * The client's ApiError is never reported (the server logged it), nor an
 * abort. The app never puts text a person wrote, or the server sent, in an
 * Error's message (web/CLAUDE.md); the server scrubs every message too.
 *
 * A report is sent only when the server says it passes them on (the
 * config's feedback), through the client, once (never retried), and its
 * failure is swallowed: nothing is shown or written to the console. In a
 * page load one error (its name, its message and its first frame) is sent
 * once, at most PER_MINUTE a minute and PER_PAGE in all.
 */

/** How an error was caught: uncaught on the window, a rejection no one handled, or by an error boundary. */
export type ErrorKind = "error" | "rejection" | "render";

/** The most reports sent in any minute. */
export const PER_MINUTE = 5;
/** The most reports a page load sends. */
export const PER_PAGE = 20;

/** The browser's bounds, a courtesy: the server cuts and scrubs whatever it is sent. */
const MAX_NAME = 64;
const MAX_MESSAGE = 1_000;
const MAX_STACK = 8_000;

/** The fixed words for a rejection, or a throw, of a value that is not an Error. */
export const NOT_AN_ERROR_REJECTION = "A promise was rejected with a value that is not an Error";
export const NOT_AN_ERROR_THROWN = "A value that is not an Error was thrown";

let client: QueryClient | null = null;
/** Whether the server passes reports on, asked once a page. */
let on: Promise<boolean> | null = null;
/** Each error sent, by its name, message and first frame, with its reference. */
let sent = new Map<string, string>();
/** When each report of the last minute was sent. */
let recent: number[] = [];
let total = 0;

/**
 * Listens for errors and rejections that reach window uncaught, and makes
 * queryClient the one reports read the server's config through (main.tsx).
 * Returns what stops listening.
 */
export function installErrorReports(win: Window, queryClient: QueryClient): () => void {
  client = queryClient;
  const onError = (e: ErrorEvent) => {
    reportError(e.error, "error");
  };
  const onRejection = (e: PromiseRejectionEvent) => {
    reportError(e.reason, "rejection");
  };
  win.addEventListener("error", onError);
  win.addEventListener("unhandledrejection", onRejection);
  return () => {
    win.removeEventListener("error", onError);
    win.removeEventListener("unhandledrejection", onRejection);
    if (client === queryClient) client = null;
  };
}

/** Forgets what this page sent, and whether reports are on: for tests. */
export function resetErrorReportsForTests(): void {
  client = null;
  on = null;
  sent = new Map();
  recent = [];
  total = 0;
}

/** A new reference: 32 lower-case hex digits, the event's id at Sentry. */
export function newReference(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

function isAbort(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

/** s if it is a string, else "", cut to max UTF-16 units, never between a pair's halves. */
function bounded(s: unknown, max: number): string {
  if (typeof s !== "string") return "";
  if (s.length <= max) return s;
  const cut = s.slice(0, max);
  const last = cut.charCodeAt(cut.length - 1);
  return last >= 0xd800 && last <= 0xdbff ? cut.slice(0, -1) : cut;
}

/** The first line of stack that names a frame: Chrome's "at …", or Firefox's and Safari's "f@url". */
function firstFrame(stack: string): string {
  for (const line of stack.split("\n")) {
    const l = line.trim();
    if (l.startsWith("at ") || l.includes("@")) return l;
  }
  return "";
}

/** What is read of err: an Error's name, message and stack, and nothing else; fixed words otherwise. */
function readError(err: unknown, kind: ErrorKind): Pick<ErrorReport, "name" | "message" | "stack"> {
  if (!(err instanceof Error)) {
    return {
      name: "Error",
      message: kind === "rejection" ? NOT_AN_ERROR_REJECTION : NOT_AN_ERROR_THROWN,
      stack: "",
    };
  }
  return {
    name: bounded(err.name, MAX_NAME) || "Error",
    message: bounded(err.message, MAX_MESSAGE),
    stack: bounded(err.stack, MAX_STACK),
  };
}

/** Whether the server passes reports on: the config, asked for once a page. */
function reportsOn(): Promise<boolean> {
  if (on) return on;
  const qc = client;
  if (!qc) return Promise.resolve(false);
  on = qc.fetchQuery(configQuery).then(
    (c) => c.feedback === true,
    () => false,
  );
  return on;
}

/**
 * Reports err, caught as kind, and returns its reference, which the error
 * screen shows and a feedback can name; null for what is never reported
 * (an ApiError, an abort). An error this page already sent gives the
 * reference it was sent with, and is not sent again; past the caps,
 * nothing is sent.
 */
export function reportError(err: unknown, kind: ErrorKind): string | null {
  try {
    return report(err, kind);
  } catch {
    // An error whose name or message throws as it is read: let go, so that
    // reporting never throws an error of its own.
    return null;
  }
}

function report(err: unknown, kind: ErrorKind): string | null {
  if (isApiError(err) || isAbort(err)) return null;
  const read = readError(err, kind);
  const key = `${read.name}\n${read.message}\n${firstFrame(read.stack)}`;
  const already = sent.get(key);
  if (already) return already;
  const reference = newReference();
  const now = Date.now();
  recent = recent.filter((t) => now - t < 60_000);
  if (recent.length >= PER_MINUTE || total >= PER_PAGE) return reference;
  sent.set(key, reference);
  recent.push(now);
  total++;
  const body: ErrorReport = {
    kind,
    ...read,
    screen: screenOf(window.location.pathname),
    layout: currentLayout(),
    reference,
  };
  void reportsOn()
    .then((yes) => (yes ? api.reportError(body) : undefined))
    .catch(() => {
      // A report that could not be sent is let go: nothing to show, nothing to retry.
    });
  return reference;
}
