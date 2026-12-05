import {
  carryNote,
  carryReady,
  describe as describeRule,
  FIRST_DATE,
  fromRule,
  LAST_DATE,
  leadOf,
  leadText,
  MAX_INTERVAL,
  MAX_LEAD_DAYS,
  modeWords,
  ordinal,
  overdueWords,
  readyOn,
  repeatPatch,
  repeatText,
  skipWarning,
  toRule,
  weekdayOf,
  WEEKDAYS,
  type Preset,
  type Weekday,
} from "@/lib/repeat";
import { task } from "@/test/fixtures";

// As text, so that TypeScript does not infer a type from 400 kB of JSON.
import casesText from "./repeat-cases.gen.json?raw";

/**
 * The CLI's own cases, written by the Go (api/internal/cli/dates,
 * TestWebRepeatCases; make repeat-cases): every case of its tests of
 * Describe, SkipWarning, Every, LeadOf and ReadyOn, and thousands generated
 * beside them, each with what the Go gives. The Go fails when this file is
 * out of date, and these tests fail when the port gives anything else for
 * any row.
 */
type Row = [rule: string, due: string, words: string | null, warning: string];
type Cases = {
  max_interval: number;
  max_lead_days: number;
  first_date: string;
  last_date: string;
  ordinals: [number, string][];
  groups: { name: string; rows: Row[] }[];
  presets: [input: string, rule: string][];
  lead_of: [due: string, ready: string, days: number | null][];
  ready_on: [due: string, days: number, ready: string | null][];
  lead_text: [days: number, words: string][];
};
const cases = JSON.parse(casesText) as Cases;

const NTH = String.raw`(\d+(?:st|nd|rd|th))`;
const MONTH = String.raw`(January|February|March|April|May|June|July|August|September|October|November|December) (\d{4})`;
/** The CLI's monthly warning for every month, which names --every month-end. */
const CLI_MONTHS = new RegExp(
  `^warning: this task repeats on the ${NTH}, so it skips the months that have no \\1 \\(the first is ${MONTH}\\); ` +
    "--every month-end repeats on the last day of every month instead$",
);
/** The CLI's monthly warning for every N months, which names the rule for their last days. */
const CLI_MONTHS_EVERY = new RegExp(
  `^warning: this task repeats on the ${NTH}, so it skips the months that have no \\1 \\(the first is ${MONTH}\\); ` +
    String.raw`--rrule "(FREQ=MONTHLY;INTERVAL=([0-9]+);BYMONTHDAY=-1)" repeats every ([0-9]+) months on the last day instead$`,
);
/** The CLI's yearly warning. */
const CLI_LEAP =
  /^warning: this task repeats on 29 February, so it repeats only in leap years \(the first year it skips is (\d{4})\)$/;

/**
 * The web app's words for the CLI's warning: the same clauses, naming the
 * same first month or year skipped, and, for months, the editor's own
 * choice in place of the CLI's: "Last day of the month" for its --every
 * month-end, and "On the last day of the month" beside "Every N months"
 * for its --rrule, whose rule the editor must then write exactly. Where the
 * CLI suggests an interval above MAX_INTERVAL, which the server refuses and
 * the editor cannot offer, the web app suggests nothing. A warning in any
 * other words fails, so that a change to the CLI's is seen here.
 */
function webWarning(cli: string): string {
  if (cli === "") return "";
  const months = CLI_MONTHS.exec(cli);
  if (months) {
    const [, nth, month, year] = months;
    return (
      `This task repeats on the ${nth}, so it skips the months that have no ${nth} (the first is ${month} ${year}). ` +
      "Choose “Last day of the month” to repeat on every month's last day instead."
    );
  }
  const every = CLI_MONTHS_EVERY.exec(cli);
  if (every) {
    const [, nth, month, year, rule, n, inWords] = every;
    if (n !== inWords)
      throw new Error(`the CLI's warning names two intervals: ${JSON.stringify(cli)}`);
    const skips = `This task repeats on the ${nth}, so it skips the months that have no ${nth} (the first is ${month} ${year}).`;
    if (Number(n) > MAX_INTERVAL) {
      if (rule !== `FREQ=MONTHLY;INTERVAL=${n};BYMONTHDAY=-1`)
        throw new Error(`not the CLI's rule: ${rule}`);
      return skips;
    }
    const offered = toRule({ kind: "every", n: Number(n), unit: "month", lastDay: true });
    if (offered !== rule) {
      throw new Error(`the CLI suggests ${rule}, but the editor's choice writes ${offered}`);
    }
    return `${skips} Choose “On the last day of the month” to repeat every ${n} months on the last day instead.`;
  }
  const leap = CLI_LEAP.exec(cli);
  if (leap) {
    return `This task repeats on 29 February, so it repeats only in leap years (the first year it skips is ${leap[1]}).`;
  }
  throw new Error(`the CLI's warning has words the web app does not know: ${JSON.stringify(cli)}`);
}

