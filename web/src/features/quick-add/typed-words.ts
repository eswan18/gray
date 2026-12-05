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

/**
 * A chip of the list "Read from the title". Its face is its kind's mark
 * (chips.tsx: a calendar, the repeat icon, a folder, a hash; none for a
 * priority) and what it shows, which leaves the kind to the mark; a screen
 * reader hears the kind in words instead.
 */
export type ChipModel = {
  key: string;
  /** What its face says beside its mark: "Tomorrow, 14:00", "Every weekday", "P2", "Home", "health", "Home …". */
  shown: string;
  /** What a screen reader reads for it: "Due tomorrow at 14:00". */
  spoken: string;
  /** How the status names it: "due tomorrow at 14:00". */
  said: string;
  /** The source text its × keeps in the title, which names the ×; "" for a pending chip, which has none. */
  source: string;
  /** Every text its × puts back: a label's every occurrence. */
  keep: readonly string[];
} & (
  | { kind: "due" | "repeat" | "priority" | "project" | "label" }
  /** A name whose list is on its way (design 8.3): a project's or a label's. */
  | { kind: "pending"; of: "project" | "label" }
);

const lowerFirst = (s: string) => s.charAt(0).toLowerCase() + s.slice(1);
/** The app's own words begun as a chip's face begins: "today" as "Today", "every weekday" as "Every weekday". */
const upperFirst = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** A date as a chip says it: "today", "tomorrow", else as a row writes it ("Fri 11 Dec", "15 Apr 2027"). */
function dayWords(date: DateString, today: DateString): string {
  if (date === today) return "today";
  if (date === addDays(today, 1)) return "tomorrow";
  return formatDate(date, today);
}

/**
 * The due chip: the date and time that will be sent (the result's, merged
 * with More), or, refused, the part's own. Its face is the date, then the
 * time ("Tomorrow, 14:00", "Fri 11 Dec", a time alone "14:00"), beside a
 * calendar; a screen reader hears "Due tomorrow at 14:00", "Due at 14:00".
 */
function dueChip(part: WhenPart, result: Result, ctx: Context): ChipModel {
  const refused = result.refusal !== null;
  const date = refused ? part.date : result.due_date;
  const time = refused ? part.time : result.due_time;
  const day = date === null ? null : dayWords(date, ctx.today);
  const shown = [day === null ? null : upperFirst(day), time].filter((w) => w !== null).join(", ");
  const spoken =
    day === null ? `Due at ${time ?? ""}` : time === null ? `Due ${day}` : `Due ${day} at ${time}`;
  return chip(`due:${part.start}`, "due", shown, spoken, part.text);
}

function chip(
  key: string,
  kind: Exclude<ChipModel["kind"], "pending">,
  shown: string,
  spoken: string,
  source: string,
  keep: readonly string[] = [source],
): ChipModel {
  return { key, kind, shown, spoken, said: lowerFirst(spoken), source, keep };
}

/**
 * A pending chip: a name whose list is on its way (design 8.3), without ×.
 * Its face is the name and an ellipsis ("Home …"), its kind's mark before
 * it standing for the marker typed; a screen reader hears what was typed.
 */
