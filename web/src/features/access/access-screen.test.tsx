import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import type { AccountAccess } from "@/api/types.gen";
import { AccessScreen, NOT_AN_OWNER } from "@/features/access/access-screen";
import { runAxe } from "@/test/axe";
import { user as makeUser } from "@/test/fixtures";
import { answers, gray, ok } from "@/test/http";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";

function access(overrides: Partial<AccountAccess>): AccountAccess {
  return {
    id: "a1000000-0000-4000-8000-000000000001",
    sub: "5d1f9c2e-3b4a-4c6d-8e7f-a1b2c3d4e5f6",
    username: "sam",
    note: null,
    standing: "pending",
    grant_reason: null,
    requested_at: "2026-12-08T15:30:00Z",
    decided_at: null,
    ...overrides,
  };
}

const sam = access({ note: "It's Sam, from the gym.\n<b>hi</b>" });
const kit = access({
  id: "a1000000-0000-4000-8000-000000000002",
  sub: "6e2f0d3f-4c5b-4d7e-9f80-b2c3d4e5f607",
  username: "kit",
  standing: "granted",
  grant_reason: "invited",
  decided_at: "2026-12-08T16:00:00Z",
});
const lee = access({
  id: "a1000000-0000-4000-8000-000000000003",
  sub: "7f301e40-5d6c-4e8f-a091-c3d4e5f60718",
  username: null,
  standing: "revoked",
  decided_at: "2026-12-08T17:00:00Z",
});

function setup(owner = true, layout: Layout = "desktop") {
  answers("get", "/api/v1/me", ok(makeUser({ owner, timezone: "Europe/London" })));
  const lists = answers("get", "/api/internal/access", ok([sam, kit, lee]));
  const user = userEvent.setup();
  renderWithProviders(
    <main>
      <AccessScreen />
    </main>,
    { url: "/access", layout },
  );
  return { user, lists };
}

const region = (name: string) => screen.getByRole("region", { name });

it("lists requests, the accounts let in, and those turned away, each with its decisions", async () => {
  setup();
  expect(await screen.findByRole("heading", { level: 1, name: "Access" })).toBeInTheDocument();
  await within(await screen.findByRole("region", { name: "Requests" })).findByText("sam");
  const requests = region("Requests");
  // A note is text, never HTML.
  expect(within(requests).getByText(/It's Sam, from the gym\./)).toHaveTextContent("<b>hi</b>");
  expect(within(requests).getByRole("button", { name: "Approve “sam”" })).toBeVisible();
  expect(within(requests).getByRole("button", { name: "Decline “sam”" })).toBeVisible();

  const letIn = region("Let in");
  expect(within(letIn).getByText("kit")).toBeVisible();
  expect(within(letIn).getByRole("button", { name: "Revoke “kit”" })).toBeVisible();
  expect(within(letIn).queryByRole("button", { name: /Approve/ })).toBeNull();

  const away = region("Turned away");
  expect(within(away).getByText("An account with no username")).toBeVisible();
  expect(within(away).getByText(/Revoked/)).toBeVisible();
  expect(
    within(away).getByRole("button", { name: "Approve “An account with no username”" }),
  ).toBeVisible();
});

it("sends a decision and shows the account where the server's answer puts it", async () => {
  const { user } = setup();
  const decided = answers(
    "post",
    `/api/internal/access/${sam.id}/decision`,
    ok({
      ...sam,
      standing: "granted",
      grant_reason: "invited",
      decided_at: "2026-12-09T09:00:00Z",
    }),
  );
  await user.click(await screen.findByRole("button", { name: "Approve “sam”" }));
  await waitFor(() => expect(within(region("Let in")).getByText("sam")).toBeVisible());
  expect(decided).toHaveLength(1);
  expect(JSON.parse(decided[0].body)).toEqual({ decision: "approve" });
  expect(screen.getByRole("status")).toHaveTextContent("Let in “sam”.");
  expect(within(region("Requests")).getByText("No requests are waiting.")).toBeVisible();
});

it("says why a decision was not made, and reads the list again", async () => {
  const { user, lists } = setup();
  answers(
    "post",
    `/api/internal/access/${kit.id}/decision`,
    gray(409, "CONFLICT", "That account's access has changed; reload the page."),
  );
  await user.click(await screen.findByRole("button", { name: "Revoke “kit”" }));
  await waitFor(() =>
    expect(screen.getByRole("status")).toHaveTextContent(
      "“kit” was not changed: That account's access has changed; reload the page.",
    ),
  );
  await waitFor(() => expect(lists.length).toBeGreaterThan(1));
});

it("shows nothing of anyone's access to someone who is not an owner, and asks for none", async () => {
  const { lists } = setup(false);
  expect(await screen.findByText(NOT_AN_OWNER)).toBeVisible();
  expect(screen.queryByRole("region")).toBeNull();
  expect(lists).toHaveLength(0);
});

for (const theme of ["light", "dark"] as const) {
  for (const layout of ["desktop", "phone"] as const) {
    it(`has no violations axe can find (${theme}, ${layout})`, async () => {
      setMedia({ dark: theme === "dark" });
      setup(true, layout);
      await within(await screen.findByRole("region", { name: "Requests" })).findByText("sam");
      const results = await runAxe(document.body, {
        rules: { "color-contrast": { enabled: false } },
      });
      expect(results.violations).toEqual([]);
    });
  }
}
