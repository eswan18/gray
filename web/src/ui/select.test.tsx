import { render, screen } from "@testing-library/react";
import { createRef } from "react";

import { Select } from "@/ui/select";

it("is a native select, named by its label, with the caller's props and ref", () => {
  const ref = createRef<HTMLSelectElement>();
  render(
    <>
      <label htmlFor="p">Project</label>
      <Select id="p" ref={ref} defaultValue="b" className="min-h-8 px-2">
        <option value="a">Home</option>
        <option value="b">Work</option>
      </Select>
    </>,
  );
  const select = screen.getByRole("combobox", { name: "Project" });
  expect(select.tagName).toBe("SELECT");
  expect(select).toBe(ref.current);
  expect(select).toHaveValue("b");
  expect(select).toHaveClass("min-h-8", "px-2");
});

it("draws no native appearance, keeps its chevron's room whatever the padding, and hides the chevron", () => {
  const { container } = render(
    <Select aria-label="Priority" className="px-2">
      <option>P1</option>
    </Select>,
  );
  const select = screen.getByRole("combobox", { name: "Priority" });
  expect(select).toHaveClass("appearance-none", "pr-7");
  const chevron = container.querySelector("svg");
  expect(chevron).toHaveAttribute("aria-hidden", "true");
  expect(chevron).toHaveClass("pointer-events-none");
});
