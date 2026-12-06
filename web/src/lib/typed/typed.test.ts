import { WHITE_SPACE } from "@/features/quick-add/title";
import {
  FIRST_DATE as REPEAT_FIRST_DATE,
  LAST_DATE as REPEAT_LAST_DATE,
  MAX_INTERVAL as REPEAT_MAX_INTERVAL,
} from "@/lib/repeat";
import { FOLD } from "@/lib/typed/fold.gen";
import {
  FIRST_DATE,
  LAST_DATE,
  MAX_INTERVAL,
  nameKey,
  needs,
  parse,
  projectInEffect,
  scan,
  type Given,
  type Input,
  type Name,
  type Result,
} from "@/lib/typed/typed";

// As text, so that TypeScript does not infer a type from 2 MB of JSON.
import casesText from "./typed-cases.gen.json?raw";

/**
 * The CLI's own cases, written by the Go (api/internal/cli/typed,
 * TestWebTypedCases; make typed-cases): every case of its tests, and
 * thousands generated beside them, each with the Go's whole result. The Go
 * fails when this file is out of date, and these tests fail when the port
 * gives anything else for any member of any row.
 */
type FixtureName = { id: string; name: string };
type FixtureProject = FixtureName & { labels: FixtureName[] };
type Want = {
  title: string;
  due_date: string | null;
  due_time: string | null;
  priority: number | null;
  rrule: string | null;
  project: string;
  project_named: boolean;
  labels: string[];
  parts: unknown[][];
  notes: unknown[][];
  refusal: unknown[] | null;
  uses_now: boolean;
  unused_kept: string[];
  escapes: number[];
};
type Row = {
  id?: string;
  text: string;
  today?: string;
  now?: number;
  given?: Record<string, string | number | null>;
  kept?: string[];
  not_looked_up?: "projects" | "labels";
  projects?: FixtureProject[];
  want: Want;
};
type World = { today: string; now: number; default: string; projects: FixtureProject[] };
type Fixture = {
  note: string;
  first_date: string;
  last_date: string;
  max_interval: number;
  world: World;
  groups: { name: string; rows: Row[] }[];
};
const cases = JSON.parse(casesText) as Fixture;
const world = cases.world;

/** The input a row gives, exactly as the Go's genRow.result builds it. */
function runRow(row: Row): Result {
  const projects = row.projects ?? world.projects;
  const given: Given = {};
  for (const [key, value] of Object.entries(row.given ?? {})) {
    switch (key) {
      case "due_date":
      case "due_time":
      case "rrule":
        given[key] = value as string | null;
        break;
      case "priority":
        given.priority = value as number;
        break;
      case "project":
        given.project = value as string;
        break;
      default:
        throw new Error(`a given member the port does not know: ${key}`);
    }
  }
  let names: Name[] | null = projects.map((p) => ({ id: p.id, name: p.name }));
  let labelsOf = (id: string): Name[] | null => projects.find((p) => p.id === id)?.labels ?? [];
  if (row.not_looked_up === "projects") names = null;
  if (row.not_looked_up === "labels") labelsOf = () => null;
  const input: Omit<Input, "labels"> = {
    today: row.today ?? world.today,
    now: row.now ?? world.now,
    defaultProject: world.default,
    projects: names,
    given,
  };
  return parse(row.text, row.kept ?? [], input, labelsOf);
}

