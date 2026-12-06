import { act, screen, within } from "@testing-library/react";
import { http } from "msw";

import { PROJECT_UNKNOWN } from "@/features/pickers/create";
import { PERSONAL_NOTE } from "@/features/manage/projects-section";
import { choose, renderManage, where } from "@/features/manage/test-server";
import { project } from "@/test/fixtures";
import { gray, timeout } from "@/test/http";
import { fakeClockForScreens, settle } from "@/test/task-panel";
import { toastTexts } from "@/test/task-pieces";

// Manage's Projects (phase 2 design 6.8, 7.1): the rows in the rail's
// order with their open counts, each project's ⋮, a new project, a rename
// in place, and a delete that asks first, stating the open tasks, with no
// Undo. Focus goes back to the ⋮ after a rename, to "New project" after a
// create, and to the next row's ⋮ after a delete.

fakeClockForScreens();

// The personal project made after another: it is listed first all the same.
const home = project({ name: "Home", created_at: "2026-11-01T09:00:00Z" });
const personal = project({
  name: "Personal",
  is_personal: true,
  created_at: "2026-11-02T09:00:00Z",
});
const work = project({ name: "Work", created_at: "2026-11-03T09:00:00Z" });
const side = project({ name: "Side project", created_at: "2026-11-04T09:00:00Z" });

function world() {
  return {
    projects: [home, personal, work, side],
    counts: [
      { project_id: personal.id, count: 6 },
      { project_id: work.id, count: 3 },
      { project_id: side.id, count: 1 },
    ],
  };
}

const projects = () => screen.getByRole("region", { name: "Projects" });
const rows = () => within(projects()).getAllByRole("listitem");
const more = (name: string) =>
  within(projects()).getByRole("button", { name: `Actions for the project “${name}”` });
const status = () => within(projects()).getByRole("status");
const question = () => screen.getByRole("alertdialog");

describe("the rows", () => {
  it("list the personal project first, then by creation, each a link to its screen with its open count", async () => {
    await renderManage(world());
    const links = rows().map((r) => within(r).getByRole("link"));
    expect(links.map((l) => l.textContent)).toEqual(["Personal", "Home", "Work", "Side project"]);
    expect(links[2]).toHaveAttribute("href", `/projects/${work.id}`);
    expect(rows().map((r) => r.textContent)).toEqual([
      `Personal${PERSONAL_NOTE}6 open`,
      "Home0 open",
      "Work3 open",
      "Side project1 open",
    ]);
    expect(PERSONAL_NOTE).toBe("Your default project · can't be deleted");
  });

  it("show no count while the Overview's data cannot be read", async () => {
    await renderManage(world(), {
      handlers: [http.get("/api/internal/home", () => gray(500, "DATABASE_ERROR", "x")())],
    });
    expect(rows().map((r) => r.textContent)).toEqual([
      `Personal${PERSONAL_NOTE}`,
      "Home",
      "Work",
      "Side project",
    ]);
  });

  it("go to a project's screen by its link", async () => {
    const { user } = await renderManage(world());
    await user.click(within(projects()).getByRole("link", { name: "Work" }));
    expect(where()).toBe(`/projects/${work.id}`);
  });

  it("each have a ⋮ named for the project, drawn always: Rename… and Delete project…, the personal project's Rename… alone", async () => {
    const { user } = await renderManage(world());
    expect(more("Work")).toHaveAttribute("aria-haspopup", "menu");
    await user.click(more("Work"));
    const menu = screen.getByRole("menu", { name: "Actions for the project “Work”" });
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((i) => i.textContent),
    ).toEqual(["Rename…", "Delete project…"]);
    await user.keyboard("{Escape}");
    await user.click(more("Personal"));
    expect(
      within(screen.getByRole("menu"))
        .getAllByRole("menuitem")
        .map((i) => i.textContent),
    ).toEqual(["Rename…"]);
  });
});

