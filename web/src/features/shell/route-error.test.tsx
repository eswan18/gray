import { render, screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";

import { ApiError } from "@/api/errors";
import { createApiClients } from "@/api/query-client";
import type { ErrorReport, FeedbackCreate } from "@/api/types.gen";
import { App } from "@/app";
import { RouteError } from "@/features/shell/route-error";
import { installErrorReports, resetErrorReportsForTests } from "@/lib/error-reports";
import { answers, noContent } from "@/test/http";
import { publicConfig, server } from "@/test/server";
import { fakeClockForScreens, screenUser, settle, settleSteps } from "@/test/task-panel";
import { ThemeProvider } from "@/theme/theme";

fakeClockForScreens();

let uninstall: () => void = () => {};
afterEach(() => {
  uninstall();
  resetErrorReportsForTests();
});

function Throws({ error }: { error: unknown }): never {
  throw error;
}

/** The app at /, whose screen throws error, with reports on or off. */
function renderError(error: unknown, on: boolean) {
  // React reports the error it caught on the console; the test keeps that quiet.
  vi.spyOn(console, "error").mockImplementation(() => {});
  server.use(http.get("/api/v1/config", () => HttpResponse.json(publicConfig(on))));
  const errors = answers("post", "/api/internal/errors", noContent);
  const feedback = answers("post", "/api/v1/feedback", noContent);
  const clients = createApiClients();
  uninstall = installErrorReports(window, clients.queryClient);
  const router = createMemoryRouter([
    { path: "/", element: <Throws error={error} />, errorElement: <RouteError /> },
  ]);
  render(
    <ThemeProvider>
      <App router={router} clients={clients} />
    </ThemeProvider>,
  );
  return { errors, feedback };
}

const heading = () => screen.getByRole("heading", { level: 1, name: "Something went wrong" });

it("reports what it caught, shows the reference, and offers Report this with it attached", async () => {
  const { errors, feedback } = renderError(new Error("secret internals at line 42"), true);
  expect(heading()).toBeVisible();
  await settle(() => errors.length === 1 && screen.queryByText(/^Reference:/) !== null);
  const sent = JSON.parse(errors[0].body) as ErrorReport;
  expect(sent).toMatchObject({ kind: "render", name: "Error", screen: "/" });
  expect(sent.reference).toMatch(/^[0-9a-f]{32}$/);
  const ref8 = sent.reference.slice(0, 8);
  expect(screen.getByText(/^Reference:/)).toHaveTextContent(`Reference: ${ref8}`);
  expect(document.body).not.toHaveTextContent(sent.reference);
  expect(document.body).not.toHaveTextContent("secret internals");

  const user = screenUser();
  const reportThis = screen.getByRole("button", { name: "Report this" });
  await user.click(reportThis);
  const dialog = screen.getByRole("dialog", { name: "Report a problem" });
  expect(within(dialog).getByRole("radio", { name: "Bug" })).toBeChecked();
  expect(dialog).toHaveAccessibleDescription(
    `Sent with: this screen's name, the app's version, your browser, and your username, so a reply can find you, and the error's reference, ${ref8}.`,
  );
  await user.type(within(dialog).getByRole("textbox", { name: "What happened?" }), "It broke");
  await user.click(within(dialog).getByRole("button", { name: "Send" }));
  await settle(() => feedback.length === 1);
  expect(JSON.parse(feedback[0].body) as FeedbackCreate).toEqual({
    kind: "bug",
    message: "It broke",
    context: { client: "web", screen: "/", layout: "desktop", reference: sent.reference },
  });
  await settle(() => screen.queryByText("Thanks. Your report reached Gray's owner.") !== null);
  await user.click(screen.getByRole("button", { name: "Close" }));
  await settle(() => document.activeElement === reportThis);
  // Reported once, however often the screen rendered.
  expect(errors).toHaveLength(1);
});

it("offers neither while the server passes no reports on, and sends nothing", async () => {
  const { errors } = renderError(new Error("boom"), false);
  expect(heading()).toBeVisible();
  await settleSteps();
  expect(screen.queryByText(/^Reference:/)).toBeNull();
  expect(screen.queryByRole("button", { name: "Report this" })).toBeNull();
  expect(errors).toHaveLength(0);
});

it("reports no ApiError, which the server logged, and offers Report this with no reference", async () => {
  const { errors } = renderError(
    new ApiError("unavailable", "Gray can't be reached right now.", 0, null),
    true,
  );
  await settle(() => screen.queryByRole("button", { name: "Report this" }) !== null);
  await settleSteps();
  expect(errors).toHaveLength(0);
  expect(screen.queryByText(/^Reference:/)).toBeNull();
});
