import { act, screen, within } from "@testing-library/react";
import axe from "axe-core";
import { http, HttpResponse } from "msw";

import { api } from "@/api/routes";
import type { FilterValidation, SavedFilter } from "@/api/types.gen";
import { EDIT_FILTER_STATE } from "@/features/manage/edit-entry";
import { filterDraftName } from "@/features/manage/filter-editor";
import { claimDrafts, writeDraft } from "@/lib/drafts";
import { home, savedFilter, task, user as makeUser } from "@/test/fixtures";
import { answers, gray, noContent, ok, type Reply } from "@/test/http";
import { setMedia } from "@/test/media";
import { loadLazyRoutes, renderApp } from "@/test/render";
import { server } from "@/test/server";
import { fakeClockForScreens, screenUser, settle } from "@/test/task-panel";

// A saved filter's Edit and Delete on its own screen (phase 2 design 6.6
// and 7.3): the editor in place of the rule, the heading "Edit filter" and
// "Delete filter…" beside it while it is open, the list the saved one's
// until Save; a draft, or Manage's "Edit…", opening it; a delete going to
// the Overview with a toast; and a refused saved text's "Edit filter".

beforeAll(loadLazyRoutes);
fakeClockForScreens();

/** Runs the clock until name's element is on screen, and gives it. */
async function shown<T extends HTMLElement>(find: () => T | null): Promise<T> {
  await settle(() => find() !== null);
  return find()!;
}
const heading = (name: string) => screen.queryByRole("heading", { level: 1, name });

const ME = makeUser();
const URGENT_ID = "0a0b0c0d-0000-4000-8000-000000000003";
const CLAUSE = "priority = 1 AND completed_at IS NULL";
const urgent = savedFilter({ id: URGENT_ID, name: "Urgent", where: CLAUSE });
const VALID: FilterValidation = { valid: true, error: null };
const fence = task({ title: "Quote for the fence", priority: 1 });

function serve({ filter = urgent, tasks = ok([fence]) as Reply } = {}) {
  let saved: SavedFilter = filter;
  answers("get", "/api/v1/me", ok(ME));
  answers("get", "/api/v1/projects", ok([]));
  answers("get", "/api/internal/home", ok(home()));
  server.use(http.get("/api/v1/filters", () => HttpResponse.json([saved])));
  const listed = answers("get", "/api/v1/tasks", tasks);
  const validated = answers("post", "/api/v1/filters/validate", ok(VALID));
  const patches: unknown[] = [];
  server.use(
    http.patch("/api/v1/filters/:id", async ({ request }) => {
      const body = (await request.json()) as Partial<SavedFilter>;
      patches.push(body);
      saved = { ...saved, ...body };
      return HttpResponse.json(saved);
    }),
  );
  const deletes = answers("delete", "/api/v1/filters/:id", noContent);
  return { listed, validated, patches, deletes };
}

const edit = () => screen.getByRole("button", { name: "Edit filter" });

async function show(state?: unknown) {
  const sent = serve();
  const view = renderApp("/");
  await shown(() => heading("Overview"));
  await act(() => view.router.navigate(`/filters/${URGENT_ID}`, { state }));
  await shown(() => heading(state ? "Edit filter" : "Urgent"));
  await shown(() => screen.queryByRole("link", { name: "Quote for the fence" }));
  return { ...view, ...sent, user: screenUser() };
}

describe("editing a saved filter on its screen", () => {
  it("opens the editor in place of the rule, the heading Edit filter, Delete filter… beside it", async () => {
    const { user } = await show();
    expect(edit()).toHaveTextContent("Edit");
    await user.click(edit());
    expect(await shown(() => heading("Edit filter"))).toBeVisible();
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("Urgent");
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveFocus();
    expect(screen.getByRole("textbox", { name: "WHERE clause" })).toHaveValue(CLAUSE);
    expect(screen.getByRole("button", { name: "Delete filter…" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Show the query for/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "Edit filter" })).toBeNull();
    // The list below is still the saved filter's.
    expect(screen.getByRole("link", { name: "Quote for the fence" })).toBeInTheDocument();
  });

  it("saves what changed, reads the list again, and gives focus back to Edit", async () => {
    const { user, listed, patches, validated } = await show();
    const before = listed.length;
    await user.click(edit());
    const clause = screen.getByRole("textbox", { name: "WHERE clause" });
    await user.clear(clause);
    await user.type(clause, "priority = 2");
    await shown(() =>
      screen.queryByText(
        "The clause is valid. Save runs it; the list below is still the saved one.",
      ),
    );
    expect(JSON.parse(validated[validated.length - 1].body)).toEqual({ where: "priority = 2" });
    expect(listed).toHaveLength(before);
    await user.click(screen.getByRole("button", { name: "Save" }));
    await shown(() => heading("Urgent"));
    expect(patches).toEqual([{ where: "priority = 2" }]);
    await settle(() => listed.length > before);
    await settle(() => document.activeElement === edit());
    expect(
      screen.getByRole("button", { name: "Show the query for Urgent: priority = 2" }),
    ).toBeInTheDocument();
  });

  it("puts the screen back on Cancel or Escape, sending nothing, focus on Edit", async () => {
    const { user, patches } = await show();
    await user.click(edit());
    await user.type(screen.getByRole("textbox", { name: "Name" }), "!");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await shown(() => heading("Urgent"));
    await settle(() => document.activeElement === edit());
    await user.click(edit());
    await user.keyboard("{Escape}");
    await shown(() => heading("Urgent"));
    await settle(() => document.activeElement === edit());
    expect(patches).toEqual([]);
  });

  it("opens with the editor when Manage's Edit… brought the person, focus in Name", async () => {
    await show(EDIT_FILTER_STATE);
    const name = screen.getByRole("textbox", { name: "Name" });
    expect(name).toHaveValue("Urgent");
    await settle(() => document.activeElement === name);
  });

  it("opens with the editor, without taking focus, when a draft of the clause was kept", async () => {
    serve();
    claimDrafts(ME.id);
    writeDraft(filterDraftName(urgent), "priority = 3");
    renderApp(`/filters/${URGENT_ID}`);
    await shown(() => heading("Edit filter"));
    expect(screen.getByRole("textbox", { name: "WHERE clause" })).toHaveValue("priority = 3");
    expect(screen.getByRole("textbox", { name: "Name" })).not.toHaveFocus();
  });
});