describe("a new project", () => {
  it("is the pickers' form in the place of New project, and the new row, announced, focus back on New project", async () => {
    const { user, srv } = await renderManage(world());
    await user.click(within(projects()).getByRole("button", { name: "New project" }));
    const field = screen.getByRole("textbox", { name: "Name of the new project" });
    expect(field).toHaveFocus();
    expect(
      within(projects())
        .getAllByRole("button")
        .filter((b) => ["Add project", "Cancel"].includes(b.textContent ?? ""))
        .map((b) => b.textContent),
    ).toEqual(["Add project", "Cancel"]);
    await user.type(field, "Garden{Enter}");
    await settle(() => within(projects()).queryByRole("link", { name: "Garden" }) !== null);
    expect(srv.writes()).toEqual([`POST /projects {"name":"Garden"}`]);
    expect(rows().at(-1)).toHaveTextContent("Garden0 open");
    expect(status()).toHaveTextContent("Created the project “Garden”.");
    expect(status().querySelector("bdi")).toHaveTextContent("Garden");
    expect(within(projects()).getByRole("button", { name: "New project" })).toHaveFocus();
    // Its labels are none, and Labels shows it.
    const labels = screen.getByRole("region", { name: "Labels" });
    expect(within(labels).getByRole("group", { name: "Garden" })).toBeInTheDocument();
  });

  it("warns, quietly, of a name another project has in any case, and lets it through", async () => {
    const { user, srv } = await renderManage(world());
    await user.click(within(projects()).getByRole("button", { name: "New project" }));
    const field = screen.getByRole("textbox", { name: "Name of the new project" });
    await user.type(field, "WORK");
    expect(within(projects()).getByText(/You have another project named/)).toHaveTextContent(
      "You have another project named “Work”.",
    );
    expect(field).toHaveAccessibleDescription("You have another project named “Work”.");
    expect(screen.queryByRole("alert")).toBeNull();
    await user.keyboard("{Enter}");
    await settle(() => srv.writes().length === 1);
    expect(srv.writes()).toEqual([`POST /projects {"name":"WORK"}`]);
  });

  it("says beside the field when Gray did not confirm it, and reads the projects again", async () => {
    const { user, srv } = await renderManage(world());
    srv.refuseNext("POST projects", timeout);
    await user.click(within(projects()).getByRole("button", { name: "New project" }));
    await user.type(
      screen.getByRole("textbox", { name: "Name of the new project" }),
      "Garden{Enter}",
    );
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent(PROJECT_UNKNOWN);
    expect(srv.writes()).toHaveLength(1);
    await settle(() => srv.reads("/api/v1/projects") === 2);
  });
});

describe("a rename", () => {
  it("puts the name in a field in its row, selected, then Save sends it, and focus goes back to the ⋮", async () => {
    const { user, srv } = await renderManage(world());
    await choose(user, "Actions for the project “Home”", "Rename…");
    const field = screen.getByRole("textbox", { name: "Project name" }) as HTMLInputElement;
    expect(field).toHaveFocus();
    expect(field).toHaveValue("Home");
    expect([field.selectionStart, field.selectionEnd]).toEqual([0, 4]);
    expect(rows()[1]).toContainElement(field);
    await user.keyboard("Office");
    await user.click(within(projects()).getByRole("button", { name: "Save" }));
    await settle(() => within(projects()).queryByRole("link", { name: "Office" }) !== null);
    expect(srv.writes()).toEqual([`PATCH /projects/${home.id} {"name":"Office"}`]);
    expect(more("Office")).toHaveFocus();
    expect(status()).toHaveTextContent("Renamed the project “Home” to “Office”.");
    // Its row stays where it was: projects are listed by when they were made.
    expect(rows().map((r) => within(r).getByRole("link").textContent)).toEqual([
      "Personal",
      "Office",
      "Work",
      "Side project",
    ]);
  });

  it("warns of another project's name as it is typed, but not of its own", async () => {
    const { user } = await renderManage(world());
    await choose(user, "Actions for the project “Home”", "Rename…");
    const field = screen.getByRole("textbox", { name: "Project name" });
    await user.keyboard("home");
    expect(within(projects()).queryByText(/You have another project/)).toBeNull();
    await user.clear(field);
    await user.type(field, "side PROJECT");
    expect(field).toHaveAccessibleDescription("You have another project named “Side project”.");
  });

  it("says the server's refusal beside the field, the form open", async () => {
    const { user, srv } = await renderManage(world());
    srv.refuseNext(
      "PATCH project",
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { name: ["name must be at most 100 characters"] },
      }),
    );
    await choose(user, "Actions for the project “Home”", "Rename…");
    await user.keyboard("Office{Enter}");
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent("name must be at most 100 characters");
    expect(screen.getByRole("textbox", { name: "Project name" })).toHaveValue("Office");
  });

  it("sends nothing on Cancel, and gives focus back to the ⋮", async () => {
    const { user, srv } = await renderManage(world());
    await choose(user, "Actions for the project “Work”", "Rename…");
    await user.keyboard("Office");
    await user.click(within(projects()).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("textbox", { name: "Project name" })).toBeNull();
    expect(more("Work")).toHaveFocus();
    expect(srv.writes()).toEqual([]);
  });

  it("says in a toast when the project was deleted elsewhere, and takes its row away", async () => {
    const { user, srv } = await renderManage(world());
    await choose(user, "Actions for the project “Work”", "Rename…");
    srv.projects = srv.projects.filter((p) => p.id !== work.id);
    await user.keyboard("Office{Enter}");
    await settle(() => within(projects()).queryByRole("link", { name: "Work" }) === null);
    expect(toastTexts()).toEqual(["The project “Work” was already deleted."]);
    expect(more("Side project")).toHaveFocus();
  });
});

