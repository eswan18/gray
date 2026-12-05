import { codePointEnd, lineAndColumn, utf16Index } from "@/lib/positions";

describe("utf16Index", () => {
  it("counts the server's position in characters, so an astral character before it is one", () => {
    const text = "ab😀cd"; // a b 😀(two UTF-16 units) c d
    expect(utf16Index(text, 1)).toBe(0);
    expect(utf16Index(text, 3)).toBe(2); // the emoji
    expect(utf16Index(text, 4)).toBe(4); // c, after both of the emoji's units
    expect(utf16Index(text, 5)).toBe(5);
    expect(utf16Index(text, 6)).toBe(6); // one past the last: the end
    expect(utf16Index(text, 99)).toBe(6);
  });

  it("counts a combining mark as a character of its own, as Postgres does", () => {
    const e = "é"; // é as e and a combining acute accent
    expect(utf16Index(e, 1)).toBe(0);
    expect(utf16Index(e, 2)).toBe(1);
    expect(utf16Index(e + "x", 3)).toBe(2);
  });

  it("counts several astral characters and line breaks", () => {
    const text = "😀😀\n😀x";
    expect(utf16Index(text, 3)).toBe(4); // the line break
    expect(utf16Index(text, 4)).toBe(5);
    expect(utf16Index(text, 5)).toBe(7); // x
  });

  it("gives the start for a position before the first character", () => {
    expect(utf16Index("abc", 0)).toBe(0);
    expect(utf16Index("abc", -3)).toBe(0);
  });
});

describe("codePointEnd", () => {
  it("is just past the character that starts at index, both units of an astral one", () => {
    expect(codePointEnd("ab😀cd", 0)).toBe(1);
    expect(codePointEnd("ab😀cd", 2)).toBe(4);
    expect(codePointEnd("ab😀cd", 6)).toBe(6);
  });
});

describe("lineAndColumn", () => {
  it("is the 0-based line and column, in characters, of the position", () => {
    expect(lineAndColumn("a\nbc", 4)).toEqual({ line: 1, column: 1 });
    expect(lineAndColumn("a\nbc", 1)).toEqual({ line: 0, column: 0 });
    expect(lineAndColumn("a\nbc", 2)).toEqual({ line: 0, column: 1 }); // the line break ends line 0
    expect(lineAndColumn("a\nbc", 3)).toEqual({ line: 1, column: 0 });
    expect(lineAndColumn("😀😀\n😀x", 5)).toEqual({ line: 1, column: 1 });
    expect(lineAndColumn("ab", 9)).toEqual({ line: 0, column: 2 }); // past the end: the end
  });
});
