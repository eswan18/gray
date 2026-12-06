import {
  caretOf,
  codePointsBefore,
  isTyping,
  typedAt,
  waitsAt,
} from "@/features/quick-add/word-in-progress";
import { resolve, scan, type Note } from "@/lib/typed/typed";

/**
 * The word being typed in quick add's field (typed entry design 8.7):
 * which changes are typing, the caret in code points as the parser's spans
 * are, and which notes wait for it.
 */

const projects = [{ id: "home", name: "Home" }];

/** The notes of line, its projects known: none called anything but Home, and no labels. */
function notesOf(line: string): Note[] {
  return resolve(scan(line, []), {
    today: "2026-12-04",
    now: 600,
    defaultProject: "home",
    projects,
    labels: [],
    given: {},
  }).notes;
}

/** Whether a note of line waits with the caret after its code point at (all of it when left out). */
const waiting = (line: string, at = Array.from(line).length) =>
  notesOf(line).map((n) => waitsAt(n, at));

describe("isTyping", () => {
  it("takes a key's character, an input method's composition and a key's deletion for typing", () => {
    for (const kind of [
      "insertText",
      "insertCompositionText",
      "deleteContentBackward",
      "deleteContentForward",
      "deleteWordBackward",
      "deleteSoftLineBackward",
    ]) {
      expect(isTyping(kind), kind).toBe(true);
    }
  });

  it("takes nothing else for typing: a paste, a drop, a cut, an undo, a suggestion, the page's own change", () => {
    for (const kind of [
      "insertFromPaste",
      "insertFromDrop",
      "insertFromYank",
      "insertReplacementText",
      "deleteByCut",
      "deleteByDrag",
      "historyUndo",
      "historyRedo",
      "",
    ]) {
      expect(isTyping(kind), kind).toBe(false);
    }
  });
});

describe("the caret, in code points", () => {
  it("counts code points before a UTF-16 offset, as Array.from does", () => {
    const text = "a\u{1F3E0}b /H\u{1F3E0}me";
    for (let at = 0; at <= text.length; at++) {
      expect(codePointsBefore(text, at), `at ${at}`).toBe(Array.from(text.slice(0, at)).length);
    }
    // Lone halves count one each, as the parser's split does.
    for (const odd of ["\uDC00x", "\uD800𐀀", "𐀀\uDC00", "x\uD800"]) {
      for (let at = 0; at <= odd.length; at++) {
        expect(codePointsBefore(odd, at)).toBe(Array.from(odd.slice(0, at)).length);
      }
    }
    expect(codePointsBefore("abc", 10)).toBe(3);
  });

  it("reads a field's caret in code points, and none while a range is selected", () => {
    const field = document.createElement("input");
    document.body.append(field);
    field.value = "\u{1F3E0} /Hoem";
    field.setSelectionRange(8, 8);
    expect(caretOf(field)).toBe(7);
    field.setSelectionRange(3, 8);
    expect(caretOf(field)).toBeNull();
    field.remove();
  });

  it("takes a change for typing only when it is the person's, in the field they are in", () => {
    const field = document.createElement("input");
    document.body.append(field);
    field.value = "Fix /Hoem";
    field.focus();
    field.setSelectionRange(5, 5);
    expect(typedAt(field, new InputEvent("input", { inputType: "insertText" }))).toBe(5);
    expect(typedAt(field, new InputEvent("input", { inputType: "insertFromPaste" }))).toBeNull();
    // The page's own change, as a test's or a fill's, carries no input type.
    expect(typedAt(field, new Event("input"))).toBeNull();
    field.blur();
    expect(typedAt(field, new InputEvent("input", { inputType: "insertText" }))).toBeNull();
    field.remove();
  });
});

describe("which notes wait", () => {
  it("holds a name's note while the caret is in its word, after its first code point and up to its end", () => {
    const line = "Fix /Hoem now";
    expect(notesOf(line).map((n) => [n.start, n.end])).toEqual([[4, 9]]);
    const at = (caret: number) => waiting(line, caret)[0];
    expect([0, 3, 4].map(at)).toEqual([false, false, false]);
    expect([5, 6, 9].map(at)).toEqual([true, true, true]);
    expect([10, 13].map(at)).toEqual([false, false]);
  });

  it("holds every kind of note alike: a date's, a time's and a repeat's phrase are its words", () => {
    expect(waiting("Party due feb 30")).toEqual([true]);
    expect(waiting("Party due feb 30 ")).toEqual([false]);
    expect(waiting("Call due 25:00")).toEqual([true]);
    expect(waiting("Water every 0 days")).toEqual([true]);
    // In the phrase's first word too: editing it is typing the phrase.
    expect(waiting("Water every 0 days", "Water ev".length)).toEqual([true]);
    expect(waiting("Water every 0 days", "Water".length)).toEqual([false]);
  });

  it("holds a name whose quote is still open, which may yet hold a space, wherever the caret is after it", () => {
    expect(waiting('Plan /"Side')).toEqual([true]);
    expect(waiting('Plan /"Side Pro')).toEqual([true]);
    expect(waiting('Plan /"Side Pro"')).toEqual([true]);
    // Closed: the note is the whole quoted word's, and waits as any word's.
    expect(notesOf('Plan /"Side Pro" x')[0].text).toBe('/"Side Pro"');
    expect(waiting('Plan /"Side Pro" x')).toEqual([false]);
    // Before it, nothing waits; a label's quote likewise.
    expect(waiting('Plan /"Side Pro', 2)).toEqual([false]);
    expect(waiting("Buy +“health food")).toEqual([true]);
  });

  it("holds a name's note only while its own word is typed, not another's", () => {
    // Two unknown names: only the one the caret is in waits.
    expect(waiting("Fix /Hoem /Wrok")).toEqual([false, true]);
    expect(waiting("Fix /Hoem /Wrok", 6)).toEqual([true, false]);
  });
});