describe("a delete", () => {
  it.each([
    [
      "Work",
      "Its 3 open tasks go with it, with any completed ones, its labels and every comment on them. Nothing deleted can be brought back.",
    ],
    [
      "Side project",
      "Its open task goes with it, with any completed ones, its labels and every comment on them. Nothing deleted can be brought back.",
    ],
    [
      "Home",
      "It has no open tasks. Any completed ones go with it, with its labels and their comments. Nothing deleted can be brought back.",
    ],
  ])("asks first, stating %s's open tasks, Cancel focused", async (name, description) => {
    const { user } = await renderManage(world());
    await choose(user, `Actions for the project “${name}”`, "Delete project…");
    expect(question()).toHaveAccessibleName(`Delete the project “${name}”?`);
    expect(question()).toHaveAccessibleDescription(description);
    expect(within(question()).getByRole("button", { name: "Cancel" })).toHaveFocus();
    expect(within(question()).getByRole("button", { name: "Delete project" })).toHaveClass(
      "text-warn",
    );
  });

  it("says all its tasks go when the open count could not be read", async () => {
    const { user } = await renderManage(world(), {
      handlers: [http.get("/api/internal/home", () => gray(500, "DATABASE_ERROR", "x")())],
    });
    await choose(user, "Actions for the project “Work”", "Delete project…");
    expect(question()).toHaveAccessibleDescription(
      "All its tasks go with it, with its labels and every comment on them. Nothing deleted can be brought back.",
    );
  });

  it("sends nothing on Cancel, and gives focus back to the ⋮", async () => {
    const { user, srv } = await renderManage(world());
    await choose(user, "Actions for the project “Work”", "Delete project…");
    await user.click(within(question()).getByRole("button", { name: "Cancel" }));
    // Radix gives focus back on a timer of its own.
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(more("Work")).toHaveFocus();
    expect(srv.writes()).toEqual([]);
  });

  it("sends one DELETE, takes the row away with no Undo, says so, and puts focus on the next row's ⋮", async () => {
    const { user, srv } = await renderManage(world());
    await choose(user, "Actions for the project “Work”", "Delete project…");
    await user.click(within(question()).getByRole("button", { name: "Delete project" }));
    await settle(() => within(projects()).queryByRole("link", { name: "Work" }) === null);
    expect(srv.writes()).toEqual([`DELETE /projects/${work.id}`]);
    expect(more("Side project")).toHaveFocus();
    expect(status()).toHaveTextContent("Deleted the project “Work”.");
    expect(toastTexts()).toEqual([]);
    expect(screen.queryByRole("button", { name: /Undo/ })).toBeNull();
    // Gone from Labels too.
    const labels = screen.getByRole("region", { name: "Labels" });
    expect(within(labels).queryByRole("group", { name: "Work" })).toBeNull();
  });

  it("puts focus on the row before when the last is deleted", async () => {
    const { user } = await renderManage(world());
    await choose(user, "Actions for the project “Side project”", "Delete project…");
    await user.click(within(question()).getByRole("button", { name: "Delete project" }));
    await settle(() => within(projects()).queryByRole("link", { name: "Side project" }) === null);
    expect(more("Work")).toHaveFocus();
  });

  it("says in a toast that it may or may not have been deleted when Gray did not confirm it, never sending it again", async () => {
    const { user, srv } = await renderManage(world());
    srv.refuseNext("DELETE project", timeout);
    await choose(user, "Actions for the project “Work”", "Delete project…");
    await user.click(within(question()).getByRole("button", { name: "Delete project" }));
    await settle(() => toastTexts().length > 0);
    expect(toastTexts()).toEqual([
      "Gray didn't confirm it; the project may or may not have been deleted.",
    ]);
    expect(srv.writes()).toEqual([`DELETE /projects/${work.id}`]);
    expect(more("Work")).toHaveFocus();
  });

  it("shows the row as being deleted while it is on its way", async () => {
    const { user, srv } = await renderManage(world());
    srv.hold("DELETE project");
    await choose(user, "Actions for the project “Work”", "Delete project…");
    await user.click(within(question()).getByRole("button", { name: "Delete project" }));
    await settle(() => srv.writes().length === 1);
    const row = more("Work").closest("li");
    expect(row).toHaveTextContent("Deleting…");
    expect(row).toHaveAttribute("aria-busy", "true");
    srv.release("DELETE project");
    await settle(() => within(projects()).queryByRole("link", { name: "Work" }) === null);
  });
});

describe("on a phone", () => {
  it("gives each ⋮ a 44 px target, whose menu is a sheet of the same name", async () => {
    const { user } = await renderManage(world(), { layout: "phone" });
    expect(more("Work")).toHaveClass("size-11");
    expect(more("Work")).toHaveAttribute("aria-haspopup", "dialog");
    await user.click(more("Work"));
    const sheet = screen.getByRole("dialog", { name: "Actions for the project “Work”" });
    expect(within(sheet).getByRole("button", { name: "Delete project…" })).toHaveClass("min-h-11");
  });

  it("deletes through the sheet and the question", async () => {
    const { user, srv } = await renderManage(world(), { layout: "phone" });
    await choose(user, "Actions for the project “Work”", "Delete project…");
    await user.click(within(question()).getByRole("button", { name: "Delete project" }));
    await settle(() => srv.writes().length === 1);
    expect(srv.writes()).toEqual([`DELETE /projects/${work.id}`]);
  });
});
