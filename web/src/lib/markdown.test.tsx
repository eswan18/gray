import { render, screen, within } from "@testing-library/react";

import { Markdown } from "@/lib/markdown";
import { runAxe } from "@/test/axe";

// A description is the user's own text, read as markdown: what it can make
// is React's elements of a fixed few kinds, never markup it carries, a link
// of another scheme than http or https, or an image.

function shown(text: string, headingLevel: 2 | 3 = 3) {
  const { container } = render(<Markdown text={text} headingLevel={headingLevel} />);
  const links = [...container.querySelectorAll("a")];
  return { container, links, hrefs: links.map((a) => a.getAttribute("href")) };
}

/** Every attribute on every element shown, as name=value. */
const attributes = (container: HTMLElement) =>
  [...container.querySelectorAll("*")].flatMap((el) =>
    [...el.attributes].map((a) => `${el.tagName.toLowerCase()} ${a.name}=${a.value}`),
  );

describe("plain text, as descriptions were written before", () => {
  it("keeps a single line break as one", () => {
    const { container } = shown("Line one\nline two");
    expect(container.querySelectorAll("p")).toHaveLength(1);
    expect(container.querySelectorAll("p br")).toHaveLength(1);
    expect(container.querySelector("p")).toHaveTextContent("Line one line two");
  });

  it("makes a blank line a new paragraph", () => {
    const { container } = shown("One\n\nTwo");
    expect([...container.querySelectorAll("p")].map((p) => p.textContent)).toEqual(["One", "Two"]);
  });

  it("links a bare http or https URL, its full stop left as text, opening in a new tab as Linkified's", () => {
    const { container, links, hrefs } = shown(
      "Pay at https://bank.test/pay_now_please. Or http://b.test/x",
    );
    expect(hrefs).toEqual(["https://bank.test/pay_now_please", "http://b.test/x"]);
    expect(links[0]).toHaveTextContent(/^https:\/\/bank\.test\/pay_now_please$/);
    for (const a of links) {
      expect(a).toHaveAttribute("target", "_blank");
      expect(a).toHaveAttribute("rel", "noopener noreferrer nofollow");
    }
    expect(container).toHaveTextContent(
      "Pay at https://bank.test/pay_now_please. Or http://b.test/x",
    );
  });

  it("keeps text that only looks like markup as it was typed", () => {
    const { container } = shown("Use the <div> tag, not <b>bold</b>; 2 * 3 * 4");
    expect(container).toHaveTextContent("Use the <div> tag, not <b>bold</b>; 2 * 3 * 4");
    expect(container.firstElementChild?.querySelector("div, b")).toBeNull();
  });
});

