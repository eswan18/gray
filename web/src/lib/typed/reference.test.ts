import { nowFor } from "@/lib/typed/reference";

/**
 * Now, for a parse (typed entry design 6): the device's clock read in the
 * account's zone, never the browser's, and held to the account's today.
 * The clock is a parameter, so no fake timers are needed.
 */
describe("nowFor", () => {
  const at = (iso: string) => Date.parse(iso);

  it("is the minutes past midnight in the account's zone", () => {
    expect(nowFor(at("2026-12-04T16:00:00Z"), "America/Chicago", "2026-12-04")).toEqual({
      now: 600,
      known: true,
    });
    expect(nowFor(at("2026-12-05T05:30:00Z"), "America/Chicago", "2026-12-04")).toEqual({
      now: 1410,
      known: true,
    });
    // UTC+5:30: half-hour zones count their own minutes.
    expect(nowFor(at("2026-12-04T04:30:00Z"), "Asia/Kolkata", "2026-12-04")).toEqual({
      now: 600,
      known: true,
    });
    expect(nowFor(at("2026-12-04T06:00:00Z"), "America/Chicago", "2026-12-04")).toEqual({
      now: 0,
      known: true,
    });
  });

  it("is 1440 once the clock's date there is after today, and 0 while it is before", () => {
    // 01:30 on the 5th in Chicago, the home not yet read again: every time
    // of today has passed.
    expect(nowFor(at("2026-12-05T07:30:00Z"), "America/Chicago", "2026-12-04")).toEqual({
      now: 1440,
      known: true,
    });
    // 23:30 on the 3rd in Chicago, the server already on the 4th: nothing
    // of today has passed.
    expect(nowFor(at("2026-12-04T05:30:00Z"), "America/Chicago", "2026-12-04")).toEqual({
      now: 0,
      known: true,
    });
    expect(nowFor(at("2027-01-01T05:59:00Z"), "America/Chicago", "2026-12-31")).toEqual({
      now: 1439,
      known: true,
    });
    expect(nowFor(at("2027-01-01T06:00:00Z"), "America/Chicago", "2026-12-31")).toEqual({
      now: 1440,
      known: true,
    });
  });

  it("is 0, and not known, for a zone this browser refuses", () => {
    expect(nowFor(at("2026-12-04T16:00:00Z"), "Mars/Olympus", "2026-12-04")).toEqual({
      now: 0,
      known: false,
    });
    expect(nowFor(at("2026-12-04T16:00:00Z"), "", "2026-12-04")).toEqual({ now: 0, known: false });
  });
});
