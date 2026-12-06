import type { DateString, Label, Project, Task } from "@/api/types.gen";
import { chipsOf, type ChipModel, type Context } from "@/features/quick-add/typed-words";
import { parse, type Name, type Result } from "@/lib/typed/typed";

/**
 * The introduction's example (web design 5, "A first visit"): the lines it
 * types into its copy of quick add, read by the app's own parser
 * (lib/typed) against a made-up account's projects and labels and the
 * person's own today, so that what it shows is what quick add would read
 * and send (script.test.ts holds both, and welcome.test.tsx holds the
 * real quick add to each line).
 */

/** The made-up account's projects: Personal, its default, and three more, in the wire's shape. */
const STAMP = "2026-01-01T12:00:00Z";
const project = (id: string, name: string, personal = false): Project => ({
  id,
  name,
  is_personal: personal,
  created_at: STAMP,
  updated_at: STAMP,
});
const label = (id: string, projectId: string, name: string): Label => ({
  id,
  project_id: projectId,
  name,
  created_at: STAMP,
  updated_at: STAMP,
});

export const DEMO_PERSONAL = project("d1000000-0000-4000-8000-000000000001", "Personal", true);
const HOME = project("d1000000-0000-4000-8000-000000000002", "Home");
const WORK = project("d1000000-0000-4000-8000-000000000003", "Work");
const SIDE = project("d1000000-0000-4000-8000-000000000004", "Side project");
export const DEMO_PROJECTS: readonly Project[] = [DEMO_PERSONAL, HOME, WORK, SIDE];

export const DEMO_LABELS: ReadonlyMap<string, readonly Label[]> = new Map([
  [
    DEMO_PERSONAL.id,
    [
      label("d2000000-0000-4000-8000-000000000001", DEMO_PERSONAL.id, "errands"),
      label("d2000000-0000-4000-8000-000000000002", DEMO_PERSONAL.id, "health"),
    ],
  ],
  [
    HOME.id,
    [
      label("d2000000-0000-4000-8000-000000000003", HOME.id, "garden"),
      label("d2000000-0000-4000-8000-000000000004", HOME.id, "repairs"),
    ],
  ],
  [WORK.id, [label("d2000000-0000-4000-8000-000000000005", WORK.id, "urgent")]],
  [SIDE.id, [label("d2000000-0000-4000-8000-000000000006", SIDE.id, "design")]],
]);

/**
 * The lines, each teaching one thing, and what the example says under its
 * field while it is typed. The first has a chip of every kind. Its repeat
 * counts days, so that it skips no month on any day of the year: a monthly
 * one due tomorrow would, whenever tomorrow is a 29th to 31st, read "Every
 * 6 months on the 31st (months without a 31st are skipped)" and warn.
 * The second reads nothing ("Friday" alone is a word, not a date). The
 * third types its date after its label, and the date's chip still comes
 * first. The fourth quotes a project's name with a space in it.
 */
export const LINES: readonly { text: string; lesson: string; hold?: number }[] = [
  {
    text: "Water the plants due tom 9am every 3 days p2 /Home #garden",
    lesson: "Each marker becomes a chip the moment it is read. The words left over are the title.",
  },
  {
    text: "Watch Friday Night Lights",
    lesson:
      "“Friday” on its own is a word, not a date: nothing is read, so the whole line is the title.",
    hold: 1700,
  },
  {
    text: "Return the library books #errands +3d",
    lesson:
      "“+3d” is three days from today. The chips keep one order, the date first, whatever order you type in.",
  },
  {
    text: 'Sketch the logo /"Side project" p3',
    lesson: "Quotes keep a project’s name together when it has a space in it.",
  },
];

/**
 * The lines the invitation offers, to put into the person's own field:
 * markers any account can use, a new one included, which has its personal
 * project alone and no labels.
 */
export const EXAMPLES: readonly string[] = [
  "Call the dentist due tom 2pm",
  "Stretch every day",
  "Renew the passport p1",
];

const NAMES: readonly Name[] = DEMO_PROJECTS.map(({ id, name }) => ({ id, name }));
const labelsOf = (projectId: string): readonly Name[] =>
  (DEMO_LABELS.get(projectId) ?? []).map(({ id, name }) => ({ id, name }));

/** The words' context: the made-up account's, against today. */
export function demoContext(today: DateString): Context {
  return {
    today,
    defaultProject: DEMO_PERSONAL.id,
    projectName: (id) => DEMO_PROJECTS.find((p) => p.id === id)?.name ?? null,
  };
}

/**
 * text read as quick add reads it, against the made-up account, its lists
 * all at hand, and today. now is midnight: no line of the example has a
 * time alone, the one thing now changes (script.test.ts).
 */
export function readLine(text: string, today: DateString): Result {
  return parse(
    text,
    [],
    { today, now: 0, defaultProject: DEMO_PERSONAL.id, projects: NAMES, given: {} },
    labelsOf,
  );
}

/** The chips quick add would show for text: the app's own (typed-words.ts). */
export function chipsOfLine(text: string, today: DateString): ChipModel[] {
  return chipsOf(readLine(text, today), [], demoContext(today));
}