/** r in the fixture's shape: parts, notes and the refusal as arrays. */
function toWant(r: Result): Want {
  return {
    title: r.title,
    due_date: r.due_date,
    due_time: r.due_time,
    priority: r.priority,
    rrule: r.rrule,
    project: r.project,
    project_named: r.project_named,
    labels: r.labels,
    parts: r.parts.map((p) => {
      const head = [p.kind, p.start, p.end, p.text];
      switch (p.kind) {
        case "due":
        case "date":
          return [...head, p.date, p.time];
        case "repeat":
          return [...head, p.rule];
        case "priority":
          return [...head, p.priority];
        case "project":
        case "label":
          return [...head, p.id];
      }
    }),
    notes: r.notes.map((n) => [n.kind, n.start, n.end, n.text, n.name, n.project, n.count, n.why]),
    refusal:
      r.refusal === null
        ? null
        : r.refusal.kind === "duplicate"
          ? [r.refusal.kind, r.refusal.of, r.refusal.texts]
          : r.refusal.kind === "conflict"
            ? [r.refusal.kind, r.refusal.field, [r.refusal.text]]
            : [r.refusal.kind, "", []],
    uses_now: r.uses_now,
    unused_kept: r.unused_kept,
    escapes: r.escapes,
  };
}

describe("the port against the CLI's own output", () => {
  it("has every group, and thousands of rows", () => {
    expect(cases.groups.map((g) => g.name)).toEqual([
      "cases",
      "dates",
      "times",
      "repeats",
      "words",
      "names",
      "given",
      "kept",
      "random",
    ]);
    expect(cases.groups.reduce((n, g) => n + g.rows.length, 0)).toBeGreaterThan(5000);
    // The rows the cases document names, each once.
    const ids = cases.groups[0].rows.map((r) => r.id);
    expect(ids).toEqual(expect.arrayContaining(["1.1", "5.4", "6.1", "8.35", "10.5", "11.18"]));
    expect(new Set(ids).size).toBe(ids.length);
  });

  it.each(cases.groups.map((g) => [g.name, g.rows] as const))(
    "%s: every member of every row is the Go's",
    (_name, rows) => {
      const wrong: string[] = [];
      for (const [i, row] of rows.entries()) {
        const got = toWant(runRow(row));
        try {
          expect(got).toEqual(row.want);
        } catch {
          if (wrong.length < 10) {
            wrong.push(
              `${row.id ?? i} ${JSON.stringify(row.text)}:\n  got  ${JSON.stringify(got)}\n  want ${JSON.stringify(row.want)}`,
            );
          } else {
            wrong.push(`${row.id ?? i}`);
          }
        }
      }
      expect(wrong).toEqual([]);
    },
  );

  it("has the CLI's first and last dates and largest interval, as lib/repeat does", () => {
    expect(FIRST_DATE).toBe(cases.first_date);
    expect(LAST_DATE).toBe(cases.last_date);
    expect(MAX_INTERVAL).toBe(cases.max_interval);
    expect(FIRST_DATE).toBe(REPEAT_FIRST_DATE);
    expect(LAST_DATE).toBe(REPEAT_LAST_DATE);
    expect(MAX_INTERVAL).toBe(REPEAT_MAX_INTERVAL);
  });
});

/**
 * Lines where a port written with JavaScript's defaults would read what the
 * Go does not (design 9.1), beyond those the fixture holds: a Kelvin sign,
 * which toLowerCase turns into k, inside a keyword; and numbers that Number
 * or parseInt would take (0x, 1e3, a sign, another script's digits). Each
 * expectation is the Go's own answer for the line in the cases' world.
 */
