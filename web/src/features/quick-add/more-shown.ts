import type { Result, WhenPart } from "@/lib/typed/typed";

/**
 * What quick add's "More" has chosen itself (typed entry design 8.4): the
 * given values. A null due date is the screen's default (today on Today's
 * screen, none elsewhere), and "" none, chosen by clearing it; a null
 * project is the default. The labels chosen are those of labelsAt, the
 * project whose labels More listed when the first was chosen; null while
 * none is.
 */
export type Choice = {
  dueDate: string | null;
  dueTime: string;
  projectId: string | null;
  labelIds: readonly string[];
  labelsAt: string | null;
};

export const NO_CHOICE: Choice = {
  dueDate: null,
  dueTime: "",
  projectId: null,
  labelIds: [],
  labelsAt: null,
};

/**
 * A field as More shows it: its value ("YYYY-MM-DD", "HH:MM", a project's
 * id; "" for none), and, when the title sets it, the words of the markers
 * that do, as typed: the control is then read-only (design 8.4). Empty
 * when More, the screen or nothing sets it.
 */
export type Shown = { value: string; fromTitle: readonly string[] };

/** What More shows: the values in effect, wherever they came from (design 8.4). */
export type MoreShown = {
  dueDate: Shown;
  dueTime: Shown;
  project: Shown;
  /**
   * The project whose labels are listed: the one the labels chosen under
   * More were chosen in, while any are, else the project shown.
   */
  labelsOf: string;
  /** The labels the title sets that are listed (labelsOf is the project in effect), by id: checked and disabled. */
  typedLabels: ReadonlySet<string>;
  /** The words of the label markers that set them, as typed, each once, in text order. */
  labelsFromTitle: readonly string[];
  /** The labels checked: the title's that are listed, and those chosen under More. */
  checked: ReadonlySet<string>;
};

const none: Shown = { value: "", fromTitle: [] };
const own = (value: string): Shown => ({ value, fromTitle: [] });
const unique = (texts: readonly string[]) => [...new Set(texts)];

/**
 * What More shows for a parse (typed entry design 8.4), the first that
 * applies for each field: More's own value, editable; the value the title
 * sets, read-only (fromTitle); a date the title implies, editable, since a
 * date chosen there replaces it; the screen's default (defaultDue: Today's
 * date, or null); none.
 *
 * On a line the parse refused, which sends nothing and has no field values
 * (design 5.15), only what was read: a field one marker sets shows that
 * marker's value; a field two markers set (a duplicate) shows nothing,
 * naming both; an implied date, not worked out, nothing. A project not
 * chosen under More is the one in effect (result.project, the first the
 * title names), refused or not.
 *
 * When the line can be sent, the values shown are those of the request
 * (quick-add.tsx's submit): the due date result.due_date, else the
 * screen's unless cleared; the time result.due_time; the project
 * result.project; the labels checked the title's and More's.
 */
export function moreShown(result: Result, choice: Choice, defaultDue: string | null): MoreShown {
  const refused = result.refusal !== null;
  const whens = result.parts.filter((p): p is WhenPart => p.kind === "due" || p.kind === "date");
  const repeats = result.parts.some((p) => p.kind === "repeat");
  const projectTexts = result.parts.filter((p) => p.kind === "project").map((p) => p.text);
  const screenDate = own(choice.dueDate === null ? (defaultDue ?? "") : "");

  let dueDate: Shown;
  let dueTime: Shown;
  if (!refused) {
    // At most one marker of a kind: the parse refuses a duplicate.
    const when = whens.length > 0 ? whens[0] : null;
    if (choice.dueDate !== null && choice.dueDate !== "") dueDate = own(choice.dueDate);
    else if (when !== null && when.date !== null && result.due_date !== null) {
      dueDate = { value: result.due_date, fromTitle: [when.text] };
    } else if (result.due_date !== null) dueDate = own(result.due_date);
    else dueDate = screenDate;

    if (choice.dueTime !== "") dueTime = own(choice.dueTime);
    else if (when !== null && when.time !== null && result.due_time !== null) {
      dueTime = { value: result.due_time, fromTitle: [when.text] };
    } else dueTime = none;
  } else {
    const twice = whens.length >= 2 ? { value: "", fromTitle: whens.map((w) => w.text) } : null;
    const one = whens.length === 1 ? whens[0] : null;
    if (choice.dueDate !== null && choice.dueDate !== "") dueDate = own(choice.dueDate);
    else if (twice !== null) dueDate = twice;
    else if (one !== null && one.date !== null)
      dueDate = { value: one.date, fromTitle: [one.text] };
    // A date the title implies (a time alone's, a repeat's) is not worked out.
    else if (one !== null || repeats) dueDate = none;
    else dueDate = screenDate;

    if (choice.dueTime !== "") dueTime = own(choice.dueTime);
    else if (twice !== null) dueTime = twice;
    else if (one !== null && one.time !== null)
      dueTime = { value: one.time, fromTitle: [one.text] };
    else dueTime = none;
  }

  // More's own project, even when the title names another (a conflict the
  // parse refuses, whose project in effect is the title's).
  let project: Shown;
  if (choice.projectId !== null) project = own(choice.projectId);
  else if (projectTexts.length > 0) project = { value: result.project, fromTitle: projectTexts };
  else project = own(result.project);

  const labelsOf =
    choice.labelIds.length > 0 && choice.labelsAt !== null ? choice.labelsAt : project.value;
  // The title's labels are the project in effect's: listed only when it is.
  const typed = result.parts.filter((p) => p.kind === "label" && labelsOf === result.project);
  const typedLabels = new Set(typed.map((p) => (p.kind === "label" ? p.id : "")));
  return {
    dueDate,
    dueTime,
    project,
    labelsOf,
    typedLabels,
    labelsFromTitle: unique(typed.map((p) => p.text)),
    checked: new Set([...typedLabels, ...choice.labelIds]),
  };
}

/**
 * Whether the labels chosen under More are of a project the task no longer
 * goes to (design 8.4, 8.5): the line is refused until they are cleared.
 */
export function chosenElsewhere(
  chosen: Pick<Choice, "labelIds" | "labelsAt">,
  result: Result,
): boolean {
  return (
    chosen.labelIds.length > 0 && chosen.labelsAt !== null && chosen.labelsAt !== result.project
  );
}
