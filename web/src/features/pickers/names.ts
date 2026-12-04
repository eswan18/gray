import { collapseWhiteSpace, normalizeTitle, titleLength } from "@/features/quick-add/title";

/**
 * A new project's or label's name, by the server's rules (api/internal/ops,
 * normalizeText with maxName, for CreateProject and CreateLabel): 1 to 100
 * characters once the white space around it is trimmed, and no NUL. The
 * server trims with Go's strings.TrimSpace and counts runes, so this trims
 * the same white space (title.ts) and counts code points. As the CLI's gray
 * project add and gray label add do (newName), each run of white space
 * inside becomes one space: a page shows such a run as one space anyway,
 * so two names that differ only there would look the same.
 *
 * Uniqueness is the server's: a label's name must not be another live
 * label's of its project (exactly, as the database compares it); projects
 * may share a name.
 */

export type NameOf = "project" | "label";

/** The most characters in a name (ops' maxName; the database's projects_name_length and labels_name_length). */
export const MAX_NAME = 100;

export const NAME_REQUIRED: Record<NameOf, string> = {
  label: "Give the label a name.",
  project: "Give the project a name.",
};
export const NAME_TOO_LONG: Record<NameOf, string> = {
  label: `A label's name is at most ${MAX_NAME} characters.`,
  project: `A project's name is at most ${MAX_NAME} characters.`,
};
export const NAME_NUL = "A name can't contain the NUL character.";

/** The name as it is sent: trimmed, each run of white space inside one space. */
export function normalizeName(raw: string): string {
  return collapseWhiteSpace(normalizeTitle(raw));
}

/** How many characters the server counts in a name: code points. */
export const nameLength = titleLength;

/**
 * What is wrong with raw as the name of a new what, in words fit to show
 * beside the field, or null. A blank name is wrong only when blank is set:
 * when Add is pressed, not while the field is empty.
 */
export function nameProblem(
  raw: string,
  what: NameOf,
  { blank = false }: { blank?: boolean } = {},
): string | null {
  const name = normalizeName(raw);
  if (name === "") return blank ? NAME_REQUIRED[what] : null;
  if (nameLength(name) > MAX_NAME) return NAME_TOO_LONG[what];
  if (name.includes("\u0000")) return NAME_NUL;
  return null;
}
