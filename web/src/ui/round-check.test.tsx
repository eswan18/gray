import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { CHECK_FILL, CHECK_MS, RING_MS } from "@/features/complete/timing";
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

it("pulls the phone row's target in, so that its square starts at the row's edge", () => {
  render(<RoundCheck checked={false} label="Complete" onChange={() => {}} size="phone-row" />);
  expect(screen.getByRole("checkbox")).toHaveClass("-ml-[9.5px]");
});

it("draws the check only when checked, the drawing hidden from assistive technology", () => {
  const { container, rerender } = render(
    <RoundCheck checked={false} label="Complete" onChange={() => {}} size="panel" />,
  );
  const svg = container.querySelector("svg")!;
  expect(svg).toHaveAttribute("aria-hidden", "true");
  const fill = svg.querySelector<SVGElement>("[data-fill]")!;
  const tick = svg.querySelector<SVGElement>("[data-tick]")!;
  expect(fill.style.transform).toBe("scale(0)");
  expect(tick.style.strokeDashoffset).not.toBe("0");
  expect(svg.querySelector("[data-sweep]")).toBeNull();
  rerender(<RoundCheck checked label="Complete" onChange={() => {}} size="panel" />);
  // Filled first, the tick drawn after the fill, over CHECK_MS.
  expect(fill.style.transform).toBe("scale(1)");
  expect(fill.style.transition).toBe(`transform ${CHECK_MS * CHECK_FILL}ms ease-out`);
  expect(tick.style.strokeDashoffset).toBe("0");
  expect(tick.style.transitionDelay).toBe(`${CHECK_MS * CHECK_FILL}ms`);
  // The ring in fg, whole, under the fill; not sweeping.
  expect(svg.querySelector<SVGElement>("[data-sweep]")!.style.animationName).toBe("");
});

it("rings while ringSince is given: shown checked, its ring sweeping, and a press asks for unchecked", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  const { container, rerender } = render(
    <RoundCheck
      checked={false}
      ringSince={Date.now()}
      label="Complete"
      onChange={onChange}
      size="row"
    />,
  );
  const box = screen.getByRole("checkbox", { name: "Complete" });
  expect(box).toBeChecked();
  const sweep = container.querySelector<SVGElement>("[data-sweep]")!;
  expect(sweep.style.animationName).toBe("gray-sweep");
  expect(sweep.style.animationDuration).toBe(`${RING_MS}ms`);
  await user.click(box);
  expect(onChange).toHaveBeenLastCalledWith(false);
  rerender(<RoundCheck checked={false} label="Complete" onChange={onChange} size="row" />);
  expect(box).not.toBeChecked();
  expect(container.querySelector("[data-sweep]")).toBeNull();
});

it("goes on from where its ring has got to when drawn again mid-ring", () => {
  const { container } = render(
    <RoundCheck
      checked={false}
      ringSince={Date.now() - 200}
      label="Complete"
      onChange={() => {}}
      size="row"
    />,
  );
  const delay = container.querySelector<SVGElement>("[data-sweep]")!.style.animationDelay;
  expect(Number.parseInt(delay)).toBeLessThanOrEqual(-200);
});

it.each(["row", "panel"] as const)(
  "gives the %s checkbox a target of at least 24 px (WCAG 2.5.8), its 22 px square inside it",
  (size) => {
    render(<RoundCheck checked={false} label="Complete" onChange={() => {}} size={size} />);
    const box = screen.getByRole("checkbox", { name: "Complete" });
    // jsdom has no layout: the classes are the sizes. The browser suite measures them.
    expect(box).toHaveClass("size-6");
    expect(box.firstElementChild).toHaveClass("size-[22px]");
  },
);