it("translates the CLI's warnings by exact patterns, refusing any other words", () => {
  expect(webWarning("")).toBe("");
  for (const cli of [
    "warning: this task repeats on the 31st, so it skips the months that have no 31st; --every month-end repeats on the last day of every month instead",
    "warning: this task repeats on the 31st, so it skips the months that have no 30th (the first is February 2027); --every month-end repeats on the last day of every month instead",
    "warning: this task repeats on the 31st, so it skips the months that have no 31st (the first is Febuary 2027); --every month-end repeats on the last day of every month instead",
    'warning: this task repeats on the 29th, so it skips the months that have no 29th (the first is February 2027); --rrule "FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1" repeats every 4 months on the last day instead',
    'warning: this task repeats on the 29th, so it skips the months that have no 29th (the first is February 2027); --rrule "FREQ=MONTHLY;BYMONTHDAY=-1;INTERVAL=3" repeats every 3 months on the last day instead',
    "warning: this task repeats on 29 February, so it repeats only in leap years",
    "warning: this task repeats on 29 February, so it repeats only in leap years (the first year it skips is 2100).",
  ]) {
    expect(() => webWarning(cli), cli).toThrow();
  }
});

describe("the port against the CLI's own output", () => {
  it("has the cases: the CLI's tables and the generated ones", () => {
    const names = cases.groups.map((g) => g.name);
    expect(names).toEqual(
      expect.arrayContaining([
        "TestDescribe",
        "TestDescribeLeavesOtherRulesAlone",
        "TestDescribeEveryPreset",
        "TestDescribeSaysWhatIsSkipped",
        "TestSkipWarning",
        "every day of 2028, a leap year",
        "intervals",
        "every set of weekdays",
        "firstSkip: every 1 to 12 months from the 29th to the 31st",
        "firstSkip: longer intervals in months",
        "firstSkip: 29 February every N years",
        "raw rules: only a rule put into words is warned of",
        "the rules the warnings suggest",
      ]),
    );
    const rows = cases.groups.reduce((n, g) => n + g.rows.length, 0);
    expect(rows).toBeGreaterThan(9000);
    // Each of the CLI's three warnings, and rules on the 29th to the 31st
    // that skip nothing.
    const all = cases.groups.flatMap((g) => g.rows);
    expect(all.filter(([, , , w]) => CLI_MONTHS.test(w)).length).toBeGreaterThan(300);
    expect(all.filter(([, , , w]) => CLI_MONTHS_EVERY.test(w)).length).toBeGreaterThan(1000);
    expect(all.filter(([, , , w]) => CLI_LEAP.test(w)).length).toBeGreaterThan(200);
    const firstSkip = cases.groups.find((g) => g.name.startsWith("firstSkip: every 1 to 12"));
    expect(firstSkip?.rows.filter(([, , , w]) => w === "").length).toBeGreaterThan(1000);
    // Every day of a leap year, under each rule whose words depend on it.
    const leap = cases.groups.find((g) => g.name === "every day of 2028, a leap year");
    expect(new Set(leap?.rows.map(([, due]) => due)).size).toBe(366);
  });

  it.each(cases.groups.map((g) => [g.name, g.rows] as const))(
    "%s: describe and skipWarning give the Go's answer for every row",
    (_name, rows) => {
      const wrong: string[] = [];
      for (const [rule, due, words, warning] of rows) {
        const d = due === "" ? null : due;
        const gotWords = describeRule(rule, d);
        if (gotWords !== words) {
          wrong.push(
            `describe(${JSON.stringify(rule)}, ${due}) = ${JSON.stringify(gotWords)}, want ${JSON.stringify(words)}`,
          );
        }
        const gotWarning = skipWarning(rule, d);
        const want = webWarning(warning);
        if (gotWarning !== want) {
          wrong.push(
            `skipWarning(${JSON.stringify(rule)}, ${due}) = ${JSON.stringify(gotWarning)}, want ${JSON.stringify(want)}`,
          );
        }
      }
      expect(wrong).toEqual([]);
    },
  );

  it("gives the Go's ordinal for every number", () => {
    expect(cases.ordinals.length).toBeGreaterThan(150);
    const wrong = cases.ordinals.filter(([n, s]) => ordinal(n) !== s);
    expect(wrong).toEqual([]);
  });

  it("has the CLI's largest interval, longest lead, and first and last dates", () => {
    expect(MAX_INTERVAL).toBe(cases.max_interval);
    expect(MAX_LEAD_DAYS).toBe(cases.max_lead_days);
    expect(FIRST_DATE).toBe(cases.first_date);
    expect(LAST_DATE).toBe(cases.last_date);
  });

  it("offers, and writes exactly, every rule the CLI's warnings suggest instead", () => {
    const suggested = cases.groups.find((g) => g.name === "the rules the warnings suggest");
    expect(suggested?.rows.length).toBeGreaterThan(10);
    const wrong: string[] = [];
    let offered = 0;
    for (const [rule, due] of suggested?.rows ?? []) {
      const preset = fromRule(rule);
      const n = Number(/INTERVAL=([0-9]+)/.exec(rule)?.[1]);
      if (n > MAX_INTERVAL) {
        // A rule the server refuses: the editor keeps it as it is, and the warning suggests nothing.
        if (preset.kind !== "custom")
          wrong.push(`${rule}: fromRule gives ${JSON.stringify(preset)}`);
      } else if (preset.kind !== "every" || !preset.lastDay || toRule(preset) !== rule) {
        wrong.push(`${rule}: fromRule gives ${JSON.stringify(preset)}`);
      } else {
        offered++;
      }
      if (describeRule(rule, due) !== `every ${n} months on the last day`) {
        wrong.push(`${rule}: ${describeRule(rule, due)}`);
      }
      if (skipWarning(rule, due) !== "") wrong.push(`${rule} due ${due} is warned of`);
    }
    expect(wrong).toEqual([]);
    expect(offered).toBeGreaterThan(10);
  });

  it("counts a lead from a due date and a ready date as the CLI's LeadOf does, for every row", () => {
    expect(cases.lead_of.length).toBeGreaterThan(1000);
    const wrong = cases.lead_of
      .filter(([due, ready, days]) => leadOf(due, ready) !== days)
      .map(
        ([due, ready, days]) => `leadOf(${due}, ${ready}) = ${leadOf(due, ready)}, want ${days}`,
      );
    expect(wrong).toEqual([]);
    // Both answers, and both ends of the range, are among the rows.
    expect(cases.lead_of.some(([, , days]) => days === null)).toBe(true);
    expect(cases.lead_of.some(([, , days]) => days === 0)).toBe(true);
    expect(cases.lead_of.some(([, , days]) => days === MAX_LEAD_DAYS)).toBe(true);
  });

  it("counts a ready date back from a due date as the CLI's ReadyOn does, for every row", () => {
    expect(cases.ready_on.length).toBeGreaterThan(500);
    const wrong = cases.ready_on
      .filter(([due, days, ready]) => readyOn(due, days) !== ready)
      .map(
        ([due, days, ready]) => `readyOn(${due}, ${days}) = ${readyOn(due, days)}, want ${ready}`,
      );
    expect(wrong).toEqual([]);
    expect(cases.ready_on.some(([, , ready]) => ready === FIRST_DATE)).toBe(true);
    expect(cases.ready_on.some(([, , ready]) => ready === null)).toBe(true);
  });

  it("puts a lead into words as the CLI's show and edit do", () => {
    expect(cases.lead_text.length).toBeGreaterThan(10);
    const wrong = cases.lead_text.filter(([days, words]) => leadText(days) !== words);
    expect(wrong).toEqual([]);
  });

  it("writes the rule the CLI's --every writes for each preset both have", () => {
    const wrong: string[] = [];
    for (const [input, rule] of cases.presets) {
      const preset = presetOf(input);
      if (preset === null) {
        // A preset the editor does not offer (every 2 years): shown as set elsewhere.
        if (fromRule(rule).kind !== "custom") wrong.push(`${input}: ${rule} is not custom`);
        continue;
      }
      if (toRule(preset) !== rule)
        wrong.push(`${input}: toRule gives ${toRule(preset)}, the CLI ${rule}`);
      const back = fromRule(rule);
      if (back.kind === "custom" || toRule(back) !== rule) {
        wrong.push(`${input}: fromRule(${rule}) is ${JSON.stringify(back)}`);
      }
    }
    expect(wrong).toEqual([]);
    expect(cases.presets.length).toBeGreaterThan(250);
  });
});

