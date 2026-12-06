import {
  isDateShortcutName,
  LABEL_DATE_SHORTCUT,
  MAX_NAME,
  nameLength,
  nameProblem,
  normalizeName,
  NAME_NUL,
  NAME_REQUIRED,
  NAME_TOO_LONG,
} from "@/features/pickers/names";

// A new project's or label's name, by the server's rules (ops.normalizeText
// with maxName): 1 to 100 characters after trimming, no NUL; and, as the
// CLI's gray project add and gray label add make it, each run of white
// space one space. A label's name may not be shaped like a date shortcut's
// body, such as 3d (the server's rules.IsDateShortcutName, migration 0012).

describe("normalizeName", () => {
  it("trims the white space around it, as Go's strings.TrimSpace does", () => {
    expect(normalizeName("  Garden \t")).toBe("Garden");
    // NEL is white space to Go; the byte order mark is not.
    expect(normalizeName("\u0085Garden\u0085")).toBe("Garden");
    expect(normalizeName("﻿Garden")).toBe("﻿Garden");
  });

  it("makes each run of white space inside one space, as the CLI does", () => {
    expect(normalizeName("Home   Office")).toBe("Home Office");
    expect(normalizeName("Home 　Office")).toBe("Home Office");
    expect(normalizeName("Home\tOffice")).toBe("Home Office");
  });
});

describe("nameProblem", () => {
  it("says nothing of a name the server takes", () => {
    expect(nameProblem("Garden", "project")).toBeNull();
    expect(nameProblem("x", "label")).toBeNull();
    expect(nameProblem("a".repeat(MAX_NAME), "label")).toBeNull();
  });

  it("asks for a name only when Add is pressed, not while typing", () => {
    expect(nameProblem("   ", "label")).toBeNull();
    expect(nameProblem("   ", "label", { adding: true })).toBe(NAME_REQUIRED.label);
    expect(nameProblem("", "project", { adding: true })).toBe(NAME_REQUIRED.project);
    expect(NAME_REQUIRED).toEqual({
      label: "Give the label a name.",
      project: "Give the project a name.",
      filter: "Give the filter a name.",
    });
  });

  it("refuses more than 100 characters, counted as the server counts them: code points", () => {
    expect(nameProblem("a".repeat(MAX_NAME + 1), "label")).toBe(NAME_TOO_LONG.label);
    expect(nameProblem(`  ${"a".repeat(MAX_NAME)}  `, "label")).toBeNull();
    // 100 emoji are 200 UTF-16 units, and 100 characters to the server.
    expect(nameLength("😀".repeat(MAX_NAME))).toBe(MAX_NAME);
    expect(nameProblem("😀".repeat(MAX_NAME), "project")).toBeNull();
    expect(nameProblem("😀".repeat(MAX_NAME + 1), "project")).toBe(NAME_TOO_LONG.project);
    expect(NAME_TOO_LONG).toEqual({
      label: "A label's name is at most 100 characters.",
      project: "A project's name is at most 100 characters.",
      filter: "A filter's name is at most 100 characters.",
    });
  });

  it("measures the name as it is sent: runs of white space count once", () => {
    expect(nameProblem(`${"a".repeat(50)}${" ".repeat(10)}${"b".repeat(49)}`, "label")).toBeNull();
  });

  it("refuses the NUL character, as the server does", () => {
    expect(nameProblem("Gar\u0000den", "label")).toBe(NAME_NUL);
    expect(NAME_NUL).toBe("A name can't contain the NUL character.");
  });
});

// The server's table of label names (labelNameVerdicts, in
// api/internal/dbtest/label_names_test.go, which holds the Go rule and the
// database's to it): a name as a request sends it, and whether a label may
// not be named so. Keep the two tables the same.
const SERVER_VERDICTS: readonly (readonly [name: string, refused: boolean])[] = [
  ["3d", true],
  ["3D", true],
  ["10w", true],
  ["10W", true],
  ["1m", true],
  ["1M", true],
  ["2y", true],
  ["2Y", true],
  ["0d", true],
  ["0003d", true],
  // More digits than a shortcut takes (4): refused all the same, so that a
  // plus, digits and a unit is always a date, if one too far to accept.
  ["1234567890d", true],
  // 100 characters, the most a name may have.
  ["9".repeat(99) + "d", true],
  // White space around the name: the server trims it, and would store 3d.
  ["3d ", true],
  [" 3d", true],
  ["\t3d\n", true],
  ["3d\u00a0", true],

  ["3", false],
  ["d", false],
  ["D", false],
  ["3dd", false],
  ["3 d", false],
  ["d3", false],
  ["3days", false],
  ["3h", false],
  ["3x", false],
  ["-3d", false],
  ["3.5d", false],
  ["3w2d", false],
  ["y2k", false],
  ["plumbing", false],
  ["Home", false],
  // Typed as ++3d: a plus and then the label +3d, never a date.
  ["+3d", false],
  // Digits and letters of other scripts are not the shortcut's.
  ["\u0663d", false], // ARABIC-INDIC DIGIT THREE, then d
  ["\uff13d", false], // FULLWIDTH DIGIT THREE, then d
  ["3\uff44", false], // 3, then FULLWIDTH LATIN SMALL LETTER D
  ["a".repeat(100), false],
  ["plumbing ", false],
];

