import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";

import { useLabels, useProjects } from "@/api/hooks";
import type { DateString, User } from "@/api/types.gen";
import {
  chipsOf,
  failedNote,
  noteWords,
  refusalWords,
  STILL_LOOKING,
  summaryOf,
  zoneNote,
  type ChipModel,
  type Context,
} from "@/features/quick-add/typed-words";
import { defaultProjectId } from "@/lib/defaults";
import { clearDraft, readDraft, writeDraft } from "@/lib/drafts";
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

/** The draft the texts put back with × are kept in, a JSON array, beside the text's (design 8.6, Q16). */
export const KEPT_DRAFT = "quick-add-kept";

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
  notes: string[];
  /** The refusal in the web's words, or null; no title only once Enter is pressed, and only when something was read. */
  refusal: string | null;
  /** The skip warning of a typed repeat (design 8.1), or "". */
  warning: string;
  /** What the status says: what was read, once the chips have been still for STATUS_PAUSE ms. */
  status: string;
  /** What the words were made with: today, the default project, the projects' names. */
  context: Context;
  /** × on a chip: keeps its texts in the title (design 8.2, 5.14). */
  keep(texts: readonly string[]): void;
  /** The field's text changed: the kept texts no marker has any more are dropped. */
  textChanged(next: string): void;
  /** The task was added: the kept texts and their draft go with the text. */
  clear(): void;
}

function readKept(): string[] {
  const raw = readDraft(KEPT_DRAFT);
  if (raw === "") return [];
  try {
    const kept: unknown = JSON.parse(raw);
    return Array.isArray(kept) && kept.every((k) => typeof k === "string") ? kept : [];
  } catch {
    return [];
  }
}

function writeKept(kept: readonly string[]): void {
  if (kept.length === 0) clearDraft(KEPT_DRAFT);
  else writeDraft(KEPT_DRAFT, JSON.stringify(kept));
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
 *   - The texts put back with × are kept, and in the draft KEPT_DRAFT;
 *     those no marker has any more are dropped as the text changes.
 *   - The status says what was read once the chips have been still for
 *     STATUS_PAUSE ms, and only when that differs from what it said last.
 */
export function useTyped(
  text: string,
  {
    me,
    today,
    given,
    enterPressed,
  }: { me: User; today: DateString; given: Given; enterPressed: boolean },
): Typed {
  const [kept, setKept] = useState<readonly string[]>(readKept);
  const scanned = useMemo(() => scan(text, kept), [text, kept]);
  const need = needs(scanned, given);
  const def = defaultProjectId(me);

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
    defaultProject: def,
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
  const notes: string[] = [];
  for (const n of result.notes) {
    if (n.kind !== "not-looked-up") {
      const words = noteWords(n, text, context);
      if (words !== null) notes.push(words);
      continue;
    }
    const failed = failedList(n);
    if (failed !== null) notes.push(failedNote(n, failed));
  }
  if (result.uses_now && !known) notes.push(zoneNote(me.timezone));

  const chips = chipsOf(result, pendingNotes, context);
  const pending = pendingNotes.length > 0;
  const refusal =
    result.refusal === null ||
    (result.refusal.kind === "no-title" && !(enterPressed && result.parts.length > 0))
      ? null
      : refusalWords(result.refusal, result, given, context);
  const repeat = result.parts.find((p) => p.kind === "repeat");
  const warning =
    repeat?.kind === "repeat" && result.refusal === null
      ? skipWarning(repeat.rule, result.due_date)
      : "";

  // The status: set once the chips have been still for the pause, and only
  // when it differs from what it said last (design 8.6).
  const summary = summaryOf(chips, notes);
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
    status: enterPressed && pending ? STILL_LOOKING : said,
    context,
    keep(texts) {
      const next = [...kept, ...texts];
      setKept(next);
      writeKept(next);
    },
    textChanged(next) {
      if (kept.length === 0) return;
      // Which kept texts a marker of next has needs no list (design 5.14:
      // a name word is compared before it is looked up), only today.
      const unused = resolve(scan(next, kept), {
        today,
        now: 0,
        defaultProject: def,
        projects: null,
        labels: null,
        given: {},
      }).unused_kept;
      if (unused.length === 0) return;
      const left = [...kept];
      for (const u of unused) left.splice(left.indexOf(u), 1);
      setKept(left);
      writeKept(left);
    },
    clear() {
      setKept([]);
      clearDraft(KEPT_DRAFT);
    },
  };
}