describe("JavaScript's pitfalls (design 9.1)", () => {
  const projects = world.projects.map((p) => ({ id: p.id, name: p.name }));
  const labelsOf = (id: string) => world.projects.find((p) => p.id === id)?.labels ?? [];
  const read = (text: string) => {
    const r = parse(
      text,
      [],
      { today: world.today, now: world.now, defaultProject: world.default, projects, given: {} },
      labelsOf,
    );
    return {
      title: r.title,
      parts: r.parts.map((p) => `${p.kind}:${p.text}`),
      notes: r.notes.map((n) => `${n.kind}:${n.text}`),
    };
  };
  it.each([
    "Gym every weeK",
    "Gym every 2 weeKs",
    "Gym every weeKday",
    "x due 2pmK",
    "x due Km",
    "x every 0x3d",
    "x every 1e3d",
    "x every 3.0 days",
    "x every 0b11 days",
    "x every ٣ days",
    "x every ３ days",
    "x every 0x3 days",
    "x every 1e2 days",
    "x due apr 1e1",
    "x due 0x4/15",
    "x due 4/15/2.0e3",
    "x due 1e1:00",
    "x due 0x9:00",
    // Characters a font may draw as a backslash, or a regular expression
    // misread as one: none escapes.
    "x \uff3cp1",
    "x \u00a5p1",
    "x \u20a9p1",
    "x \u2216p1",
    "x \ufe68p1",
    "x \u29f5p1",
  ])("reads nothing in %j", (text) => {
    expect(read(text)).toEqual({ title: text, parts: [], notes: [] });
  });
  it("reads a sign as a label's sigil, never as a number's", () => {
    expect(read("x every +3 days")).toEqual({
      title: "x every +3 days",
      parts: [],
      notes: ["unknown-label:+3"],
    });
    expect(read("x due +3e1d")).toEqual({
      title: "x due +3e1d",
      parts: [],
      notes: ["unknown-label:+3e1d"],
    });
  });
  // # and ASCII digits alone is text; what Number, parseInt or a Unicode
  // \p{Nd} would take for digits is a label word, as the Go reads it.
  it.each([
    "#1e3",
    "#0x1f",
    "#-1",
    "#+1",
    "#1.5",
    "#Infinity",
    "#\u0661\u0662",
    "#１２",
    "#𝟙",
    "#1_000",
    "#12\u200b",
  ])("reads %j as a label word, not as digits", (word) => {
    expect(read(`x ${word}`)).toEqual({
      title: `x ${word}`,
      parts: [],
      notes: [`unknown-label:${word}`],
    });
  });
  it.each(["#1", "#0042", "#123456", "#", "##", "#1#2"])(
    "reads %j as text, with no note",
    (word) => {
      expect(read(`x ${word}`)).toEqual({ title: `x ${word}`, parts: [], notes: [] });
    },
  );
  it("escapes with U+005C alone, before a word that would begin a marker", () => {
    expect(read("x \\p1")).toEqual({ title: "x p1", parts: [], notes: [] });
    expect(read("x \\\\p1")).toEqual({ title: "x \\\\p1", parts: [], notes: [] });
    expect(read("x \\p5")).toEqual({ title: "x \\p5", parts: [], notes: [] });
  });
  it("still reads the ASCII words", () => {
    expect(read("Gym every WEEK").parts).toEqual(["repeat:every WEEK"]);
    expect(read("x every 3 days").parts).toEqual(["repeat:every 3 days"]);
  });
});

describe("nameKey", () => {
  it("gives every member of a folding orbit the key of its least member, from the Go's table", () => {
    expect(FOLD.size).toBeGreaterThan(1400);
    const wrong: string[] = [];
    for (const [cp, least] of FOLD) {
      const a = nameKey(String.fromCodePoint(cp));
      const b = nameKey(String.fromCodePoint(least));
      if (a !== b) wrong.push(`U+${cp.toString(16)} ${a} U+${least.toString(16)} ${b}`);
    }
    expect(wrong).toEqual([]);
  });

  it("folds as Go's simple case folding does, not as the browser's case mapping", () => {
    expect(nameKey("Home")).toBe(nameKey("hOME"));
    expect(nameKey(" Side   project ")).toBe(nameKey("side project"));
    expect(nameKey("Café")).toBe(nameKey("CAFÉ")); // NFC, then folding
    expect(nameKey("ſun")).toBe(nameKey("Sun")); // the long s folds with s
    expect(nameKey("σς")).toBe(nameKey("ΣΣ")); // sigma and final sigma
    expect(nameKey("K")).toBe(nameKey("k")); // the Kelvin sign
    expect(nameKey("İ")).not.toBe(nameKey("i")); // dotted capital I has no simple folding
    expect(nameKey("ı")).not.toBe(nameKey("I")); // nor has dotless i
    expect(nameKey("to read")).not.toBe(nameKey("to​read")); // a zero-width space is a character
    expect(nameKey("Home")).not.toBe(nameKey("Home,"));
  });
});

