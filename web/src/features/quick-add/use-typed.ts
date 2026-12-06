import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";

import { useLabels, useProjects } from "@/api/hooks";
import type { DateString, User } from "@/api/types.gen";
import {
  chipsOf,
  failedNote,
  labelsElsewhere,
  noteWords,
  refusalWords,
  STILL_LOOKING,
  summaryOf,
  zoneNote,
  type ChipModel,
  type Context,
} from "@/features/quick-add/typed-words";
import { chosenElsewhere, type Choice } from "@/features/quick-add/more-shown";
import { defaultProjectId } from "@/lib/defaults";
import type { Phrase } from "@/lib/phrase";
import { readDraftEntry, writeDraft } from "@/lib/drafts";
import { skipWarning } from "@/lib/repeat";
import { nowFor } from "@/lib/typed/reference";
import {
  needs,
  projectInEffect,
  resolve,
  scan,
  type Given,
  type Name,
  type Note,
  type Result,
} from "@/lib/typed/typed";

/** How long the chips must be still before the status says what was read (design 8.6: 750 to 1,500 ms). */
export const STATUS_PAUSE = 1000;

/** Quick add's reading of its line (typed entry design 8). */
export interface Typed {
  /** The parse, against today and now, the lists as far as they have come, and More's values. */
  result: Result;
  /** The chips, in their fixed order, pending names among them. */
  chips: ChipModel[];
  /** A /name or +name whose list is on its way: Enter adds nothing. */
  pending: boolean;
  /** The notes in the web's words (design 8.5), and the zone's when the parse used now and Intl refused it. */
  notes: Phrase[];
  /**
   * The refusal in the web's words, or null: the parse's, else that of
   * labels chosen under More for a task the title puts elsewhere (8.4); no
   * title only once Enter is pressed, and only when something was read.
   */
  refusal: Phrase | null;
  /** The skip warning of a typed repeat (design 8.1), or "": none on a refused line. */
  warning: string;
  /** What was read, the notes and a refusal in words, now: the field's description. */
  summary: string;
  /** What the status says: the summary, once the chips have been still for STATUS_PAUSE ms. */
  status: string;
  /** What the words were made with: today, the default project, the projects' names. */
  context: Context;
  /** × on a chip: keeps its texts in the title (design 8.2, 5.14). */
  keep(texts: readonly string[]): void;
  /**
   * The field's text changed: kept with the kept texts in the draft, those
   * no marker has any more dropped.
   */
  textChanged(next: string): void;
  /** The task was added: the kept texts go with the text (whose draft the caller clears). */
  clear(): void;
  /** The field's text was put there whole (an example the introduction offers): kept as the draft, with no kept texts. */
  replace(next: string): void;
}

/** A store of the clock's minute: its subscription wakes at each minute's start. */
const currentMinute = () => Math.floor(Date.now() / 60_000);
function everyMinute(onChange: () => void): () => void {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const next = () => {
    timer = setTimeout(
      () => {
        onChange();
        next();
      },
      60_000 - (Date.now() % 60_000),
    );
  };
  next();
  return () => clearTimeout(timer);
}
const never = () => () => {};

const named = (list: readonly { id: string; name: string }[]): Name[] =>
  list.map(({ id, name }) => ({ id, name }));

/**
 * Reads quick add's line as typed entry (lib/typed), as the CLI's gray add
 * does (design 8):
 *
 *   - The projects are asked for (useProjects, cached and shared with
 *     More) only once the line holds a project word, and the labels of the
 *     project in effect (useLabels) once it holds a label word and the
 *     project is known: a plain title costs no request. While one is on
 *     its way its words are passed as not looked up and shown as pending
 *     chips, and Enter adds nothing (pending); one that fails leaves them
 *     in the title with a note.
 *   - Today is the caller's (the home's, else me.today); now is the
 *     device's clock read in me.timezone, never the browser's own zone,
 *     read again at each minute's start while the line needs it.
 *   - The texts put back with × are kept, in the text's own draft (draft),
 *     so that the two are kept and let go together; those no marker has
 *     any more are dropped as the text changes.
 *   - The status says what was read, the notes and a refusal once the
 *     chips have been still for STATUS_PAUSE ms, and only when that differs
 *     from what it said last; a refusal is an alert only once Enter is
 *     pressed on it (the caller's), so typing is never interrupted.
 */
