import { fireEvent, screen, within } from "@testing-library/react";
import { http } from "msw";

import type { Task } from "@/api/types.gen";
import { project, task as makeTask, user as makeUser } from "@/test/fixtures";
import { gray, timeout } from "@/test/http";
import { server } from "@/test/server";
import { fakeClockForScreens, settle, settleSteps } from "@/test/task-panel";
import { brief, label, openPanel, toastTexts, where } from "@/test/task-pieces";

// The Project row: a picker of the
// caller's projects, with a field to filter them. A move takes the task's labels off, since labels
// belong to a project (ops.MoveTask retires every label link), so the panel
// warns first, naming them, and says after which the server removed. A move
// is sent once (not repeatable) and is not shown before it is answered.

fakeClockForScreens();

const ME = makeUser({ today: "2026-12-03" });
const HOME = project({ name: "Home" });
const WORK = project({ name: "Work" });
const HEALTH = label("health", HOME);
const PHONE = label("phone", HOME);

const LABELLED = makeTask({
  title: "Pay rent",
  project_id: HOME.id,
  project_name: "Home",
  labels: ["health", "phone"],
  label_ids: [HEALTH.id, PHONE.id],
});
const BARE = { ...LABELLED, labels: [], label_ids: [] };

async function open(t: Task = LABELLED) {
  return openPanel(t, { me: ME, projects: [HOME, WORK], labels: [HEALTH, PHONE] });
}

// hidden: a modal dialog hides the rest of the page from the accessibility tree while open.
const select = () => screen.getByRole("listbox", { name: "Project", hidden: true });
const filterField = () => screen.getByRole("combobox", { name: "Filter projects" });
const noPicker = () => screen.queryByRole("dialog", { name: "Project" }) === null;
/** The option the keys are on. */
const onOption = () =>
  document.getElementById(filterField().getAttribute("aria-activedescendant") ?? "");
const dialog = () => screen.getByRole("alertdialog", { name: "Move to Work?" });
const noDialog = () => screen.queryByRole("alertdialog") === null;
const chipCount = () =>
  document.querySelector("[data-labels]")?.querySelectorAll("[data-chip]").length ?? 0;

// The row's value: a button named "Project: <name>, change", as every field's.
const valueButton = () =>
  screen.getByRole("button", { name: /^Project: .*, change$/, hidden: true });
/** Whether the row shows the task in project name. */
const shows = (name: string) =>
  valueButton().getAttribute("aria-label") === `Project: ${name}, change`;

/** Opens the row's picker from its value, unless it is open. */
async function openSelect(user: Awaited<ReturnType<typeof open>>["user"]) {
  if (noPicker()) await user.click(valueButton());
  await settle(() => screen.queryByRole("listbox", { name: "Project", hidden: true }) !== null);
  return select();
}

async function choose(user: Awaited<ReturnType<typeof open>>["user"], name: string) {
  await openSelect(user);
  await settle(() => within(select()).queryByRole("option", { name }) !== null);
  await user.click(within(select()).getByRole("option", { name }));
}

