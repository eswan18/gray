import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { ProblemScreen } from "@/features/session/problem-screen";

it("shows the heading and the message, as text", () => {
  render(<ProblemScreen heading="Not allowed" message="<b>Not invited</b>" />);
  expect(screen.getByRole("heading", { level: 1, name: "Not allowed" })).toBeVisible();
  expect(screen.getByText("<b>Not invited</b>")).toBeVisible();
  expect(document.querySelector("b")).toBeNull();
  expect(screen.queryByRole("button")).toBeNull();
});

it("offers Try again when it can, and calls it", async () => {
  const user = userEvent.setup();
  const onRetry = vi.fn();
  render(<ProblemScreen heading="Gray can't be reached right now." onRetry={onRetry} />);
  await user.click(screen.getByRole("button", { name: "Try again" }));
  expect(onRetry).toHaveBeenCalledTimes(1);
  expect(screen.getByRole("button", { name: "Try again" })).toHaveClass("min-h-11");
});

it("marks the page busy while a retry is under way", () => {
  render(<ProblemScreen heading="Gray can't be reached right now." onRetry={() => {}} busy />);
  expect(screen.getByRole("main")).toHaveAttribute("aria-busy", "true");
});
