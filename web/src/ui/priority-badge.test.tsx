import { render, screen } from "@testing-library/react";

import { PriorityBadge } from "@/ui/priority-badge";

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
