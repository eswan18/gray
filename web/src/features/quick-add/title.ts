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

/**
 * White space as Go's unicode.IsSpace gives it: Unicode's White_Space
 * property, these 25 code points exactly. JavaScript's \s and trim() differ
 * (they add U+FEFF and leave out U+0085), so neither is used. Typed entry
 * splits words on this set too (lib/typed, its design 5.1).
 */
export const WHITE_SPACE: ReadonlySet<number> = new Set([
  0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x20, 0x85, 0xa0, 0x1680, 0x2000, 0x2001, 0x2002, 0x2003, 0x2004,
  0x2005, 0x2006, 0x2007, 0x2008, 0x2009, 0x200a, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000,
]);

const SPACE = [...WHITE_SPACE].map((cp) => `\\u{${cp.toString(16)}}`).join("");
const AROUND = new RegExp(`^[${SPACE}]+|[${SPACE}]+$`, "gu");
const RUNS = new RegExp(`[${SPACE}]+`, "gu");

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
