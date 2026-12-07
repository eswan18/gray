import { render, screen } from "@testing-library/react";

import { VisuallyHidden } from "@/ui/visually-hidden";

it("keeps its text for assistive technology while taking no space: a span, sr-only", () => {
  render(
    <p>
      <VisuallyHidden>Overdue, </VisuallyHidden>
      09:00
    </p>,
  );
  const hidden = screen.getByText("Overdue,");
  expect(hidden.tagName).toBe("SPAN");
  expect(hidden).toHaveClass("sr-only");
  expect(hidden).not.toHaveAttribute("aria-hidden");
  // Tailwind's sr-only, not inline styles: the app hides text one way.
  expect(hidden).not.toHaveAttribute("style");
  expect(screen.getByText(/09:00/)).toHaveTextContent("Overdue, 09:00");
});
