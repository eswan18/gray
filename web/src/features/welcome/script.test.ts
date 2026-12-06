import { skipWarning } from "@/lib/repeat";
import { addDays } from "@/lib/dates";
import { parse } from "@/lib/typed/typed";
import {
  chipsOfLine,
  DEMO_LABELS,
  DEMO_PERSONAL,
  DEMO_PROJECTS,
  describeExample,
  EXAMPLES,
  LINES,
  nextStill,
  readLine,
  START,
  taskOfLine,
  timeline,
} from "@/features/welcome/script";

const TODAY = "2026-12-04"; // a Friday

const faces = (text: string, today = TODAY) => chipsOfLine(text, today).map((c) => c.shown);
const projectNamed = (name: string) => DEMO_PROJECTS.find((p) => p.name === name)!;
const labelNamed = (project: string, name: string) =>
  DEMO_LABELS.get(projectNamed(project).id)!.find((l) => l.name === name)!;

describe("the example's lines, read by the app's parser", () => {
  it("read, typed whole, what the example shows", () => {
    expect(LINES.map((l) => faces(l.text))).toEqual([
      ["Tomorrow, 09:00", "Every 3 days", "P2", "Home", "garden"],
      [],
      ["P3", "Side project"],
    ]);
    expect(LINES.map((l) => readLine(l.text, TODAY).title)).toEqual([
      "Water the plants",
      "Watch Friday Night Lights",
      "Sketch the logo",
    ]);
  });

  it("end with no note and no refusal, use no clock, and keep nothing back", () => {
    for (const { text } of LINES) {
      const r = readLine(text, TODAY);
      expect(r.notes, text).toEqual([]);
      expect(r.refusal, text).toBeNull();
      expect(r.uses_now, text).toBe(false);
      expect(r.unused_kept, text).toEqual([]);
    }
  });

  it("give rows that are the tasks quick add would make of them", () => {
    const rows = LINES.map((_, i) => taskOfLine(i, TODAY));
    expect(
      rows.map((t) => [
        t.title,
        t.project_name,
        t.priority,
        t.due_date,
        t.due_time,
        t.rrule,
        t.labels,
      ]),
    ).toEqual([
      ["Water the plants", "Home", 2, "2026-12-05", "09:00", "FREQ=DAILY;INTERVAL=3", ["garden"]],
      ["Watch Friday Night Lights", "Personal", 4, null, null, null, []],
      ["Sketch the logo", "Side project", 3, null, null, null, []],
    ]);
    expect(rows[0].label_ids).toEqual([labelNamed("Home", "garden").id]);
    expect(rows[0].is_recurring).toBe(true);
    expect(rows[2].project_id).toBe(projectNamed("Side project").id);
    expect(new Set(rows.map((t) => t.id)).size).toBe(3);
  });

  it("repeat with no skip and no warning, whatever the day, a leap year's included", () => {
    let today = "2027-01-01";
    for (let i = 0; i < 2 * 366; i++, today = addDays(today, 1)) {
      const r = readLine(LINES[0].text, today);
      expect(faces(LINES[0].text, today)[1], today).toBe("Every 3 days");
      expect(skipWarning(r.rrule!, r.due_date), today).toBe("");
      expect(r.due_date, today).toBe(addDays(today, 1));
    }
  });

  it("teach what the parser reads: a date after “due” or “du”, and none from a day word alone", () => {
    expect(LINES[1].lesson).toBe(
      "Due dates are detected by the presence of “due …” or “du …”. Other day words aren’t parsed.",
    );
    const dueOf = (text: string) => readLine(text, TODAY).due_date;
    expect(dueOf(`${LINES[1].text} due fri`)).toBe("2026-12-11");
    expect(dueOf(`${LINES[1].text} du fri`)).toBe("2026-12-11");
    expect(dueOf(LINES[1].text)).toBeNull();
    expect(dueOf("Watch the game fri")).toBeNull();
  });

  it("are described once, in the status's words, for assistive technology", () => {
    expect(describeExample(TODAY)).toBe(
      "An example of quick add. " +
        "Typing “Water the plants due tom 9am every 3 days p2 /Home #garden” adds “Water the plants”, " +
        "reading due tomorrow at 09:00, repeats every 3 days, priority 2, project Home, label garden. " +
        "Typing “Watch Friday Night Lights” adds “Watch Friday Night Lights”, reading nothing else. " +
        'Typing “Sketch the logo /"Side project" p3” adds “Sketch the logo”, reading priority 3, project Side project.',
    );
  });
});

describe("the lines offered to try", () => {
  it("each read something, and nothing a new account lacks: no note, no refusal", () => {
    // A new account: its personal project alone, with no labels.
    const own = { id: DEMO_PERSONAL.id, name: "Personal" };
    for (const text of EXAMPLES) {
      const r = parse(
        text,
        [],
        { today: TODAY, now: 600, defaultProject: own.id, projects: [own], given: {} },
        () => [],
      );
      expect(r.parts.length, text).toBeGreaterThan(0);
      expect(r.notes, text).toEqual([]);
      expect(r.refusal, text).toBeNull();
      expect(r.title, text).not.toBe("");
    }
  });
});

describe("the example's run", () => {
  const tl = timeline(TODAY);

  it("starts empty, and types its first key once the welcome has shown", () => {
    expect(tl.steps[0]).toEqual({ at: 0, frame: { text: "", added: 0, line: 0 } });
    expect(tl.steps[1].at).toBe(START);
    expect(tl.steps[1].frame.text).toBe("W");
  });

  it("moves forward only, a code point at a time, each line added after it is typed", () => {
    for (let k = 1; k < tl.steps.length; k++) {
      expect(tl.steps[k].at).toBeGreaterThan(tl.steps[k - 1].at);
    }
    LINES.forEach((line, i) => {
      const typed = tl.steps.filter((s) => s.frame.line === i && s.frame.text !== "");
      expect(typed.map((s) => s.frame.text)).toEqual(
        Array.from(line.text).map((_, k) =>
          Array.from(line.text)
            .slice(0, k + 1)
            .join(""),
        ),
      );
      expect(typed.every((s) => s.frame.added === i)).toBe(true);
    });
    expect(tl.addedAt).toHaveLength(3);
    const last = tl.steps[tl.steps.length - 1];
    expect(last.frame).toEqual({ text: "", added: 3, line: 2 });
    expect(last.at).toBe(tl.addedAt[2]);
    // Under half a minute, start to end.
    expect(last.at).toBeGreaterThan(20_000);
    expect(last.at).toBeLessThan(45_000);
  });

  it("has a still for each line typed whole, and the end", () => {
    expect(tl.stills.map((s) => tl.steps[s].frame)).toEqual([
      { text: LINES[0].text, added: 0, line: 0 },
      { text: LINES[1].text, added: 1, line: 1 },
      { text: LINES[2].text, added: 2, line: 2 },
      { text: "", added: 3, line: 2 },
    ]);
    expect(nextStill(tl, 0)).toBe(tl.stills[0]);
    expect(nextStill(tl, tl.stills[0])).toBe(tl.stills[1]);
    expect(nextStill(tl, tl.stills[3])).toBe(tl.stills[0]);
  });

  it("is the same run every time", () => {
    expect(timeline(TODAY)).toEqual(tl);
  });
});
