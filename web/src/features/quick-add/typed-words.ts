import type { DateString } from "@/api/types.gen";
import { addDays, formatDate } from "@/lib/dates";
import { describe } from "@/lib/repeat";
import type { Given, Note, Refusal, Result, WhenPart } from "@/lib/typed/typed";

/**
 * What quick add says of a typed line (typed entry design 8.1 and 8.5): the
 * chips, the notes and the refusals, in the web's words. Pure, so that the
 * chips and the status that reads them out say the same.
 */

/** What the words need beyond the parse. */
export type Context = {
  /** The account's today, by which "today" and "tomorrow" are said. */
  today: DateString;
  /** The default project's id: defaultProjectId(me). */
  defaultProject: string;
  /** A project's name by its id, or null when it is not at hand. */
  projectName(id: string): string | null;
};

/** A chip of the list "Read from the title". */
export type ChipModel = {
  key: string;
  kind: "due" | "repeat" | "priority" | "project" | "label" | "pending";
  /** What it shows. */
  shown: string;
  /** What a screen reader reads for it: "Due tomorrow at 14:00". */
  spoken: string;
  /** How the status names it: "due tomorrow at 14:00". */
  said: string;
  /** The source text its × keeps in the title, which names the ×; "" for a pending chip, which has none. */
  source: string;
  /** Every text its × puts back: a label's every occurrence. */
  keep: readonly string[];
};

const lowerFirst = (s: string) => s.charAt(0).toLowerCase() + s.slice(1);

/** A date as a chip says it: "today", "tomorrow", else as a row writes it ("Fri 11 Dec", "15 Apr 2027"). */
function dayWords(date: DateString, today: DateString): string {
  if (date === today) return "today";
  if (date === addDays(today, 1)) return "tomorrow";
  return formatDate(date, today);
}

/** The due chip: the date and time that will be sent (the result's, merged with More), or, refused, the part's own. */
function dueChip(part: WhenPart, result: Result, ctx: Context): ChipModel {
  const refused = result.refusal !== null;
  const date = refused ? part.date : result.due_date;
  const time = refused ? part.time : result.due_time;
  const day = date === null ? null : dayWords(date, ctx.today);
  let shown: string;
  let spoken: string;
  if (day !== null && time !== null) {
    shown = `Due ${day}, ${time}`;
    spoken = `Due ${day} at ${time}`;
  } else if (day !== null) {
    shown = spoken = `Due ${day}`;
  } else {
    shown = `Due ${time ?? ""}`;
    spoken = `Due at ${time ?? ""}`;
  }
  return chip(`due:${part.start}`, "due", shown, spoken, part.text);
}

function chip(
  key: string,
  kind: ChipModel["kind"],
  shown: string,
  spoken: string,
  source: string,
  keep: readonly string[] = [source],
): ChipModel {
  return { key, kind, shown, spoken, said: lowerFirst(spoken), source, keep };
}

/** A pending chip: a name whose list is on its way (design 8.3), without ×. */
function pendingChip(note: Note): ChipModel {
  return {
    key: `pending:${note.start}`,
    kind: "pending",
    shown: `${note.text} …`,
    spoken: `Looking up “${note.text}”`,
    said: `looking up “${note.text}”`,
    source: "",
    keep: [],
  };
}

/**
 * The chips of result, in the fixed order whatever the text's (design
 * 8.1): due, repeat, priority, project, labels, each label once in the
 * order first typed, its × keeping every occurrence; pending are the
 * not-looked-up notes whose lists are on their way, shown in their kind's
 * place.
 */
export function chipsOf(result: Result, pending: readonly Note[], ctx: Context): ChipModel[] {
  const due: ChipModel[] = [];
  const repeats: ChipModel[] = [];
  const priorities: ChipModel[] = [];
  // Projects and labels with the pending ones among them, by where they were typed.
  const projects: [number, ChipModel][] = [];
  const labels = new Map<string, [number, ChipModel]>();
  for (const p of result.parts) {
    switch (p.kind) {
      case "due":
      case "date":
        due.push(dueChip(p, result, ctx));
        break;
      case "repeat": {
        const words = describe(p.rule, result.due_date) ?? p.rule;
        repeats.push(
          chip(`repeat:${p.start}`, "repeat", `Repeats ${words}`, `Repeats ${words}`, p.text),
        );
        break;
      }
      case "priority":
        priorities.push(
          chip(
            `priority:${p.start}`,
            "priority",
            `P${p.priority}`,
            `Priority ${p.priority}`,
            p.text,
          ),
        );
        break;
      case "project": {
        const c = chip(`project:${p.start}`, "project", p.name, `Project: ${p.name}`, p.text);
        projects.push([p.start, { ...c, said: `project ${p.name}` }]);
        break;
      }
      case "label": {
        const seen = labels.get(p.id);
        if (seen) {
          seen[1] = { ...seen[1], keep: [...seen[1].keep, p.text] };
        } else {
          const c = chip(`label:${p.id}`, "label", p.name, `Label: ${p.name}`, p.text);
          labels.set(p.id, [p.start, { ...c, said: `label ${p.name}` }]);
        }
        break;
      }
    }
  }
  const labelChips = [...labels.values()];
  for (const n of pending) {
    (n.why === "projects" ? projects : labelChips).push([n.start, pendingChip(n)]);
  }
  const inOrder = (xs: [number, ChipModel][]) => xs.sort((a, b) => a[0] - b[0]).map(([, c]) => c);
  return [...due, ...repeats, ...priorities, ...inOrder(projects), ...inOrder(labelChips)];
}

