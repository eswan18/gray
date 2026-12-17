import { useProjectMenu } from "./project-suggestions";
import { useQueryClient } from "@tanstack/react-query";
import { ChevronDown, CornerDownLeft, Plus } from "lucide-react";
import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ClipboardEvent,
  type FormEvent,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from "react";

import { isApiError } from "@/api/errors";
import { useLabels, useProjects } from "@/api/hooks";
import { keys } from "@/api/keys";
import { useRefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { DateString, Label, Project, Task, TaskCreate, User } from "@/api/types.gen";
import { makeLabel, makeProject } from "@/features/pickers/create";
import { NameForm, type Problem } from "@/features/pickers/name-form";
import { NewLabelEntry, type Answer } from "@/features/pickers/new-label";
import { Chips } from "@/features/quick-add/chips";
import { UNDER_TEXT } from "@/features/quick-add/gutter";
import { Message } from "@/features/quick-add/message";
import {
  chosenElsewhere,
  moreShown,
  NO_CHOICE,
  type Choice,
  type MoreShown,
  type Shown,
} from "@/features/quick-add/more-shown";
import { collapseWhiteSpace, normalizeTitle, titleProblem } from "@/features/quick-add/title";
import { fromTitleWords, labelsOfWords, type Context } from "@/features/quick-add/typed-words";
import { useTyped } from "@/features/quick-add/use-typed";
import { caretOf, typedAt } from "@/features/quick-add/word-in-progress";
import { LONG_DESCRIPTION, MAX_DESCRIPTION } from "@/features/task/fields/description-field";
import { useGoToTask } from "@/features/task/task-navigation";
import { defaultDueDate, defaultProjectId, type ScreenKind } from "@/lib/defaults";
import { clearDraft, readDraft, readDraftEntry } from "@/lib/drafts";
import { report } from "@/lib/report";
// The range of dates the database takes (tasks_due_date_range), as the
// panel's date fields use it.
import { FIRST_DATE, LAST_DATE } from "@/lib/repeat";
import type { Given } from "@/lib/typed/typed";
import { ImageDrop } from "@/features/task/image-drop";
import { useImages } from "@/features/task/images";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { control, controlClass } from "@/ui/control";
import { fieldFrame, framedField } from "@/ui/field-frame";
import { Kbd } from "@/ui/kbd";
import { Select } from "@/ui/select";
import { toast } from "@/ui/toast-store";
import { Words } from "@/ui/words";

/** The draft quick add keeps its text and its details in (lib/drafts.ts): the inline field's and the phone sheet's alike. */
export const DRAFT_NAME = "quick-add";
/** The most labels a task may have (ops.MaxLabelsPerTask). */
export const MAX_LABELS = 50;
export const OUTCOME_UNKNOWN =
  "Gray didn't confirm the task was added; it may or may not have been. Check the list before adding it again.";
export const OFFLINE =
  "You're offline, so the task wasn't added. It's kept here: add it again once you're back online.";
export const PROJECT_GONE = "That project was deleted, or you're no longer in it.";
export const TIME_NEEDS_DATE = "A due time needs a due date.";
export const DATE_RANGE = "Choose a due date from 1 Jan 1900 to 31 Dec 2200.";
export const DATE_PARTIAL = "Enter a whole date, or clear it.";
export const TIME_PARTIAL = "Enter a whole time, or clear it.";
export const LABELS_MAX = `A task can have at most ${MAX_LABELS} labels.`;
/** The Project select's last option, which opens the new project's form: never a project's id (a UUID). */
export const NEW_PROJECT = "new-project";

/** The fields of a new task quick add sets, by their names on the wire. */
type Field =
  | "title"
  | "description"
  | "due_date"
  | "due_time"
  | "project_id"
  | "label_ids"
  | "priority"
  | "rrule";
const FIELDS: readonly Field[] = [
  "title",
  "description",
  "due_date",
  "due_time",
  "project_id",
  "label_ids",
  "priority",
  "rrule",
];
/** Those the expander holds: a message about one opens it, so the message is on screen. */
const EXPANDER_FIELDS: ReadonlySet<Field> = new Set([
  "due_date",
  "due_time",
  "project_id",
  "label_ids",
]);
type Errors = Partial<Record<Field, string>>;

/**
 * The screen quick add is on, whose defaults it takes:
 * a project's screen adds to that project (projectName, when known, in the
 * placeholder), Today's dates the task today, and every other screen adds
 * to the personal project with no date.
 */
export type QuickAddScreen =
  | { kind: Exclude<ScreenKind, "project"> }
  | { kind: "project"; projectId: string; projectName: string | null };

const OVERVIEW: QuickAddScreen = { kind: "overview" };

/**
 * The field's placeholder on screen: the project it adds to, the name
 * between Unicode isolates (U+2068, U+2069), since a placeholder cannot
 * hold a <bdi>; Today's; or the field's name. The name stays "Add a task".
 */
export function placeholderOf(screen: QuickAddScreen): string {
  if (screen.kind === "today") return "Add a task for today";
  if (screen.kind === "project" && screen.projectName !== null) {
    return `Add a task to \u2068${screen.projectName}\u2069`;
  }
  return "Add a task";
}

type Layout = "desktop" | "phone";

export interface QuickAddProps {
  /** The signed-in user: the default project is read from it, through defaultProjectId alone. */
  me: User;
  /**
   * The account's today, which typed dates are read against: the newest the
   * app has read, the home's, else me.today. me.today when left out.
   */
  today?: DateString;
  /** A phone's controls are 44 px targets, and it shows no key hint. */
  layout: Layout;
  /**
   * "inline": the home's field, first on the screen, on desktop (the shell
   * mounts it). "sheet": inside the phone's add sheet (the dialog "Add a
   * task", add-button.tsx), with its "Add" button always shown. Inline when
   * left out.
   */
  variant?: "inline" | "sheet";
  /** Puts focus in the field when it mounts, as the phone's sheet wants. */
  autoFocus?: boolean;
  /** Called with the task once the server has made it: the sheet closes itself. */
  onAdded?(task: Task): void;
  /** The screen it is on, whose defaults it takes: the Overview's when left out. */
  screen?: QuickAddScreen;
}

// The inline field on screen now, and what puts a line into it, for
// quickAddRef. One at a time: the home has one, and the phone's sheet
// never registers (a phone has no n key).
let inlineField: HTMLInputElement | null = null;
let inlineFill: ((text: string) => boolean) | null = null;

export const quickAddRef = {
  /**
   * What the keyboard's n calls: focuses the home's inline field
   * and says whether there was one to focus. False on a phone or on a
   * screen without quick add, where a caller may open the phone's sheet
   * instead.
   */
  focus(): boolean {
    const el = inlineField;
    if (!el || !el.isConnected) return false;
    el.focus();
    return true;
  },
  /**
   * What an example the introduction offers calls (features/welcome): puts
   * text into the inline field in place of what it held, as its draft,
   * focuses it with the caret at the end, and sends nothing. False where
   * there is no inline field, or while it is sending, when it takes no text.
   */
  fill(text: string): boolean {
    return inlineFill?.(text) ?? false;
  },
};

/** Focuses the field with the caret after what it holds. */
function focusAtEnd(el: HTMLInputElement | null) {
  if (!el) return;
  el.focus();
  el.setSelectionRange(el.value.length, el.value.length);
}

/** What is wrong with the details, in words fit to show under them, or null: the panel's bound on a description, in code points. */
function detailsProblem(details: string): string | null {
  return Array.from(details).length > MAX_DESCRIPTION ? LONG_DESCRIPTION : null;
}

function inRange(date: string): boolean {
  return /^\d{4}-\d{2}-\d{2}$/.test(date) && date >= FIRST_DATE && date <= LAST_DATE;
}

/** The server's messages for the fields quick add shows, or null when it named none of them. */
function placed(fields: Readonly<Record<string, readonly string[]>>): Errors | null {
  const found: Errors = {};
  for (const f of FIELDS) {
    const msgs = fields[f];
    if (msgs && msgs.length > 0) found[f] = msgs.join(" ");
  }
  return Object.keys(found).length > 0 ? found : null;
}

/**
 * Quick add: one field, first on each screen of tasks, and its details
 * under it once it holds a word. Enter adds the
 * task to the default project (defaultProjectId: the screen's project on
 * a project's screen, else the personal project), with no dates but on
 * Today's screen, which dates it today (defaultDueDate). Both defaults show under More as chosen, and a
 * project or date the text names, or More chooses, wins over them.
 * "More" reveals typed controls for the due date and time, the project
 * and the project's labels.
 *
 *   - The details ("Details", "Add details…") are the new task's
 *     description: plain text, read by nothing, pasted line breaks kept,
 *     sent as typed, and not at all when blank. They show under the field
 *     once it holds more than white space, or while they hold anything,
 *     next after it in Tab's order. On desktop Enter in them adds the task
 *     as Enter in the field does, and Shift+Enter is a new line; on a
 *     phone the return key is a new line and Add adds. Over 20,000
 *     characters they say so and nothing is sent, as the panel's editor
 *     does (MAX_DESCRIPTION).
 *   - What is typed is the "quick-add" draft (lib/drafts.ts), the details
 *     in the same entry as the text, written on every change, so a sign-in
 *     redirect or a reload loses none of it. It is cleared once the task is
 *     made, the field and the details emptied and focus back in the field,
 *     and both are kept when it is not, or when nobody knows.
 *   - One request at a time: a second Enter, a held Enter's repeats, the
 *     Enter that ends an input method's composition, and Add pressed while
 *     sending send nothing; the field and the details are read-only until
 *     the answer.
 *   - Lines pasted in the field become one title, each run of white space
 *     one space.
 *   - A create is never repeated (api/routes.ts, kind "once"): when Gray
 *     does not confirm it, the field says the task may or may not have
 *     been added, keeps the text and the lists are read again.
 *   - The new task shows in its section once the lists are read again,
 *     through the refetch gate: while an undo window is open, when it
 *     closes.
 *   - The line is typed entry (useTyped): what it reads is shown as chips
 *     under the field and its details, each with a × that keeps its words in the title; what is sent is the parse the chips showed
 *     when Enter was pressed, and nothing while a list is on its way or a
 *     refusal holds. More's due date, time and project are the given
 *     values, which a typed one must agree with; typed labels are added to
 *     More's, which must be of the project the task goes to.
 *   - More shows the values in effect, wherever they came from
 *     (moreShown): its own, else the title's, else the screen's; a value the title sets is read-only there, said to be
 *     from the title, and changed in the field. What it shows when Enter
 *     is pressed is the request's body, or nothing is sent and why is
 *     shown.
 */
export function QuickAdd({
  me,
  today = me.today,
  layout,
  variant = "inline",
  autoFocus = false,
  onAdded,
  screen = OVERVIEW,
}: QuickAddProps) {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const goToTask = useGoToTask();
  const phone = layout === "phone";
  const inline = variant === "inline";

  const [text, setText] = useState(() => readDraft(DRAFT_NAME));
  const [details, setDetails] = useState(() => readDraftEntry(DRAFT_NAME).details);
  const [expanded, setExpanded] = useState(false);
  // The expander's controls stay mounted, hidden, once first opened, so
  // what a date control holds unfinished is still checked when it is shut.
  const [opened, setOpened] = useState(false);
  const [choice, setChoice] = useState<Choice>(NO_CHOICE);
  const [errors, setErrors] = useState<Errors>({});
  // The server's refusals of fields only the text set: under the chips.
  const [textErrors, setTextErrors] = useState<Errors>({});
  const [notice, setNotice] = useState<string | null>(null);
  const [cleared, setCleared] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  // Enter was pressed on this text: "no title" and "still looking up" show.
  const [enterPressed, setEnterPressed] = useState(false);
  // The guard itself: set before the first await, so a second Enter in
  // the same moment, before React renders again, finds it.
  const inFlight = useRef(false);
  // The fields of the request on its way that only the text set.
  const sentFromText = useRef<ReadonlySet<Field>>(new Set());
  const form = useRef<HTMLFormElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const dateRef = useRef<HTMLInputElement>(null);
  const timeRef = useRef<HTMLInputElement>(null);
  const panelId = useId();
  const titleErrorId = useId();
  const detailsErrorId = useId();
  const noticeId = useId();
  const summaryId = useId();

  // The caret goes to the end of what the field holds as it takes focus by
  // itself: the sheet opened with a draft, or an example put in.
  useEffect(() => {
    if (autoFocus) focusAtEnd(input.current);
  }, [autoFocus]);

  // A line put in whole (fill): the caret at its end once it is shown.
  const caretToEnd = useRef(false);
  useLayoutEffect(() => {
    if (!caretToEnd.current) return;
    caretToEnd.current = false;
    focusAtEnd(input.current);
  });

  const fill = useRef<(text: string) => boolean>(() => false);
  useEffect(() => {
    if (!inline) return;
    const el = input.current;
    const own = (text: string) => fill.current(text);
    inlineField = el;
    inlineFill = own;
    return () => {
      if (inlineField === el) inlineField = null;
      if (inlineFill === own) inlineFill = null;
    };
  }, [inline]);

  const screenProjectId = screen.kind === "project" ? screen.projectId : null;
  const defaultProject = defaultProjectId(me, screenProjectId);
  // The screen's date (Today's), which More shows until another is chosen
  // or it is cleared; a date the text gives wins over it.
  const defaultDue = defaultDueDate(screen.kind, today);
  // More's own date, which its checks are of: chosen, else the screen's.
  const ownDueDate = choice.dueDate ?? defaultDue ?? "";
  // More's values, the given ones typed values must agree with.
  // The screen's defaults are not given: what the text says wins over them.
  const given: Given = {};
  if (choice.dueDate !== null && choice.dueDate !== "") given.due_date = choice.dueDate;
  if (choice.dueTime !== "") given.due_time = choice.dueTime;
  if (choice.projectId !== null) given.project = choice.projectId;
  // Labels chosen under More are the project's they were chosen in: the
  // task may not go elsewhere (useTyped refuses it).
  const typed = useTyped(text, {
    me,
    today,
    given,
    chosen: choice,
    enterPressed,
    draft: DRAFT_NAME,
    details,
    screenProjectId,
  });
  const result = typed.result;
  const refusal = typed.refusal;
  // What More shows: the values in effect, the title's read-only.
  const shown = moreShown(result, choice, defaultDue);
  // The title's own problems are the parse's title's, not the line's.
  const titleError = errors.title ?? titleProblem(result.title);
  const detailsError = errors.description ?? detailsProblem(details);
  // The details show once the title holds a word, and stay while they hold
  // anything, so that nothing typed in them is ever hidden.
  const attachments = useImages(details, changeDetails, "details", phone, sending);
  const showDetails =
    normalizeTitle(text) !== "" || details !== "" || attachments.busy || !!attachments.error;
  const labelsError =
    errors.label_ids ?? (choice.labelIds.length > MAX_LABELS ? LABELS_MAX : undefined);

  function open() {
    setExpanded(true);
    setOpened(true);
  }

  function show(found: Errors) {
    setErrors(found);
    if (FIELDS.some((f) => found[f] && EXPANDER_FIELDS.has(f))) open();
  }

  function clearErrors(...fields: Field[]) {
    setErrors((e) => {
      const next = { ...e };
      for (const f of fields) delete next[f];
      return next;
    });
  }

  const projectsMenu = useProjectMenu(
    typed.suggestions,
    input,
    change,
    typed.dismissSuggestions,
    inline,
  );

  /** The text changed: caret is where the person typed it, or null for a paste or a fill. */
  function change(value: string, caret: number | null = null) {
    setText(value);
    // Kept as the draft, with the texts put back (useTyped).
    projectsMenu.reset();
    typed.textChanged(value, caret);
    clearErrors("title");
    setTextErrors({});
    setNotice(null);
    setEnterPressed(false);
  }

  /** The details changed: kept in the same draft as the text. */
  function changeDetails(value: string) {
    setDetails(value);
    typed.detailsChanged(value);
    clearErrors("description");
    setNotice(null);
  }

  // quickAddRef.fill: the line in place of the field's text, nothing kept
  // back, the caret at its end, nothing sent. The details stay: they are
  // the person's own, and the line put in is only a title.
  useLayoutEffect(() => {
    fill.current = (value) => {
      if (inFlight.current) return false;
      setText(value);
      typed.replace(value);
      clearErrors("title");
      setTextErrors({});
      setNotice(null);
      setEnterPressed(false);
      caretToEnd.current = true;
      input.current?.focus();
      return true;
    };
  });

  async function submit() {
    // Enter finishes the word being typed: a note it waited for shows.
    typed.finish();
    if (inFlight.current || attachments.busy) return;
    setEnterPressed(true);
    // What is sent is what the chips show: nothing while a name is being
    // looked up (the status says so) or a refusal holds (it is shown).
    if (typed.pending || result.refusal !== null || refusal !== null) return;
    const title = result.title;
    if (titleProblem(title)) return; // a problem is already shown beside the field
    if (detailsProblem(details)) return; // and under the details

    const labelIds = [
      ...result.labels,
      ...choice.labelIds.filter((id) => !result.labels.includes(id)),
    ];
    // The text's date, else More's, else the screen's (Today's), unless
    // More's was cleared.
    const dueDate = result.due_date ?? (choice.dueDate === null ? defaultDue : null);
    const found: Errors = {};
    if (dateRef.current?.validity.badInput) found.due_date = DATE_PARTIAL;
    else if (ownDueDate !== "" && !inRange(ownDueDate)) found.due_date = DATE_RANGE;
    if (timeRef.current?.validity.badInput) found.due_time = TIME_PARTIAL;
    else if (choice.dueTime !== "" && dueDate === null && !found.due_date) {
      found.due_time = TIME_NEEDS_DATE;
    }
    if (choice.labelIds.length > MAX_LABELS) found.label_ids = LABELS_MAX;
    if (Object.keys(found).length > 0) {
      show(found);
      return;
    }
    if (labelIds.length > MAX_LABELS) {
      setTextErrors({ label_ids: LABELS_MAX });
      return;
    }
    // Offline, the request could not reach Gray: say for certain it was
    // not added, rather than that nobody knows.
    if (navigator.onLine === false) {
      setNotice(OFFLINE);
      return;
    }

    // The parse: the text's values, else More's.
    const body: TaskCreate = { title, project_id: result.project };
    // The details as typed, line breaks and all; white space alone is none.
    if (normalizeTitle(details) !== "") body.description = details;
    if (dueDate !== null) body.due_date = dueDate;
    if (result.due_time !== null) body.due_time = result.due_time;
    if (result.priority !== null) body.priority = result.priority;
    if (result.rrule !== null) body.rrule = result.rrule;
    if (labelIds.length > 0) body.label_ids = labelIds;
    // The server's refusal of a field only the text set is shown under the chips.
    const fromText = new Set<Field>(["priority", "rrule"]);
    if (result.due_date !== null && !given.due_date) fromText.add("due_date");
    if (result.due_time !== null && choice.dueTime === "") fromText.add("due_time");
    if (result.parts.some((p) => p.kind === "project") && choice.projectId === null) {
      fromText.add("project_id");
    }
    if (result.labels.length > 0 && choice.labelIds.length === 0) fromText.add("label_ids");
    sentFromText.current = fromText;
    // A note is said now: the task is about to be made with its words.
    typed.sayNow();

    inFlight.current = true;
    setSending(true);
    setErrors({});
    setTextErrors({});
    setNotice(null);
    try {
      added(await api.createTask(body));
    } catch (err) {
      failed(err);
    } finally {
      inFlight.current = false;
      setSending(false);
    }
  }

  function added(task: Task) {
    // Cleared even when the field has gone meanwhile (the sheet closed):
    // a draft left behind would offer to add the task a second time.
    clearDraft(DRAFT_NAME);
    typed.clear();
    setText("");
    setDetails("");
    attachments.cancel();
    setEnterPressed(false);
    setChoice(NO_CHOICE);
    setCleared(null);
    const id = toast.show({
      title: `Added “${task.title}”`,
      polite: true,
      action: {
        label: "Open",
        altText: `Open “${task.title}”`,
        onClick: () => {
          toast.dismiss(id);
          // As a row's link opens it: over an open task, in its place.
          goToTask(task.id);
        },
      },
    });
    if (form.current?.contains(document.activeElement)) input.current?.focus();
    onAdded?.(task);
    gate.invalidateLists();
  }

  /** The server's refusals: of a field only the text set under the chips, of any other beside it. */
  function showRefused(found: Errors) {
    const fromText: Errors = {};
    const rest: Errors = {};
    for (const f of FIELDS) {
      const msg = found[f];
      if (msg === undefined) continue;
      if (sentFromText.current.has(f)) fromText[f] = msg;
      else rest[f] = msg;
    }
    setTextErrors(fromText);
    show(rest);
  }

  function failed(err: unknown) {
    if (isApiError(err)) {
      switch (err.kind) {
        case "validation": {
          const found = placed(err.fields);
          if (found) {
            showRefused(found);
            return;
          }
          break; // a refusal about no field here: report's toast
        }
        case "outcome-unknown":
          setNotice(OUTCOME_UNKNOWN);
          gate.invalidateLists();
          return;
        case "not-found":
          // Nothing quick add sends names a task: the project is what is gone.
          showRefused({ project_id: PROJECT_GONE });
          void qc.invalidateQueries({ queryKey: keys.projects });
          return;
      }
    }
    // Not allowed, busy, a server error, a conflict: a toast. Signed out:
    // none, since the sign-in screen replaces this one; the draft waits.
    report(err, "added", gate);
  }

  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (projectsMenu.handleKey(e)) return;
    if (e.key === "Escape") {
      // Leaves the field. In the sheet Escape is the dialog's, which closes
      // and puts focus back where it was; a blur there would drop focus
      // out of the dialog.
      if (inline) e.currentTarget.blur();
      return;
    }
    if (e.key !== "Enter") return;
    e.preventDefault();
    // A held Enter repeats; an input method's Enter ends its composition
    // (Safari's comes after compositionend, isComposing false, keyCode 229).
    if (e.repeat || e.nativeEvent.isComposing || e.keyCode === 229) return;
    void submit();
  }

  // The details' keys. On desktop Enter adds the task, by the title's
  // guards, and Shift+Enter is a new line; on a phone the return key is a
  // new line, and Add adds. Escape is the title's. A paste is kept as it is.
  function onDetailsKeyDown(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (e.key === "Escape") {
      if (inline) e.currentTarget.blur();
      return;
    }
    if (e.key !== "Enter" || e.shiftKey || phone) return;
    e.preventDefault();
    if (e.repeat || e.nativeEvent.isComposing || e.keyCode === 229) return;
    void submit();
  }

  function onPaste(e: ClipboardEvent<HTMLInputElement>) {
    const pasted = e.clipboardData.getData("text/plain");
    const oneLine = collapseWhiteSpace(pasted);
    if (oneLine === pasted) return; // the browser pastes it as it is
    e.preventDefault();
    const el = e.currentTarget;
    el.setRangeText(
      oneLine,
      el.selectionStart ?? el.value.length,
      el.selectionEnd ?? el.value.length,
      "end",
    );
    change(el.value);
  }

  function onSubmit(e: FormEvent) {
    e.preventDefault();
    void submit();
  }

  // Focusing the field reads what was read from it, and why words stay.
  const described = [
    titleError ? titleErrorId : null,
    notice ? noticeId : null,
    typed.summary !== "" ? summaryId : null,
  ]
    .filter(Boolean)
    .join(" ");
  // The person's own choices: the screen's defaults are none.
  const setCount =
    (choice.dueDate !== null && choice.dueDate !== (defaultDue ?? "") ? 1 : 0) +
    (choice.dueTime !== "" ? 1 : 0) +
    (choice.projectId !== null && choice.projectId !== defaultProject ? 1 : 0) +
    (choice.labelIds.length > 0 ? 1 : 0);

  const field = (
    <div className="relative min-w-0">
      <input
        {...projectsMenu.attributes}
        ref={input}
        type="text"
        aria-label="Add a task"
        placeholder={placeholderOf(screen)}
        value={text}
        onChange={(e) => change(e.target.value, typedAt(e.target, e.nativeEvent))}
        // The caret's moves and the field's blur finish the word being typed (useTyped).
        onSelect={(e) => typed.caretMoved(caretOf(e.currentTarget))}
        onBlur={() => typed.finish()}
        onKeyDown={onKeyDown}
        onPaste={onPaste}
        readOnly={sending}
        autoComplete="off"
        enterKeyHint="done"
        aria-keyshortcuts={inline && !phone ? "n" : undefined}
        aria-invalid={titleError ? true : undefined}
        aria-describedby={described || undefined}
        // Inline, the field is framed, and its focus drawn on the frame
        // (ui/field-frame.ts); in the sheet it is its own box, ringed.
        data-framed-field={inline ? "" : undefined}
        className={cn(
          "min-w-0 text-[15px] text-fg placeholder:text-muted",
          inline ? [framedField, "w-full"] : [control, "w-full px-3"],
          phone && "min-h-11",
        )}
      />
      {projectsMenu.menu}
    </div>
  );

  // Under the title, and next after it in Tab's order, so that Tab reaches
  // it and Shift+Tab goes back with no key of either taken. Plain text,
  // one line that grows with what it holds, up to a part of the screen.
  const detailsField = showDetails ? (
    <>
      <textarea
        {...attachments.input}
        aria-label="Details"
        placeholder="Add details…"
        rows={1}
        onKeyDown={onDetailsKeyDown}
        readOnly={sending}
        aria-invalid={detailsError ? true : undefined}
        aria-describedby={detailsError ? detailsErrorId : undefined}
        // Framed with the title inline, its focus drawn on the frame; in the
        // sheet its own box, ringed, as the title is.
        data-framed-field={inline ? "" : undefined}
        className={cn(
          "block max-h-[40vh] min-w-0 resize-none text-body placeholder:text-muted [field-sizing:content]",
          inline
            ? [framedField, "col-start-2 row-start-2 w-full"]
            : [control, "w-full px-3 py-2.5"],
          phone && "min-h-11",
        )}
      />
      <div
        className={cn(
          "flex min-w-0 flex-col gap-1 empty:hidden",
          inline && "col-span-2 col-start-2 row-start-3",
        )}
      >
        {attachments.previews}
      </div>
    </>
  ) : null;

  const more = (
    <button
      type="button"
      aria-expanded={expanded}
      aria-controls={panelId}
      onClick={() => (expanded ? setExpanded(false) : open())}
      className={cn(
        "inline-flex shrink-0 items-center gap-1 rounded-full px-2.5 py-1 text-meta text-muted",
        "hover:bg-chip hover:text-fg",
        phone && "min-h-11 px-3",
        // In the sheet, its word starts at the sheet's edge, where the
        // labels of More's rows do.
        !inline && "-ml-3",
      )}
    >
      More
      {!expanded && setCount > 0 ? ` · ${setCount} set` : null}
      <ChevronDown
        aria-hidden="true"
        size={14}
        className={cn("transition-transform duration-150", expanded && "rotate-180")}
      />
    </button>
  );

  // Inline, Add ends the title's line while More is shut, after More, and
  // closes More's last row at its right while it is open, so that it is
  // last in Tab's order either way; in the sheet it ends the line of More,
  // and the sheet. The return key in it says that Enter in the field adds
  // too (a phone's keyboard shows its own).
  const add = (
    <Button
      type="submit"
      variant="primary"
      size={phone ? "phone" : "desktop"}
      aria-disabled={sending || attachments.busy || undefined}
      className={cn(
        inline ? (expanded ? "self-end" : "-my-1") : "ml-auto",
        !phone && "min-h-8 py-1",
      )}
    >
      Add
      {phone ? null : <CornerDownLeft aria-hidden="true" size={14} />}
    </Button>
  );

  const chips = (
    <Chips
      chips={typed.chips}
      notes={typed.notes}
      refusal={refusal}
      refusalAlert={enterPressed}
      warning={typed.warning}
      summary={typed.summary}
      summaryId={summaryId}
      status={typed.status}
      errors={FIELDS.flatMap((f) => textErrors[f] ?? [])}
      phone={phone}
      inline={inline}
      onKeep={(texts) => typed.keep(texts)}
      focusField={() => input.current?.focus()}
    />
  );

  const messages = (
    <>
      {titleError ? (
        <Message id={titleErrorId} inline={inline}>
          {titleError}
        </Message>
      ) : null}
      {detailsError ? (
        <Message id={detailsErrorId} inline={inline}>
          {detailsError}
        </Message>
      ) : null}
      {notice ? (
        <Message id={noticeId} inline={inline}>
          {notice}
        </Message>
      ) : null}
    </>
  );

  const panel = (
    <div
      id={panelId}
      hidden={!expanded}
      className={
        inline
          ? cn("flex items-end gap-4 border-t border-line py-3", UNDER_TEXT)
          : // In the sheet, a line of its own between More and Add, no wider
            // than the sheet: a select is as wide as its longest option, and
            // a long project's name took the fields past the sheet's edge.
            "basis-full min-w-0 border-t border-line"
      }
    >
      {opened ? (
        <MoreFields
          phone={phone}
          choice={choice}
          shown={shown}
          elsewhere={chosenElsewhere(choice, result)}
          context={typed.context}
          errors={errors}
          labelsError={labelsError}
          cleared={cleared}
          dateRef={dateRef}
          timeRef={timeRef}
          onDate={(dueDate) => {
            setChoice((c) => ({ ...c, dueDate }));
            clearErrors("due_date", "due_time");
          }}
          onTime={(dueTime) => {
            setChoice((c) => ({ ...c, dueTime }));
            clearErrors("due_time");
          }}
          onProject={(id, note) => {
            setChoice((c) => ({ ...c, projectId: id, labelIds: [], labelsAt: null }));
            setCleared(note);
            clearErrors("project_id", "label_ids");
          }}
          onLabel={(id, on, at) => {
            setChoice((c) => {
              const labelIds = on ? [...c.labelIds, id] : c.labelIds.filter((x) => x !== id);
              // The labels are the project's they were chosen in.
              return {
                ...c,
                labelIds,
                labelsAt: labelIds.length === 0 ? null : (c.labelsAt ?? at),
              };
            });
            setCleared(null);
            clearErrors("label_ids");
          }}
        />
      ) : null}
      {inline && expanded ? add : null}
    </div>
  );

  return (
    <form
      ref={form}
      noValidate
      onSubmit={onSubmit}
      aria-busy={sending || undefined}
      className={cn(
        inline
          ? // Focus on More or in the expander darkens the frame's line to
            // the control colour; the field's focus is the frame's own.
            cn(fieldFrame, "rounded-2xl bg-raised focus-within:border-control")
          : "flex flex-col gap-3",
        "relative",
      )}
    >
      <ImageDrop zone={form} field="details" receive={sending ? null : attachments.attach} />
      {inline ? (
        <>
          {/* The details lie under the title, in its column, and More and
              the key beside the two: the title, then its details, then
              More, in the order the eye reads the title's column and what
              is beside it, and in Tab's. */}
          <div className="grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-2.5 gap-y-1 py-[11px] pr-2 pl-4">
            <Plus aria-hidden="true" size={16} className="shrink-0 text-muted" />
            {field}
            {detailsField}
            <div className="col-start-3 row-start-1 flex items-center gap-2">
              {phone ? null : (
                <span aria-hidden="true">
                  <Kbd>n</Kbd>
                </span>
              )}
              {more}
              {phone || expanded ? null : add}
            </div>
            {showDetails && (
              <div className="col-start-3 row-start-2 flex justify-end">{attachments.button}</div>
            )}
          </div>
          {chips}
          {messages}
          {panel}
        </>
      ) : (
        <>
          {field}
          {detailsField}
          {chips}
          {messages}
          {/* More and Add share a line while More is shut, and More's
              fields come between them, a line of their own, when it is
              open: the order the eye reads is the order Tab takes. */}
          <div className="flex flex-wrap items-center gap-x-2 gap-y-3">
            {more}
            {showDetails && attachments.button}
            {panel}
            {add}
          </div>
        </>
      )}
    </form>
  );
}

