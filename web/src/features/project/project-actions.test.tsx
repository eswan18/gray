import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { http, HttpResponse } from "msw";

import type { Project } from "@/api/types.gen";
import {
  home,
  homeSection,
  PERSONAL_PROJECT_ID,
  project,
  projectHome,
  task,
  user as makeUser,
} from "@/test/fixtures";
import { answers, noContent, ok, type Reply } from "@/test/http";
import { setMedia } from "@/test/media";
import { loadLazyRoutes, renderApp, type Layout } from "@/test/render";
import { server } from "@/test/server";

// A project's ⋮ on its own screen (phase 2 design 6.5, 7.1): Rename…, in
// place of the heading, and Delete project…, asking first with the
// project's open count, then going to the Overview, the address replaced,
// with a toast. The personal project's menu has Rename… alone.

beforeAll(loadLazyRoutes);

const WORK_ID = "11111111-0000-4000-8000-000000000001";
const PERSONAL = project({ id: PERSONAL_PROJECT_ID, name: "Personal", is_personal: true });
const WORK = project({ id: WORK_ID, name: "Work" });
const inWork = (title: string) => task({ title, project_id: WORK_ID, project_name: "Work" });

function serve({
  projects = [PERSONAL, WORK],
  rename = (name: string) => ok({ ...WORK, name }),
  remove = noContent as Reply,
}: {
  projects?: Project[];
  rename?: (name: string) => Reply;
  remove?: Reply;
} = {}) {
  let list = projects;
  answers("get", "/api/v1/me", ok(makeUser()));
  answers("get", "/api/v1/projects/:id/labels", ok([]));
  answers("get", "/api/internal/home", ok(home()));
  server.use(
    http.get("/api/v1/projects", () => HttpResponse.json(list)),
    http.get("/api/internal/projects/:id/home", ({ params }) => {
      const p = list.find((x) => x.id === params.id);
      if (!p)
        return HttpResponse.json({ error: { code: "NOT_FOUND", message: "no" } }, { status: 404 });
      return HttpResponse.json(
        projectHome(
          [
            homeSection({ key: "ready", tasks: [inWork("Draft the plan"), inWork("Book a room")] }),
            homeSection({ key: "later", tasks: [inWork("Someday")] }),
          ],
          { project: p },
        ),
      );
    }),
  );
  const patches = answers("patch", "/api/v1/projects/:id", async () => {
    const body = JSON.parse(await Promise.resolve(patches[patches.length - 1].body)) as {
      name: string;
    };
    list = list.map((p) => (p.id === WORK_ID ? { ...p, name: body.name } : p));
    return rename(body.name)();
  });
  const deletes = answers("delete", "/api/v1/projects/:id", () => {
    list = list.filter((p) => p.id !== WORK_ID);
    return remove();
  });
  return { patches, deletes };
}

const actions = (name = "Work") =>
  screen.getByRole("button", { name: `Actions for the project “${name}”` });

async function show(
  id = WORK_ID,
  layout: Layout = "desktop",
  opts: Parameters<typeof serve>[0] = {},
) {
  const sent = serve(opts);
  const view = renderApp(`/projects/${id}`, { layout });
  await screen.findByRole("region", { name: "Ready" });
  return { ...view, ...sent, user: userEvent.setup() };
}

/** Chooses item in the open ⋮'s menu (desktop) or sheet (phone). */
async function choose(
  user: ReturnType<typeof userEvent.setup>,
  item: string,
  layout: Layout = "desktop",
) {
  await user.click(actions());
  const where =
    layout === "phone"
      ? await screen.findByRole("dialog", { name: "Actions for the project “Work”" })
      : await screen.findByRole("menu", { name: "Actions for the project “Work”" });
  await user.click(
    within(where).getByRole(layout === "phone" ? "button" : "menuitem", { name: item }),
  );
}