/** The status' words (design 8.6): "Read from the title: due tomorrow at 14:00, priority 2, label health.", then the notes; "" for nothing. */
export function summaryOf(chips: readonly ChipModel[], notes: readonly string[]): string {
  const read =
    chips.length > 0 ? `Read from the title: ${chips.map((c) => c.said).join(", ")}.` : "";
  return [read, ...notes].filter((s) => s !== "").join(" ");
}

/** What the status says when Enter is pressed while a list is on its way (design 8.3). */
export const STILL_LOOKING =
  "Still looking up your projects and labels. Press Enter again in a moment.";

/** The refusal of a line that leaves nothing for a title (design 8.5). */
export const NO_TITLE = "Add a title too: every word was read as a detail of the task.";

/** The project id's name in a sentence's subject: its name, else your personal project, else this project. */
function projectWords(id: string, ctx: Context, capital: boolean): string {
  const name = ctx.projectName(id);
  if (name !== null) return name;
  const words = id === ctx.defaultProject ? "your personal project" : "this project";
  return capital ? words.charAt(0).toUpperCase() + words.slice(1) : words;
}

/**
 * A note in the web's words (design 8.5), or null for a not-looked-up note,
 * whose words depend on whether its list failed (failedNote). text is the
 * line typed, for the whole phrase of a repeat that names no period.
 */
export function noteWords(note: Note, text: string, ctx: Context): string | null {
  switch (note.kind) {
    case "unknown-project":
      return `No project is called “${note.name}”, so “${note.text}” stays in the title.`;
    case "ambiguous-project":
      return `More than one project is called “${note.name}”, so “${note.text}” stays in the title.`;
    case "unknown-label":
      return `${projectWords(note.project, ctx, true)} has no label “${note.name}”, so “${note.text}” stays in the title.`;
    case "ambiguous-label":
      return `${projectWords(note.project, ctx, true)} has more than one label called “${note.name}”, so “${note.text}” stays in the title.`;
    case "not-a-date":
      return `“${note.text}” isn't a date, so it stays in the title.`;
    case "not-a-time":
      return `“${note.text}” isn't a time, so it stays in the title.`;
    case "not-a-period": {
      const phrase = Array.from(text).slice(note.start, note.end).join("");
      return `“${phrase}” isn't a repeat Gray can make, so it stays in the title.`;
    }
    case "not-looked-up":
      return null;
  }
}

/** A not-looked-up note whose list could not be loaded (design 8.3): which list failed decides the words. */
export function failedNote(note: Note, failed: "projects" | "labels"): string {
  return `Your ${failed} couldn't be loaded, so “${note.text}” stays in the title.`;
}

/** The note for a parse that used now in a zone the browser does not know (design 8.5). */
export function zoneNote(zone: string): string {
  return `This browser doesn't know the time zone ${zone}, so the time is taken as not yet passed today.`;
}

const TWO: Record<Extract<Refusal, { kind: "duplicate" }>["of"], string> = {
  due: "two due dates",
  repeat: "two repeats",
  priority: "two priorities",
  project: "two projects",
};

/**
 * A refusal in the web's words (design 8.5). A conflict is with More,
 * which gives a due date, a due time and a project (8.4); the CLI's flag's
 * none, a priority and a rule never come from it, and are said plainly.
 */
export function refusalWords(refusal: Refusal, result: Result, given: Given, ctx: Context): string {
  switch (refusal.kind) {
    case "duplicate":
      return `The title has ${TWO[refusal.of]}, “${refusal.texts[0]}” and “${refusal.texts[1]}”. Keep one.`;
    case "no-title":
      return NO_TITLE;
    case "needs-date":
      return "Gray can't tell when this repeat first falls: add a due date too.";
    case "conflict": {
      const part = result.parts.find((p) => p.text === refusal.text);
      const when = part?.kind === "due" || part?.kind === "date" ? part : null;
      if (refusal.field === "due_date" && when?.date && given.due_date) {
        return `The title says due ${formatDate(when.date, ctx.today)}, but More says ${formatDate(given.due_date, ctx.today)}. Change one.`;
      }
      if (refusal.field === "due_time" && when?.time && given.due_time) {
        return `The title says ${when.time}, but More says ${given.due_time}. Change one.`;
      }
      if (refusal.field === "project" && part?.kind === "project" && given.project) {
        return `The title says ${part.name}, but More says ${projectWords(given.project, ctx, false)}. Change one.`;
      }
      return `The title says “${refusal.text}”, but More says otherwise. Change one.`;
    }
  }
}

/**
 * The refusal of labels chosen under More for a task the title puts in
 * another project (design 8.4): the labels are More's project's.
 */
export function labelsElsewhere(moreProject: string, inEffect: string, ctx: Context): string {
  const theirs = ctx.projectName(moreProject);
  const owner = theirs === null ? "another project’s" : `${theirs}’s`;
  return `The labels chosen under More are ${owner}, but the title puts the task in ${projectWords(inEffect, ctx, false)}. Clear them, or change the title.`;
}
