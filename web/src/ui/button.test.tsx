import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { Button } from "@/ui/button";

it("is a button that does not submit a form unless told to", () => {
  render(<Button variant="plain">Skip this one</Button>);
  const button = screen.getByRole("button", { name: "Skip this one" });
  expect(button).toHaveAttribute("type", "button");
});

it("may be a submit button", () => {
  render(
    <Button variant="plain" type="submit">
      Save
    </Button>,
  );
  expect(screen.getByRole("button", { name: "Save" })).toHaveAttribute("type", "submit");
});

it("calls onClick from the mouse and the keyboard", async () => {
  const user = userEvent.setup();
  const onClick = vi.fn();
  render(
    <Button variant="danger" onClick={onClick}>
      Delete
    </Button>,
  );
  const button = screen.getByRole("button", { name: "Delete" });
  await user.click(button);
  button.blur();
  await user.tab();
  expect(button).toHaveFocus();
  await user.keyboard("{Enter}");
  await user.keyboard(" ");
  expect(onClick).toHaveBeenCalledTimes(3);
});

it("draws danger in the warning colour", () => {
  render(<Button variant="danger">Delete</Button>);
  expect(screen.getByRole("button", { name: "Delete" })).toHaveClass("text-warn");
});

it("names an icon button by its aria-label", () => {
  render(
    <Button variant="icon" aria-label="Close">
      <svg aria-hidden="true" />
    </Button>,
  );
  expect(screen.getByRole("button", { name: "Close" })).toHaveClass("size-7");
});

it("gives an icon button a 44 px target on a phone", () => {
  render(
    <Button variant="icon" size="phone" aria-label="Search">
      <svg aria-hidden="true" />
    </Button>,
  );
  expect(screen.getByRole("button", { name: "Search" })).toHaveClass("size-11");
});

it("gives a text button a 44 px height on a phone", () => {
  render(
    <Button variant="plain" size="phone">
      Back
    </Button>,
  );
  expect(screen.getByRole("button", { name: "Back" })).toHaveClass("min-h-11");
});

it("gives a borderless button a bordered one's 32 px box, so a pair of them lines up", () => {
  render(
    <>
      <Button variant="plain">Save</Button>
      <Button variant="ghost">Cancel</Button>
    </>,
  );
  expect(screen.getByRole("button", { name: "Save" })).toHaveClass("min-h-8");
  expect(screen.getByRole("button", { name: "Cancel" })).toHaveClass("min-h-8");
});

it("gives a borderless button a 44 px height on a phone", () => {
  render(
    <Button variant="ghost" size="phone">
      Cancel
    </Button>,
  );
  const cancel = screen.getByRole("button", { name: "Cancel" });
  expect(cancel).toHaveClass("min-h-11");
  expect(cancel).not.toHaveClass("min-h-8");
});

it("refuses an icon button without an aria-label, at compile time", () => {
  // @ts-expect-error: an icon button has no text, so it must be named.
  const unnamed = <Button variant="icon" />;
  expect(unnamed).toBeTruthy();
});
