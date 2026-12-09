import { render, screen } from "@testing-library/react";

import { PriorityBadge, PriorityMark } from "@/ui/priority-badge";

it("renders nothing for the default priority, 4", () => {
  const { container } = render(<PriorityBadge priority={4} />);
  expect(container).toBeEmptyDOMElement();
});

it.each([1, 2, 3])("shows P%i, and says it in words to assistive technology", (priority) => {
  const { container } = render(<PriorityBadge priority={priority} />);
  const visible = screen.getByText(`P${priority}`);
  expect(visible).toHaveAttribute("aria-hidden", "true");
  expect(screen.getByText(`Priority ${priority}`)).toBeInTheDocument();
  // What a screen reader reads: the hidden badge left out.
  const read = [...container.querySelectorAll("*")]
    .filter((el) => el.children.length === 0 && !el.closest("[aria-hidden='true']"))
    .map((el) => el.textContent)
    .join(" ");
  expect(read).toBe(`Priority ${priority}`);
});

describe("PriorityMark", () => {
  it("renders nothing for the default priority, 4", () => {
    const { container } = render(<PriorityMark priority={4} />);
    expect(container).toBeEmptyDOMElement();
  });

  it("draws P1 in the inverse colours, P2 on mid and P3 on the chip, each in words", () => {
    render(
      <>
        <PriorityMark priority={1} />
        <PriorityMark priority={2} />
        <PriorityMark priority={3} />
      </>,
    );
    expect(screen.getByText("P1")).toHaveClass("bg-inverse", "text-on-inverse");
    expect(screen.getByText("P2")).toHaveClass("bg-mid", "text-fg");
    expect(screen.getByText("P3")).toHaveClass("bg-chip", "text-fg");
  });
});
