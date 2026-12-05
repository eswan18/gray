import type { DateString } from "@/api/types.gen";

/**
 * The reference a parse is made against (typed entry design 6): today is
 * the account's, the server's (the home's today, else me.today), and now
 * is the device's clock read in the account's zone, me.timezone, never the
 * browser's own. The port of the CLI's nowIn (api/internal/cli/task_add.go).
 */

const formats = new Map<string, Intl.DateTimeFormat>();

/** The format that reads an instant's date and time of day in timeZone; a RangeError when Intl refuses the zone. */
function formatIn(timeZone: string): Intl.DateTimeFormat {
  let f = formats.get(timeZone);
  if (!f) {
    f = new Intl.DateTimeFormat("en-CA", {
      timeZone,
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      hourCycle: "h23",
    });
    formats.set(timeZone, f);
  }
  return f;
}

/**
 * Now, for a parse: the minutes past midnight of clock (milliseconds since
 * the epoch) in timeZone, held to today: 0 when the clock's date there is
 * before today, 1440 when it is after (every time of today has passed), so
 * that a clock and a server that disagree about the day never make a time
 * alone land in the past. known is false when Intl refuses the zone, or
 * none is given; now is then 0, and the caller says so when the parse used
 * it (uses_now).
 */
export function nowFor(
  clock: number,
  timeZone: string,
  today: DateString,
): { now: number; known: boolean } {
  if (timeZone === "") return { now: 0, known: false };
  let parts: Intl.DateTimeFormatPart[];
  try {
    parts = formatIn(timeZone).formatToParts(clock);
  } catch {
    return { now: 0, known: false };
  }
  const part: Record<string, string> = {};
  for (const p of parts) part[p.type] = p.value;
  const date = `${part.year.padStart(4, "0")}-${part.month}-${part.day}`;
  if (date < today) return { now: 0, known: true };
  if (date > today) return { now: 1440, known: true };
  return { now: Number(part.hour) * 60 + Number(part.minute), known: true };
}
