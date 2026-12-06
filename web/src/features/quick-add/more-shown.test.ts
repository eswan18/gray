import { describe, expect, it } from "vitest";

import {
  chosenElsewhere,
  moreShown,
  NO_CHOICE,
  type Choice,
} from "@/features/quick-add/more-shown";
import { parse, type Given, type Name } from "@/lib/typed/typed";
import { deep, errand, health, home, personal, plumbing, TODAY, work } from "@/test/typed-world";

// What quick add's More shows for a line and its own choices (typed entry
// design 8.4): each field's value in effect, the title's read-only.

const named = (xs: readonly { id: string; name: string }[]): Name[] =>
  xs.map(({ id, name }) => ({ id, name }));
const projects = named([personal, home, work]);
const labelsOf: Record<string, Name[]> = {
  [personal.id]: named([errand, health]),
  [home.id]: named([plumbing]),
  [work.id]: named([deep]),
};

/** More's choices as the parse's given values, as quick-add.tsx passes them. */
function givenOf(c: Choice): Given {
  const g: Given = {};
  if (c.dueDate !== null && c.dueDate !== "") g.due_date = c.dueDate;
  if (c.dueTime !== "") g.due_time = c.dueTime;
  if (c.projectId !== null) g.project = c.projectId;
  return g;
}

function shown(
  text: string,
  choice: Partial<Choice> = {},
  { defaultDue = null, lists = true }: { defaultDue?: string | null; lists?: boolean } = {},
) {
  const c = { ...NO_CHOICE, ...choice };
  const result = parse(
    text,
    [],
    {
      today: TODAY,
      now: 600,
      defaultProject: personal.id,
      projects: lists ? projects : null,
      given: givenOf(c),
    },
    lists ? (p) => labelsOf[p] ?? [] : null,
  );
  return { ...moreShown(result, c, defaultDue), result, elsewhere: chosenElsewhere(c, result) };
}

const own = (value: string) => ({ value, fromTitle: [] });

describe("nothing typed", () => {
  it("shows More's own values, else the screen's", () => {
    const s = shown("Buy milk");
    expect(s.dueDate).toEqual(own(""));
    expect(s.dueTime).toEqual(own(""));
    expect(s.project).toEqual(own(personal.id));
    expect(s.labelsOf).toBe(personal.id);
    expect([...s.checked]).toEqual([]);
  });

  it("shows Today's date as the default, and none once cleared under More", () => {
    expect(shown("Buy milk", {}, { defaultDue: TODAY }).dueDate).toEqual(own(TODAY));
    expect(shown("Buy milk", { dueDate: "" }, { defaultDue: TODAY }).dueDate).toEqual(own(""));
  });

  it("shows a project's screen's project, as the default the parse was given", () => {
    const s = shown("Buy milk", { projectId: home.id });
    expect(s.project).toEqual(own(home.id));
    expect(s.labelsOf).toBe(home.id);
  });
});

describe("a value the title sets", () => {
  it("shows a due phrase's date and time, read-only, naming the words", () => {
    const s = shown("Call dentist due tom 2pm");
    expect(s.dueDate).toEqual({ value: "2026-12-05", fromTitle: ["due tom 2pm"] });
    expect(s.dueTime).toEqual({ value: "14:00", fromTitle: ["due tom 2pm"] });
  });

  it("wins over the screen's date, and over a date cleared under More", () => {
    expect(shown("Pay due mon", {}, { defaultDue: TODAY }).dueDate).toEqual({
      value: "2026-12-07",
      fromTitle: ["due mon"],
    });
    expect(shown("Pay due mon", { dueDate: "" }, { defaultDue: TODAY }).dueDate.value).toBe(
      "2026-12-07",
    );
  });

  it("shows a typed project, read-only, and lists its labels", () => {
    const s = shown("Fix sink /Home");
    expect(s.project).toEqual({ value: home.id, fromTitle: ["/Home"] });
    expect(s.labelsOf).toBe(home.id);
  });

  it("shows typed labels checked and read-only, each sigil's words once", () => {
    const s = shown("Walk +health #errand +health");
    expect([...s.typedLabels]).toEqual([health.id, errand.id]);
    expect(s.labelsFromTitle).toEqual(["+health", "#errand"]);
    expect([...s.checked]).toEqual([health.id, errand.id]);
  });

  it("adds labels chosen under More to the title's, once each", () => {
    const s = shown("Walk +health", { labelIds: [health.id, errand.id], labelsAt: personal.id });
    expect([...s.checked].sort()).toEqual([health.id, errand.id].sort());
    expect([...s.typedLabels]).toEqual([health.id]);
    expect(s.elsewhere).toBe(false);
  });
});