type MoreFieldsProps = {
  phone: boolean;
  choice: Choice;
  /** What each field shows, the title's values among them. */
  shown: MoreShown;
  /** The labels chosen are of a project the task no longer goes to: listed under their project's name. */
  elsewhere: boolean;
  /** The words' context, for the projects' names. */
  context: Context;
  errors: Errors;
  labelsError: string | undefined;
  cleared: string | null;
  dateRef: RefObject<HTMLInputElement | null>;
  timeRef: RefObject<HTMLInputElement | null>;
  onDate(date: string): void;
  onTime(time: string): void;
  /** A new project; note says which chosen labels were cleared, or is null. */
  onProject(id: string, note: string | null): void;
  /** A label of at (the project whose labels are listed) checked or not. */
  onLabel(id: string, on: boolean, at: string): void;
};

/**
 * A control showing a value the title sets: not More's to
 * change, its border dashed and its value in the text's own colour (a
 * disabled control's dimming would take that colour below the contrast a
 * value needs), the pointer an arrow.
 */
const fromTitleLook = "border-dashed cursor-default disabled:cursor-default disabled:opacity-100";

/** Each marker's words that set one of a row's fields, once, in the order given. */
const wordsOf = (...fields: Shown[]) => [...new Set(fields.flatMap((f) => f.fromTitle))];