describe("needs", () => {
  const needsOf = (text: string, given: Given = {}) => needs(scan(text, []), given);
  it("asks for nothing a plain title does not need", () => {
    const none = { today: false, now: false, projects: false, labels: false, default: false };
    expect(needsOf("Buy milk")).toEqual(none);
    expect(needsOf("x due 2027-04-15")).toEqual(none);
    expect(needsOf('x "due fri"')).toEqual(none);
  });
  it("asks for the lists a name word is looked up in", () => {
    expect(needsOf("x /Home")).toMatchObject({ projects: true, labels: false });
    expect(needsOf("x +errand")).toMatchObject({ projects: false, labels: true, default: true });
    expect(needsOf("x +errand /Home")).toMatchObject({
      projects: true,
      labels: true,
      default: false,
    });
    expect(needsOf("x +errand", { project: world.projects[1].id })).toMatchObject({
      labels: true,
      default: false,
    });
  });
  it("asks for the labels for #name as for +name, and for nothing for # and digits", () => {
    expect(needsOf("x #errand")).toMatchObject({ projects: false, labels: true, default: true });
    expect(needsOf('x #"to read"')).toMatchObject({ labels: true });
    const none = { today: false, now: false, projects: false, labels: false, default: false };
    expect(needsOf("Fix issue #123")).toEqual(none);
    expect(needsOf("x # ## #1#2 C# a#b")).toEqual(none);
  });
  it("asks for today and now as the Go does", () => {
    expect(needsOf("x due fri")).toMatchObject({ today: true, now: false });
    expect(needsOf("x due 9am")).toMatchObject({ today: true, now: true });
    expect(needsOf("x every day")).toMatchObject({ today: true, now: false });
    expect(needsOf("x every day", { due_time: "09:00" })).toMatchObject({ today: true, now: true });
  });
});

describe("projectInEffect", () => {
  const projects = world.projects.map((p) => ({ id: p.id, name: p.name }));
  const [personal, home, work] = projects;
  it("is the first project word that names one project, else the given, else the default", () => {
    expect(projectInEffect(scan("x /Hoem /home", []), projects, {}, personal.id)).toBe(home.id);
    expect(projectInEffect(scan("x /garden", []), projects, {}, personal.id)).toBe(personal.id);
    expect(projectInEffect(scan("x", []), projects, { project: work.id }, personal.id)).toBe(
      work.id,
    );
    expect(projectInEffect(scan("x /Home", ["/Home"]), projects, {}, personal.id)).toBe(
      personal.id,
    );
    expect(projectInEffect(scan("x /Home", []), null, {}, personal.id)).toBe(personal.id);
  });
});

