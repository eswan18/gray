import {
  clauseBytes,
  clauseTooLong,
  parseSearchInput,
  searchHref,
  startsClause,
} from "@/features/search/parse-input";

describe("parseSearchInput", () => {
  it("reads a raw clause after the word WHERE, in any case, and keeps the rest exactly", () => {
    expect(parseSearchInput("WHERE is_ready")).toEqual({ mode: "where", where: "is_ready" });
    expect(parseSearchInput("where")).toEqual({ mode: "where", where: "" });
    expect(parseSearchInput("  wHeRe\n  priority = 1")).toEqual({
      mode: "where",
      where: "priority = 1",
    });
    // The rest is the clause as typed: nothing after the first run of
    // white space is trimmed or changed.
    expect(parseSearchInput("WHERE title ILIKE '%a%'  \n")).toEqual({
      mode: "where",
      where: "title ILIKE '%a%'  \n",
    });
  });

  it("reads anything else as a title search, trimmed", () => {
    expect(parseSearchInput("Wherever")).toEqual({ mode: "q", q: "Wherever" });
    expect(parseSearchInput("  milk  ")).toEqual({ mode: "q", q: "milk" });
    expect(parseSearchInput("100% done")).toEqual({ mode: "q", q: "100% done" });
    expect(parseSearchInput("nowhere is_ready")).toEqual({ mode: "q", q: "nowhere is_ready" });
  });
});

describe("startsClause", () => {
  it("is true once WHERE is followed by white space, never for a word that only begins with it", () => {
    expect(startsClause("where ")).toBe(true);
    expect(startsClause("  WHERE\tx")).toBe(true);
    expect(startsClause("Where\n")).toBe(true);
    expect(startsClause("where")).toBe(false);
    expect(startsClause("Wherever")).toBe(false);
    expect(startsClause("milk where ")).toBe(false);
  });
});

describe("searchHref", () => {
  it("puts a title search in ?q= and a clause in ?where=, each exactly, encoded", () => {
    const clause = "title ILIKE '%a&b%' AND priority = 1 + 0 -- #😀\nOR is_ready";
    const href = searchHref({ mode: "where", where: clause });
    const url = new URL(href, "http://localhost");
    expect(url.pathname).toBe("/search");
    expect([...url.searchParams.keys()]).toEqual(["where"]);
    expect(url.searchParams.get("where")).toBe(clause);

    const q = searchHref({ mode: "q", q: "50% off; a+b" });
    expect([...new URL(q, "http://localhost").searchParams]).toEqual([["q", "50% off; a+b"]]);
  });

  it("is plain /search for an empty title search, and keeps clause mode for an empty clause", () => {
    expect(searchHref({ mode: "q", q: "" })).toBe("/search");
    expect(searchHref({ mode: "where", where: "" })).toBe("/search?where=");
  });

  it("keeps a project's scope after the search, by its id (phase 2 design 6.7)", () => {
    const id = "0a0b0c0d-0000-4000-8000-000000000001";
    const where = new URL(searchHref({ mode: "where", where: "is_ready" }, id), "http://x");
    expect([...where.searchParams]).toEqual([
      ["where", "is_ready"],
      ["project", id],
    ]);
    expect(searchHref({ mode: "q", q: "" }, id)).toBe(`/search?project=${id}`);
    expect(searchHref({ mode: "q", q: "milk" }, null)).toBe("/search?q=milk");
  });
});

describe("a clause's length", () => {
  it("is counted in UTF-8 bytes, as the server counts it", () => {
    expect(clauseBytes("abc")).toBe(3);
    expect(clauseBytes("é")).toBe(2);
    expect(clauseBytes("😀")).toBe(4);
    // 667 three-byte characters: 2,001 bytes in 667 characters.
    const long = "€".repeat(667);
    expect(long.length).toBe(667);
    expect(clauseTooLong(long)).toBe(true);
    expect(clauseTooLong("€".repeat(666) + "ab")).toBe(false);
  });
});