/** The editor's preset for one of the CLI's --every presets, or null when it has none. */
function presetOf(input: string): Preset | null {
  const plain: Record<string, Preset> = {
    day: { kind: "daily" },
    week: { kind: "weekly" },
    month: { kind: "monthly" },
    year: { kind: "yearly" },
    weekday: { kind: "weekdays" },
    "month-end": { kind: "month-end" },
  };
  if (Object.hasOwn(plain, input)) return plain[input];
  const m = /^([0-9]+)([dwmy])$/.exec(input);
  if (m) {
    const n = Number(m[1]);
    const unit = ({ d: "day", w: "week", m: "month", y: "year" } as const)[
      m[2] as "d" | "w" | "m" | "y"
    ];
    if (n === 1) return plain[unit];
    return unit === "year" ? null : { kind: "every", n, unit };
  }
  const names: Record<string, Weekday> = {
    mon: "MO",
    tue: "TU",
    wed: "WE",
    thu: "TH",
    fri: "FR",
    sat: "SA",
    sun: "SU",
  };
  return { kind: "weekly-on", days: input.split(",").map((name) => names[name]) };
}

describe("describe", () => {
  // TestDescribe's and TestDescribeSaysWhatIsSkipped's words, as the
  // panel's readers will meet them.
  it.each([
    ["FREQ=WEEKLY;INTERVAL=2", "2026-12-15", "every 2 weeks"],
    ["FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", "2026-12-15", "every weekday"],
    ["FREQ=WEEKLY;BYDAY=SU,MO", "2026-12-15", "every week on Mon and Sun"],
    ["FREQ=MONTHLY;BYMONTHDAY=-1", "2026-12-15", "every month on its last day"],
    ["FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1", "2026-12-15", "every 3 months on the last day"],
    ["FREQ=MONTHLY", "2027-01-31", "every month on the 31st (months without a 31st are skipped)"],
    ["FREQ=MONTHLY", "2027-01-28", "every month"],
    ["FREQ=YEARLY", "2028-02-29", "every 29 February (leap years only)"],
    [
      "FREQ=YEARLY;INTERVAL=3",
      "2028-02-29",
      "every 3 years on 29 February (years without a 29 February are skipped)",
    ],
    // Only when a month or year the rule lands on, up to 2200-12-31, lacks the day.
    ["FREQ=MONTHLY;INTERVAL=12", "2027-01-31", "every 12 months"], // only Januaries
    ["FREQ=MONTHLY;INTERVAL=2", "2027-01-30", "every 2 months"], // never a February
    [
      "FREQ=MONTHLY;INTERVAL=3",
      "2026-11-29",
      "every 3 months on the 29th (months without a 29th are skipped)",
    ],
    [
      "FREQ=MONTHLY;INTERVAL=48",
      "2028-02-29",
      "every 48 months on the 29th (months without a 29th are skipped)",
    ], // February 2100
    ["FREQ=MONTHLY;INTERVAL=192", "2028-02-29", "every 192 months"], // 2044 to 2188, all leap years
    ["FREQ=MONTHLY", "2200-12-31", "every month"], // no month after it
    [
      "FREQ=YEARLY;INTERVAL=4",
      "2028-02-29",
      "every 4 years on 29 February (years without a 29 February are skipped)",
    ], // 2100
    ["FREQ=YEARLY;INTERVAL=16", "2028-02-29", "every 16 years"],
    ["FREQ=YEARLY;INTERVAL=400", "2000-02-29", "every 400 years"], // 2400 is past the last date
  ])("describes %s due %s as %j", (rule, due, words) => {
    expect(describeRule(rule, due)).toBe(words);
  });

  it("leaves a rule it cannot put exactly into words alone", () => {
    for (const rule of ["FREQ=MONTHLY;BYDAY=-1FR", "freq=daily", "FREQ=DAILY;COUNT=3", ""]) {
      expect(describeRule(rule, "2026-12-15")).toBeNull();
    }
  });

  it("does not describe a monthly or yearly rule without a due date, but does the rest", () => {
    for (const rule of ["FREQ=MONTHLY", "FREQ=YEARLY", "FREQ=MONTHLY;INTERVAL=2"]) {
      expect(describeRule(rule, null)).toBeNull();
    }
    for (const rule of ["FREQ=DAILY", "FREQ=WEEKLY;BYDAY=MO", "FREQ=MONTHLY;BYMONTHDAY=-1"]) {
      expect(describeRule(rule, null)).not.toBeNull();
    }
  });

  it("reads a due date that is not a date as none, never through Date", () => {
    for (const due of [
      "2027-02-29",
      "1900-02-29", // a century that is not a leap year
      "2100-02-29",
      "2027-04-31",
      "2027-13-01",
      "2027-1-31",
      "2027-01-31T00:00:00Z",
      "31/01/2027",
      "",
      "0000-01-31",
    ]) {
      expect(describeRule("FREQ=MONTHLY", due)).toBeNull();
      expect(describeRule("FREQ=YEARLY", due)).toBeNull();
      expect(skipWarning("FREQ=MONTHLY", due)).toBe("");
      expect(skipWarning("FREQ=YEARLY", due)).toBe("");
      expect(describeRule("FREQ=DAILY", due)).toBe("every day");
    }
    // 2000 was a leap year: a century divisible by 400.
    expect(describeRule("FREQ=YEARLY", "2000-02-29")).toBe("every 29 February (leap years only)");
  });
});

