import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";

import { ApiError } from "@/api/errors";
import { api } from "@/api/routes";
import { reachability } from "@/api/session";
import { OFFLINE_MESSAGE, OfflineBanner } from "@/features/shell/offline-banner";
import { answers, failure, noAnswer, ok, outcome } from "@/test/http";
import { user as makeUser } from "@/test/fixtures";

let onLine = true;
beforeEach(() => {
  onLine = true;
  vi.spyOn(navigator, "onLine", "get").mockImplementation(() => onLine);
});
afterEach(() => reachability.report(true));

function goOffline() {
  onLine = false;
  act(() => {
    window.dispatchEvent(new Event("offline"));
  });
}
function goOnline() {
  onLine = true;
  act(() => {
    window.dispatchEvent(new Event("online"));
  });
}

const status = () => screen.getByRole("status");

it("says nothing while online, in a live region that is already there", () => {
  render(<OfflineBanner />);
  expect(status()).toBeEmptyDOMElement();
});

it("shows when the browser goes offline and hides when it is back", () => {
  render(<OfflineBanner />);
  goOffline();
  expect(status()).toHaveTextContent(OFFLINE_MESSAGE);
  expect(OFFLINE_MESSAGE).toBe(
    "You're offline, or Gray can't be reached. Changes will fail until it's back.",
  );
  goOnline();
  expect(status()).toBeEmptyDOMElement();
});

it("shows when the page loads offline", () => {
  onLine = false;
  render(<OfflineBanner />);
  expect(status()).toHaveTextContent(OFFLINE_MESSAGE);
});

it("shows when a read gets no answer, twice, and hides at the next success", async () => {
  vi.useFakeTimers();
  render(<OfflineBanner />);
  answers("get", "/api/v1/me", noAnswer, noAnswer, ok(makeUser()));

  let err: unknown;
  await act(async () => {
    err = await failure(api.me());
  });
  expect(err).toBeInstanceOf(ApiError);
  expect((err as ApiError).kind).toBe("unavailable");
  expect(status()).toHaveTextContent(OFFLINE_MESSAGE);

  await act(async () => {
    expect((await outcome(api.me())).ok).toBe(true);
  });
  expect(status()).toBeEmptyDOMElement();
});

it("does not show for a single lost answer the client's retry recovers", async () => {
  vi.useFakeTimers();
  render(<OfflineBanner />);
  answers("get", "/api/v1/me", noAnswer, ok(makeUser()));
  await act(async () => {
    expect((await outcome(api.me())).ok).toBe(true);
  });
  expect(status()).toBeEmptyDOMElement();
});

it("stays while the server is unreachable though the browser is back online", () => {
  render(<OfflineBanner />);
  goOffline();
  act(() => reachability.report(false));
  goOnline();
  expect(status()).toHaveTextContent(OFFLINE_MESSAGE);
  act(() => reachability.report(true));
  expect(status()).toBeEmptyDOMElement();
});

it("leaves the controls around it usable", async () => {
  const user = userEvent.setup();
  const onClick = vi.fn();
  render(
    <>
      <OfflineBanner />
      <button type="button" onClick={onClick}>
        Add
      </button>
    </>,
  );
  goOffline();
  await user.click(screen.getByRole("button", { name: "Add" }));
  expect(onClick).toHaveBeenCalled();
  expect(screen.getByRole("button", { name: "Add" })).toBeEnabled();
});

it.each(["light", "dark"] as const)(
  "has no violations axe can find when shown (%s)",
  async (theme) => {
    document.documentElement.setAttribute("data-theme", theme);
    const { container } = render(<OfflineBanner />);
    goOffline();
    const results = await axe.run(container, { rules: { "color-contrast": { enabled: false } } });
    expect(results.violations).toEqual([]);
  },
);