describe("deleting a saved filter on its screen", () => {
  it("asks first; Cancel sends nothing", async () => {
    const { user, deletes } = await show();
    await user.click(edit());
    await user.click(screen.getByRole("button", { name: "Delete filter…" }));
    const question = await shown(() =>
      screen.queryByRole("alertdialog", { name: "Delete the filter “Urgent”?" }),
    );
    expect(question).toHaveAccessibleDescription(
      "Your tasks are not changed. Nothing deleted can be brought back.",
    );
    expect(within(question).getByRole("button", { name: "Cancel" })).toHaveFocus();
    await user.click(within(question).getByRole("button", { name: "Cancel" }));
    await settle(() => screen.queryByRole("alertdialog") === null);
    expect(deletes).toEqual([]);
    expect(screen.getByRole("heading", { level: 1, name: "Edit filter" })).toBeInTheDocument();
  });

  it("deletes, then goes to the Overview in the address's place, with a toast", async () => {
    const { user, deletes, router } = await show();
    await user.click(edit());
    await user.click(screen.getByRole("button", { name: "Delete filter…" }));
    const question = await shown(() =>
      screen.queryByRole("alertdialog", { name: "Delete the filter “Urgent”?" }),
    );
    await user.click(within(question).getByRole("button", { name: "Delete filter" }));
    await settle(() => router.state.location.pathname === "/");
    expect(router.state.historyAction).toBe("REPLACE");
    expect(deletes).toHaveLength(1);
    const notifications = screen.getByRole("region", { name: /^Notifications/ });
    await shown(() => within(notifications).queryByText("Deleted the filter “Urgent”"));
    expect(screen.queryByRole("heading", { level: 1, name: "Saved filter not found" })).toBeNull();
  });
});

describe("a saved text the server refuses", () => {
  it("offers Edit filter in the alert, and checks the text with a signal that stops it", async () => {
    const check = vi.spyOn(api, "validateFilter");
    serve({
      filter: { ...urgent, where: "priorty = 1" },
      tasks: gray(400, "VALIDATION_ERROR", "no", {
        fields: { filter_id: ["The saved filter is no longer valid"] },
      }),
    });
    server.use(
      http.post("/api/v1/filters/validate", () =>
        HttpResponse.json({
          valid: false,
          error: { kind: "invalid", message: "nope", position: 1 },
        } satisfies FilterValidation),
      ),
    );
    const user = screenUser();
    renderApp(`/filters/${URGENT_ID}`);
    const alert = await shown(() => screen.queryByRole("alert"));
    await settle(() => alert.querySelector("[data-caret]") !== null);
    expect(check).toHaveBeenCalledWith("priorty = 1", expect.any(AbortSignal));
    // One way to the editor: the alert's.
    expect(screen.getAllByRole("button", { name: "Edit filter" })).toHaveLength(1);
    await user.click(within(alert).getByRole("button", { name: "Edit filter" }));
    expect(await shown(() => screen.queryByRole("textbox", { name: "WHERE clause" }))).toHaveValue(
      "priorty = 1",
    );
  });
});

describe("accessibility", () => {
  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
  for (const theme of ["light", "dark"] as const) {
    it(`has no violations axe can find with the editor open and a refused clause (${theme})`, async () => {
      act(() => setMedia({ dark: theme === "dark" }));
      const { user } = await show();
      await user.click(edit());
      server.use(
        http.post("/api/v1/filters/validate", () =>
          HttpResponse.json({
            valid: false,
            error: { kind: "syntax", message: "syntax error", position: 10 },
          } satisfies FilterValidation),
        ),
      );
      const clause = screen.getByRole("textbox", { name: "WHERE clause" });
      await user.clear(clause);
      await user.type(clause, "priority =");
      await shown(() => screen.queryByRole("alert"));
      // axe waits on timers of its own.
      vi.useRealTimers();
      expect((await axe.run(document.body, options)).violations).toEqual([]);
    });
  }
});
