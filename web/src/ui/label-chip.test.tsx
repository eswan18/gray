import { render, screen } from "@testing-library/react";

import { LabelChip } from "@/ui/label-chip";

it("shows a label's name as text, never as markup", () => {
  const name = `<img src=x onerror="alert(1)"> & home`;
  const { container } = render(<LabelChip name={name} size="desktop" />);
  expect(screen.getByText(name)).toBeInTheDocument();
  expect(container.querySelector("img")).toBeNull();
});

it.each([
  ["desktop", "text-meta"],
  ["phone", "text-[13px]"],
] as const)("is sized for %s", (size, cls) => {
  render(<LabelChip name="home" size={size} />);
  expect(screen.getByText("home").parentElement).toHaveClass(cls, "bg-chip");
});