function pendingChip(note: Note): ChipModel {
  return {
    key: `pending:${note.start}`,
    kind: "pending",
    of: note.why === "projects" ? "project" : "label",
    shown: `${note.name} …`,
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
          chip(`repeat:${p.start}`, "repeat", upperFirst(words), `Repeats ${words}`, p.text),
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

/**
 * A sentence with the person's words in it: each name or typed fragment
 * inserted is kept apart from the sentence around it ({ bdi }), so that
 * right-to-left text, or a direction override, in a name cannot reorder
 * the rest of the sentence. Chips render each such piece in a <bdi>.
 */
export type Phrase = readonly (string | { bdi: string })[];

/**
 * phrase`No project is called “${name}”…`: the sentence, each string
 * inserted one of the person's (isolated), each Phrase inserted the app's
 * own words (as they are).
 */
function phrase(strings: TemplateStringsArray, ...values: (string | Phrase)[]): Phrase {
  const out: (string | { bdi: string })[] = [strings[0]];
  values.forEach((v, i) => {
    if (typeof v === "string") out.push({ bdi: v });
    else out.push(...v);
    out.push(strings[i + 1]);
  });
  return out.filter((piece) => piece !== "");
}

/** A phrase as plain text: for the status and the field's description. */
export function phraseText(p: Phrase): string {
  return p.map((piece) => (typeof piece === "string" ? piece : piece.bdi)).join("");
}

/**
 * The most chips the list shows, and notes their lines: a line holding more
 * (a paste of thousands of words) shows these and how many more, and is
 * still sent whole as its parse reads it. A task has at most 50 labels, so a
 * line that can be sent never has more than about 55 chips.
 */
export const SHOWN_CHIPS = 60;
export const SHOWN_NOTES = 10;

/** "and 3 more": what the list or the notes leave out. */
export const moreWords = (n: number) => `and ${n} more`;

/**
 * The status' words, which describe the field too (design 8.6): "Read from
 * the title: due tomorrow at 14:00, priority 2, label health.", then the
 * notes, then the refusal; "" for nothing. Bounded as the list is.
 */
export function summaryOf(
  chips: readonly ChipModel[],
  notes: readonly Phrase[],
  refusal: Phrase | null,
): string {
  const said = chips.slice(0, SHOWN_CHIPS).map((c) => c.said);
  if (chips.length > SHOWN_CHIPS) said.push(moreWords(chips.length - SHOWN_CHIPS));
  const read = said.length > 0 ? `Read from the title: ${said.join(", ")}.` : "";
  const noted = notes.slice(0, SHOWN_NOTES).map(phraseText);
  if (notes.length > SHOWN_NOTES) noted.push(`And ${notes.length - SHOWN_NOTES} more notes.`);
  return [read, ...noted, refusal === null ? "" : phraseText(refusal)]
    .filter((s) => s !== "")
    .join(" ");
}

/** What the status says when Enter is pressed while a list is on its way (design 8.3). */
export const STILL_LOOKING =
  "Still looking up your projects and labels. Press Enter again in a moment.";

/** The refusal of a line that leaves nothing for a title (design 8.5). */
export const NO_TITLE = "Add a title too: every word was read as a detail of the task.";

/** The project id in a sentence: its name, else your personal project, else this project. */
function projectWords(id: string, ctx: Context, capital: boolean): Phrase {
  const name = ctx.projectName(id);
  if (name !== null) return [{ bdi: name }];
  const words = id === ctx.defaultProject ? "your personal project" : "this project";
  return [capital ? words.charAt(0).toUpperCase() + words.slice(1) : words];
}

/**
 * A note in the web's words (design 8.5), or null for a not-looked-up note,
 * whose words depend on whether its list failed (failedNote). points are
 * the line's code points, split once (Scanned.points), for the whole phrase
 * of a repeat that names no period.
 */
export function noteWords(note: Note, points: readonly string[], ctx: Context): Phrase | null {
  switch (note.kind) {
    case "unknown-project":
      return phrase`No project is called “${note.name}”, so “${note.text}” stays in the title.`;
    case "ambiguous-project":
      return phrase`More than one project is called “${note.name}”, so “${note.text}” stays in the title.`;
    case "unknown-label":
      return phrase`${projectWords(note.project, ctx, true)} has no label “${note.name}”, so “${note.text}” stays in the title.`;
    case "ambiguous-label":
      return phrase`${projectWords(note.project, ctx, true)} has more than one label called “${note.name}”, so “${note.text}” stays in the title.`;
    case "not-a-date":
      return phrase`“${note.text}” isn't a date, so it stays in the title.`;
    case "not-a-time":
      return phrase`“${note.text}” isn't a time, so it stays in the title.`;
    case "not-a-period": {
      const words = points.slice(note.start, note.end).join("");
      return phrase`“${words}” isn't a repeat Gray can make, so it stays in the title.`;
    }
    case "not-looked-up":
      return null;
  }
}

/** A not-looked-up note whose list could not be loaded (design 8.3): which list failed decides the words. */
export function failedNote(note: Note, failed: "projects" | "labels"): Phrase {
  return phrase`Your ${[failed]} couldn't be loaded, so “${note.text}” stays in the title.`;
}

/** The note for a parse that used now in a zone the browser does not know (design 8.5). */
export function zoneNote(zone: string): Phrase {
  return phrase`This browser doesn't know the time zone ${zone}, so the time is taken as not yet passed today.`;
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
export function refusalWords(refusal: Refusal, result: Result, given: Given, ctx: Context): Phrase {
  switch (refusal.kind) {
    case "duplicate":
      return phrase`The title has ${[TWO[refusal.of]]}, “${refusal.texts[0]}” and “${refusal.texts[1]}”. Keep one.`;
    case "no-title":
      return [NO_TITLE];
    case "needs-date":
      return ["Gray can't tell when this repeat first falls: add a due date too."];
    case "conflict": {
      const part = result.parts.find((p) => p.text === refusal.text);
      const when = part?.kind === "due" || part?.kind === "date" ? part : null;
      if (refusal.field === "due_date" && when?.date && given.due_date) {
        return phrase`The title says due ${formatDate(when.date, ctx.today)}, but More says ${formatDate(given.due_date, ctx.today)}. Change one.`;
      }
      if (refusal.field === "due_time" && when?.time && given.due_time) {
        return phrase`The title says ${when.time}, but More says ${given.due_time}. Change one.`;
      }
      if (refusal.field === "project" && part?.kind === "project" && given.project) {
        return phrase`The title says ${part.name}, but More says ${projectWords(given.project, ctx, false)}. Change one.`;
      }
      return phrase`The title says “${refusal.text}”, but More says otherwise. Change one.`;
    }
  }
}

/**
 * The refusal of labels chosen under More for a task the title puts in
 * another project (design 8.4): the labels are More's project's.
 */
export function labelsElsewhere(moreProject: string, inEffect: string, ctx: Context): Phrase {
  const theirs = ctx.projectName(moreProject);
  const owner: Phrase = theirs === null ? ["another project’s"] : [{ bdi: theirs }, "’s"];
  return phrase`The labels chosen under More are ${owner}, but the title puts the task in ${projectWords(inEffect, ctx, false)}. Clear them, or change the title.`;
}