// A seeded property loop, as the Go's TestProperties: lines from the same
// vocabulary as its randomTexts, from a small linear congruential generator
// (no dependency), each under one of a few todays, nows and given values.
const VOCABULARY = [
  ...["due", "Due", "DUE", "dues", "overdue", "every", "Every", "everyday", "at", "AT"],
  ...["du", "Du", "DU", "dune", "duo", "jour", "\\du", "ｄｕ", "ԁu"],
  ...["p1", "p2", "P3", "p4", "p0", "p5", "p10", "p1."],
  ...["today", "tod", "tomorrow", "tom", "Tom", "yesterday", "tmrw", "mon", "fri", "Friday"],
  ...["sun", "tues", "apr", "April", "may", "dec", "sept", "15", "4", "31", "30", "0", "123"],
  ...["2028", "1430", "0000", "4/15", "4/15/2028", "12/5", "13/1", "2/30", "4/15/28"],
  ...["2027-04-15", "1899-12-31", "2201-01-01", "2026-02-30", "12-05", "02-29", "13-01"],
  ...[
    "+3d",
    "+3D",
    "+2w",
    "+1m",
    "+1y",
    "+0d",
    "+12345d",
    "+3",
    "+d",
    "+3x",
    "++3d",
    "fri.",
    "15,",
  ],
  ...["2pm", "2PM", "2:30pm", "14:30", "9:05", "noon", "12am", "12pm", "25:00", "9:75", "0am"],
  ...["13pm", "2", "1430", "midnight", "2p", "day", "days", "week", "weeks", "month", "year"],
  ...["weekday", "month-end", "3", "2w", "3d", "0d", "1001d", "mon,wed,fri", "mon,", "wed,"],
  ...["fri", "monday,FRIDAY", "mon,,wed", "now", "then", "other"],
  ...["/Home", "/home", "/Hoem", "/Work", "/garden", "/Garden", '/"Side project"'],
  ...["/“Side project”", "/'Side project'", "/", "/api/v1", "//x", '/""', "+errand"],
  ...["+plumbing", "+urgent", "+health", '+"to read"', "+Errand", "+", "C++", "2+2"],
  ...['"', "'", "“", "”", "‘", "’", '"due', 'fri"', '"p1"', "Anna's", "'90s"],
  ...["Smiths'", '"a b"', "«", "»", "Buy", "milk", "Call", "mom", "Fix", "sink", "the"],
  ...["a", "é", "ｄｕｅ", "ԁue", "Café", "ſun", "p​1"],
  ...["\u{1f95b}", "x\u{1d54f}y"],
  ...["#errand", "#ERRAND", "#plumbing", "#urgent", '#"to read"', "#“to read”", '#""', "#"],
  ...["##", "#123", "#42", "#1#2", '#"123"', "#3d", "#fff", "#errand.", "#123,", "##errand"],
  ...["#+3d", "+#x", "C#", "a#b", "+123", "#1e3", "＃errand"],
  ...["\\#fff", "\\p1", "\\P2", "\\/Home", "\\+errand", "\\#errand", "\\due", "\\every", "\\+3d"],
  ...[
    '\\/"Side project"',
    "\\#123",
    "\\\\p1",
    "\\",
    "C:\\temp",
    "\\o/",
    "\\p5",
    "\uff3cp1",
    "\u00a5p1",
  ],
];
const SEPARATORS = [" ", " ", " ", " ", "  ", "\t", " ", "　", "\n", ""];

/** n lines, the same for the same seed. */
function randomTexts(seed: number, n: number): string[] {
  let state = seed >>> 0;
  const next = (below: number) => {
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
    return Math.floor((state / 2 ** 32) * below);
  };
  const out: string[] = [];
  for (let i = 0; i < n; i++) {
    let text = next(8) === 0 ? SEPARATORS[next(SEPARATORS.length)] : "";
    const words = 1 + next(8);
    for (let k = 0; k < words; k++) {
      if (k > 0) text += SEPARATORS[next(SEPARATORS.length)];
      text += VOCABULARY[next(VOCABULARY.length)];
    }
    if (next(8) === 0) text += SEPARATORS[next(SEPARATORS.length)];
    out.push(text);
  }
  return out;
}

const isWhiteSpace = (s: string) => WHITE_SPACE.has(s.codePointAt(0) ?? -1);

/**
 * The title worked out from the text, the parts' spans and the escapes
 * alone (design 5.9), apart from the port's own splitting into words: the
 * text's code points less each part's span and the run of white space just
 * before it, and less each escape's backslash, without the white space
 * around what is left.
 */