/**
 * The row the example's list shows for line i once it is added: the task
 * quick add would make of it, as the server would answer it, open, on its
 * shown date.
 */
export function taskOfLine(i: number, today: DateString): Task {
  const r = readLine(LINES[i].text, today);
  const labels = DEMO_LABELS.get(r.project) ?? [];
  return {
    id: `d3000000-0000-4000-8000-00000000000${i + 1}`,
    short_id: `d300000${i + 1}`,
    project_id: r.project,
    project_name: DEMO_PROJECTS.find((p) => p.id === r.project)?.name ?? "",
    title: r.title,
    description: null,
    priority: r.priority ?? 4,
    due_date: r.due_date,
    display_due_date: r.due_date,
    due_time: r.due_time,
    ready_date: null,
    ready_lead_days: null,
    rrule: r.rrule,
    repeat_mode: r.rrule === null ? null : "schedule",
    overdue_mode: "stay",
    completed_at: null,
    labels: r.labels.map((id) => labels.find((l) => l.id === id)?.name ?? ""),
    label_ids: [...r.labels],
    is_overdue: false,
    is_ready: true,
    is_recurring: r.rrule !== null,
    is_expired: false,
    parent_task_id: null,
    assignee_id: null,
    position: null,
    created_by: DEMO_PERSONAL.id,
    created_at: STAMP,
    updated_at: STAMP,
  };
}

/**
 * The example's one description for assistive technology, which hears
 * none of its typing: each line, what it adds, and what was read from it,
 * in the words quick add's status uses (the chips' said).
 */
export function describeExample(today: DateString): string {
  const lines = LINES.map(({ text }) => {
    const r = readLine(text, today);
    const said = chipsOf(r, [], demoContext(today)).map((c) => c.said);
    const read = said.length > 0 ? `, reading ${said.join(", ")}` : ", reading nothing else";
    return `Typing “${text}” adds “${r.title}”${read}.`;
  });
  return `An example of quick add. ${lines.join(" ")}`;
}

/** One moment of the example: the field's text, how many lines are added, and the line it is at. */
export type Frame = { text: string; added: number; line: number };

/** A moment and when it comes, in ms from the start. */
export type Step = { at: number; frame: Frame };

/**
 * The example's whole run: every moment in order, from an empty field to
 * the four lines added; the stills, the moments each line is typed whole,
 * and the end; and when each line is added.
 */
export type Timeline = {
  steps: readonly Step[];
  stills: readonly number[];
  addedAt: readonly number[];
};

/** Before the first key: the welcome shows, then the example begins. */
export const START = 900;
/** Before each later line's first key, after the gap. */
const NEXT_LINE = 650;
/** After a line is added, before the next begins. */
const GAP = 2300;
/** A typed line is held this long before it is added, unless it says otherwise. */
const HOLD = 1150;
/** A beat after a chip appears or changes, to see it. */
const BEAT = 300;

/** A small seeded generator (mulberry32), so that every run types alike. */
function seeded(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** Whether a code point is one a typist pauses before, after a space: a capital or a sigil. */
const PAUSES_BEFORE = new Set([...'ABCDEFGHIJKLMNOPQRSTUVWXYZ/#+"']);

/**
 * The example's run against today: each line typed a code point at a time,
 * 58 to 120 ms apart, longer at each word, with a beat whenever the chips
 * change; held typed, then added (the field empties, its row appears);
 * then the next. Pure, so that a test can walk it.
 */
export function timeline(today: DateString): Timeline {
  const steps: Step[] = [{ at: 0, frame: { text: "", added: 0, line: 0 } }];
  const stills: number[] = [];
  const addedAt: number[] = [];
  let t = 0;
  LINES.forEach((line, i) => {
    const rand = seeded(41 + i * 977);
    t += i === 0 ? START : NEXT_LINE;
    const points = Array.from(line.text);
    let typed = "";
    let shown: string[] = [];
    points.forEach((ch, k) => {
      if (k > 0) {
        t += 58 + rand() * 62;
        if (points[k - 1] === " ") t += 70 + rand() * 120 + (PAUSES_BEFORE.has(ch) ? 60 : 0);
      }
      typed += ch;
      steps.push({ at: Math.round(t), frame: { text: typed, added: i, line: i } });
      const now = chipsOfLine(typed, today).map((c) => `${c.key}=${c.shown}`);
      // A chip appeared or changed (not one taken back as the words grew).
      if (now.join("|") !== shown.join("|") && now.length >= shown.length) t += BEAT;
      shown = now;
    });
    stills.push(steps.length - 1);
    t += line.hold ?? HOLD;
    steps.push({ at: Math.round(t), frame: { text: "", added: i + 1, line: i } });
    addedAt.push(Math.round(t));
    if (i < LINES.length - 1) t += GAP;
  });
  stills.push(steps.length - 1);
  return { steps, stills, addedAt };
}

/** The still after step at: the next line typed whole, or the end; after the end, the first. */
export function nextStill(tl: Timeline, at: number): number {
  return tl.stills.find((s) => s > at) ?? tl.stills[0];
}
