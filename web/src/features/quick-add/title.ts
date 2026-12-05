/**
 * A new task's title, by the server's rules (api/internal/rules,
 * ValidateTaskFields; api/CLAUDE.md "Field limits"): 1 to 500 characters once
 * the white space around it is trimmed, and no NUL. The server trims with
 * Go's strings.TrimSpace and counts runes, so this trims the same white
 * space (Unicode's White_Space, which is not quite JavaScript's: NEL is in
 * it, the byte order mark is not) and counts code points, not UTF-16 units.
 */

export const MAX_TITLE = 500;
export const TOO_LONG = `A title is at most ${MAX_TITLE} characters.`;
export const WITH_NUL = "A title can't contain the NUL character.";

// Go's unicode.IsSpace: Unicode's White_Space property.
const SPACE =
  "\\t\\n\\v\\f\\r \\u0085\\u00a0\\u1680\\u2000-\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000";
const AROUND = new RegExp(`^[${SPACE}]+|[${SPACE}]+$`, "g");
const RUNS = new RegExp(`[${SPACE}]+`, "g");

/** The title as the server stores it: without the white space around it. */
export function normalizeTitle(raw: string): string {
  return raw.replace(AROUND, "");
}

/** How many characters the server counts in title: code points. */
export function titleLength(title: string): number {
  return Array.from(title).length;
}

/**
 * What is wrong with raw as a title, in words fit to show beside the
 * field, or null. A blank title is not wrong, only not sent.
 */
export function titleProblem(raw: string): string | null {
  const title = normalizeTitle(raw);
  if (titleLength(title) > MAX_TITLE) return TOO_LONG;
  if (title.includes("\u0000")) return WITH_NUL;
  return null;
}

/** text on one line: each run of white space, line breaks included, one space. */
export function collapseWhiteSpace(text: string): string {
  return text.replace(RUNS, " ");
}