describe("skipWarning", () => {
  // TestSkipWarning's cases, in the web app's words.
  const lastDayOfTheMonth =
    "Choose “Last day of the month” to repeat on every month's last day instead.";
  it.each([
    [
      "FREQ=MONTHLY",
      "2027-01-31",
      `This task repeats on the 31st, so it skips the months that have no 31st (the first is February 2027). ${lastDayOfTheMonth}`,
    ],
    [
      "FREQ=MONTHLY;INTERVAL=3",
      "2026-11-29",
      "This task repeats on the 29th, so it skips the months that have no 29th (the first is February 2027). " +
        "Choose “On the last day of the month” to repeat every 3 months on the last day instead.",
    ],
    [
      "FREQ=MONTHLY;INTERVAL=48",
      "2028-02-29",
      "This task repeats on the 29th, so it skips the months that have no 29th (the first is February 2100). " +
        "Choose “On the last day of the month” to repeat every 48 months on the last day instead.",
    ],
    [
      "FREQ=YEARLY",
      "2028-02-29",
      "This task repeats on 29 February, so it repeats only in leap years (the first year it skips is 2029).",
    ],
    [
      "FREQ=YEARLY;INTERVAL=2",
      "2028-02-29",
      "This task repeats on 29 February, so it repeats only in leap years (the first year it skips is 2030).",
    ],
    [
      "FREQ=YEARLY;INTERVAL=4",
      "2028-02-29",
      "This task repeats on 29 February, so it repeats only in leap years (the first year it skips is 2100).",
    ],
    [
      "INTERVAL=3;FREQ=MONTHLY",
      "2026-11-29",
      "This task repeats on the 29th, so it skips the months that have no 29th (the first is February 2027). " +
        "Choose “On the last day of the month” to repeat every 3 months on the last day instead.",
    ],
    // A rule the server refuses (INTERVAL above 1,000): no choice the editor could offer.
    [
      "FREQ=MONTHLY;INTERVAL=1001",
      "2027-01-31",
      "This task repeats on the 31st, so it skips the months that have no 31st (the first is June 2110).",
    ],
    // Every month, or year, it lands on has the day, up to 2200-12-31.
    ["FREQ=MONTHLY;INTERVAL=12", "2027-01-31", ""],
    ["FREQ=MONTHLY;INTERVAL=2", "2027-01-30", ""],
    ["FREQ=MONTHLY;INTERVAL=3", "2027-01-29", ""],
    ["FREQ=MONTHLY;INTERVAL=192", "2028-02-29", ""],
    ["FREQ=YEARLY;INTERVAL=16", "2028-02-29", ""],
    ["FREQ=MONTHLY", "2200-12-31", ""],
    ["FREQ=MONTHLY", "2027-01-28", ""],
    ["FREQ=MONTHLY;BYMONTHDAY=-1", "2027-01-31", ""],
    ["FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1", "2026-11-29", ""],
    ["FREQ=YEARLY", "2027-01-31", ""],
    ["FREQ=DAILY", "2027-01-31", ""],
    ["FREQ=WEEKLY;BYDAY=MO", "2027-01-31", ""],
    // A rule whose day may not be its due date's is not warned of.
    ["FREQ=MONTHLY;BYMONTHDAY=15", "2027-01-31", ""],
    ["FREQ=MONTHLY;BYDAY=-1FR", "2027-01-31", ""],
    ["FREQ=YEARLY;BYMONTH=3", "2028-02-29", ""],
    ["FREQ=MONTHLY;BYMONTHDAY=31", "2027-01-31", ""],
    ["FREQ=MONTHLY;UNTIL=20271231", "2027-01-31", ""],
    ["freq=monthly", "2027-01-31", ""],
  ])("warns of %s due %s: %j", (rule, due, warning) => {
    expect(skipWarning(rule, due)).toBe(warning);
  });

  it("says nothing without a due date", () => {
    expect(skipWarning("FREQ=MONTHLY", null)).toBe("");
  });

  it("writes a month in year 1 as Go does, and a year as it is", () => {
    expect(skipWarning("FREQ=MONTHLY", "0001-01-31")).toBe(
      `This task repeats on the 31st, so it skips the months that have no 31st (the first is February 0001). ${lastDayOfTheMonth}`,
    );
    expect(skipWarning("FREQ=YEARLY", "0004-02-29")).toBe(
      "This task repeats on 29 February, so it repeats only in leap years (the first year it skips is 5).",
    );
  });
});

