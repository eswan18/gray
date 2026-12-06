import type { Note } from "@/lib/typed/typed";

/**
 * The word the person is typing in quick add's field, for which its notes
 * wait (typed entry design 8.7). The caret is read in code points, as the
 * parser's spans are, never in UTF-16 units.
 */

/**
 * The input types of a person typing at the caret: a character, an input
 * method's composition, and each deletion by a key. Anything else that
 * changes the text (a paste, a drop, a cut, an undo or a redo, a spelling
 * suggestion taken, or the page itself, whose events have no inputType)
 * leaves no word being typed.
 */
export function isTyping(inputType: string): boolean {
  if (inputType === "insertText" || inputType === "insertCompositionText") return true;
  return (
    inputType.startsWith("delete") && inputType !== "deleteByCut" && inputType !== "deleteByDrag"
  );
}

const isHigh = (unit: number) => unit >= 0xd800 && unit <= 0xdbff;
const isLow = (unit: number) => unit >= 0xdc00 && unit <= 0xdfff;

/**
 * How many code points of text come before its UTF-16 offset at, as
 * Array.from counts them: a surrogate pair is one, and a pair the offset
 * cuts in two counts its first half as one.
 */
export function codePointsBefore(text: string, at: number): number {
  let n = 0;
  const end = Math.min(at, text.length);
  for (let i = 0; i < end; i++) {
    if (!(isLow(text.charCodeAt(i)) && i > 0 && isHigh(text.charCodeAt(i - 1)))) n++;
  }
  return n;
}

/** The field's caret, in code points, or null while a range of it is selected. */
export function caretOf(field: HTMLInputElement): number | null {
  const { selectionStart: start, selectionEnd: end } = field;
  return start === null || start !== end ? null : codePointsBefore(field.value, start);
}

/**
 * Where the person typed, when event is their typing in the field they are
 * in: the caret after it, in code points. Null for any other change.
 */
export function typedAt(field: HTMLInputElement, event: Event): number | null {
  const kind = "inputType" in event && typeof event.inputType === "string" ? event.inputType : "";
  if (!isTyping(kind) || field.ownerDocument.activeElement !== field) return null;
  return caretOf(field);
}

/** The index of the word the caret is in (after its first code point, up to its end), or -1. */
export function wordAt(words: readonly { start: number; end: number }[], caret: number): number {
  return words.findIndex((w) => w.start < caret && caret <= w.end);
}

/** The quote characters that may open a name's quoted span (design 5.1). */
const QUOTES = new Set(['"', "“", "”", "'", "‘", "’"]);

/**
 * Whether note waits while the person types at caret: the caret is in its
 * words, after their first code point and up to their end; or it is after
 * a name word whose quote is still open (`/"Side Pro`), whose name may yet
 * hold spaces.
 */
export function waitsAt(note: Note, caret: number): boolean {
  if (caret <= note.start) return false;
  return caret <= note.end || opensQuote(note);
}

/** The notes about a name word (design 5.13): the others are about a date, a time or a repeat. */
const NAME_NOTES: ReadonlySet<Note["kind"]> = new Set([
  "unknown-project",
  "ambiguous-project",
  "unknown-label",
  "ambiguous-label",
  "not-looked-up",
]);

/**
 * A name word whose quote is open: its sigil, then a quote character and
 * no closing one (a closed one's name is the words between the quotes).
 */
function opensQuote(note: Note): boolean {
  return (
    NAME_NOTES.has(note.kind) &&
    note.text.length === note.name.length + 1 &&
    QUOTES.has(note.name.charAt(0))
  );
}
