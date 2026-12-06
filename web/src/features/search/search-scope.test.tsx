import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";

import { keys } from "@/api/keys";
import type { FilterValidation } from "@/api/types.gen";
import { PERSONAL_PROJECT_ID, project, task, user as makeUser } from "@/test/fixtures";
import { answers, gray, ok } from "@/test/http";
import { setMedia } from "@/test/media";
import { loadLazyRoutes, renderApp, type Layout } from "@/test/render";

// The search narrowed to a project (phase 2 design 6.7): the address's
// project=<id>, sent as the task list's project_id beside q or where, shown
// above the field as "In <name>", whose button takes it away.

beforeAll(loadLazyRoutes);

const WORK_ID = "0a0b0c0d-0000-4000-8000-000000000001";
const work = project({ id: WORK_ID, name: "Work" });
const personal = project({ id: PERSONAL_PROJECT_ID, name: "Personal", is_personal: true });
const CLAUSE = "is_ready AND completed_at IS NULL";
const VALID: FilterValidation = { valid: true, error: null };
const plan = task({ title: "Draft the plan", project_id: WORK_ID, project_name: "Work" });
const milk = task({ title: "Buy milk" });

async function open(url: string, layout: Layout = "desktop") {
  answers("get", "/api/v1/me", ok(makeUser()));
  answers("get", "/api/v1/projects", ok([personal, work]));
  const view = renderApp(url, { layout });
  await screen.findByRole("textbox", { name: /^(Search titles|WHERE clause)$/ });
  return view;
}

const scoped = (search: string) => `/search?${search}&project=${WORK_ID}`;
const clauseURL = scoped(`where=${encodeURIComponent(CLAUSE)}`);
const chip = () =>
  screen.queryByText((_, el) => el?.textContent === "In Work" && el.tagName === "P");

describe("a search narrowed to a project", () => {
  it("shows its scope above the field, and sends the clause with the project's id", async () => {
    const validated = answers("post", "/api/v1/filters/validate", ok(VALID));
    const listed = answers("get", "/api/v1/tasks", ok([plan]));
    await open(clauseURL);
    await screen.findByRole("link", { name: "Draft the plan" });
    expect(chip()).not.toBeNull();
    expect(chip()!.querySelector("bdi")).toHaveTextContent("Work");
    const field = screen.getByRole("textbox", { name: "WHERE clause" });
    expect(chip()!.compareDocumentPosition(field) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // The clause is checked alone, and listed within the project.
    expect(JSON.parse(validated[0].body)).toEqual({ where: CLAUSE });
    const params = listed[0].url.searchParams;
    expect([...params.keys()].sort()).toEqual(["limit", "project_id", "where"]);
    expect(params.get("project_id")).toBe(WORK_ID);
    expect(params.get("where")).toBe(CLAUSE);
  });

  it("narrows a title search too, keeping the scope in the address as the person types", async () => {
    const listed = answers("get", "/api/v1/tasks", ok([plan]));
    const { router } = await open(scoped("q="));
    const user = userEvent.setup();
    await user.type(screen.getByRole("textbox", { name: "Search titles" }), "plan{Enter}");
    await screen.findByRole("link", { name: "Draft the plan" });
    const params = listed.at(-1)!.url.searchParams;
    expect(params.get("q")).toBe("plan");
    expect(params.get("project_id")).toBe(WORK_ID);
    const address = new URLSearchParams(router.state.location.search);
    expect(address.get("q")).toBe("plan");
    expect(address.get("project")).toBe(WORK_ID);
  });

  it("keeps the scope when the mode changes", async () => {
    const { router } = await open(scoped("q="));
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "SQL" }));
    await screen.findByRole("textbox", { name: "WHERE clause" });
    expect(new URLSearchParams(router.state.location.search).get("project")).toBe(WORK_ID);
    expect(chip()).not.toBeNull();
  });

  it("takes the scope away with “Search all projects”, in place, and searches every project", async () => {
    answers("post", "/api/v1/filters/validate", ok(VALID));
    const listed = answers("get", "/api/v1/tasks", ok([plan]), ok([plan, milk]));
    const { router } = await open(clauseURL);
    await screen.findByRole("link", { name: "Draft the plan" });
    const length = router.state.historyAction;
    expect(length).toBe("POP");
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Search all projects" }));
    expect(router.state.historyAction).toBe("REPLACE");
    const address = new URLSearchParams(router.state.location.search);
    expect(address.get("project")).toBeNull();
    expect(address.get("where")).toBe(CLAUSE);
    await screen.findByRole("link", { name: "Buy milk" });
    expect(listed.at(-1)!.url.searchParams.get("project_id")).toBeNull();
    expect(chip()).toBeNull();
    expect(screen.getByRole("textbox", { name: "WHERE clause" })).toHaveFocus();
  });

  it("caches scoped and unscoped results apart", async () => {
    answers("post", "/api/v1/filters/validate", ok(VALID));
    answers("get", "/api/v1/tasks", ok([plan]));
    const { queryClient } = await open(clauseURL);
    await screen.findByRole("link", { name: "Draft the plan" });
    expect(queryClient.getQueryData(keys.search("where", CLAUSE, WORK_ID))).toBeDefined();
    expect(queryClient.getQueryData(keys.search("where", CLAUSE, null))).toBeUndefined();
  });

  it("says a scope the person cannot see is gone, with a way to search all projects", async () => {
    answers("post", "/api/v1/filters/validate", ok(VALID));
    answers("get", "/api/v1/tasks", gray(404, "NOT_FOUND", "project not found"), ok([milk]));
    const { router } = await open(clauseURL);
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("This project was deleted, or you're no longer in it.");
    const user = userEvent.setup();
    await user.click(within(alert).getByRole("button", { name: "Search all projects" }));
    expect(new URLSearchParams(router.state.location.search).get("project")).toBeNull();
    expect(await screen.findByRole("link", { name: "Buy milk" })).toBeInTheDocument();
  });

  it("says a scope that is not an id is gone too", async () => {
    answers(
      "get",
      "/api/v1/tasks",
      gray(400, "VALIDATION_ERROR", "invalid", {
        fields: { project_id: ["project_id must be a UUID"] },
      }),
    );
    await open("/search?q=milk&project=nope");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "This project was deleted, or you're no longer in it.",
    );
  });

  it("names a scope the projects do not hold as a project", async () => {
    answers("get", "/api/v1/tasks", ok([]));
    answers("get", "/api/v1/me", ok(makeUser()));
    answers("get", "/api/v1/projects", ok([personal]));
    renderApp(scoped("q=x"));
    await screen.findByRole("textbox", { name: "Search titles" });
    await waitFor(() =>
      expect(
        screen.getByText((_, el) => el?.textContent === "In a project" && el.tagName === "P"),
      ).toBeInTheDocument(),
    );
  });
});

describe("accessibility", () => {
  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
  for (const theme of ["light", "dark"] as const) {
    for (const layout of ["desktop", "phone"] as const) {
      it(`has no violations axe can find with a scope (${theme}, ${layout})`, async () => {
        setMedia({ dark: theme === "dark" });
        answers("post", "/api/v1/filters/validate", ok(VALID));
        answers("get", "/api/v1/tasks", ok([plan]));
        await open(clauseURL, layout);
        await screen.findByRole("link", { name: "Draft the plan" });
        await act(() => new Promise((r) => setTimeout(r, 20)));
        expect((await axe.run(document.body, options)).violations).toEqual([]);
      });
    }
  }
});