it.each([
  [1, "1st"],
  [2, "2nd"],
  [3, "3rd"],
  [4, "4th"],
  [11, "11th"],
  [12, "12th"],
  [13, "13th"],
  [21, "21st"],
  [22, "22nd"],
  [23, "23rd"],
  [29, "29th"],
  [30, "30th"],
  [31, "31st"],
  [101, "101st"],
  [111, "111th"],
])("ordinal(%i) is %s", (n, s) => {
  expect(ordinal(n)).toBe(s);
});

it("refuses an ordinal of a number that is not whole", () => {
  expect(() => ordinal(1.5)).toThrow(RangeError);
  expect(() => ordinal(Number.NaN)).toThrow(RangeError);
});

describe("toRule and fromRule", () => {
  const presets: [Preset, string | null][] = [
    [{ kind: "none" }, null],
    [{ kind: "daily" }, "FREQ=DAILY"],
    [{ kind: "weekdays" }, "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"],
    [{ kind: "weekly" }, "FREQ=WEEKLY"],
    [{ kind: "weekly-on", days: ["MO", "WE", "FR"] }, "FREQ=WEEKLY;BYDAY=MO,WE,FR"],
    [{ kind: "weekly-on", days: ["SU"] }, "FREQ=WEEKLY;BYDAY=SU"],
    [{ kind: "monthly" }, "FREQ=MONTHLY"],
    [{ kind: "month-end" }, "FREQ=MONTHLY;BYMONTHDAY=-1"],
    [{ kind: "yearly" }, "FREQ=YEARLY"],
    [{ kind: "every", n: 2, unit: "day" }, "FREQ=DAILY;INTERVAL=2"],
    [{ kind: "every", n: 3, unit: "week" }, "FREQ=WEEKLY;INTERVAL=3"],
    [{ kind: "every", n: 1000, unit: "month" }, "FREQ=MONTHLY;INTERVAL=1000"],
    [
      { kind: "every", n: 3, unit: "month", lastDay: true },
      "FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1",
    ],
    [
      { kind: "every", n: 1000, unit: "month", lastDay: true },
      "FREQ=MONTHLY;INTERVAL=1000;BYMONTHDAY=-1",
    ],
  ];

  it.each(presets)("round-trips %j through %s", (preset, rule) => {
    expect(toRule(preset)).toBe(rule);
    expect(fromRule(rule)).toEqual(preset);
  });

  it("writes weekly days Monday first, each once, whatever order they were chosen in", () => {
    expect(toRule({ kind: "weekly-on", days: ["FR", "MO", "FR"] })).toBe("FREQ=WEEKLY;BYDAY=MO,FR");
    expect(toRule({ kind: "weekly-on", days: ["SU", "SA"] })).toBe("FREQ=WEEKLY;BYDAY=SA,SU");
  });

  it("writes every day of the week as every day, and Monday to Friday as the weekday rule", () => {
    expect(toRule({ kind: "weekly-on", days: [...WEEKDAYS].reverse() })).toBe("FREQ=DAILY");
    expect(toRule({ kind: "weekly-on", days: ["MO", "TU", "WE", "TH", "FR"] })).toBe(
      "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR",
    );
  });

  it("refuses what the editor never offers", () => {
    for (const n of [-1, 0, 1, 1001, 2.5, Number.NaN]) {
      expect(() => toRule({ kind: "every", n, unit: "week" })).toThrow(RangeError);
    }
    expect(() => toRule({ kind: "weekly-on", days: [] })).toThrow(RangeError);
    for (const unit of ["day", "week"] as const) {
      expect(() => toRule({ kind: "every", n: 2, unit, lastDay: true })).toThrow(RangeError);
    }
    expect(() => toRule({ kind: "every", n: 1001, unit: "month", lastDay: true })).toThrow(
      RangeError,
    );
  });

  it("writes every N months without lastDay as the plain rule", () => {
    expect(toRule({ kind: "every", n: 3, unit: "month", lastDay: false })).toBe(
      "FREQ=MONTHLY;INTERVAL=3",
    );
  });

  it("reads a rule no preset writes exactly as custom, kept as it is", () => {
    for (const rule of [
      "FREQ=MONTHLY;BYDAY=-1FR",
      "FREQ=WEEKLY;BYDAY=FR,MO", // the same days, but not as a preset writes them
      "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR,SA,SU",
      "FREQ=DAILY;INTERVAL=1",
      "FREQ=DAILY;INTERVAL=0002",
      "FREQ=DAILY;INTERVAL=1001",
      "INTERVAL=2;FREQ=WEEKLY",
      "FREQ=YEARLY;INTERVAL=2",
      "FREQ=MONTHLY;BYMONTHDAY=-1;INTERVAL=3", // every 3 months on the last day, written otherwise
      "FREQ=MONTHLY;INTERVAL=1;BYMONTHDAY=-1",
      "FREQ=MONTHLY;INTERVAL=1001;BYMONTHDAY=-1",
      "FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=31",
      "FREQ=WEEKLY;INTERVAL=2;BYMONTHDAY=-1",
      "FREQ=WEEKLY;INTERVAL=2;BYDAY=MO",
      "FREQ=WEEKLY;BYDAY=MO,XX",
      "FREQ=WEEKLY;BYDAY=MO,MO",
      "FREQ=DAILY;UNTIL=20271231",
      "freq=daily",
      "FREQ=DAILY;FREQ=DAILY",
      "",
    ]) {
      expect(fromRule(rule)).toEqual({ kind: "custom", rule });
    }
  });
});

