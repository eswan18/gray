import { screen } from "@testing-library/react";
import { http, HttpResponse } from "msw";

import { createApiClients } from "@/api/query-client";
import type { ErrorReport } from "@/api/types.gen";
import { TaskBoundary } from "@/features/task/task-boundary";
import { installErrorReports, resetErrorReportsForTests } from "@/lib/error-reports";
import { answers, noContent } from "@/test/http";
import { renderWithProviders } from "@/test/render";
import { publicConfig, server } from "@/test/server";
import { fakeClockForScreens, settle } from "@/test/task-panel";

fakeClockForScreens();

let uninstall: () => void = () => {};
afterEach(() => {
  uninstall();
  resetErrorReportsForTests();
});

function Throws(): never {
  throw new TypeError("labels is null");
}

it("reports what it catches, and shows the task's own way out", async () => {
  // React reports the error it caught on the console; the test keeps that quiet.
  vi.spyOn(console, "error").mockImplementation(() => {});
  server.use(http.get("/api/v1/config", () => HttpResponse.json(publicConfig(true))));
  const errors = answers("post", "/api/internal/errors", noContent);
  // The page's reports read the config through a query client of their own here.
  uninstall = installErrorReports(window, createApiClients().queryClient);
  renderWithProviders(
    <TaskBoundary titleId="t" layout="desktop" onClose={() => {}}>
      <Throws />
    </TaskBoundary>,
    { url: "/task/0f000000-0000-4000-8000-000000000002" },
  );
  expect(screen.getByRole("heading", { name: "Couldn't show this task" })).toBeVisible();
  await settle(() => errors.length === 1);
  expect(JSON.parse(errors[0].body) as ErrorReport).toMatchObject({
    kind: "render",
    name: "TypeError",
    message: "labels is null",
  });
});
