import { render, screen } from "@testing-library/react";

import { MarkdownText } from "@/slots/markdown";

// The parser is a chunk of its own: until it arrives a description is its
// plain text with its links (Linkified), never a blank; once it has, every
// description is markdown at once. This file's tests run in order: the
// first is before the chunk has arrived.

const TEXT = "**Pay** at https://bank.test/pay";

it("shows the plain text with its links until the parser arrives, then the markdown", async () => {
  const { container } = render(<MarkdownText text={TEXT} headingLevel={3} />);
  expect(container).toHaveTextContent("**Pay** at https://bank.test/pay");
  expect(screen.getByRole("link")).toHaveAttribute("href", "https://bank.test/pay");
  expect(await screen.findByText("Pay", { selector: "strong" })).toBeInTheDocument();
  expect(container).toHaveTextContent(/^Pay at https:\/\/bank\.test\/pay$/);
});

it("shows the markdown at once once the parser has arrived", () => {
  render(<MarkdownText text={TEXT} headingLevel={3} />);
  expect(screen.getByText("Pay", { selector: "strong" })).toBeInTheDocument();
});
