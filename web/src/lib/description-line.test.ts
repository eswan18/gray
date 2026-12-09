import {
  DESCRIPTION_LINE_MAX,
  DESCRIPTION_LINE_READ,
  descriptionLine,
} from "@/lib/description-line";

// A row's preview of a description (ui/task-row.tsx): one line of plain
// text, what a reader sees of the markdown without its marks, and only
// the start of it.

describe("descriptionLine", () => {
  it("keeps plain words as they are", () => {
    expect(descriptionLine("Call the landlord about the boiler")).toBe(
      "Call the landlord about the boiler",
    );
  });

  it("joins lines and paragraphs with one space", () => {
    expect(descriptionLine("First line\nsecond line\r\n\r\nNext paragraph\rlast")).toBe(
      "First line second line Next paragraph last",
    );
  });

  it("squeezes white space, the typed text's kinds, to single spaces, none at either end", () => {
    expect(descriptionLine("  \t a\u00a0\u00a0b\u3000c\u2028d \u2029 ")).toBe("a b c d");
    expect(descriptionLine(" \n\t\n \u00a0")).toBe("");
    expect(descriptionLine("")).toBe("");
  });

  it("drops a heading's hashes, closing ones too, and keeps its words", () => {
    expect(descriptionLine("# Before\n## Packing ##\n###### Six")).toBe("Before Packing Six");
    expect(descriptionLine("#hashtag stays")).toBe("#hashtag stays");
  });

  it("drops emphasis, strike-through and code marks", () => {
    expect(descriptionLine("Book **photos** and _forms_, ~~not~~ `npm ci` ***now***")).toBe(
      "Book photos and forms, not npm ci now",
    );
  });

  it("keeps an underscore inside a word", () => {
    expect(descriptionLine("run make_web_check")).toBe("run make_web_check");
  });

  it("takes a backslash's escape as the character it escapes", () => {
    expect(descriptionLine("2 \\* 3 is \\_six\\_, C:\\Users")).toBe("2 * 3 is _six_, C:\\Users");
  });

  it("drops quote and list markers, and a task list's boxes", () => {
    expect(
      descriptionLine(
        "> quoted\n> > twice\n- one\n* two\n+ three\n1. first\n2) second\n- [ ] open\n- [x] done",
      ),
    ).toBe("quoted twice one two three first second open done");
  });

  it("keeps a minus or a number that starts a sentence", () => {
    expect(descriptionLine("-5 degrees\n2024 was long")).toBe("-5 degrees 2024 was long");
  });

  it("keeps a link's words and an image's, without their addresses", () => {
    expect(
      descriptionLine(
        "See [the form](https://x.test/form) and ![a cat](https://x.test/cat.png) <https://x.test/a>",
      ),
    ).toBe("See the form and a cat https://x.test/a");
    expect(descriptionLine("Pay at https://bank.test/pay")).toBe("Pay at https://bank.test/pay");
  });

  it("drops a fence's lines and keeps the code between them as written", () => {
    expect(descriptionLine("Run:\n```sh\nmake **web**-check\n```\n~~~\nx\n~~~\nthen")).toBe(
      "Run: make **web**-check x then",
    );
  });

  it("drops rules, a setext heading's underline and a table's line under its head", () => {
    expect(
      descriptionLine("Above\n---\nbelow\n***\n_ _ _\nTitle\n=====\n| a | b |\n|---|:-:|\nend"),
    ).toBe("Above below Title | a | b | end");
  });

  it("keeps raw HTML and hostile text as text", () => {
    expect(descriptionLine("<b>the fee</b> <img src=x onerror=alert(1)>")).toBe(
      "<b>the fee</b> <img src=x onerror=alert(1)>",
    );
    expect(descriptionLine("<script>alert(1)</script>")).toBe("<script>alert(1)</script>");
    expect(descriptionLine("[x](javascript:alert(1))")).toBe("x)");
  });

  it("keeps right-to-left text and its controls as written", () => {
    expect(descriptionLine("## שלום עולם\n\u202eevil\u202c done")).toBe(
      "שלום עולם \u202eevil\u202c done",
    );
  });

  it(`keeps only the first ${DESCRIPTION_LINE_MAX} code points, cutting between them`, () => {
    const long = "😀".repeat(DESCRIPTION_LINE_MAX + 50);
    const line = descriptionLine(long);
    expect(Array.from(line)).toHaveLength(DESCRIPTION_LINE_MAX);
    expect(line).toBe("😀".repeat(DESCRIPTION_LINE_MAX));
  });

  it("reads only as many lines as the bound needs, and ends on no space", () => {
    const words = "a".repeat(DESCRIPTION_LINE_MAX - 1);
    expect(descriptionLine(`${words}\nnext\n`.repeat(2_000))).toBe(words);
  });

  it(`reads only the first ${DESCRIPTION_LINE_READ} code points`, () => {
    expect(descriptionLine("*".repeat(DESCRIPTION_LINE_READ) + "beyond")).toBe("");
    expect(descriptionLine("[".repeat(20_000))).toBe("[".repeat(DESCRIPTION_LINE_MAX));
  });
});
