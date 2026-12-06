import { collapseWhiteSpace, normalizeTitle, titleLength } from "@/features/quick-add/title";

/**
 * A project's, a label's or a saved filter's name, by the server's rules (api/internal/ops,
 * normalizeText with maxName, for CreateProject and CreateLabel): 1 to 100
 * characters once the white space around it is trimmed, and no NUL. The
 * server trims with Go's strings.TrimSpace and counts runes, so this trims
 * the same white space (title.ts) and counts code points. As the CLI's gray
 * project add and gray label add do (newName), each run of white space
 * inside becomes one space: a page shows such a run as one space anyway,
 * so two names that differ only there would look the same.
 *
 * Uniqueness is the server's: a label's name must not be another live
 * label's of its project, ignoring case, as typed entry compares names
 * (nameKey; migration 0014), which create.ts checks against the cached
 * labels first; projects may share a name.
 *
 * A label's name, but not a project's, must not be shaped like a relative
 * date shortcut's body, the 3d of +3d (isDateShortcutName), so that in
 * typed task entry a plus, digits and a unit is always a date. The rule is
 * the server's, and this is a copy of it, refused in its words: keep it
 * with api/internal/rules/labelname.go (IsDateShortcutName,
 * DateShortcutNameMessage), whose table of names this file's test repeats
 * (labelNameVerdicts, api/internal/dbtest/label_names_test.go); the
 * database's own guarantee is migration 0012's
 * labels_name_not_a_date_shortcut, and the CLI's copy is
 * api/internal/cli/dates' IsShortcutBody. The app checks it without
 * relying on the server, and the server's refusal of a name, in these words
 * or any other, is shown beside the field as it comes (create.ts).
 */

/**
 * What a name is of. A saved filter's name follows a project's rules
 * (ops.CreateFilter and UpdateFilter: normalizeText with maxName; the CLI's
 * gray filter add makes it one line too); it must be free among the
 * person's live filters, which features/manage/writes.ts checks.
 */
export type NameOf = "project" | "label" | "filter";

/** The most characters in a name (ops' maxName; the database's projects_name_length and labels_name_length). */
export const MAX_NAME = 100;

export const NAME_REQUIRED: Record<NameOf, string> = {
  label: "Give the label a name.",
  project: "Give the project a name.",
  filter: "Give the filter a name.",
};
export const NAME_TOO_LONG: Record<NameOf, string> = {
  label: `A label's name is at most ${MAX_NAME} characters.`,
  project: `A project's name is at most ${MAX_NAME} characters.`,
  filter: `A filter's name is at most ${MAX_NAME} characters.`,
};
export const NAME_NUL = "A name can't contain the NUL character.";
/** The server's words, exactly (rules.DateShortcutNameMessage). */
export const LABEL_DATE_SHORTCUT =
  "a label cannot be named like a date shortcut, such as 3d or 2w (digits and then d, w, m or y)";

/** The name as it is sent: trimmed, each run of white space inside one space. */
export function normalizeName(raw: string): string {
  return collapseWhiteSpace(normalizeTitle(raw));
}

/** How many characters the server counts in a name: code points. */
export const nameLength = titleLength;

/*
 * The migration's own regular expression. Every character it accepts is
 * named in a class of literal characters, and it has no flag: no i, so the
 * unit's two cases are both listed and no case folding (the Kelvin sign's
 * to k, say) applies; no m, so ^ and $ match only at the ends. A literal
 * matches only its own UTF-16 unit, so no digit of another script, nor
 * half of a surrogate pair, is taken for an ASCII digit or letter.
 */
const DATE_SHORTCUT = /^[0123456789]+[dDwWmMyY]$/;

/**
 * Whether name, as it is sent (normalizeName), is shaped like the body of
 * a relative date shortcut, the 3d of +3d: one or more ASCII digits, of
 * any number, and then exactly one of d, w, m or y, in either case, and
 * nothing else. A label may not be named so (rules.IsDateShortcutName).
 */
export function isDateShortcutName(name: string): boolean {
  return DATE_SHORTCUT.test(name);
}

/**
 * What is wrong with raw as the name of a new what, in words fit to show
 * beside the field, or null. Some names are wrong only when adding is set,
 * when Add is pressed, not while the name is typed: a blank one, and a
 * label's named like a date shortcut, which a longer name being typed
 * passes through (3d on the way to 3days). What more typing cannot mend,
 * a name too long or holding NUL, is said at once.
 */
export function nameProblem(
  raw: string,
  what: NameOf,
  { adding = false }: { adding?: boolean } = {},
): string | null {
  const name = normalizeName(raw);
  if (name === "") return adding ? NAME_REQUIRED[what] : null;
  if (nameLength(name) > MAX_NAME) return NAME_TOO_LONG[what];
  if (name.includes("\u0000")) return NAME_NUL;
  if (adding && what === "label" && isDateShortcutName(name)) return LABEL_DATE_SHORTCUT;
  return null;
}
