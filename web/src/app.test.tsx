import { render, screen } from "@testing-library/react";
import { createMemoryRouter } from "react-router";

import { ApiError } from "@/api/errors";
import { App } from "@/app";
import { RouteError } from "@/features/shell/route-error";
import { createAppRouter } from "@/routes";
import { answers, gray } from "@/test/http";
import { ThemeProvider } from "@/theme/theme";

it("routes the browser's address into the shell, with clients of its own", async () => {
  answers("get", "/api/v1/me", gray(401, "UNAUTHORIZED", "Sign in to continue"));
  render(
    <ThemeProvider>
      <App router={createAppRouter()} />
    </ThemeProvider>,
  );
  expect(await screen.findByRole("button", { name: "Sign in" })).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Skip to tasks" })).toBeInTheDocument();
});

describe("the route error page", () => {
  function Throws({ error }: { error: unknown }): never {
    throw error;
  }

  function renderError(error: unknown) {
    vi.spyOn(console, "error").mockImplementation(() => {});
    const router = createMemoryRouter([
      { path: "/", element: <Throws error={error} />, errorElement: <RouteError /> },
    ]);
    render(
      <ThemeProvider>
        <App router={router} />
      </ThemeProvider>,
    );
  }

  it("says something went wrong, without the error's own words, and offers a fresh start", () => {
    renderError(new Error("secret internals at line 42"));
    expect(
      screen.getByRole("heading", { level: 1, name: "Something went wrong" }),
    ).toBeInTheDocument();
    expect(document.body).not.toHaveTextContent("secret internals");
    // A full load of /, since what broke may be in the page's state.
    expect(screen.getByRole("link", { name: "Go to your tasks" })).toHaveAttribute("href", "/");
  });

  it("gives an ApiError's safe message", () => {
    renderError(new ApiError("unavailable", "Gray can't be reached right now.", 0, null));
    expect(screen.getByText("Gray can't be reached right now.")).toBeInTheDocument();
  });
});
