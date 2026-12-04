import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { SignInScreen } from "@/features/session/sign-in-screen";
import { browser } from "@/lib/browser";
import { renderWithProviders } from "@/test/render";

beforeEach(() => {
  vi.spyOn(Intl.DateTimeFormat.prototype, "resolvedOptions").mockReturnValue({
    ...new Intl.DateTimeFormat().resolvedOptions(),
    timeZone: "America/Chicago",
  });
});

it("shows the wordmark, why, and one Sign in button, and navigates nowhere by itself", () => {
  const assign = vi.spyOn(browser, "assign").mockImplementation(() => {});
  renderWithProviders(<SignInScreen />);
  expect(screen.getByRole("banner")).toHaveTextContent("Gray");
  expect(
    screen.getByRole("heading", { level: 1, name: "Sign in to see your tasks." }),
  ).toBeVisible();
  expect(screen.getAllByRole("button")).toHaveLength(1);
  expect(assign).not.toHaveBeenCalled();
});

it("goes to the server's sign-in, told to come back here, with the browser's zone", async () => {
  const user = userEvent.setup();
  const assign = vi.spyOn(browser, "assign").mockImplementation(() => {});
  renderWithProviders(<SignInScreen />, { url: "/search?q=milk#results" });
  await user.click(screen.getByRole("button", { name: "Sign in" }));
  expect(assign).toHaveBeenCalledWith(
    "/oauth/login?returnUrl=%2Fsearch%3Fq%3Dmilk&tz=America%2FChicago",
  );
});

it("is pressed with the keyboard", async () => {
  const user = userEvent.setup();
  const assign = vi.spyOn(browser, "assign").mockImplementation(() => {});
  renderWithProviders(<SignInScreen />);
  await user.tab();
  expect(screen.getByRole("button", { name: "Sign in" })).toHaveFocus();
  await user.keyboard("{Enter}");
  expect(assign).toHaveBeenCalledTimes(1);
});