describe("the Project row", () => {
  it("shows the project as a button that opens a picker of the caller's projects, the task's checked", async () => {
    const { user } = await open();
    expect(shows("Home")).toBe(true);
    expect(noPicker()).toBe(true);
    await openSelect(user);
    expect(filterField()).toHaveFocus();
    await settle(() => within(select()).queryAllByRole("option").length === 3);
    // The last makes a project, rather than being one (see "a new project").
    expect(
      within(select())
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Home", "Work", "New project…"]);
    expect(within(select()).getByRole("option", { name: "Home" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(onOption()).toHaveTextContent("Home");
  });

  it("lists the task's project, checked, when the projects read do not", async () => {
    const { user } = await openPanel(BARE, { me: ME, projects: [WORK], labels: [] });
    await openSelect(user);
    await settle(() => within(select()).queryAllByRole("option").length === 3);
    expect(
      within(select())
        .getAllByRole("option")
        .map((o) => [o.textContent, o.getAttribute("aria-selected")]),
    ).toEqual([
      ["Home", "true"],
      ["Work", "false"],
      ["New project…", "false"],
    ]);
  });

  it("filters the projects by name as it is typed in, keeping New project…", async () => {
    const { user } = await open();
    await openSelect(user);
    await settle(() => within(select()).queryAllByRole("option").length === 3);
    await user.type(filterField(), "wo");
    expect(
      within(select())
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Work", "New project…"]);
    expect(onOption()).toHaveTextContent("Work");
    await user.type(filterField(), "x");
    expect(screen.getByText("No project has that name.")).toBeInTheDocument();
    expect(
      within(select())
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["New project…"]);
  });

  it("closes the picker unchanged on Escape, focus back on the value, the panel open", async () => {
    const { srv, user } = await open();
    await openSelect(user);
    await user.keyboard("{Escape}");
    await settle(noPicker);
    expect(valueButton()).toHaveFocus();
    expect(where()).toBe(`/task/${LABELLED.id}`);
    expect(srv.writes()).toEqual([]);
  });
});

describe("by keyboard", () => {
  /** The picker open, its projects listed. */
  async function listed(user: Awaited<ReturnType<typeof open>>["user"]) {
    await openSelect(user);
    await settle(() => within(select()).queryAllByRole("option").length === 3);
  }

  it("moves through the projects with the arrows, moving nothing, and moves to the one it is on with Enter", async () => {
    const { srv, user } = await open(BARE);
    await listed(user);
    await user.keyboard("{ArrowDown}"); // Work
    expect(onOption()).toHaveTextContent("Work");
    expect(filterField()).toHaveFocus();
    await settleSteps();
    expect(srv.writes()).toEqual([]);
    await user.keyboard("{Enter}");
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()).toEqual([`POST move {"project_id":"${WORK.id}"}`]);
    expect(toastTexts()).toEqual(["Moved to Work"]);
    await settle(() => shows("Work"));
    expect(valueButton()).toHaveAccessibleName("Project: Work, change");
  });

  it("asks first on Enter for a task with labels, naming them", async () => {
    const { srv, user } = await open();
    await listed(user);
    await user.keyboard("{ArrowDown}");
    await settleSteps();
    expect(noDialog()).toBe(true);
    await user.keyboard("{Enter}");
    await settle(() => !noDialog());
    expect(dialog()).toHaveTextContent("health, phone");
    expect(srv.writes()).toEqual([]);
  });

  it("moves nothing on Escape after the arrows moved", async () => {
    const { srv, user } = await open(BARE);
    await listed(user);
    await user.keyboard("{ArrowDown}{Escape}");
    await settle(noPicker);
    expect(valueButton()).toHaveFocus();
    expect(shows("Home")).toBe(true);
    await settleSteps();
    expect(srv.writes()).toEqual([]);
  });

  it("moves to what the filter leaves on Enter", async () => {
    const { srv, user } = await open(BARE);
    await listed(user);
    await user.type(filterField(), "work{Enter}");
    await settle(() => srv.writes().length === 1);
    expect(srv.writes()).toEqual([`POST move {"project_id":"${WORK.id}"}`]);
  });
});

describe("moving a task with labels", () => {
  it("asks first, naming the labels, with Cancel focused, and sends nothing yet", async () => {
    const { srv, user } = await open();
    await choose(user, "Work");
    await settle(() => !noDialog());
    expect(dialog()).toHaveAccessibleDescription(
      "Its labels (health, phone) will be removed, since labels belong to a project.",
    );
    expect(within(dialog()).getByRole("button", { name: "Cancel" })).toHaveFocus();
    expect(srv.writes()).toEqual([]);
    // The row still shows where the task is.
    expect(shows("Home")).toBe(true);
  });

  it("sends nothing on Cancel, and gives focus back to the row's value", async () => {
    const { srv, user } = await open();
    await choose(user, "Work");
    await settle(() => !noDialog());
    await user.click(within(dialog()).getByRole("button", { name: "Cancel" }));
    await settle(noDialog);
    await settleSteps();
    expect(srv.writes()).toEqual([]);
    expect(shows("Home")).toBe(true);
    expect(valueButton()).toHaveFocus();
  });

  it("sends nothing on Escape, which closes the dialog and not the panel", async () => {
    const { srv, user } = await open();
    await choose(user, "Work");
    await settle(() => !noDialog());
    await user.keyboard("{Escape}");
    await settle(noDialog);
    await settleSteps();
    expect(srv.writes()).toEqual([]);
    expect(screen.getByRole("complementary", { name: "Pay rent" })).toBeInTheDocument();
    expect(where()).toBe(`/task/${LABELLED.id}`);
  });

  it("sends nothing on Enter, Cancel being the default", async () => {
    const { srv, user } = await open();
    await choose(user, "Work");
    await settle(() => !noDialog());
    await user.keyboard("{Enter}");
    await settle(noDialog);
    await settleSteps();
    expect(srv.writes()).toEqual([]);
  });

  it("moves on Move, once, and says which labels the server removed", async () => {
    const { srv, user, homes } = await open();
    await settle(() => homes.length === 1);
    srv.hold("POST move");
    await choose(user, "Work");
    await settle(() => !noDialog());
    await user.click(within(dialog()).getByRole("button", { name: "Move" }));
    await settle(() => srv.writes().length === 1);
    expect(srv.writes()).toEqual([`POST move {"project_id":"${WORK.id}"}`]);
    // Not shown before it is answered: a move is not repeatable. The row
    // says it is moving, and a status says so to a screen reader.
    expect(shows("Moving to Work…")).toBe(true);
    expect(chipCount()).toBe(2);
    expect(screen.getByText("Moving to Work…", { selector: "[role=status]" })).toBeInTheDocument();

    srv.release("POST move");
    await settle(() => toastTexts().length === 1);
    expect(toastTexts()).toEqual(["Moved to Work / Removed labels: health, phone"]);
    await settle(() => shows("Work") && chipCount() === 0);
    await settle(() => homes.length === 2);
    expect(srv.writes()).toHaveLength(1);
  });

  it("names the labels the server removed, not the ones the screen had", async () => {
    const { srv, user } = await open(BARE);
    // Elsewhere, a label is put on the task after the panel read it.
    srv.task = { ...LABELLED, labels: ["phone"], label_ids: [PHONE.id] };
    await choose(user, "Work");
    // No labels on screen: it moves at once.
    await settle(() => toastTexts().length === 1);
    expect(toastTexts()).toEqual(["Moved to Work / Removed labels: phone"]);
  });
});

describe("moving a task without labels", () => {
  it("moves at once, without asking", async () => {
    const { srv, user } = await open(BARE);
    await choose(user, "Work");
    await settle(() => toastTexts().length === 1);
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(srv.writes()).toEqual([`POST move {"project_id":"${WORK.id}"}`]);
    expect(toastTexts()).toEqual(["Moved to Work"]);
    await settle(() => shows("Work"));
  });

  it("does nothing for the project it is in", async () => {
    const { srv, user } = await open(BARE);
    await choose(user, "Home");
    await settleSteps();
    expect(srv.writes()).toEqual([]);
    expect(toastTexts()).toEqual([]);
  });
});

describe("a move that fails", () => {
  it("is sent once on a timeout, says it may or may not have been made, and reads the task again", async () => {
    const { srv, user, homes } = await open(BARE);
    await settle(() => homes.length === 1);
    srv.refuseNext("POST move", timeout);
    await choose(user, "Work");
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()).toHaveLength(1);
    expect(toastTexts()).toEqual([
      "Gray didn't confirm it; the task may or may not have been moved.",
    ]);
    await settle(() => srv.reads(`/api/v1/tasks/${BARE.id}`) === 2 && homes.length >= 2);
    expect(shows("Home")).toBe(true);
  });

  it("says so when the project is gone, and lists the projects as they are now", async () => {
    const { srv, user } = await open(BARE);
    await openSelect(user);
    await settle(() => within(select()).queryByRole("option", { name: "Work" }) !== null);
    srv.projects = [HOME]; // Work deleted elsewhere: the move is answered 404
    await choose(user, "Work");
    await settle(() => toastTexts().length === 1);
    expect(toastTexts()).toEqual(["Couldn't move the task / That project is no longer there."]);
    expect(srv.reads("/api/v1/projects")).toBe(2);
    await openSelect(user);
    await settle(() => within(select()).queryByRole("option", { name: "Work" }) === null);
    expect(where()).toBe(`/task/${BARE.id}`);
  });

  it("says only that the task is gone when the 404 was the task's: one toast, and the panel closes", async () => {
    const { srv, user } = await open(BARE);
    await openSelect(user);
    await settle(() => within(select()).queryByRole("option", { name: "Work" }) !== null);
    srv.task = null; // deleted elsewhere: the move, then the read after it, are answered 404
    await choose(user, "Work");
    await settle(() => where() === "/");
    await settleSteps();
    expect(toastTexts()).toEqual(["That task was deleted, or the link is out of date."]);
  });

  it("says the project or the task is gone when the projects cannot be read to tell which", async () => {
    const { srv, user } = await open(BARE);
    await openSelect(user);
    await settle(() => within(select()).queryByRole("option", { name: "Work" }) !== null);
    srv.refuseNext("POST move", gray(404, "NOT_FOUND", "Not found"));
    server.use(http.get("/api/v1/projects", () => gray(500, "DATABASE_ERROR", "database error")()));
    await choose(user, "Work");
    await settle(() => toastTexts().length === 1);
    expect(toastTexts()).toEqual([
      "Couldn't move the task / The project, or the task, is no longer there.",
    ]);
  });

  it("shows a refusal's message", async () => {
    const { srv, user } = await open(BARE);
    srv.refuseNext("POST move", gray(409, "CONFLICT", "Changed meanwhile"));
    await choose(user, "Work");
    await settle(() => toastTexts().length === 1);
    expect(toastTexts()).toEqual(["Changed meanwhile"]);
    expect(shows("Home")).toBe(true);
  });
});

describe("with the task's other edits", () => {
  it("waits for a title edit made first, and keeps it", async () => {
    const { srv, user } = await open(BARE);
    srv.hold("PATCH");
    await user.click(screen.getByRole("button", { name: "Title: Pay rent, change" }));
    await user.type(screen.getByRole("textbox", { name: "Title" }), "!{Enter}");
    await settle(() => srv.writes().length === 1);
    await choose(user, "Work");
    await brief();
    expect(srv.writes()).toEqual(['PATCH {"title":"Pay rent!"}']);

    srv.release("PATCH");
    await settle(() => srv.writes().length === 2);
    expect(srv.writes()[1]).toBe(`POST move {"project_id":"${WORK.id}"}`);
    await settle(() => toastTexts().length === 1 && shows("Work"));
    expect(screen.getByRole("button", { name: "Title: Pay rent!, change" })).toBeInTheDocument();
  });

  it("names the labels a label change still on its way will have put on", async () => {
    const { srv, user } = await open(BARE);
    srv.hold("PUT labels");
    await user.click(screen.getByRole("button", { name: /^Labels: .*, change$|^Add a label$/ }));
    await settle(() => screen.queryByRole("checkbox", { name: "phone" }) !== null);
    await user.click(screen.getByRole("checkbox", { name: "phone" }));
    await user.keyboard("{Escape}");
    // The popover closes, and gives focus back to the Labels row's value, before
    // the next click a person could make.
    await brief();
    await choose(user, "Work");
    await settle(() => !noDialog());
    expect(dialog()).toHaveAccessibleDescription(
      "Its labels (phone) will be removed, since labels belong to a project.",
    );
    await user.click(within(dialog()).getByRole("button", { name: "Move" }));
    await brief();
    expect(srv.writes()).toHaveLength(1);
    srv.release("PUT labels");
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()[1]).toBe(`POST move {"project_id":"${WORK.id}"}`);
    expect(toastTexts()).toEqual(["Moved to Work / Removed labels: phone"]);
  });
});

// A new project from the Project select: its last
// option, "New project…", opens a field for the name
// in the select's place; it is never a move. Add makes the project, a
// create sent once, and then the move goes as a choice of any project
// does: for a task with labels, through the same question that names the
// labels it removes; Cancel there leaves the project made and the task
// where it was, and says so.
describe("a new project", () => {
  const nameField = () =>
    screen.getByRole("textbox", { name: "Name of the new project", hidden: true });
  const noForm = () =>
    screen.queryByRole("textbox", { name: "Name of the new project", hidden: true }) === null;
  const madeId = (srv: { projects: { id: string; name: string }[] }, name: string) =>
    srv.projects.find((p) => p.name === name)?.id;

  async function listed(user: Awaited<ReturnType<typeof open>>["user"]) {
    await openSelect(user);
    await settle(() => within(select()).queryByRole("option", { name: "New project…" }) !== null);
  }

  it("is the picker's last choice", async () => {
    const { user } = await open();
    await listed(user);
    expect(
      within(select())
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Home", "Work", "New project…"]);
  });

  it("opens a labelled field on a choice by the pointer, moving nothing, with focus in it", async () => {
    const { srv, user } = await open(BARE);
    await choose(user, "New project…");
    await settle(() => !noForm());
    expect(nameField()).toHaveFocus();
    expect(screen.queryByRole("listbox", { name: "Project" })).toBeNull();
    await settleSteps();
    expect(srv.writes()).toEqual([]);
    expect(toastTexts()).toEqual([]);
  });

  it("is reached by the arrows, and opens the field on Enter", async () => {
    const { srv, user } = await open(BARE);
    await listed(user);
    await user.keyboard("{ArrowDown}{ArrowDown}"); // Work, New project…
    expect(onOption()).toHaveTextContent("New project…");
    expect(noForm()).toBe(true);
    await user.keyboard("{Enter}");
    await settle(() => !noForm());
    expect(nameField()).toHaveFocus();
    await settleSteps();
    expect(srv.writes()).toEqual([]);
  });

  it("goes back to the projects on Escape, and on Cancel, sending nothing, the panel open", async () => {
    const { srv, user } = await open(BARE);
    await choose(user, "New project…");
    await settle(() => !noForm());
    await user.type(nameField(), "Garden");
    await user.keyboard("{Escape}");
    await settle(() => !noPicker() && noForm());
    await settle(() => document.activeElement === filterField());
    expect(
      screen.getByRole("complementary", { name: "Pay rent", hidden: true }),
    ).toBeInTheDocument();
    expect(where()).toBe(`/task/${BARE.id}`);

    await choose(user, "New project…");
    await settle(() => !noForm());
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await settle(() => !noPicker() && noForm());
    // Escape now closes the picker, focus back on the value.
    await user.keyboard("{Escape}");
    await settle(noPicker);
    expect(valueButton()).toHaveFocus();
    await settleSteps();
    expect(srv.writes()).toEqual([]);
  });

  it("checks the name as the server would before anything is sent", async () => {
    const { srv, user } = await open(BARE);
    await choose(user, "New project…");
    await settle(() => !noForm());
    await user.type(nameField(), "   {Enter}");
    expect(screen.getByRole("alert")).toHaveTextContent("Give the project a name.");
    await settleSteps();
    expect(srv.writes()).toEqual([]);
  });

  it("makes the project, once, then asks before moving a task with labels, naming them", async () => {
    const { srv, user } = await open();
    await choose(user, "New project…");
    await settle(() => !noForm());
    await user.type(nameField(), " Garden {Enter}");
    await settle(() => screen.queryByRole("alertdialog") !== null);
    const garden = screen.getByRole("alertdialog", { name: "Move to Garden?" });
    expect(garden).toHaveAccessibleDescription(
      "Its labels (health, phone) will be removed, since labels belong to a project.",
    );
    expect(within(garden).getByRole("button", { name: "Cancel" })).toHaveFocus();
    // Made, and not moved: the move waits for the answer.
    await settleSteps();
    expect(srv.writes()).toEqual([`POST projects {"name":"Garden"}`]);
    expect(shows("Home")).toBe(true);

    await user.click(within(garden).getByRole("button", { name: "Move" }));
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()).toEqual([
      `POST projects {"name":"Garden"}`,
      `POST move {"project_id":"${madeId(srv, "Garden")}"}`,
    ]);
    expect(toastTexts()).toEqual(["Moved to Garden / Removed labels: health, phone"]);
    await settle(() => shows("Garden"));
  });

  it("leaves the project made and the task where it was on Cancel, and says so", async () => {
    const { srv, user } = await open();
    await choose(user, "New project…");
    await settle(() => !noForm());
    await user.type(nameField(), "Garden{Enter}");
    await settle(() => screen.queryByRole("alertdialog") !== null);
    await user.click(
      within(screen.getByRole("alertdialog")).getByRole("button", { name: "Cancel" }),
    );
    await settle(noDialog);
    await settle(() => toastTexts().length === 1);
    expect(toastTexts()).toEqual(["Created the project “Garden” / The task stays in Home."]);
    expect(valueButton()).toHaveFocus();
    await settleSteps();
    expect(srv.writes()).toEqual([`POST projects {"name":"Garden"}`]);
    expect(shows("Home")).toBe(true);
    // It is there to choose, without reading the projects again.
    await openSelect(user);
    expect(within(select()).getByRole("option", { name: "Garden" })).toBeInTheDocument();
    expect(srv.reads("/api/v1/projects")).toBe(1);
  });

  it("moves a task without labels at once once made, as a choice of any project does", async () => {
    const { srv, user } = await open(BARE);
    await choose(user, "New project…");
    await settle(() => !noForm());
    await user.type(nameField(), "Garden{Enter}");
    await settle(() => toastTexts().length === 1);
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(srv.writes()).toEqual([
      `POST projects {"name":"Garden"}`,
      `POST move {"project_id":"${madeId(srv, "Garden")}"}`,
    ]);
    expect(toastTexts()).toEqual(["Moved to Garden"]);
    await settle(() => shows("Garden"));
  });

  it("sends a create once when its outcome is unknown, says so, reads the projects again and moves nothing", async () => {
    const { srv, user } = await open(BARE);
    srv.refuseNext("POST projects", timeout);
    await choose(user, "New project…");
    await settle(() => !noForm());
    await user.type(nameField(), "Garden{Enter}");
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Gray didn't confirm the project was created; it may or may not have been. Check the list of projects before adding it again.",
    );
    await settleSteps();
    expect(srv.writes()).toEqual([`POST projects {"name":"Garden"}`]);
    expect(srv.reads("/api/v1/projects")).toBe(2);
    // The form stays, with the name, for another try once the list is checked.
    expect(nameField()).toHaveValue("Garden");
    expect(srv.task?.project_id).toBe(HOME.id);
    expect(toastTexts()).toEqual([]);
  });

  it("sends one create for two Enters in one moment", async () => {
    const { srv, user } = await open(BARE);
    srv.hold("POST projects");
    await choose(user, "New project…");
    await settle(() => !noForm());
    await user.type(nameField(), "Garden");
    fireEvent.keyDown(nameField(), { key: "Enter" });
    fireEvent.keyDown(nameField(), { key: "Enter" });
    await user.click(screen.getByRole("button", { name: "Add project" }));
    await brief();
    expect(srv.writes()).toEqual([`POST projects {"name":"Garden"}`]);
    srv.release("POST projects");
    await settle(() => toastTexts().length === 1);
    expect(srv.writes().filter((w) => w.startsWith("POST projects"))).toHaveLength(1);
  });

  it("works on a phone: the picker's choice opens the field, with 44 px targets", async () => {
    const { srv, user } = await openPanel(BARE, {
      me: ME,
      projects: [HOME, WORK],
      labels: [HEALTH, PHONE],
      layout: "phone",
    });
    await choose(user, "New project…");
    await settle(() => !noForm());
    expect(nameField()).toHaveClass("min-h-11");
    expect(screen.getByRole("button", { name: "Add project" })).toHaveClass("min-h-11");
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveClass("min-h-11");
    await user.type(nameField(), "Garden{Enter}");
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()[1]).toBe(`POST move {"project_id":"${madeId(srv, "Garden")}"}`);
  });
});
