import { fireEvent, screen, within } from "@testing-library/react";
import { http } from "msw";

import type { Task } from "@/api/types.gen";
import { resetToasts } from "@/features/task/notices";
import { project, task as makeTask, user as makeUser } from "@/test/fixtures";
import { gray, timeout } from "@/test/http";
import { server } from "@/test/server";
import { arrowOnClosedSelect, fakeClockForScreens, settle, settleSteps } from "@/test/task-panel";
import { brief, label, openPanel, toastTexts, where } from "@/test/task-pieces";

// The Project row (web design 6, "Edit"; plan Task 13): a native select of
// the caller's projects. A move takes the task's labels off, since labels
// belong to a project (ops.MoveTask retires every label link), so the panel
// warns first, naming them, and says after which the server removed. A move
// is sent once (not repeatable) and is not shown before it is answered.

fakeClockForScreens();
afterEach(() => resetToasts());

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
const select = () =>
  screen.getByRole<HTMLSelectElement>("combobox", { name: "Project", hidden: true });
const dialog = () => screen.getByRole("alertdialog", { name: "Move to Work?" });
const noDialog = () => screen.queryByRole("alertdialog") === null;
const chipCount = () =>
  document.querySelector("[data-labels]")?.querySelectorAll("[data-chip]").length;

// The row's value: a button named "Project: <name>, change", as every field's.
const valueButton = () =>
  screen.getByRole("button", { name: /^Project: .*, change$/, hidden: true });
/** Whether the row shows the task in project name. */
const shows = (name: string) =>
  valueButton().getAttribute("aria-label") === `Project: ${name}, change`;

/** Opens the row's select from its value, unless it is open. */
async function openSelect(user: Awaited<ReturnType<typeof open>>["user"]) {
  if (screen.queryByRole("combobox", { name: "Project", hidden: true }) === null) {
    await user.click(valueButton());
  }
  return select();
}

async function choose(user: Awaited<ReturnType<typeof open>>["user"], name: string) {
  await openSelect(user);
  await settle(() => within(select()).queryByRole("option", { name }) !== null);
  await user.selectOptions(select(), name);
}

describe("the Project row", () => {
  it("shows the project as a button that opens a select of the caller's projects, the task's chosen", async () => {
    const { user } = await open();
    expect(shows("Home")).toBe(true);
    expect(screen.queryByRole("combobox", { name: "Project" })).toBeNull();
    await openSelect(user);
    expect(select()).toHaveFocus();
    await settle(() => within(select()).queryAllByRole("option").length === 2);
    expect(
      within(select())
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Home", "Work"]);
    expect(select().value).toBe(HOME.id);
  });

  it("shows the task's project while the projects are read", async () => {
    const { user } = await open();
    expect(shows("Home")).toBe(true);
    await openSelect(user);
    expect(select().value).toBe(HOME.id);
    expect(select()).toHaveDisplayValue("Home");
  });

  it("closes the select unchanged on Escape, focus back on the value, the panel open", async () => {
    const { srv, user } = await open();
    await openSelect(user);
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("combobox", { name: "Project" })).toBeNull();
    expect(valueButton()).toHaveFocus();
    expect(where()).toBe(`/task/${LABELLED.id}`);
    expect(srv.writes()).toEqual([]);
  });
});

describe("by keyboard", () => {
  /** The select open, its projects listed. */
  async function listed(user: Awaited<ReturnType<typeof open>>["user"]) {
    await openSelect(user);
    await settle(() => within(select()).queryAllByRole("option").length === 2);
  }

  it("moves through the projects with the arrows, moving nothing, and moves to the one shown on Enter", async () => {
    const { srv, user } = await open(BARE);
    await listed(user);
    arrowOnClosedSelect(select(), "ArrowDown"); // Work
    await settleSteps();
    expect(select()).toHaveFocus();
    expect(select()).toHaveDisplayValue("Work");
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
    arrowOnClosedSelect(select(), "ArrowDown");
    await settleSteps();
    expect(noDialog()).toBe(true);
    await user.keyboard("{Enter}");
    await settle(() => !noDialog());
    expect(dialog()).toHaveTextContent("health, phone");
    expect(srv.writes()).toEqual([]);
  });

  it("moves to the project the arrows reached when focus leaves it", async () => {
    const { srv, user } = await open(BARE);
    await listed(user);
    arrowOnClosedSelect(select(), "ArrowDown");
    await settleSteps();
    expect(srv.writes()).toEqual([]);
    await user.tab();
    await settle(() => srv.writes().length === 1);
    expect(srv.writes()).toEqual([`POST move {"project_id":"${WORK.id}"}`]);
  });

  it("takes back the projects moved through on Escape, moving nothing", async () => {
    const { srv, user } = await open(BARE);
    await listed(user);
    arrowOnClosedSelect(select(), "ArrowDown");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("combobox", { name: "Project" })).toBeNull();
    expect(valueButton()).toHaveFocus();
    expect(shows("Home")).toBe(true);
    await settleSteps();
    expect(srv.writes()).toEqual([]);
  });

  it("moves at once on a choice made in the open list, after the key that opened it", async () => {
    const { srv, user } = await open(BARE);
    await listed(user);
    fireEvent.keyDown(select(), { key: "ArrowDown" });
    fireEvent.keyUp(select(), { key: "ArrowDown" });
    await settleSteps(2);
    fireEvent.change(select(), { target: { value: WORK.id } });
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
    expect(screen.getByRole("status", { hidden: true, name: "" })).toHaveTextContent(
      "Moving to Work…",
    );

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
    await user.click(screen.getByRole("button", { name: "Change labels" }));
    await settle(() => screen.queryByRole("checkbox", { name: "phone" }) !== null);
    await user.click(screen.getByRole("checkbox", { name: "phone" }));
    await user.keyboard("{Escape}");
    // The popover closes, and gives focus back to Change labels, before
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