describe("a value the title implies", () => {
  it("shows a repeat's first date as More's to change, not the title's", () => {
    const s = shown("Standup every weekday");
    expect(s.dueDate).toEqual(own("2026-12-04"));
  });

  it("shows a time alone read-only, and its date editable", () => {
    const s = shown("Call due 2pm", {}, { defaultDue: TODAY });
    expect(s.dueDate).toEqual(own("2026-12-04"));
    expect(s.dueTime).toEqual({ value: "14:00", fromTitle: ["due 2pm"] });
  });

  it("puts a time alone on More's date", () => {
    const s = shown("Call due 2pm", { dueDate: "2026-12-09" });
    expect(s.dueDate).toEqual(own("2026-12-09"));
    expect(s.dueTime).toEqual({ value: "14:00", fromTitle: ["due 2pm"] });
  });
});

describe("More's own values", () => {
  it("are shown, editable, when they equal the title's", () => {
    const s = shown("Pay due fri", { dueDate: "2026-12-11" });
    expect(s.result.refusal).toBeNull();
    expect(s.dueDate).toEqual(own("2026-12-11"));
  });

  it("are shown, editable, when the title differs: the conflict the person made", () => {
    const date = shown("Pay due fri", { dueDate: "2026-12-07" });
    expect(date.result.refusal).toEqual({ kind: "conflict", field: "due_date", text: "due fri" });
    expect(date.dueDate).toEqual(own("2026-12-07"));
    const time = shown("Pay due fri 2pm", { dueTime: "09:30" });
    expect(time.dueTime).toEqual(own("09:30"));
    // The date the phrase reads, not More's, is the title's.
    expect(time.dueDate).toEqual({ value: "2026-12-11", fromTitle: ["due fri 2pm"] });
    const project = shown("Fix /Home", { projectId: work.id });
    expect(project.project).toEqual(own(work.id));
    expect(project.labelsOf).toBe(work.id);
  });
});

describe("a refused line shows only what was read", () => {
  it("shows the one due phrase's own date, the line refused for something else", () => {
    const s = shown("Fix due tom p1 p2");
    expect(s.result.refusal?.kind).toBe("duplicate");
    expect(s.dueDate).toEqual({ value: "2026-12-05", fromTitle: ["due tom"] });
    expect(s.dueTime).toEqual(own(""));
  });

  it("shows nothing for two due dates, naming both", () => {
    const s = shown("Fix due tom +3d", {}, { defaultDue: TODAY });
    expect(s.dueDate).toEqual({ value: "", fromTitle: ["due tom", "+3d"] });
    expect(s.dueTime).toEqual({ value: "", fromTitle: ["due tom", "+3d"] });
  });

  it("works out no implied date", () => {
    expect(shown("Water every day p1 p2", {}, { defaultDue: TODAY }).dueDate).toEqual(own(""));
    expect(shown("due 2pm").result.refusal).toEqual({ kind: "no-title" });
    expect(shown("due 2pm").dueDate).toEqual(own(""));
    expect(shown("due 2pm").dueTime).toEqual({ value: "14:00", fromTitle: ["due 2pm"] });
  });

  it("keeps the screen's date when the title reads no date", () => {
    expect(shown("Fix p1 p2", {}, { defaultDue: TODAY }).dueDate).toEqual(own(TODAY));
  });

  it("shows the first project of two, naming both, and the typed labels", () => {
    const s = shown("Fix /Home /Work");
    expect(s.result.refusal?.kind).toBe("duplicate");
    expect(s.project).toEqual({ value: home.id, fromTitle: ["/Home", "/Work"] });
  });
});

describe("names not read", () => {
  it("shows the default for a project that names nothing", () => {
    expect(shown("Fix /Hoem").project).toEqual(own(personal.id));
  });

  it("shows the default while the projects are not looked up", () => {
    const s = shown("Fix /Home +plumbing", {}, { lists: false });
    expect(s.project).toEqual(own(personal.id));
    expect([...s.checked]).toEqual([]);
  });
});

describe("labels chosen for a project the task no longer goes to", () => {
  it("lists them among their own project's labels, and refuses the line", () => {
    const s = shown("Fix /Home", { labelIds: [errand.id], labelsAt: personal.id });
    expect(s.labelsOf).toBe(personal.id);
    expect([...s.checked]).toEqual([errand.id]);
    expect(s.elsewhere).toBe(true);
  });

  it("does not list the title's labels of the other project", () => {
    const s = shown("Fix /Home +plumbing", { labelIds: [errand.id], labelsAt: personal.id });
    expect([...s.typedLabels]).toEqual([]);
    expect(s.labelsFromTitle).toEqual([]);
    expect([...s.checked]).toEqual([errand.id]);
  });

  it("is no refusal once they are the project's again", () => {
    expect(shown("Fix", { labelIds: [plumbing.id], labelsAt: home.id }).elsewhere).toBe(true);
    expect(shown("Fix /Home", { labelIds: [plumbing.id], labelsAt: home.id }).elsewhere).toBe(
      false,
    );
  });
});
