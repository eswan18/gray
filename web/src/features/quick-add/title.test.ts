import {
  collapseWhiteSpace,
  MAX_TITLE,
  normalizeTitle,
  titleLength,
  titleProblem,
  TOO_LONG,
  WHITE_SPACE,
  WITH_NUL,
} from "@/features/quick-add/title";

describe("WHITE_SPACE", () => {
  it("is Unicode's White_Space, Go's unicode.IsSpace: 25 code points, NEL in, the byte order mark and the zero-width space out", () => {
    expect(WHITE_SPACE.size).toBe(25);
    expect(WHITE_SPACE.has(0x85)).toBe(true);
    expect(WHITE_SPACE.has(0xfeff)).toBe(false);
    expect(WHITE_SPACE.has(0x200b)).toBe(false);
    expect(WHITE_SPACE.has(0x180e)).toBe(false);
    for (const cp of WHITE_SPACE) {
      const ws = String.fromCodePoint(cp);
      expect(normalizeTitle(`${ws}x${ws}y${ws}`), cp.toString(16)).toBe(`x${ws}y`);
      expect(collapseWhiteSpace(`x${ws}${ws}y`), cp.toString(16)).toBe("x y");
    }
  });
});

describe("normalizeTitle", () => {
  it("trims the white space Go's strings.TrimSpace trims, as the server does", () => {
    expect(normalizeTitle("  Buy milk \t\n")).toBe("Buy milk");
    // NEL and the ideographic space are white space to Go; so is NBSP.
    expect(normalizeTitle("\u0085　 Buy milk ")).toBe("Buy milk");
    // A byte order mark is not, though JavaScript's trim takes it.
    expect(normalizeTitle("﻿Buy milk")).toBe("﻿Buy milk");
  });

  it("keeps white space inside the title", () => {
    expect(normalizeTitle(" Buy  milk ")).toBe("Buy  milk");
  });
});

describe("titleLength", () => {
  it("counts characters, as the server's runes, not UTF-16 units", () => {
    expect(titleLength("abc")).toBe(3);
    expect(titleLength("🥛🥛")).toBe(2);
  });
});

describe("titleProblem", () => {
  it("allows 1 to 500 characters after trimming", () => {
    expect(MAX_TITLE).toBe(500);
    expect(titleProblem("a")).toBeNull();
    expect(titleProblem("a".repeat(500))).toBeNull();
    expect(titleProblem(`  ${"a".repeat(500)}  `)).toBeNull();
    expect(titleProblem("🥛".repeat(500))).toBeNull();
  });

  it("refuses more than 500", () => {
    expect(titleProblem("a".repeat(501))).toBe(TOO_LONG);
    expect(titleProblem("🥛".repeat(501))).toBe(TOO_LONG);
    expect(TOO_LONG).toBe("A title is at most 500 characters.");
  });

  it("refuses the NUL character, as the server does", () => {
    expect(titleProblem("Buy\u0000milk")).toBe(WITH_NUL);
  });

  it("finds nothing wrong with a blank title, which is simply not sent", () => {
    expect(titleProblem("   ")).toBeNull();
  });
});

describe("collapseWhiteSpace", () => {
  it("makes lines one line, each run of white space one space", () => {
    expect(collapseWhiteSpace("Buy milk\nand\r\n\r\n  eggs\t\tnow")).toBe("Buy milk and eggs now");
  });

  it("keeps the ends' white space as one space, so words either side stay apart", () => {
    expect(collapseWhiteSpace("\n milk \n")).toBe(" milk ");
  });
});
