import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { http, HttpResponse } from "msw";

import type { FilterValidation, SavedFilter } from "@/api/types.gen";
import { home, project, savedFilter, task, user as makeUser } from "@/test/fixtures";
import { answers, ok, type Seen } from "@/test/http";
import { setMedia } from "@/test/media";
import { loadLazyRoutes, renderApp } from "@/test/render";
import { server } from "@/test/server";

// "Save as filter…" (phase 2 design 6.7): in the search's WHERE mode, once
// a clause has run and been accepted, a button beside Run opens a form for
// the filter's name; it saves the clause that ran, never the field's newer
// text. A search narrowed to a project offers it disabled, saying why.

beforeAll(loadLazyRoutes);

const VALID: FilterValidation = { valid: true, error: null };
const WORK = project({ name: "Work" });
const milk = task({ title: "Buy milk" });
const CLAUSE = "is_ready AND completed_at IS NULL";

function serve({ filters = [] as SavedFilter[] } = {}) {
  let list = filters;
  answers("get", "/api/v1/me", ok(makeUser()));
  answers("get", "/api/v1/projects", ok([WORK]));
  answers("get", "/api/v1/projects/:id/labels", ok([]));
  answers("get", "/api/internal/home", ok(home()));
  answers("post", "/api/v1/filters/validate", ok(VALID));
  answers("get", "/api/v1/tasks", ok([milk]));
  server.use(http.get("/api/v1/filters", () => HttpResponse.json(list)));
  const made: Seen[] = [];
  server.use(
    http.post("/api/v1/filters", async ({ request }) => {
      const body = await request.text();
      made.push({ method: "POST", url: new URL(request.url), headers: request.headers, body });
      const f = savedFilter({ ...(JSON.parse(body) as { name: string; where: string }) });
      list = [...list, f];
      return HttpResponse.json(f);
    }),
  );
  return { made };
}

const save = () => screen.getByRole("button", { name: "Save as filter…" });
const nameField = () => screen.getByRole("textbox", { name: "Name of the filter" });

async function open(url: string, opts: Parameters<typeof serve>[0] = {}) {
  const sent = serve(opts);
  const view = renderApp(url);
  await screen.findByRole("textbox", { name: /^(Search titles|WHERE clause)$/ });
  return { ...view, ...sent, user: userEvent.setup() };
}

describe("Save as filter…", () => {
  it("is offered beside Run once a clause has run and been accepted, and not before", async () => {
    const { router } = await open("/search?where=");
    expect(screen.queryByRole("button", { name: "Save as filter…" })).toBeNull();
    await act(() => router.navigate(`/search?where=${encodeURIComponent(CLAUSE)}`));
    await screen.findByRole("link", { name: "Buy milk" });
    const run = screen.getByRole("button", { name: "Run" });
    expect(run.parentElement).toContainElement(save());
  });

  it("is not offered for a title search", async () => {
    await open("/search?q=milk");
    await screen.findByRole("link", { name: "Buy milk" });
    expect(screen.queryByRole("button", { name: "Save as filter…" })).toBeNull();
  });

  it("opens a form in its place, then saves the clause that ran, not the field's newer text", async () => {
    const { user, made } = await open(`/search?where=${encodeURIComponent(CLAUSE)}`);
    await screen.findByRole("link", { name: "Buy milk" });
    const clause = screen.getByRole("textbox", { name: "WHERE clause" });
    await user.type(clause, " AND priority = 1");
    await user.click(save());
    expect(nameField()).toHaveFocus();
    expect(screen.queryByRole("button", { name: "Save as filter…" })).toBeNull();
    const buttons = within(nameField().closest("[data-name-form]") as HTMLElement)
      .getAllByRole("button")
      .map((b) => b.textContent);
    expect(buttons).toEqual(["Save filter", "Cancel"]);
    await user.type(nameField(), "Ready{Enter}");
    await waitFor(() => expect(made).toHaveLength(1));
    expect(JSON.parse(made[0].body)).toEqual({ name: "Ready", where: CLAUSE });
    await waitFor(() => expect(save()).toHaveFocus());
    const notifications = screen.getByRole("region", { name: /^Notifications/ });
    expect(await within(notifications).findByText("Saved the filter “Ready”")).toBeInTheDocument();
    // The rail lists it at once.
    const rail = screen.getByRole("navigation", { name: "Go to" });
    expect(await within(rail).findByRole("link", { name: "Ready" })).toBeInTheDocument();
  });

  it("opens the saved filter's screen from the toast's Open", async () => {
    const { user, router } = await open(`/search?where=${encodeURIComponent(CLAUSE)}`);
    await screen.findByRole("link", { name: "Buy milk" });
    await user.click(save());
    await user.type(nameField(), "Ready{Enter}");
    const notifications = screen.getByRole("region", { name: /^Notifications/ });
    await user.click(await within(notifications).findByRole("button", { name: /^Open/ }));
    await waitFor(() => expect(router.state.location.pathname).toMatch(/^\/filters\//));
    expect(await screen.findByRole("heading", { level: 1, name: "Ready" })).toBeInTheDocument();
  });

  it("refuses a name another filter has, beside the field, sending nothing", async () => {
    const { user, made } = await open(`/search?where=${encodeURIComponent(CLAUSE)}`, {
      filters: [savedFilter({ name: "Ready" })],
    });
    await screen.findByRole("link", { name: "Buy milk" });
    await user.click(save());
    await user.type(nameField(), "Ready{Enter}");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "You already have a filter named “Ready”.",
    );
    expect(nameField()).toHaveAttribute("aria-invalid", "true");
    expect(made).toEqual([]);
  });

  it("sends nothing on Cancel or Escape, and gives focus back to the button", async () => {
    const { user, made } = await open(`/search?where=${encodeURIComponent(CLAUSE)}`);
    await screen.findByRole("link", { name: "Buy milk" });
    await user.click(save());
    await user.type(nameField(), "x");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(save()).toHaveFocus());
    await user.click(save());
    await user.keyboard("{Escape}");
    await waitFor(() => expect(save()).toHaveFocus());
    expect(made).toEqual([]);
  });

  it("is disabled on a search narrowed to a project, and says why", async () => {
    const { user } = await open(`/search?where=${encodeURIComponent(CLAUSE)}&project=${WORK.id}`);
    await screen.findByRole("link", { name: "Buy milk" });
    await waitFor(() =>
      expect(save()).toHaveAccessibleDescription(
        "A saved filter is a clause alone, so it can't keep “In Work”.",
      ),
    );
    expect(save()).toHaveAttribute("aria-disabled", "true");
    await user.click(save());
    expect(screen.queryByRole("textbox", { name: "Name of the filter" })).toBeNull();
  });
});

describe("accessibility", () => {
  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
  for (const theme of ["light", "dark"] as const) {
    it(`has no violations axe can find with the form open (${theme})`, async () => {
      act(() => setMedia({ dark: theme === "dark" }));
      const { user } = await open(`/search?where=${encodeURIComponent(CLAUSE)}`);
      await screen.findByRole("link", { name: "Buy milk" });
      await user.click(save());
      expect((await axe.run(document.body, options)).violations).toEqual([]);
    });
  }
});
