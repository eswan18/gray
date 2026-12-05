import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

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

// Every select of the app is this one: a bare select keeps the platform's
// own height and type on Safari and Chrome on macOS, beside the app's
// 32 px fields (ui/control.ts), and the pinned headless browser of the
// end-to-end suite would not show it.
it("is the only select the app's code renders", () => {
  const src = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
  const files = (function under(dir: string): string[] {
    return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
      const full = path.join(dir, entry.name);
      return entry.isDirectory() ? under(full) : [full];
    });
  })(src).filter((f) => /\.tsx$/.test(f) && !/\.test\.tsx$/.test(f));
  expect(files.length).toBeGreaterThan(50);
  const bare = files.filter(
    (f) => f !== path.join(src, "ui/select.tsx") && /<select\b/.test(readFileSync(f, "utf8")),
  );
  expect(bare).toEqual([]);
});
