import {
  describe as describeRule,
  fromRule,
  MAX_INTERVAL,
  modeWords,
  ordinal,
  overdueWords,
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
 * Describe, SkipWarning and Every, and thousands generated beside them,
 * each with what the Go gives. The Go fails when this file is out of date,
 * and these tests fail when the port gives anything else for any row.
 */
type Row = [rule: string, due: string, words: string | null, warning: string];
type Cases = {
  max_interval: number;
  ordinals: [number, string][];
  groups: { name: string; rows: Row[] }[];
  presets: [input: string, rule: string][];
};
const cases = JSON.parse(casesText) as Cases;

/**
 * The web app's words for the CLI's warning: the same first clause, and,
 * for months, the editor's preset in place of the CLI's flag. A warning in
 * any other words fails, so that a change to the CLI's is seen here.
 */
function webWarning(cli: string): string {
  if (cli === "") return "";
  const months =
    /^warning: this task repeats on the (\d+(?:st|nd|rd|th)), so it skips the months that have no (\d+(?:st|nd|rd|th)); --every month-end repeats on the last day of every month instead$/.exec(
      cli,
    );
  if (months && months[1] === months[2]) {
    return (
      `This task repeats on the ${months[1]}, so it skips the months that have no ${months[1]}. ` +
      "Choose “Last day of the month” to repeat on every month's last day instead."
    );
  }
  if (cli === "warning: this task repeats on 29 February, so it repeats only in leap years") {
    return "This task repeats on 29 February, so it repeats only in leap years.";
  }
  throw new Error(`the CLI's warning has words the web app does not know: ${JSON.stringify(cli)}`);
}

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
      ]),
    );
    const rows = cases.groups.reduce((n, g) => n + g.rows.length, 0);
    expect(rows).toBeGreaterThan(4000);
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

  it("has the CLI's largest interval", () => {
    expect(MAX_INTERVAL).toBe(cases.max_interval);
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
  const months31 =
    "This task repeats on the 31st, so it skips the months that have no 31st. Choose “Last day of the month” to repeat on every month's last day instead.";
  const months29 =
    "This task repeats on the 29th, so it skips the months that have no 29th. Choose “Last day of the month” to repeat on every month's last day instead.";
  const leap = "This task repeats on 29 February, so it repeats only in leap years.";
  it.each([
    ["FREQ=MONTHLY", "2027-01-31", months31],
    ["FREQ=MONTHLY;INTERVAL=3", "2027-01-29", months29],
    ["FREQ=YEARLY", "2028-02-29", leap],
    ["FREQ=YEARLY;INTERVAL=2", "2028-02-29", leap],
    ["FREQ=MONTHLY", "2027-01-28", ""],
    ["FREQ=MONTHLY;BYMONTHDAY=-1", "2027-01-31", ""],
    ["FREQ=YEARLY", "2027-01-31", ""],
    ["FREQ=DAILY", "2027-01-31", ""],
    ["FREQ=WEEKLY;BYDAY=MO", "2027-01-31", ""],
  ])("warns of %s due %s: %j", (rule, due, warning) => {
    expect(skipWarning(rule, due)).toBe(warning);
  });

  it("says nothing without a due date", () => {
    expect(skipWarning("FREQ=MONTHLY", null)).toBe("");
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
      "FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1",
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

describe("repeatPatch", () => {
  const oneOff = task({ due_date: "2027-01-31", ready_date: "2027-01-20" });
  const repeating = task({
    due_date: "2027-01-31",
    rrule: "FREQ=MONTHLY",
    repeat_mode: "schedule",
    ready_lead_days: 3,
    overdue_mode: "bump_today",
    is_recurring: true,
  });

  it("makes a one-off repeat with its mode, clearing its ready date in the same patch", () => {
    expect(repeatPatch(oneOff, "FREQ=MONTHLY;BYMONTHDAY=-1", "after_today")).toEqual({
      rrule: "FREQ=MONTHLY;BYMONTHDAY=-1",
      repeat_mode: "after_today",
      ready_date: null,
    });
  });

  it("sends nothing for a one-off left one-off", () => {
    expect(repeatPatch(oneOff, null, "schedule")).toBeNull();
  });

  it("stops a repeat, clearing what only a repeating task has", () => {
    expect(repeatPatch(repeating, null, "schedule")).toEqual({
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
      overdue_mode: "stay",
    });
  });

  it("sends only the rule when only the rule changes, and only the mode when only the mode does", () => {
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
