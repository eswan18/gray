import { screen } from "@testing-library/react";

import { HeaderSearch } from "@/slots/search";
import { renderWithProviders } from "@/test/render";
import { fieldFrame, framedField } from "@/ui/field-frame";

it("draws the field's focus on its frame, the label around it, as quick add's (ui/field-frame.ts)", () => {
  renderWithProviders(<HeaderSearch layout="desktop" />);
  const field = screen.getByRole("textbox", { name: "Search" });
  expect(field).toHaveAttribute("data-framed-field");
  expect(field).toHaveClass(...framedField.split(" "));
  const frame = field.closest("label")!;
  expect(frame).toHaveClass(...fieldFrame.split(" "), "rounded-md");
  // Not the ring offset around the frame it drew before.
  expect(frame.className).not.toMatch(/focus-within:outline/);
  expect(frame.querySelectorAll("[data-framed-field]")).toHaveLength(1);
});

it("is a button on a phone, which keeps its own ring", () => {
  renderWithProviders(<HeaderSearch layout="phone" />, { layout: "phone" });
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(screen.getByRole("button", { name: "Search" }).className).not.toMatch(/outline/);
});