it.each([
  ["2026-12-14", "MO"],
  ["2026-12-15", "TU"],
  ["2026-12-03", "TH"],
  ["2026-12-20", "SU"],
  ["2027-01-01", "FR"],
  ["2028-02-29", "TU"],
  ["2000-02-29", "TU"],
  ["1900-03-01", "TH"],
  ["0001-01-01", "MO"],
  ["9999-12-31", "FR"],
])("weekdayOf(%s) is %s", (due, day) => {
  expect(weekdayOf(due)).toBe(day);
});

it("has no weekday without a date", () => {
  expect(weekdayOf(null)).toBeNull();
  expect(weekdayOf("2027-02-29")).toBeNull();
  expect(weekdayOf("2100-02-29")).toBeNull();
});

it("puts the modes into words, and any other as it is", () => {
  expect(["schedule", "after_today", "from_completion", "weekly"].map(modeWords)).toEqual([
    "on schedule",
    "after today",
    "from completion",
    "weekly",
  ]);
  expect(["stay", "bump_today", "bump_next", "expire", "later"].map(overdueWords)).toEqual([
    "Stays overdue",
    "Moves to today",
    "Moves to the next occurrence",
    "Expires",
    "later",
  ]);
});

describe("repeatText", () => {
  it.each([
    [null, null, null, "Doesn't repeat"],
    ["FREQ=MONTHLY;INTERVAL=6", "2026-12-15", "from_completion", "Every 6 months, from completion"],
    [
      "FREQ=MONTHLY",
      "2027-01-31",
      "schedule",
      "Every month on the 31st (months without a 31st are skipped), on schedule",
    ],
    [
      "FREQ=MONTHLY;BYDAY=-1FR",
      "2026-12-15",
      "after_today",
      "FREQ=MONTHLY;BYDAY=-1FR, after today",
    ],
    ["FREQ=YEARLY", null, "schedule", "FREQ=YEARLY, on schedule"],
    ["FREQ=DAILY", "2026-12-15", null, "Every day"],
  ])("shows %s due %s (%s) as %j", (rrule, due_date, repeat_mode, text) => {
    expect(repeatText({ rrule, due_date, repeat_mode })).toBe(text);
  });
});

