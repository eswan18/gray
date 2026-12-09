import type { ErrorCode } from "@/api/types.gen";

/**
 * Whether sending a request twice could do more than sending it once
 * (api/internal/cli/CLAUDE.md, "Standing rules"): a read changes nothing;
 * a repeatable write changes nothing more the second time (every PATCH,
 * PUT labels, POST /filters/validate, and complete and skip when they name
 * their occurrence); every other write is sent once.
 */
export type Kind = "read" | "repeatable" | "once";

export const DEFAULT_RETRY_MS = 1_000;
export const MAX_RETRY_MS = 10_000;

/** An HTTP date as servers send it (RFC 9110's IMF-fixdate), "Sun, 06 Nov 1994 08:49:37 GMT". */
const HTTP_DATE = /^[A-Z][a-z]{2}, \d{2} [A-Z][a-z]{2} \d{4} \d{2}:\d{2}:\d{2} GMT$/;

/**
 * A Retry-After value, whole seconds or an HTTP date, as a wait from 0 to
 * 10 s; 1 s when missing or unreadable (the CLI's retryAfter).
 */
export function retryAfterMs(
  value: string | null,
  now: number = Date.now(),
  maximum = MAX_RETRY_MS,
): number {
  const v = (value ?? "").trim();
  if (v === "") return DEFAULT_RETRY_MS;
  if (/^\d+$/.test(v)) return Math.min(Number(v) * 1000, maximum);
  if (!HTTP_DATE.test(v)) return DEFAULT_RETRY_MS;
  const at = Date.parse(v);
  if (Number.isNaN(at)) return DEFAULT_RETRY_MS;
  return Math.min(Math.max(at - now, 0), maximum);
}

/**
 * Whether an answer is sent again, once, after its Retry-After: BUSY for
 * any request, since the server refused before doing anything; TIMEOUT,
 * and an edge's 502, 503 or 504 that is not Gray's error envelope, only
 * for a request safe to repeat, since its outcome is unknown. envelope says
 * whether the answer is Gray's {"error":{…}}, whose code is code.
 */
export function shouldRetry(
  status: number,
  code: ErrorCode | null,
  envelope: boolean,
  kind: Kind,
): boolean {
  if (envelope && status === 429 && code === "BUSY") return true;
  if (envelope && status === 503 && code === "TIMEOUT") return kind !== "once";
  if (!envelope && (status === 502 || status === 503 || status === 504)) return kind !== "once";
  return false;
}
