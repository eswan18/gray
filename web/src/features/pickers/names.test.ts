import {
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
// space one space.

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

  it("asks for a name only when blank ones count (on Add, not while typing)", () => {
    expect(nameProblem("   ", "label")).toBeNull();
    expect(nameProblem("   ", "label", { blank: true })).toBe(NAME_REQUIRED.label);
    expect(nameProblem("", "project", { blank: true })).toBe(NAME_REQUIRED.project);
    expect(NAME_REQUIRED).toEqual({
      label: "Give the label a name.",
      project: "Give the project a name.",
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
