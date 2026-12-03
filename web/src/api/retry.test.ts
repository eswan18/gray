import { DEFAULT_RETRY_MS, MAX_RETRY_MS, retryAfterMs, shouldRetry, type Kind } from "@/api/retry";
import type { ErrorCode } from "@/api/types.gen";

// The CLI's rules (api/internal/cli/client/retry.go): a Retry-After wait is
// held to 0 to 10 s and is 1 s when missing or unreadable; BUSY is sent
// again for any request, TIMEOUT only for one safe to repeat. The web app
// adds an edge's 502, 503 or 504 that is not Gray's JSON (web design 7: the
// request may have been sent), treated as TIMEOUT is.

it("bounds the waits as the CLI does", () => {
  expect(DEFAULT_RETRY_MS).toBe(1_000);
  expect(MAX_RETRY_MS).toBe(10_000);
});

describe("retryAfterMs", () => {
  const now = Date.UTC(2026, 11, 3, 12, 0, 0);
  it.each([
    [null, 1_000],
    ["", 1_000],
    ["   ", 1_000],
    ["0", 0],
    ["2", 2_000],
    [" 2 ", 2_000],
    ["10", 10_000],
    ["11", 10_000],
    ["999999999999", 10_000],
    ["99999999999999999999999999999999999999", 10_000],
    [new Date(now + 3_000).toUTCString(), 3_000],
    [new Date(now - 60_000).toUTCString(), 0],
    [new Date(now + 3_600_000).toUTCString(), 10_000],
    ["soon", 1_000],
    ["-1", 1_000],
    ["1.5", 1_000],
  ] as const)("reads %j as %i ms", (value, ms) => {
    expect(retryAfterMs(value, now)).toBe(ms);
  });
});

describe("shouldRetry", () => {
  const kinds: Kind[] = ["read", "repeatable", "once"];
  const codes: (ErrorCode | null)[] = [
    "BUSY",
    "CONFLICT",
    "DATABASE_ERROR",
    "NOT_FOUND",
    "TIMEOUT",
    "UNAUTHORIZED",
    "UNKNOWN_ERROR",
    "VALIDATION_ERROR",
    null, // an envelope whose code this build does not know
  ];
  const statuses = [0, 200, 204, 302, 400, 401, 403, 404, 405, 409, 429, 500, 502, 503, 504];

  type Row = [status: number, code: ErrorCode | null, envelope: boolean, kind: Kind];
  const rows: Row[] = [];
  for (const status of statuses) {
    for (const kind of kinds) {
      for (const code of codes) rows.push([status, code, true, kind]);
      rows.push([status, null, false, kind]); // not Gray's envelope
    }
  }

  function expected([status, code, envelope, kind]: Row): boolean {
    if (status === 429 && code === "BUSY" && envelope) return true;
    if (status === 503 && code === "TIMEOUT" && envelope) return kind !== "once";
    if (!envelope && [502, 503, 504].includes(status)) return kind !== "once";
    return false;
  }

  it("retries only BUSY for every kind, and TIMEOUT or an edge's 502-504 for a read or a repeatable write", () => {
    const wrong = rows.filter((r) => shouldRetry(...r) !== expected(r));
    expect(wrong).toEqual([]);
    // The table holds each case that is true.
    expect(rows.filter(expected).length).toBe(3 + 2 + 3 * 2);
  });
});