describe("a saved filter's name", () => {
  // ops.CreateFilter and UpdateFilter: normalizeText with maxName, as a
  // project's; the CLI's gray filter add makes it one line (newName).
  it("is a project's: 1 to 100 characters, no NUL, and any shape", () => {
    expect(nameProblem("Waiting on someone", "filter")).toBeNull();
    expect(nameProblem("3d", "filter", { adding: true })).toBeNull();
    expect(nameProblem(" ", "filter", { adding: true })).toBe(NAME_REQUIRED.filter);
    expect(nameProblem("a".repeat(MAX_NAME + 1), "filter")).toBe(NAME_TOO_LONG.filter);
    expect(nameProblem("a\u0000b", "filter")).toBe(NAME_NUL);
  });
});

describe("isDateShortcutName", () => {
  // The server's own cases (TestIsDateShortcutName, api/internal/rules), of
  // a name as it is stored: trimmed already, so white space around it is
  // not trimmed here.
  it.each([
    "3d",
    "3D",
    "10w",
    "10W",
    "1m",
    "1M",
    "2y",
    "2Y",
    "0d",
    "0003d",
    "1234567890d",
    "9".repeat(99) + "d",
  ])("is true of %j", (name) => {
    expect(isDateShortcutName(name)).toBe(true);
  });

  it.each([
    "",
    "3",
    "d",
    "D",
    "+3d",
    "3dd",
    "3 d",
    "d3",
    "3days",
    "3h",
    "3x",
    "-3d",
    "3.5d",
    "3w2d",
    "2k",
    "y2k",
    "dw",
    " 3d",
    "3d ",
    "3d\n",
    "a".repeat(100),
    "\u0663d", // ARABIC-INDIC DIGIT THREE, then d
    "\uff13d", // FULLWIDTH DIGIT THREE, then d
    "3\uff44", // 3, then FULLWIDTH LATIN SMALL LETTER D
    "\u{1d7d1}d", // MATHEMATICAL BOLD DIGIT THREE, then d
    "3\u212a", // 3, then KELVIN SIGN, which folds to k, not a unit
    "3d\u0301", // 3, d and a combining acute accent
  ])("is false of %j", (name) => {
    expect(isDateShortcutName(name)).toBe(false);
  });

  it("decides every short string as the server's loop does: ASCII digits, then one unit letter", () => {
    // The server's rules.IsDateShortcutName, written again as a loop over
    // characters, against every string of up to four of these, as the
    // server's TestIsDateShortcutNameIsTheMigrationsExpression does.
    const goRule = (s: string) => {
      const chars = [...s];
      const last = chars.pop();
      return (
        last !== undefined &&
        "dDwWmMyY".includes(last) &&
        chars.length > 0 &&
        chars.every((c) => c >= "0" && c <= "9")
      );
    };
    const alphabet = [
      "0",
      "5",
      "9",
      "d",
      "D",
      "w",
      "W",
      "m",
      "M",
      "y",
      "Y",
      "x",
      "h",
      "+",
      " ",
      "\n",
      "\u0663",
      "\uff44",
      "\u00e9",
      "\u{1d7d1}",
    ];
    let checked = 0;
    const each = (prefix: string, depth: number) => {
      if (isDateShortcutName(prefix) !== goRule(prefix)) {
        expect.fail(`isDateShortcutName(${JSON.stringify(prefix)}) is not the server's verdict`);
      }
      checked++;
      if (depth === 0) return;
      for (const s of alphabet) each(prefix + s, depth - 1);
    };
    each("", 4);
    expect(checked).toBe(1 + 20 + 20 ** 2 + 20 ** 3 + 20 ** 4);
  });
});

describe("a label named like a date shortcut", () => {
  it("is refused in the server's words", () => {
    expect(LABEL_DATE_SHORTCUT).toBe(
      "a label cannot be named like a date shortcut, such as 3d or 2w (digits and then d, w, m or y)",
    );
  });

  it.each(SERVER_VERDICTS)(
    "%j: refused when Add is pressed is %s, as the server decides",
    (raw, refused) => {
      expect(nameProblem(raw, "label", { adding: true })).toBe(
        refused ? LABEL_DATE_SHORTCUT : null,
      );
    },
  );

  it("is read from the name as it is sent: trimmed as Go trims, each run of white space one space", () => {
    expect(nameProblem("  10W\u3000", "label", { adding: true })).toBe(LABEL_DATE_SHORTCUT);
    // NEL is white space to Go, and trimmed; the byte order mark is not.
    expect(nameProblem("\u00853d\u0085", "label", { adding: true })).toBe(LABEL_DATE_SHORTCUT);
    expect(nameProblem("\ufeff3d", "label", { adding: true })).toBeNull();
    // A run inside is one space, and a space is not a digit.
    expect(nameProblem("3\u00a0\u00a0d", "label", { adding: true })).toBeNull();
  });

  it("is said only when Add is pressed: a longer name being typed, 3days, passes through 3d", () => {
    expect(nameProblem("3d", "label")).toBeNull();
    expect(nameProblem("3d", "label", { adding: true })).toBe(LABEL_DATE_SHORTCUT);
  });

  it("is a fine name for a project, whose names are not restricted", () => {
    for (const [raw] of SERVER_VERDICTS) {
      expect(nameProblem(raw, "project", { adding: true }), JSON.stringify(raw)).toBeNull();
    }
  });
});