describe("a project's ⋮", () => {
  it("is beside the heading, outside it, with Rename… and Delete project…", async () => {
    const { user } = await show();
    const h1 = screen.getByRole("heading", { level: 1, name: "Work" });
    expect(h1).not.toContainElement(actions());
    expect(actions()).toHaveAttribute("aria-haspopup", "menu");
    await user.click(actions());
    const menu = await screen.findByRole("menu", { name: "Actions for the project “Work”" });
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((i) => i.textContent),
    ).toEqual(["Rename…", "Delete project…"]);
  });

  it("offers the personal project Rename… alone", async () => {
    const { user } = await show(PERSONAL_PROJECT_ID);
    await user.click(screen.getByRole("button", { name: "Actions for the project “Personal”" }));
    const menu = await screen.findByRole("menu", { name: "Actions for the project “Personal”" });
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((i) => i.textContent),
    ).toEqual(["Rename…"]);
  });

  it("renames in place of the heading, the name selected, and gives focus back to the ⋮", async () => {
    const { user, patches } = await show();
    await choose(user, "Rename…");
    const field = await screen.findByRole("textbox", { name: "Project name" });
    expect(field).toHaveValue("Work");
    expect(field).toHaveFocus();
    expect(field).toHaveProperty("selectionStart", 0);
    expect(field).toHaveProperty("selectionEnd", 4);
    // The heading still names the page, out of sight.
    expect(screen.getByRole("heading", { level: 1, name: "Work" })).toBeInTheDocument();
    await user.keyboard("Office{Enter}");
    await screen.findByRole("heading", { level: 1, name: "Office" });
    expect(screen.queryByRole("textbox", { name: "Project name" })).toBeNull();
    expect(JSON.parse(patches[0].body)).toEqual({ name: "Office" });
    await waitFor(() => expect(actions("Office")).toHaveFocus());
    await waitFor(() => expect(document.title).toBe("Office · Gray"));
  });

  it("sends nothing on Cancel or Escape, and gives focus back to the ⋮", async () => {
    const { user, patches } = await show();
    await choose(user, "Rename…");
    await user.type(await screen.findByRole("textbox", { name: "Project name" }), "x");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(actions()).toHaveFocus());
    await choose(user, "Rename…");
    await screen.findByRole("textbox", { name: "Project name" });
    await user.keyboard("{Escape}");
    await waitFor(() => expect(actions()).toHaveFocus());
    expect(patches).toEqual([]);
    expect(screen.getByRole("heading", { level: 1, name: "Work" })).toBeVisible();
  });

  it("asks before deleting, stating the open count; Cancel sends nothing", async () => {
    const { user, deletes } = await show();
    await choose(user, "Delete project…");
    const question = await screen.findByRole("alertdialog", {
      name: "Delete the project “Work”?",
    });
    expect(question).toHaveAccessibleDescription(
      "Its 3 open tasks go with it, with any completed ones, its labels and every comment on them. Nothing deleted can be brought back.",
    );
    expect(within(question).getByRole("button", { name: "Cancel" })).toHaveFocus();
    await user.click(within(question).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(deletes).toEqual([]);
    await waitFor(() => expect(actions()).toHaveFocus());
  });

  it("deletes, then goes to the Overview in the address's place, with a toast", async () => {
    const { user, deletes, router } = await show();
    const before = router.state.location.key;
    await choose(user, "Delete project…");
    const question = await screen.findByRole("alertdialog", {
      name: "Delete the project “Work”?",
    });
    await user.click(within(question).getByRole("button", { name: "Delete project" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
    expect(router.state.historyAction).toBe("REPLACE");
    expect(router.state.location.key).not.toBe(before);
    expect(deletes).toHaveLength(1);
    expect(deletes[0].url.pathname).toBe(`/api/v1/projects/${WORK_ID}`);
    const notifications = screen.getByRole("region", { name: /^Notifications/ });
    expect(
      await within(notifications).findByText("Deleted the project “Work”"),
    ).toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 1, name: "Project not found" })).toBeNull();
  });

  it("is a sheet of buttons on a phone", async () => {
    const { user } = await show(WORK_ID, "phone");
    await user.click(actions());
    const sheet = await screen.findByRole("dialog", { name: "Actions for the project “Work”" });
    expect(within(sheet).getByRole("button", { name: "Rename…" })).toBeInTheDocument();
    expect(within(sheet).getByRole("button", { name: "Delete project…" })).toBeInTheDocument();
  });
});

describe("accessibility", () => {
  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
  for (const theme of ["light", "dark"] as const) {
    it(`has no violations axe can find with the menu, the rename and the question (${theme})`, async () => {
      act(() => setMedia({ dark: theme === "dark" }));
      const { user } = await show();
      await user.click(actions());
      await screen.findByRole("menu");
      expect((await axe.run(document.body, options)).violations).toEqual([]);
      await user.keyboard("{Escape}");
      await choose(user, "Rename…");
      await screen.findByRole("textbox", { name: "Project name" });
      expect((await axe.run(document.body, options)).violations).toEqual([]);
      await user.keyboard("{Escape}");
      await choose(user, "Delete project…");
      await screen.findByRole("alertdialog");
      expect((await axe.run(document.body, options)).violations).toEqual([]);
    });
  }
});
