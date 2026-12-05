import { render, screen } from "@testing-library/react";

import { Kbd } from "@/ui/kbd";

it("is a kbd element holding the key", () => {
  render(<Kbd>n</Kbd>);
  const key = screen.getByText("n");
  expect(key.tagName).toBe("KBD");
  expect(key).toHaveClass("font-mono");
});
