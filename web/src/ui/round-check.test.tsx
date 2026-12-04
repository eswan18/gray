import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { RoundCheck } from "@/ui/round-check";

it("is a checkbox named by its label that follows checked", () => {
  const { rerender } = render(
    <RoundCheck checked={false} label="Complete Pay rent" onChange={() => {}} size="row" />,
  );
  const box = screen.getByRole("checkbox", { name: "Complete Pay rent" });
  expect(box.tagName).toBe("BUTTON");
  expect(box).toHaveAttribute("type", "button");
  expect(box).not.toBeChecked();
  rerender(<RoundCheck checked label="Complete Pay rent" onChange={() => {}} size="row" />);
  expect(box).toBeChecked();
});

it.each([false, true])(
  "asks for the other state on click, Space and Enter (checked %s)",
  async (checked) => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<RoundCheck checked={checked} label="Complete" onChange={onChange} size="row" />);
    const box = screen.getByRole("checkbox", { name: "Complete" });

    await user.click(box);
    expect(onChange).toHaveBeenLastCalledWith(!checked);

    box.focus();
    await user.keyboard(" ");
    await user.keyboard("{Enter}");
    expect(onChange).toHaveBeenCalledTimes(3);
    expect(onChange.mock.calls.every(([next]) => next === !checked)).toBe(true);
  },
);

it("is reached by Tab", async () => {
  const user = userEvent.setup();
  render(<RoundCheck checked={false} label="Complete" onChange={() => {}} size="row" />);
  await user.tab();
  expect(screen.getByRole("checkbox", { name: "Complete" })).toHaveFocus();
});

it("does nothing when disabled", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<RoundCheck checked={false} label="Complete" onChange={onChange} size="row" disabled />);
  const box = screen.getByRole("checkbox", { name: "Complete" });
  expect(box).toBeDisabled();
  await user.click(box);
  box.focus();
  await user.keyboard(" {Enter}");
  expect(onChange).not.toHaveBeenCalled();
});

it("does nothing when read only, but stays in the tab order and says it is read only", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<RoundCheck checked label="Complete" onChange={onChange} size="row" readOnly />);
  const box = screen.getByRole("checkbox", { name: "Complete" });
  expect(box).toBeChecked();
  expect(box).not.toBeDisabled();
  expect(box).toHaveAttribute("aria-readonly", "true");
  await user.click(box);
  await user.tab();
  await user.tab({ shift: true });
  expect(box).toHaveFocus();
  await user.keyboard(" {Enter}");
  expect(onChange).not.toHaveBeenCalled();
});

it.each(["phone-row", "phone-panel"] as const)("gives %s a 44 px target", (size) => {
  render(<RoundCheck checked={false} label="Complete" onChange={() => {}} size={size} />);
  expect(screen.getByRole("checkbox")).toHaveClass("size-11");
});

it("pulls the phone row's target into the row's edge", () => {
  render(<RoundCheck checked={false} label="Complete" onChange={() => {}} size="phone-row" />);
  expect(screen.getByRole("checkbox")).toHaveClass("-ml-3");
});

it("shows the check only when checked, hidden from assistive technology", () => {
  const { container, rerender } = render(
    <RoundCheck checked={false} label="Complete" onChange={() => {}} size="panel" />,
  );
  expect(container.querySelector("svg")).toBeNull();
  rerender(<RoundCheck checked label="Complete" onChange={() => {}} size="panel" />);
  expect(container.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
});

it.each(["row", "panel"] as const)(
  "gives the %s checkbox a target of at least 24 px (WCAG 2.5.8), its circle drawn as before",
  (size) => {
    render(<RoundCheck checked={false} label="Complete" onChange={() => {}} size={size} />);
    const box = screen.getByRole("checkbox", { name: "Complete" });
    // jsdom has no layout: the classes are the sizes. The browser suite measures them.
    expect(box).toHaveClass("size-6");
    expect(box.firstElementChild).toHaveClass(size === "row" ? "size-[18px]" : "size-[22px]");
  },
);