export function useTyped(
  text: string,
  {
    me,
    today,
    given,
    chosen,
    enterPressed,
    draft,
    screenProjectId = null,
  }: {
    me: User;
    today: DateString;
    given: Given;
    /** The labels chosen under More, and the project they were chosen in (design 8.4). */
    chosen: Pick<Choice, "labelIds" | "labelsAt">;
    enterPressed: boolean;
    /** The draft the text is kept in (lib/drafts), and the kept texts with it. */
    draft: string;
    /** The project of the screen quick add is on, which a task goes to unless another is named (phase 2 design 8). */
    screenProjectId?: string | null;
  },
): Typed {
  const [kept, setKept] = useState<readonly string[]>(() => readDraftEntry(draft).kept);
  const scanned = useMemo(() => scan(text, kept), [text, kept]);
  const need = needs(scanned, given);
  const def = defaultProjectId(me, screenProjectId);

  const projects = useProjects({ enabled: need.projects });
  const projectList = projects.data ? named(projects.data) : null;
  const projectsFailed = need.projects && projects.data === undefined && projects.isError;
  // The labels' project is known once the projects are, when a project word may name it.
  const projectKnown = !need.projects || projects.data !== undefined;
  const labelsAt = projectInEffect(scanned, projectList, given, def);
  const labels = useLabels(need.labels && projectKnown ? labelsAt : undefined);
  const labelsFailed = labels.data === undefined && labels.isError;

  // Read again at each minute's start only while the line needs now
  // (Needs.now holds whenever the parse can use it).
  const minute = useSyncExternalStore(need.now ? everyMinute : never, currentMinute);
  const { now, known } = nowFor(minute * 60_000, me.timezone, today);

  const result = resolve(scanned, {
    today,
    now,
    defaultProject: def,
    projects: projectList,
    labels: labels.data ? named(labels.data) : null,
    given,
  });

  const context: Context = {
    today,
    // The words' "your personal project": the default without a screen's.
    defaultProject: defaultProjectId(me),
    projectName: (id) => projects.data?.find((p) => p.id === id)?.name ?? null,
  };

  // A name not looked up is pending while its list is on its way, and
  // noted once the list has failed. While the projects are not looked up,
  // the labels are not either (design 5.8).
  const failedList = (n: Note): "projects" | "labels" | null => {
    if (projectsFailed) return "projects";
    return n.why === "labels" && labelsFailed ? "labels" : null;
  };
  const pendingNotes = result.notes.filter(
    (n) => n.kind === "not-looked-up" && failedList(n) === null,
  );
  const notes: Phrase[] = [];
  for (const n of result.notes) {
    if (n.kind !== "not-looked-up") {
      const words = noteWords(n, scanned.points, context);
      if (words !== null) notes.push(words);
      continue;
    }
    const failed = failedList(n);
    if (failed !== null) notes.push(failedNote(n, failed));
  }
  if (result.uses_now && !known) notes.push(zoneNote(me.timezone));

  const chips = chipsOf(result, pendingNotes, context);
  const pending = pendingNotes.length > 0;
  // Labels chosen under More are the project's they were chosen in: the
  // task may not go elsewhere (design 8.4).
  const elsewhere =
    chosenElsewhere(chosen, result) && chosen.labelsAt !== null
      ? labelsElsewhere(chosen.labelsAt, result.project, context)
      : null;
  const noTitle = result.refusal?.kind === "no-title";
  const refusal =
    result.refusal === null
      ? elsewhere
      : noTitle && !(enterPressed && result.parts.length > 0)
        ? null
        : refusalWords(result.refusal, result, given, context);
  const repeat = result.parts.find((p) => p.kind === "repeat");
  const warning =
    repeat?.kind === "repeat" && refusal === null ? skipWarning(repeat.rule, result.due_date) : "";

  // The status: set once the chips have been still for the pause, and only
  // when it differs from what it said last (design 8.6). "No title" is not
  // in it: it arises only on Enter, whose alert says it.
  const summary = summaryOf(chips, notes, noTitle ? null : refusal);
  const [said, setSaid] = useState("");
  const lastSaid = useRef("");
  useEffect(() => {
    if (summary === lastSaid.current) return;
    const timer = setTimeout(() => {
      lastSaid.current = summary;
      setSaid(summary);
    }, STATUS_PAUSE);
    return () => clearTimeout(timer);
  }, [summary]);

  return {
    result,
    chips,
    pending,
    notes,
    refusal,
    warning,
    summary,
    status: enterPressed && pending ? STILL_LOOKING : said,
    context,
    keep(texts) {
      const next = [...kept, ...texts];
      setKept(next);
      writeDraft(draft, text, next);
    },
    textChanged(next) {
      // Which kept texts a marker of next has needs no list (design 5.14:
      // a name word is compared before it is looked up), only today.
      const unused =
        kept.length === 0
          ? []
          : resolve(scan(next, kept), {
              today,
              now: 0,
              defaultProject: def,
              projects: null,
              labels: null,
              given: {},
            }).unused_kept;
      const left = [...kept];
      for (const u of unused) left.splice(left.indexOf(u), 1);
      if (unused.length > 0) setKept(left);
      writeDraft(draft, next, left);
    },
    clear() {
      setKept([]);
    },
    replace(next) {
      setKept([]);
      writeDraft(draft, next, []);
    },
  };
}
