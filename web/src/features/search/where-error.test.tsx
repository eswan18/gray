import { render, screen } from "@testing-library/react";

import { WhereError } from "@/features/search/where-error";

/** The caret line: what stands before the ^ (kept invisible, so it takes the same width as the text above it), then the ^. */
function caretLine() {
  const caret = document.querySelector("[data-caret]");
  if (!caret) throw new Error("no caret line");
  const before = caret.querySelector("[data-before]");
  return { caret, before: before?.textContent ?? "", text: caret.textContent ?? "" };
}

describe("WhereError", () => {
  it("puts the caret under the character the server names, counting an emoji before it as one", () => {
    // Position 14 is the emoji itself: 13 characters stand before it.
    render(
      <WhereError clause="is_ready AND 😀bogus" message="syntax error" position={14} id="e" />,
    );
    const alert = screen.getByRole("alert");
    expect(alert).toHaveAttribute("id", "e");
    expect(alert.querySelector("pre")?.firstChild?.textContent).toBe("is_ready AND 😀bogus");
    const { before, text } = caretLine();
    expect(before).toBe("is_ready AND ");
    expect([...before]).toHaveLength(13);
    expect(text).toBe("is_ready AND ^");
    expect(alert).toHaveTextContent("syntax error");
  });

  it("stands the whole emoji before the caret when the mistake follows it", () => {
    render(
      <WhereError clause="is_ready AND 😀bogus" message="syntax error" position={15} id="e" />,
    );
    expect(caretLine().before).toBe("is_ready AND 😀");
  });

  it("counts a combining accent as a character of its own", () => {
    // e, a combining acute, then x: x is the third character.
    render(<WhereError clause={"éx = 1"} message="bad" position={3} id="e" />);
    expect(caretLine().before).toBe("é");
  });

  it("shows only the line the position is on, and the caret under it", () => {
    render(
      <WhereError
        clause={"priority = 1\nAND 😀 nope\nOR is_ready"}
        message="column does not exist"
        position={20}
        id="e"
      />,
    );
    const pre = screen.getByRole("alert").querySelector("pre")!;
    expect(pre.firstChild?.textContent).toBe("AND 😀 nope");
    expect(caretLine().before).toBe("AND 😀 ");
  });

  it("puts a position on a line break at the end of its line, and one past the end at the end", () => {
    const { unmount } = render(<WhereError clause={"ab\ncd"} message="m" position={3} id="e" />);
    expect(screen.getByRole("alert").querySelector("pre")!.firstChild?.textContent).toBe("ab");
    expect(caretLine().before).toBe("ab");
    unmount();
    render(<WhereError clause={"ab\ncd"} message="m" position={6} id="e" />);
    expect(screen.getByRole("alert").querySelector("pre")!.firstChild?.textContent).toBe("cd");
    expect(caretLine().before).toBe("cd");
  });

  it("says where in words for a screen reader, and hides the drawn caret from it", () => {
    render(<WhereError clause={"a\nb c"} message="syntax error" position={5} id="e" />);
    expect(screen.getByRole("alert")).toHaveTextContent("Line 2, character 3:");
    expect(caretLine().caret).toHaveAttribute("aria-hidden", "true");
  });

  it("shows the message alone when there is no position", () => {
    render(
      <WhereError clause="is_ready" message="the filter is too complex" position={null} id="e" />,
    );
    const alert = screen.getByRole("alert");
    expect(alert).toHaveTextContent("the filter is too complex");
    expect(alert.querySelector("pre")).toBeNull();
    expect(document.querySelector("[data-caret]")).toBeNull();
  });

  it("renders a clause and a message that look like markup as text", () => {
    render(
      <WhereError
        clause={"title = '<img src=x onerror=alert(1)>'"}
        message={"<b>bold</b>"}
        position={9}
        id="e"
      />,
    );
    const alert = screen.getByRole("alert");
    expect(alert.querySelector("img")).toBeNull();
    expect(alert.querySelector("b")).toBeNull();
    expect(alert).toHaveTextContent("<b>bold</b>");
    expect(alert).toHaveTextContent("title = '<img src=x onerror=alert(1)>'");
  });
});