/** The line under a row of More whose value the title sets, describing its controls. */
function FromTitle({ id, texts }: { id: string; texts: readonly string[] }) {
  return (
    <p id={id} className="text-meta text-muted [overflow-wrap:anywhere]">
      <Words said={fromTitleWords(texts)} />
    </p>
  );
}

/** The ids that describe a control: its error's, and the title's line when the title sets it. */
const describedBy = (...ids: (string | false | undefined)[]) =>
  ids.filter((id): id is string => typeof id === "string").join(" ") || undefined;

/**
 * The expander's controls, each native and labelled:
 * the due date and time, the project, and the chosen project's labels.
 * Labels belong to one project, so choosing another project clears every
 * chosen label, and says which.
 *
 * They show the values in effect: More's own, else the
 * title's, else the screen's. A value the title sets is not More's to
 * change: the date and the time are read-only, the project's select and
 * a typed label's checkbox disabled, each drawn as not More's own
 * (fromTitleLook) and described by its row's line, "From the title:
 * “due tom 2pm”". The labels listed are those of the project the labels
 * chosen were chosen in, while any are, else the project shown; when that
 * is not the project the task goes to (elsewhere), a line over them names
 * it.
 *
 * They are laid out as the task panel's fields are: a row a field, its
 * quiet label first, "Due", "Project" and "Labels", and every control of one height (32 px; a phone's 44) and in
 * the panel's control look (controlClass), as wide as its value. The date
 * and the time share the row "Due", each named by a hidden label ("Due
 * date", "Due time"), as the panel's Due editor names them. On desktop
 * the labels are a column beside the controls; on a phone each row is a
 * line of the sheet, ruled, as the task's sheet draws its fields.
 *
 * A new project or label: the Project select's last option, "New
 * project…", opens a field for the new project's name under
 * the select, when chosen by the pointer, from the open list or a phone's
 * picker, or by Enter once the arrows reach it (the arrows alone, and
 * leaving it, choose nothing); "New label…", under the labels, opens one
 * for a label of the chosen project. One form is open at a time. A project
 * made (makeProject) is chosen, as a choice of it would be; a label made
 * (makeLabel) is checked. Each create is sent once, and neither form adds
 * the task: Enter in it adds the project or the label.
 */
