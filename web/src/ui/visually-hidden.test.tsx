import { render, screen } from "@testing-library/react";

import { VisuallyHidden } from "@/ui/visually-hidden";

it("keeps its text for assistive technology while taking no space", () => {
  render(<VisuallyHidden>Overdue, </VisuallyHidden>);
  const hidden = screen.getByText("Overdue,");
  expect(hidden).not.toHaveAttribute("aria-hidden");
  expect(hidden.style.position).toBe("absolute");
  expect(hidden.style.width).toBe("1px");
});