describe("leadOf, readyOn and leadText", () => {
  // TestLeadOfAndReadyOn's cases.
  it.each([
    ["2027-01-10", "2027-01-08", 2],
    ["2027-01-10", "2027-01-10", 0],
    ["2027-03-01", "2027-02-28", 1], // across a month's end
    ["2028-03-01", "2028-02-28", 2], // across 29 February
    ["2037-01-08", "2027-01-08", 3653], // ten years and three leap days
    ["2037-01-15", "2027-01-08", 3660],
    ["2037-01-16", "2027-01-08", null], // more than the longest lead
    ["2027-01-10", "2027-01-11", null], // ready after due
    ["2200-12-31", "1900-01-01", null],
    ["2100-03-01", "2100-02-28", 1], // 2100 is not a leap year
    ["0100-03-01", "0100-02-28", 1], // nor is 100, which Date.UTC would read as 1900
  ])("leadOf(%s, %s) is %s, and readyOn gives the ready date back", (due, ready, days) => {
    expect(leadOf(due, ready)).toBe(days);
    if (days !== null) expect(readyOn(due, days)).toBe(ready < FIRST_DATE ? null : ready);
  });

  it("gives no ready date before the first date a task may have", () => {
    expect(readyOn("1900-01-10", 9)).toBe(FIRST_DATE);
    expect(readyOn("1900-01-10", 10)).toBeNull();
  });

  it("refuses what is not a date or not a whole number of days", () => {
    expect(() => leadOf("2027-02-29", "2027-01-01")).toThrow(RangeError);
    expect(() => leadOf("2027-01-10", "2027-1-8")).toThrow(RangeError);
    expect(() => readyOn("2027-13-01", 1)).toThrow(RangeError);
    expect(() => readyOn("2027-01-10", 1.5)).toThrow(RangeError);
  });

  it.each([
    [0, "on each due date"],
    [1, "1 day before each due date"],
    [2, "2 days before each due date"],
    [3660, "3660 days before each due date"],
  ])("leadText(%i) is %j", (days, words) => {
    expect(leadText(days)).toBe(words);
  });
});