function MoreFields({
  phone,
  choice,
  shown,
  elsewhere,
  context,
  errors,
  labelsError,
  cleared,
  dateRef,
  timeRef,
  onDate,
  onTime,
  onProject,
  onLabel,
}: MoreFieldsProps) {
  const qc = useQueryClient();
  const projects = useProjects();
  const labels = useLabels(shown.labelsOf);
  // The one form open, if any: the new project's or the new label's.
  const [creating, setCreating] = useState<"project" | "label" | null>(null);
  // The select shows "New project…", reached by the arrows, not yet chosen.
  const [onNew, setOnNew] = useState(false);
  // What the new label's form said as it closed, in the labels' status.
  const [labelNote, setLabelNote] = useState<string | null>(null);
  const keyed = useRef(false);
  const select = useRef<HTMLSelectElement>(null);
  // What is chosen when a create is answered, which may be after a change.
  const latest = useRef({ choice, shown });
  useLayoutEffect(() => {
    latest.current = { choice, shown };
  });
  // The project's form closed: focus back on the select, unless the person
  // put it somewhere meanwhile (the other form, a control). In the commit
  // itself, as NewLabelEntry does: the phone's sheet traps focus, and takes
  // focus that falls to the page to its container.
  const wasCreating = useRef(creating);
  useLayoutEffect(() => {
    if (wasCreating.current === "project" && creating === null) {
      const active = document.activeElement;
      if (active === null || active === document.body) select.current?.focus();
    }
    wasCreating.current = creating;
  }, [creating]);
  const ids = {
    due: useId(),
    date: useId(),
    dateError: useId(),
    dueFromTitle: useId(),
    time: useId(),
    timeError: useId(),
    project: useId(),
    projectError: useId(),
    projectFromTitle: useId(),
    labels: useId(),
    labelsFromTitle: useId(),
    labelsError: useId(),
  };
  // The panel's control, one height for every control here. On desktop the
  // date and the project, one above the other, are at least 144 px wide,
  // so that their boxes end together; a date or time not given shows its
  // empty fields muted, as a placeholder is.
  const control = cn(controlClass, "py-0", phone ? "min-h-11" : "min-h-8");
  // A line of the labels, as tall as a control, so its words sit level with the row's label.
  const line = phone ? "min-h-11" : "min-h-8";
  const projectId = shown.project.value;
  const missing = projects.data && !projects.data.some((p) => p.id === projectId);
  const dateFromTitle = shown.dueDate.fromTitle.length > 0;
  const timeFromTitle = shown.dueTime.fromTitle.length > 0;
  const projectFromTitle = shown.project.fromTitle.length > 0;
  const dueWords = wordsOf(shown.dueDate, shown.dueTime);

  async function addProject(name: string): Promise<Problem | null> {
    const made = await makeProject(qc, name);
    if (!made.ok) return { message: made.message };
    chooseProject(made.project.id);
    setCreating(null);
    return null;
  }

  /** "New label…": a label of name made in the chosen project, and checked. */
  async function addLabel(name: string): Promise<Answer> {
    // A label can be made, but not added with a task that has 50, the
    // title's counted: make none.
    if (latest.current.shown.checked.size >= MAX_LABELS) {
      return { kind: "problem", message: LABELS_MAX };
    }
    const at = latest.current.shown.labelsOf;
    const atName = qc.getQueryData<Project[]>(keys.projects)?.find((p) => p.id === at)?.name;
    const made = await makeLabel(qc, { id: at, name: atName ?? null }, name);
    if (!made.ok) {
      const { existing } = made;
      return {
        kind: "problem",
        message: made.message,
        use: existing && { name: existing.name, onUse: async () => takeLabel(existing) },
      };
    }
    // Another project was chosen meanwhile: the label is the other's.
    if (latest.current.shown.labelsOf !== at) {
      return done(`Created “${made.label.name}” in the project chosen before.`);
    }
    onLabel(made.label.id, true, at);
    return done(`Created “${made.label.name}” and chose it for this task.`);
  }

  /** A label the project has already, offered for a name typed again: checked. */
  function takeLabel(l: Label): Answer {
    const { labelsOf: at, checked } = latest.current.shown;
    if (l.project_id !== at) return done(`“${l.name}” is a label of the project chosen before.`);
    if (!checked.has(l.id)) {
      if (checked.size >= MAX_LABELS) return { kind: "problem", message: LABELS_MAX };
      onLabel(l.id, true, at);
    }
    return done(`Chose “${l.name}” for this task.`);
  }

  function chooseProject(id: string) {
    // As chosen now: a project made is chosen once its create is answered.
    const {
      choice: now,
      shown: { labelsOf: from },
    } = latest.current;
    const was = qc.getQueryData<Project[]>(keys.projects)?.find((p) => p.id === from)?.name;
    const names = (qc.getQueryData<Label[]>(keys.labels(from)) ?? [])
      .filter((l) => now.labelIds.includes(l.id))
      .map((l) => l.name);
    let note: string | null = null;
    if (now.labelIds.length > 0) {
      note =
        was && names.length === now.labelIds.length
          ? `Cleared the labels of ${was}: ${names.join(", ")}.`
          : `Cleared ${now.labelIds.length === 1 ? "1 label" : `${now.labelIds.length} labels`} of the other project.`;
    }
    setLabelNote(null);
    onProject(id, note);
  }

  return (
    <div
      className={cn(
        "min-w-0 flex-1",
        phone ? "flex flex-col" : "grid grid-cols-[64px_minmax(0,1fr)] items-start gap-x-3 gap-y-2",
      )}
    >
      <Row phone={phone} label={<span id={ids.due}>Due</span>}>
        <div role="group" aria-labelledby={ids.due} className="flex flex-wrap items-center gap-2">
          <label htmlFor={ids.date} className="sr-only">
            Due date
          </label>
          <input
            id={ids.date}
            ref={dateRef}
            type="date"
            min={FIRST_DATE}
            max={LAST_DATE}
            value={shown.dueDate.value}
            readOnly={dateFromTitle}
            aria-readonly={dateFromTitle || undefined}
            onChange={(e) => {
              if (!dateFromTitle) onDate(e.target.value);
            }}
            aria-invalid={errors.due_date ? true : undefined}
            aria-describedby={describedBy(
              errors.due_date && ids.dateError,
              dateFromTitle && ids.dueFromTitle,
            )}
            className={cn(
              control,
              !phone && "min-w-36",
              dateFromTitle ? fromTitleLook : shown.dueDate.value === "" && "text-muted",
            )}
          />
          <label htmlFor={ids.time} className="sr-only">
            Due time
          </label>
          <input
            id={ids.time}
            ref={timeRef}
            type="time"
            value={shown.dueTime.value}
            readOnly={timeFromTitle}
            aria-readonly={timeFromTitle || undefined}
            onChange={(e) => {
              if (!timeFromTitle) onTime(e.target.value);
            }}
            aria-invalid={errors.due_time ? true : undefined}
            aria-describedby={describedBy(
              errors.due_time && ids.timeError,
              timeFromTitle && ids.dueFromTitle,
            )}
            className={cn(
              control,
              timeFromTitle ? fromTitleLook : shown.dueTime.value === "" && "text-muted",
            )}
          />
        </div>
        {errors.due_date ? <Message id={ids.dateError}>{errors.due_date}</Message> : null}
        {errors.due_time ? <Message id={ids.timeError}>{errors.due_time}</Message> : null}
        {dueWords.length > 0 ? <FromTitle id={ids.dueFromTitle} texts={dueWords} /> : null}
      </Row>
      <Row phone={phone} label={<label htmlFor={ids.project}>Project</label>}>
        <Select
          ref={select}
          id={ids.project}
          value={onNew ? NEW_PROJECT : projectId}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              // Enter on "New project…" shown by the arrows chooses it.
              if (onNew) {
                e.preventDefault();
                setOnNew(false);
                setCreating("project");
              }
              return;
            }
            // A change in this key's turn is the arrows' (Chrome on Windows
            // and Linux changes a closed select on them): cleared once the
            // key's default action is done.
            keyed.current = true;
            setTimeout(() => {
              keyed.current = false;
            }, 0);
          }}
          onChange={(e) => {
            const next = e.target.value;
            if (next === NEW_PROJECT) {
              // The arrows pass over it; a choice of it opens the form.
              if (keyed.current) setOnNew(true);
              else setCreating("project");
              return;
            }
            setOnNew(false);
            if (next !== projectId) chooseProject(next);
          }}
          // Left showing "New project…": nothing chosen, the project kept.
          onBlur={() => setOnNew(false)}
          disabled={projectFromTitle}
          aria-invalid={errors.project_id ? true : undefined}
          aria-describedby={describedBy(
            errors.project_id && ids.projectError,
            projectFromTitle && ids.projectFromTitle,
          )}
          className={cn(control, !phone && "min-w-36", projectFromTitle && fromTitleLook)}
        >
          {projects.data ? (
            <>
              {missing ? <option value={projectId}>A project no longer available</option> : null}
              {projects.data.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
              <option value={NEW_PROJECT}>New project…</option>
            </>
          ) : (
            <option value={projectId}>
              {projects.isError ? "Projects couldn't be loaded" : "Loading projects…"}
            </option>
          )}
        </Select>
        {errors.project_id ? <Message id={ids.projectError}>{errors.project_id}</Message> : null}
        {projectFromTitle ? (
          <FromTitle id={ids.projectFromTitle} texts={shown.project.fromTitle} />
        ) : null}
        {creating === "project" ? (
          <div className={cn("mt-1 w-full", !phone && "max-w-[360px]")}>
            <NameForm
              what="project"
              layout={phone ? "phone" : "desktop"}
              onSubmit={addProject}
              onCancel={() => setCreating(null)}
            />
          </div>
        ) : null}
      </Row>
      <Row phone={phone} label={<span id={ids.labels}>Labels</span>}>
        <div
          role="group"
          aria-labelledby={ids.labels}
          aria-describedby={labelsError ? ids.labelsError : undefined}
          className="flex w-full min-w-0 flex-col"
        >
          {elsewhere ? (
            // Not the project the task goes to: whose they are.
            <p className="text-meta text-muted [overflow-wrap:anywhere]">
              <Words said={labelsOfWords(shown.labelsOf, context)} />
            </p>
          ) : null}
          {/* The labels, then "New label…" after them on the same line,
              or after the words saying there are none: one line for an
              empty project, not two. Its form, open, takes a line. */}
          <div className={cn("flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1", line)}>
            {labels.data ? (
              labels.data.length === 0 ? (
                <p className="text-muted">This project has no labels.</p>
              ) : (
                // Each label's hover reaches past its box, which stays level
                // with the controls above.
                <ul className="-ml-1.5 flex min-w-0 flex-wrap">
                  {labels.data.map((l) => {
                    // The title's: checked, and × on its chip takes it back.
                    const typed = shown.typedLabels.has(l.id);
                    return (
                      <li key={l.id} className="min-w-0">
                        <label
                          className={cn(
                            "inline-flex max-w-full items-center gap-1.5 rounded-md px-1.5",
                            typed ? "cursor-default" : "cursor-pointer hover:bg-chip",
                            line,
                          )}
                        >
                          <input
                            type="checkbox"
                            checked={shown.checked.has(l.id)}
                            disabled={typed}
                            onChange={(e) => {
                              if (typed) return;
                              setLabelNote(null);
                              onLabel(l.id, e.target.checked, shown.labelsOf);
                            }}
                            aria-describedby={typed ? ids.labelsFromTitle : undefined}
                            className={cn(
                              "shrink-0 accent-fg disabled:opacity-100",
                              phone ? "size-5" : "size-4",
                            )}
                          />
                          <span className="truncate">{l.name}</span>
                        </label>
                      </li>
                    );
                  })}
                </ul>
              )
            ) : (
              <p className="text-muted">
                {labels.isError ? "Labels couldn't be loaded." : "Loading labels…"}
              </p>
            )}
            {labels.data ? (
              <NewLabelEntry
                layout={phone ? "phone" : "desktop"}
                open={creating === "label"}
                onOpenChange={(open) => setCreating(open ? "label" : null)}
                onAdd={addLabel}
                onNote={setLabelNote}
                className={cn(creating === "label" && "mt-1 basis-full", !phone && "max-w-[360px]")}
              />
            ) : null}
          </div>
          {shown.labelsFromTitle.length > 0 ? (
            <FromTitle id={ids.labelsFromTitle} texts={shown.labelsFromTitle} />
          ) : null}
          {/* Always there, so that what it comes to say is announced. */}
          <p role="status" className="text-meta text-muted [overflow-wrap:anywhere] not-empty:mt-1">
            {cleared ?? labelNote}
          </p>
          {labelsError ? (
            <div className="mt-1">
              <Message id={ids.labelsError}>{labelsError}</Message>
            </div>
          ) : null}
        </div>
      </Row>
    </div>
  );
}

/** A new label's form closing, saying text: politely. */
const done = (text: string): Answer => ({ kind: "done", note: { text } });

/**
 * One field of the expander. On desktop, its label in the grid's first
 * column, level with the row's first line of controls. On a phone, a line
 * of the sheet: the label at its left, the controls after it, a rule under
 * it, as the task's sheet draws a field (FieldRow's phone layout). The
 * label is 64 px wide on either, which leaves a 390 px phone room for the
 * date and the time on one line at a touch screen's 16 px type.
 */
function Row({
  phone,
  label,
  children,
}: {
  phone: boolean;
  label: ReactNode;
  children: ReactNode;
}) {
  const controls = <div className="flex min-w-0 flex-1 flex-col items-start gap-1">{children}</div>;
  if (phone) {
    return (
      <div className="flex items-start gap-3 border-b border-line py-1.5">
        <div className="flex min-h-11 w-16 shrink-0 items-center text-muted">{label}</div>
        {controls}
      </div>
    );
  }
  return (
    <>
      <div className="flex min-h-8 items-center text-muted">{label}</div>
      {controls}
    </>
  );
}
