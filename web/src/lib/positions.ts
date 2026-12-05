/**
 * Positions in a filter, as the server gives them and as the browser's
 * strings count them. The server's position is 1-based and counts
 * characters, that is code points (api/internal/filter/filter.go, Error);
 * a JavaScript string's index counts UTF-16 units, two for a character
 * outside the Basic Multilingual Plane, such as most emoji. A combining
 * mark is a character of its own in both.
 */

/** The UTF-16 index in text of the server's 1-based position, which counts characters (code points). A position past the end gives text.length; one before the first, 0. */
export function utf16Index(text: string, position: number): number {
  if (position < 1) return 0;
  let index = 0;
  let chars = 0;
  for (const ch of text) {
    if (chars === position - 1) return index;
    index += ch.length;
    chars++;
  }
  return index;
}

/** The UTF-16 index just past the character that starts at index: both units of an astral one, so a selection never splits it. */
export function codePointEnd(text: string, index: number): number {
  if (index >= text.length) return text.length;
  const cp = text.codePointAt(index) ?? 0;
  return index + (cp > 0xffff ? 2 : 1);
}

/** The 0-based line and column, in characters, of the same position: where the caret line goes. A position on a line break is the end of its line. */
export function lineAndColumn(text: string, position: number): { line: number; column: number } {
  let line = 0;
  let column = 0;
  let chars = 0;
  for (const ch of text) {
    if (chars === position - 1) break;
    chars++;
    if (ch === "\n") {
      line++;
      column = 0;
    } else {
      column++;
    }
  }
  return { line, column };
}