function titleFromSpans(
  text: string,
  parts: readonly { start: number; end: number }[],
  escapes: readonly number[],
): string {
  const points = Array.from(text);
  const drop = points.map(() => false);
  for (const p of parts) {
    for (let k = p.start; k < p.end && k < drop.length; k++) drop[k] = true;
    for (let k = p.start - 1; k >= 0 && isWhiteSpace(points[k]); k--) drop[k] = true;
  }
  for (const e of escapes) drop[e] = true;
  const kept = points.filter((_, k) => !drop[k]);
  let a = 0;
  let b = kept.length;
  while (a < b && isWhiteSpace(kept[a])) a++;
  while (b > a && isWhiteSpace(kept[b - 1])) b--;
  return kept.slice(a, b).join("");
}

/**
 * The quoted words of text (design 5.2), read here apart from the port: at
 * each word's start, a quote character, or one after /, + or #, or after a
 * backslash and one of them, opens a span that the first later member of
 * its family followed by white space or the end closes; a word that is such
 * a span is a quoted word.
 */
function quotedWords(text: string): string[] {
  const family = (s: string | undefined) =>
    s === undefined ? "" : '"“”'.includes(s) ? '"“”' : "'‘’".includes(s) ? "'‘’" : "";
  const points = Array.from(text);
  const out: string[] = [];
  let k = 0;
  while (k < points.length) {
    if (isWhiteSpace(points[k])) {
      k++;
      continue;
    }
    const sigil = (at: number) => at + 1 < points.length && "/+#".includes(points[at]);
    const q = points[k] === "\\" && sigil(k + 1) ? k + 2 : sigil(k) ? k + 1 : k;
    const members = family(points[q]);
    let close = -1;
    for (let c = q + 1; members !== "" && c < points.length; c++) {
      if (members.includes(points[c]) && (c + 1 === points.length || isWhiteSpace(points[c + 1]))) {
        close = c;
        break;
      }
    }
    if (close >= 0) {
      if (q === k) out.push(points.slice(k, close + 1).join(""));
      k = close + 1;
      continue;
    }
    while (k < points.length && !isWhiteSpace(points[k])) k++;
  }
  return out;
}