describe("repeatPatch and carryReady", () => {
  const oneOff = task({ due_date: "2027-01-31", ready_date: "2027-01-20" });
  const repeating = task({
    due_date: "2027-01-31",
    rrule: "FREQ=MONTHLY",
    repeat_mode: "schedule",
    ready_lead_days: 3,
    overdue_mode: "bump_today",
    is_recurring: true,
  });

  it("makes a one-off repeat with its mode, its ready date carried over into a lead", () => {
    expect(carryReady(oneOff, true)).toEqual({
      kind: "lead",
      ready: "2027-01-20",
      days: 11,
    });
    expect(repeatPatch(oneOff, "FREQ=MONTHLY;BYMONTHDAY=-1", "after_today")).toEqual({
      rrule: "FREQ=MONTHLY;BYMONTHDAY=-1",
      repeat_mode: "after_today",
      ready_date: null,
      ready_lead_days: 11,
    });
  });

  it.each([
    ["2027-01-31", 0],
    ["2027-01-30", 1],
    ["2017-02-10", 3642],
    ["2017-01-23", 3660], // the longest lead: ten years, two leap days and nine days
  ])("carries a ready date of %s over into a lead of %i days", (ready, days) => {
    const t = { ...oneOff, ready_date: ready };
    expect(repeatPatch(t, "FREQ=DAILY", "schedule")).toEqual({
      rrule: "FREQ=DAILY",
      repeat_mode: "schedule",
      ready_date: null,
      ready_lead_days: days,
    });
  });

  it.each([
    ["2027-02-01", "after-due"],
    ["2017-01-22", "too-early"], // 3,661 days before
    ["1900-01-01", "too-early"],
  ] as const)(
    "removes a ready date of %s, which no lead gives (%s), sending no lead",
    (ready, why) => {
      const t = { ...oneOff, ready_date: ready };
      expect(carryReady(t, true)).toEqual({ kind: "ready-removed", ready, why });
      expect(repeatPatch(t, "FREQ=DAILY", "schedule")).toEqual({
        rrule: "FREQ=DAILY",
        repeat_mode: "schedule",
        ready_date: null,
      });
    },
  );

  it("makes a one-off with no ready date repeat with only its rule and mode, as the CLI does", () => {
    const t = { ...oneOff, ready_date: null };
    expect(carryReady(t, true)).toBeNull();
    expect(repeatPatch(t, "FREQ=DAILY", "schedule")).toEqual({
      rrule: "FREQ=DAILY",
      repeat_mode: "schedule",
    });
  });

  it("carries nothing for an undated one-off, which cannot repeat, but still drops its ready date", () => {
    const t = { ...oneOff, due_date: null };
    expect(carryReady(t, true)).toBeNull();
    expect(repeatPatch(t, "FREQ=DAILY", "schedule")).toEqual({
      rrule: "FREQ=DAILY",
      repeat_mode: "schedule",
      ready_date: null,
    });
  });

  it("sends nothing for a one-off left one-off", () => {
    expect(carryReady(oneOff, false)).toBeNull();
    expect(repeatPatch(oneOff, null, "schedule")).toBeNull();
  });

  it("stops a repeat, its lead carried over into a ready date", () => {
    expect(carryReady(repeating, false)).toEqual({
      kind: "ready-date",
      days: 3,
      ready: "2027-01-28",
    });
    expect(repeatPatch(repeating, null, "schedule")).toEqual({
      rrule: null,
      repeat_mode: null,
      ready_lead_days: null,
      ready_date: "2027-01-28",
    });
  });

  it("stops a repeat with no lead with the three nulls", () => {
    const t = { ...repeating, ready_lead_days: null };
    expect(carryReady(t, false)).toBeNull();
    expect(repeatPatch(t, null, "schedule")).toEqual({
      rrule: null,
      repeat_mode: null,
      ready_lead_days: null,
    });
  });

  it("removes a lead that would fall before the first date a task may have, or has no due date", () => {
    const early = { ...repeating, due_date: "1900-01-10", ready_lead_days: 10 };
    expect(carryReady(early, false)).toEqual({
      kind: "lead-removed",
      days: 10,
      why: "before-first-date",
    });
    expect(repeatPatch(early, null, "schedule")).toEqual({
      rrule: null,
      repeat_mode: null,
      ready_lead_days: null,
    });
    expect(carryReady({ ...early, ready_lead_days: 9 }, false)).toEqual({
      kind: "ready-date",
      days: 9,
      ready: "1900-01-01",
    });
    const undated = { ...repeating, due_date: null };
    expect(carryReady(undated, false)).toEqual({ kind: "lead-removed", days: 3, why: "no-due" });
    expect(repeatPatch(undated, null, "schedule")).toEqual({
      rrule: null,
      repeat_mode: null,
      ready_lead_days: null,
    });
  });

  it("sets a bump_next task's overdue mode to stay when its repeat stops", () => {
    expect(repeatPatch({ ...repeating, overdue_mode: "bump_next" }, null, "schedule")).toEqual({
      rrule: null,
      repeat_mode: null,
      ready_lead_days: null,
      ready_date: "2027-01-28",
      overdue_mode: "stay",
    });
  });

  it("sends only the rule when only the rule changes, and only the mode when only the mode does", () => {
    expect(carryReady(repeating, true)).toBeNull();
    expect(repeatPatch(repeating, "FREQ=WEEKLY", "schedule")).toEqual({ rrule: "FREQ=WEEKLY" });
    expect(repeatPatch(repeating, "FREQ=MONTHLY", "from_completion")).toEqual({
      repeat_mode: "from_completion",
    });
    expect(repeatPatch(repeating, "FREQ=DAILY", "after_today")).toEqual({
      rrule: "FREQ=DAILY",
      repeat_mode: "after_today",
    });
  });

  it("sends nothing when nothing changes", () => {
    expect(repeatPatch(repeating, "FREQ=MONTHLY", "schedule")).toBeNull();
  });
});

describe("carryNote", () => {
  it.each([
    [
      { kind: "lead", ready: "2027-01-08", days: 2 },
      "Its ready date, 2027-01-08, will become a lead: ready 2 days before each due date, as a repeating task has no ready date.",
    ],
    [
      { kind: "lead", ready: "2027-01-10", days: 0 },
      "Its ready date, 2027-01-10, will become a lead: ready on each due date, as a repeating task has no ready date.",
    ],
    [
      { kind: "ready-removed", ready: "2027-02-01", why: "after-due" },
      "Its ready date, 2027-02-01, will be removed: it is after the due date, and a repeating task is ready a number of days before each due date.",
    ],
    [
      { kind: "ready-removed", ready: "2017-01-22", why: "too-early" },
      "Its ready date, 2017-01-22, will be removed: it is more than 3,660 days before the due date, the longest lead a repeating task may have.",
    ],
    [
      { kind: "ready-date", days: 1, ready: "2027-01-30" },
      "Its lead (ready 1 day before each due date) will become the ready date 2027-01-30, as a one-off task has no lead.",
    ],
    [
      { kind: "lead-removed", days: 3, why: "no-due" },
      "Its lead (ready 3 days before each due date) will be removed: the task has no due date to count it back from, and a one-off task has no lead.",
    ],
    [
      { kind: "lead-removed", days: 10, why: "before-first-date" },
      "Its lead (ready 10 days before each due date) will be removed: counted back from the due date, it would fall before 1900-01-01, the first date a task may have.",
    ],
  ] as const)("says %j as %j", (carry, words) => {
    expect(carryNote(carry)).toBe(words);
  });
});
