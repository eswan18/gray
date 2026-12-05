import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { SignInRefused } from "@/features/session/sign-in-refused";
import { browser } from "@/lib/browser";
import { renderWithProviders } from "@/test/render";

it.each([
  [
    "not_invited",
    "This account isn't invited",
    "Gray is invite-only, and the account you signed in with isn't on the list.",
    "Sign in with another account",
  ],
  ["sign_in_failed", "Signing in didn't work", "Gray couldn't finish signing you in.", "Try again"],
] as const)("%s: its page, whose button starts a new sign-in", async (reason, h1, body, button) => {
  const user = userEvent.setup();
  const assign = vi.spyOn(browser, "assign").mockImplementation(() => {});
  // Rendered before the gate has taken the error out of the address.
  renderWithProviders(<SignInRefused reason={reason} />, { url: `/?error=${reason}` });
  expect(screen.getByRole("heading", { level: 1, name: h1 })).toBeVisible();
  expect(screen.getByText(body)).toBeVisible();
  expect(assign).not.toHaveBeenCalled();

  await user.click(screen.getByRole("button", { name: button }));
  expect(assign).toHaveBeenCalledTimes(1);
  const url = new URL(assign.mock.calls[0][0], "http://localhost:5173");
  expect(url.pathname).toBe("/oauth/login");
  expect(url.searchParams.get("returnUrl")).toBe("/");
});
