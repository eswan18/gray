import { projectSuggestions } from "./project-suggestions";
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
import { waitsAt, wordAt } from "@/features/quick-add/word-in-progress";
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

/** How long the chips must be still before the status says what was read. */
export const STATUS_PAUSE = 1000;

/** Quick add's reading of its line. */
export interface Typed {
  suggestions: ReturnType<typeof projectSuggestions>;
  dismissSuggestions(): void;
  /** The parse, against today and now, the lists as far as they have come, and More's values. */
  result: Result;
  /** The chips, in their fixed order, pending names among them. */
  chips: ChipModel[];
  /** A /name or +name whose list is on its way: Enter adds nothing. */
  pending: boolean;
  /**
   * The notes shown, in the web's words, and the zone's when the parse
   * used now and Intl refused it: those of the word being typed wait
   * until it is finished.
   */
  notes: Phrase[];
  /**
   * The refusal in the web's words, or null: the parse's, else that of
   * labels chosen under More for a task the title puts elsewhere; no
   * title only once Enter is pressed, and only when something was read.
   */
  refusal: Phrase | null;
  /** The skip warning of a typed repeat, or "": none on a refused line. */
  warning: string;
  /** What was read, the notes shown and a refusal in words, now: the field's description. */
  summary: string;
  /** What the status says: the summary, once the chips have been still for STATUS_PAUSE ms. */
  status: string;
  /** What the words were made with: today, the default project, the projects' names. */
  context: Context;
  /** × on a chip: keeps its texts in the title. */
  keep(texts: readonly string[]): void;
  /**
   * The field's text changed: kept with the kept texts in the draft, those
   * no marker has any more dropped. typedAt is the caret, in code points,
   * when the change was the person typing there (word-in-progress.ts,
   * typedAt), and null (or left out) for any other: a paste, a fill.
   */
  textChanged(next: string, typedAt?: number | null): void;
  /**
   * The field's selection changed (React's onSelect): the caret, in code
   * points, or null for a range. The word being typed stays so while the
   * caret moves within it, and is finished once it leaves it.
   */
  caretMoved(caret: number | null): void;
  /** The word being typed is finished: the field lost focus, or Enter was pressed. */
  finish(): void;
  /**
   * The line is being added: the status says the summary at once, rather
   * than after the pause, when the line holds a note.
   */
  sayNow(): void;
  /** The task was added: the kept texts go with the text (whose draft the caller clears). */
  clear(): void;
  /** The field's text was put there whole (an example the introduction offers): kept as the draft, with no kept texts. */
  replace(next: string): void;
  /** The details under the field changed: kept in the text's own draft, with the text and its kept texts. */
  detailsChanged(next: string): void;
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
 * does:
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
 *     with the details typed under the field (details, which it reads
 *     nothing from), so that all three are kept and let go together; the
 *     kept texts no marker has any more are dropped as the text changes.
 *   - A note waits for its word: while the person types the
 *     words a note is about, it is not shown, nor in the summary, so that
 *     typing /Home passes through no note about /H, /Ho and /Hom. It shows
 *     once the word is finished: the caret leaves it (white space typed
 *     after it among the ways), the field loses focus, typing pauses for
 *     STATUS_PAUSE ms, or Enter is pressed. Only typing starts a word: a
 *     paste or a fill shows its notes at once. Chips never wait.
 *   - The status says what was read, the notes shown and a refusal once
 *     the chips have been still for STATUS_PAUSE ms, and only when that
 *     differs from what it said last; a refusal is an alert only once
 *     Enter is pressed on it (the caller's), so typing is never
 *     interrupted. A line with a note being added is said at once
 *     (sayNow).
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
    details,
    screenProjectId = null,
  }: {
    me: User;
    today: DateString;
    given: Given;
    /** The labels chosen under More, and the project they were chosen in. */
    chosen: Pick<Choice, "labelIds" | "labelsAt">;
    enterPressed: boolean;
    /** The draft the text is kept in (lib/drafts), and the kept texts and the details with it. */
    draft: string;
    /** The details typed under the field, kept in the same draft: typed entry reads nothing from them. */
    details: string;
    /** The project of the screen quick add is on, which a task goes to unless another is named. */
    screenProjectId?: string | null;
  },
): Typed {
  const [kept, setKept] = useState<readonly string[]>(() => readDraftEntry(draft).kept);
  // The word being typed: the caret, in code points, after the person's
  // last key or a move within that word; null when none is.
  // A new object for each key, so that the pause starts again.
  const [typing, setTyping] = useState<{ caret: number } | null>(null);
  // The menu stays open when the pause timer finishes a note.
  const [completionAt, setCompletionAt] = useState<number | null>(null);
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
  // the labels are not either.
  const failedList = (n: Note): "projects" | "labels" | null => {
    if (projectsFailed) return "projects";
    return n.why === "labels" && labelsFailed ? "labels" : null;
  };
  const pendingNotes = result.notes.filter(
    (n) => n.kind === "not-looked-up" && failedList(n) === null,
  );
  // Every note, each marked whether it waits for the word being typed; the
  // zone's is of no word, and never waits.
  const all: { words: Phrase; waits: boolean }[] = [];
  for (const n of result.notes) {
    const waits = typing !== null && waitsAt(n, typing.caret);
    if (n.kind !== "not-looked-up") {
      const words = noteWords(n, scanned.points, context);
      if (words !== null) all.push({ words, waits });
      continue;
    }
    const failed = failedList(n);
    if (failed !== null) all.push({ words: failedNote(n, failed), waits });
  }
  if (result.uses_now && !known) all.push({ words: zoneNote(me.timezone), waits: false });
  const notes = all.filter((n) => !n.waits).map((n) => n.words);
  const waiting = notes.length < all.length;

  const chips = chipsOf(result, pendingNotes, context);
  const pending = pendingNotes.length > 0;
  // Labels chosen under More are the project's they were chosen in: the
  // task may not go elsewhere.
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

  // A pause finishes the word being typed, while a note waits for it: the
  // person who stops mid-word, or at the end of the line before Enter,
  // sees why its words stay.
  useEffect(() => {
    if (typing === null || !waiting) return;
    const timer = setTimeout(() => setTyping(null), STATUS_PAUSE);
    return () => clearTimeout(timer);
  }, [typing, waiting]);

  // The status: set once the chips have been still for the pause, and only
  // when it differs from what it said last. "No title" is not
  // in it: it arises only on Enter, whose alert says it. A note waiting for
  // its word is in neither it nor the field's description.
  const forSummary = noTitle ? null : refusal;
  const summary = summaryOf(chips, notes, forSummary);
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
    suggestions: projectSuggestions(scanned, completionAt, projectList),
    dismissSuggestions: () => setCompletionAt(null),
    chips,
    pending,
    notes,
    refusal,
    warning,
    summary,
    status: enterPressed && pending ? STILL_LOOKING : said,
    context,
    keep(texts) {
      setCompletionAt(null);
      const next = [...kept, ...texts];
      setKept(next);
      writeDraft(draft, text, next, details);
      // A chip's × is no key typed: the word typed last is finished, as the
      // field's blur finishes it where a tap gives the × no focus (Safari).
      setTyping(null);
    },
    textChanged(next, typedAt = null) {
      setCompletionAt(typedAt);
      setTyping(typedAt === null ? null : { caret: typedAt });
      // Which kept texts a marker of next has needs no list (a name word
      // is compared before it is looked up), only today.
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
      writeDraft(draft, next, left, details);
    },
    caretMoved(caret) {
      if (caret !== completionAt) setCompletionAt(null);
      setTyping((t) => {
        if (t === null || caret === t.caret) return t;
        const word = wordAt(scanned.words, t.caret);
        return caret !== null && word >= 0 && wordAt(scanned.words, caret) === word
          ? { caret }
          : null;
      });
    },
    finish() {
      setCompletionAt(null);
      setTyping(null);
    },
    sayNow() {
      // The task is about to be made with the words a note is about: what
      // the line holds is said before it goes, every note shown.
      if (all.length === 0) return;
      const whole = summaryOf(
        chips,
        all.map((n) => n.words),
        forSummary,
      );
      if (whole === lastSaid.current) return;
      lastSaid.current = whole;
      setSaid(whole);
    },
    clear() {
      setCompletionAt(null);
      setKept([]);
      setTyping(null);
    },
    replace(next) {
      setCompletionAt(null);
      setKept([]);
      writeDraft(draft, next, [], details);
    },
    detailsChanged(next) {
      writeDraft(draft, text, kept, next);
    },
  };
}