describe("markdown", () => {
  it("shows emphasis, strong, strikethrough and inline code", () => {
    const { container } = shown("*one* **two** ~~three~~ `four`");
    expect(container.querySelector("em")).toHaveTextContent("one");
    expect(container.querySelector("strong")).toHaveTextContent("two");
    expect(container.querySelector("del")).toHaveTextContent("three");
    expect(container.querySelector("p > code")).toHaveTextContent("four");
  });

  it("shows a block of code as it is, wrapped, never read as markdown", () => {
    const { container } = shown("```js\nconst a = **b**;\n<b>x</b>\n```");
    const pre = container.querySelector("pre");
    expect(pre?.querySelector("code")?.textContent).toBe("const a = **b**;\n<b>x</b>\n");
    expect(pre).toHaveClass("whitespace-pre-wrap");
    expect(pre?.querySelector("strong, b")).toBeNull();
    // The info string names no class: nothing of the text's reaches one.
    expect(pre?.querySelector("code")?.className).not.toMatch(/language/);
  });

  it("shows lists, ordered, unordered and nested", () => {
    shown("- one\n  1. inner\n  2. second\n- two\n\n3. three\n4. four");
    const lists = screen.getAllByRole("list");
    expect(lists).toHaveLength(3);
    expect(lists[0].tagName).toBe("UL");
    expect(within(lists[0]).getAllByRole("listitem")).toHaveLength(4);
    expect(lists[1].tagName).toBe("OL");
    expect(lists[2]).toHaveAttribute("start", "3");
  });

  it("shows a task list's boxes as marks with words, never as controls", () => {
    const { container } = shown("- [x] Book\n- [ ] Pack");
    expect(container.querySelector("input")).toBeNull();
    expect(screen.queryByRole("checkbox")).toBeNull();
    const items = screen.getAllByRole("listitem");
    expect(items.map((li) => li.textContent)).toEqual(["Done:  Book", "To do:  Pack"]);
    expect(items[0]).toHaveClass("list-none");
    expect(items[0].querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  });

  it("shows a quote, a rule and a table", () => {
    const { container } = shown("> quoted\n\n---\n\n| a | b |\n|:-|-:|\n| 1 | 2 |");
    expect(container.querySelector("blockquote")).toHaveTextContent("quoted");
    expect(container.querySelector("hr")).not.toBeNull();
    expect(screen.getByRole("table")).toBeInTheDocument();
    expect(screen.getAllByRole("columnheader").map((c) => c.textContent)).toEqual(["a", "b"]);
    expect(screen.getAllByRole("cell").map((c) => c.getAttribute("style"))).toEqual([
      "text-align: left;",
      "text-align: right;",
    ]);
  });

  it("makes every heading one level, the panel's sections', whatever its depth, and an empty one none", () => {
    shown("# One\n\n### Three\n\n#\n\n###### Six");
    expect(screen.getAllByRole("heading", { level: 3 }).map((h) => h.textContent)).toEqual([
      "One",
      "Three",
      "Six",
    ]);
    expect(screen.getAllByRole("heading")).toHaveLength(3);
  });

  it("makes headings level two where the panel's sections are (the phone's sheet)", () => {
    shown("# One", 2);
    expect(screen.getByRole("heading", { level: 2 })).toHaveTextContent("One");
  });

  it("links an http or https link by its words", () => {
    const { links, hrefs } = shown("[the form](https://gov.test/form) and <http://a.test/b>");
    expect(hrefs).toEqual(["https://gov.test/form", "http://a.test/b"]);
    expect(links[0]).toHaveTextContent("the form");
  });
});

describe("hostile text", () => {
  it.each([
    ["a script", "<script>alert(1)</script>", "script"],
    ["an image that runs code", '<img src=x onerror="alert(1)">', "img"],
    ["an HTML block", '<div onclick="alert(1)">\n\n**hi**\n\n</div>', "[onclick]"],
    ["an iframe", '<iframe src="https://evil.test"></iframe>', "iframe"],
    ["a style", "<style>body{display:none}</style>", "style"],
    ["a form", '<form action="https://evil.test"><button>Go</button></form>', "form, button"],
  ])("shows %s as its text, never as markup", (_, text, selector) => {
    const { container } = shown(text);
    expect(container.querySelector(selector)).toBeNull();
    expect(container.textContent).toContain(text.split("\n")[0]);
  });

  it.each([
    ["javascript:", "[x](javascript:alert(1))"],
    ["JavaScript: in capitals", "[x](JavaScript:alert(1))"],
    ["javascript: written as entities", "[x](&#106;avascript:alert(1))"],
    ["javascript: by reference", "[x][r]\n\n[r]: javascript:alert(1)"],
    ["an autolink of javascript:", "<javascript:alert(1)>"],
    ["data:", "[x](data:text/html,<script>alert(1)</script>)"],
    ["vbscript:", "[x](vbscript:msgbox)"],
    ["a relative path", "[x](/api/v1/me)"],
    ["a protocol-relative URL", "[x](//evil.test)"],
    ["an email address", "write to a@b.test or [x](mailto:a@b.test)"],
    ["a footnote's own anchor", "Note[^1]\n\n[^1]: There."],
  ])("makes no link of %s, only its text", (_, text) => {
    const { links } = shown(text);
    expect(links).toEqual([]);
  });

  it("loads no image: its words stand for it", () => {
    const { container } = shown(
      "![a map](https://evil.test/track.png) ![](https://evil.test/x.png)",
    );
    expect(container.querySelector("img")).toBeNull();
    expect(container).toHaveTextContent(/^a map$/);
  });

  it("puts no attribute of the text's on any element: no handler, id, class or style of its own", () => {
    const { container } = shown(
      [
        "# Heading {#id .cls}",
        "Note[^1] with [link](https://a.test/ 'title') and `code`",
        "```cls\nx\n```",
        "- [x] done",
        "[^1]: Footnote.",
        '<p id="x" class="y" style="color:red" onclick="z">p</p>',
      ].join("\n\n"),
    );
    const attrs = attributes(container).filter(
      (a) => !a.startsWith("svg ") && !a.startsWith("path ") && !a.startsWith("rect "),
    );
    for (const a of attrs) {
      const [tag, rest] = a.split(" ");
      const name = rest.split("=")[0];
      if (name === "class") continue; // the app's own looks
      expect([`a href`, `a target`, `a rel`], a).toContain(`${tag} ${name}`);
    }
    expect(container.querySelector("[id], [style], [onclick], [title]")).toBeNull();
  });
});

it("has no violations axe can find", async () => {
  const { container } = render(
    <main>
      <h1>Overview</h1>
      <aside aria-label="Renew passport">
        <h2>Renew passport</h2>
        <Markdown
          text={[
            "# Before",
            "Photos at https://photo.test, then *the form*:",
            "- [x] Photos\n- [ ] Form\n  1. Page one\n  2. Page two",
            "> Bring the old one.",
            "### Costs",
            "| Item | Price |\n|---|---:|\n| Fee | 75 |",
            "```\nref 1234\n```",
            "---",
            "~~Post it~~ <b>in person</b>",
          ].join("\n\n")}
          headingLevel={3}
        />
        <h3>Comments</h3>
      </aside>
    </main>,
  );
  expect((await runAxe(container)).violations).toEqual([]);
});