describe("properties, over generated lines", () => {
  const projects = world.projects.map((p) => ({ id: p.id, name: p.name }));
  const labelsOf = (id: string) => world.projects.find((p) => p.id === id)?.labels ?? [];
  const variants: { today: string; now: number; given: Given }[] = [
    { today: world.today, now: world.now, given: {} },
    { today: "2028-02-29", now: 0, given: {} },
    { today: "2027-02-28", now: 1440, given: {} },
    { today: "2026-12-31", now: 599, given: { due_date: "2027-01-01" } },
    { today: "1900-01-01", now: 1, given: { due_date: null } },
    { today: "2200-12-31", now: 1439, given: { due_time: "09:00" } },
    { today: "2027-01-31", now: 601, given: { due_time: null, priority: 2 } },
    { today: world.today, now: 600, given: { project: world.projects[1].id } },
    { today: "2026-12-07", now: 0, given: { rrule: "FREQ=WEEKLY" } },
    { today: "2026-12-06", now: 720, given: { rrule: null } },
    { today: world.today, now: 0, given: { rrule: "FREQ=MONTHLY;BYDAY=-1FR" } },
  ];
  const texts = randomTexts(2026, 1000);

  it("holds for every line: deterministic, spans in order and their own text, the title the text less its parts", () => {
    let read = 0;
    let escaped = 0;
    for (const [i, text] of texts.entries()) {
      const v = variants[i % variants.length];
      const input = {
        today: v.today,
        now: v.now,
        defaultProject: world.default,
        projects,
        given: v.given,
      };
      const run = (kept: readonly string[]) => parse(text, kept, input, labelsOf);
      const r = run([]);
      expect(run([]), text).toEqual(r);
      const points = Array.from(text);
      let last = 0;
      for (const p of r.parts) {
        expect(last <= p.start && p.start < p.end && p.end <= points.length, text).toBe(true);
        expect(points.slice(p.start, p.end).join(""), text).toBe(p.text);
        last = p.end;
      }
      for (const n of r.notes) {
        expect(0 <= n.start && n.start < n.end && n.end <= points.length, text).toBe(true);
      }
      // Read here apart from the port (design 5.3): no part or note begins
      // inside a word (C#, a#b, C++), nor at a # whose word is # and ASCII
      // digits alone (#, ##, #123), which is text with no note.
      for (const s of [...r.parts, ...r.notes]) {
        const atStart = s.start === 0 || isWhiteSpace(points[s.start - 1]);
        expect(atStart && !isWhiteSpace(points[s.start]), text).toBe(true);
        if (points[s.start] === "#") {
          let end = s.start + 1;
          while (end < points.length && !isWhiteSpace(points[end])) end++;
          expect(/^[0-9#]*$/.test(points.slice(s.start + 1, end).join("")), text).toBe(false);
        }
      }
      // An escape is a backslash, U+005C and no other, that begins a word
      // and is followed by more of it; nothing read begins at one; and
      // without its backslash the line reads otherwise (design 5.3).
      for (const e of r.escapes) {
        const atStart = e === 0 || isWhiteSpace(points[e - 1]);
        expect(points[e] === "\\" && atStart && e + 1 < points.length, text).toBe(true);
        expect(isWhiteSpace(points[e + 1]), text).toBe(false);
        expect(
          [...r.parts, ...r.notes].some((s) => s.start === e),
          text,
        ).toBe(false);
        const other = parse(
          [...points.slice(0, e), ...points.slice(e + 1)].join(""),
          [],
          input,
          labelsOf,
        );
        expect(readingAt(other, points.length), text).not.toEqual(readingAt(r, e));
      }
      if (r.escapes.length > 0) escaped++;
      if (r.parts.length > 0) read++;
      if (r.parts.length === 0 && r.escapes.length === 0 && r.refusal === null) {
        expect(r.title, text).toBe(titleFromSpans(text, [], []));
      }
      if (r.refusal === null) {
        expect(r.title, text).toBe(titleFromSpans(text, r.parts, r.escapes));
        for (const q of quotedWords(text)) expect(r.title, text).toContain(q);
      } else {
        expect(r.title, text).toBe("");
        expect([r.due_date, r.due_time, r.priority, r.rrule], text).toEqual([
          null,
          null,
          null,
          null,
        ]);
        expect(r.labels, text).toEqual([]);
        expect(r.uses_now, text).toBe(false);
      }
      // Keeping every part reads nothing, after a second round of labels
      // only (a project put back moves the labels to another project).
      let kept: string[] = [];
      let parts = r.parts;
      for (let round = 1; ; round++) {
        kept = [...kept, ...parts.map((p) => p.text)];
        const all = run(kept);
        expect(all.unused_kept, text).toEqual([]);
        if (all.parts.length === 0) break;
        expect(round, text).toBeLessThan(2);
        expect(
          all.parts.every((p) => p.kind === "label"),
          text,
        ).toBe(true);
        parts = all.parts;
      }
    }
    expect(read).toBeGreaterThan(300);
    expect(escaped).toBeGreaterThan(50);
  });
});

/**
 * readingAt: r as what was read and where, as the text less its code point
 * k would place it: every offset after k one less, and its escapes left
 * out. Where counts, as in the Go's: \due +12345d and due +12345d give one
 * note, but on +12345d alone in the first and on the whole phrase in the
 * second (design 5.3).
 */
function readingAt(r: Result, k: number) {
  const moved = (n: number) => (n > k ? n - 1 : n);
  return {
    ...r,
    escapes: [],
    parts: r.parts.map((p) => ({ ...p, start: moved(p.start), end: moved(p.end) })),
    notes: r.notes.map((n) => ({ ...n, start: moved(n.start), end: moved(n.end) })),
  };
}
