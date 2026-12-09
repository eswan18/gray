import { screen, within } from "@testing-library/react";
import { http, HttpResponse, type HttpHandler } from "msw";

import type { Task } from "@/api/types.gen";
import { GONE_MESSAGE } from "@/features/task/open-task";
import { task as makeTask, user as makeUser } from "@/test/fixtures";
import { gray, timeout } from "@/test/http";
import type { Layout } from "@/test/render";
import { fakeClockForScreens, settle, settleSteps } from "@/test/task-panel";
import {
  brief,
  event,
  openPanel,
  SERVER,
  toastTexts,
  where,
  type PanelServerOptions,
} from "@/test/task-pieces";

// Skip, Reopen and Delete: the desktop panel's
// footer, the phone sheet's header. Skip is for an open repeating task with
// a due date and names the occurrence it skips; Reopen is offered only where
// the server would accept it (ops.ReopenTask undoes the most recent
// completion, and refuses after an edit, a move or a later event); Delete
// asks first. Reopen and Delete are sent once; each action waits its turn
// with the task's edits, and the lists are read again after.

fakeClockForScreens();

const ME = makeUser({ today: "2026-12-03" });
const AT = "2026-12-02T10:00:00.123456Z";

const WEEKLY = makeTask({
  title: "Water plants",
  due_date: "2026-12-03",
  display_due_date: "2026-12-03",
  rrule: "FREQ=WEEKLY",
  repeat_mode: "schedule",
  is_recurring: true,
});
const ONE_OFF = makeTask({
  title: "Pay rent",
  due_date: "2026-12-10",
  display_due_date: "2026-12-10",
});
const DONE = { ...ONE_OFF, completed_at: AT, updated_at: AT };

async function open(
  t: Task,
  options: Partial<PanelServerOptions> & {
    layout?: Layout;
    url?: string;
    rows?: Task[];
    handlers?: HttpHandler[];
  } = {},
) {
  return openPanel(t, { me: ME, ...options });
}

const button = (name: string) => screen.queryByRole("button", { name });
const confirm = () => screen.getByRole("alertdialog", { name: "Delete this task?" });
const noDialog = () => screen.queryByRole("alertdialog") === null;

describe("Skip this one", () => {
  it("is offered for an open repeating task with a due date, and for nothing else", async () => {
    await open(WEEKLY);
    expect(button("Skip this one")).not.toBeNull();
  });

  it.each([
    ["a one-off", ONE_OFF],
    ["an undated one-off", { ...ONE_OFF, due_date: null, display_due_date: null }],
    ["a repeating task whose rule has ended", { ...WEEKLY, completed_at: AT }],
    ["a repeating task with no due date", { ...WEEKLY, due_date: null, display_due_date: null }],
  ])("is not offered for %s", async (_name, t) => {
    await open(t);
    expect(button("Skip this one")).toBeNull();
  });

  it("sends the occurrence it skips, says which it skipped and where the task moved, and reads the lists again", async () => {
    const { srv, user, homes } = await open(WEEKLY, { skipTo: "2026-12-10" });
    await settle(() => homes.length === 1);
    await user.click(button("Skip this one")!);
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()).toEqual(['POST skip {"occurrence_date":"2026-12-03"}']);
    expect(toastTexts()).toEqual(["Skipped today; next due Thu 10 Dec"]);
    await settle(
      () => screen.queryByRole("button", { name: "Due: Thu 10 Dec, in 7 days, change" }) !== null,
    );
    await settle(() => homes.length === 2 && srv.reads(`/api/v1/tasks/${WEEKLY.id}`) === 2);
  });

  it("names the occurrence it skipped, not the date a bumped task is shown on", async () => {
    // Due Tuesday, shown on today, Thursday, until done ("Moves to today"):
    // the skip is of Tuesday's, and Wednesday's, next, is shown on today too.
    const bumped = {
      ...WEEKLY,
      rrule: "FREQ=DAILY",
      due_date: "2026-12-01",
      display_due_date: "2026-12-03",
      overdue_mode: "bump_today",
    };
    const { srv, user } = await open(bumped, { skipTo: "2026-12-02" });
    await user.click(button("Skip this one")!);
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()).toEqual(['POST skip {"occurrence_date":"2026-12-01"}']);
    expect(toastTexts()).toEqual(["Skipped Tue 1 Dec; next due Wed 2 Dec"]);
  });

  it("shows the server's refusal as its message", async () => {
    const { srv, user } = await open(WEEKLY);
    await user.click(button("Skip this one")!);
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()).toHaveLength(1);
    expect(toastTexts()).toEqual([SERVER.noLater]);
  });

  it("is sent once when pressed twice at once", async () => {
    const { srv, user } = await open(WEEKLY, { skipTo: "2026-12-10" });
    await user.dblClick(button("Skip this one")!);
    await settle(() => toastTexts().length === 1);
    await settleSteps();
    expect(srv.writes()).toEqual(['POST skip {"occurrence_date":"2026-12-03"}']);
    expect(toastTexts()).toEqual(["Skipped today; next due Thu 10 Dec"]);
  });

  it("is sent once while one is on its way", async () => {
    const { srv, user } = await open(WEEKLY, { skipTo: "2026-12-10" });
    srv.hold("POST skip");
    await user.click(button("Skip this one")!);
    await settle(() => srv.writes().length === 1);
    expect(button("Skip this one")).toHaveAttribute("aria-disabled", "true");
    await user.click(button("Skip this one")!);
    srv.release("POST skip");
    await settle(() => toastTexts().length === 1);
    await settleSteps();
    expect(srv.writes()).toHaveLength(1);
  });

  it("names the due date an edit still on its way will have set, and waits for it", async () => {
    const { srv, user } = await open(WEEKLY, { skipTo: "2026-12-12" });
    srv.hold("PATCH");
    await user.click(screen.getByRole("button", { name: "Due: Today, Thu 3 Dec, change" }));
    await user.click(screen.getByRole("button", { name: "Saturday 5 December 2026" }));
    await settle(() => srv.writes().length === 1);
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Due" }) === null);
    await user.click(button("Skip this one")!);
    await brief();
    expect(srv.writes()).toEqual(['PATCH {"due_date":"2026-12-05"}']);
    srv.release("PATCH");
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()[1]).toBe('POST skip {"occurrence_date":"2026-12-05"}');
    expect(toastTexts()).toEqual(["Skipped Sat 5 Dec; next due Sat 12 Dec"]);
  });

  it("says a skip may or may not have been made when neither attempt is answered", async () => {
    const { srv, user } = await open(WEEKLY, { skipTo: "2026-12-10" });
    srv.refuseNext("POST skip", timeout);
    srv.refuseNext("POST skip", timeout);
    await user.click(button("Skip this one")!);
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()).toHaveLength(2);
    expect(toastTexts()).toEqual([
      "Gray didn't confirm it; the task may or may not have been skipped.",
    ]);
  });
});

describe("Reopen", () => {
  it("is offered for a completed task whose completion is its last change", async () => {
    const { srv } = await open(DONE, {
      events: [event(DONE, { kind: "completed", occurred_at: AT })],
    });
    await settle(() => button("Reopen") !== null);
    expect(srv.reads(`/api/v1/tasks/${DONE.id}/events`)).toBe(1);
  });

  it("is not offered for a completed task edited after it was completed", async () => {
    const edited = { ...DONE, updated_at: "2026-12-02T11:00:00Z" };
    const { srv } = await open(edited, {
      events: [event(DONE, { kind: "completed", occurred_at: AT })],
    });
    await settle(() => srv.reads(`/api/v1/tasks/${DONE.id}/events`) === 1);
    await settleSteps();
    expect(button("Reopen")).toBeNull();
  });

  it("is not offered for an open one-off, whose history is not read", async () => {
    const { srv } = await open(ONE_OFF);
    await settleSteps();
    expect(button("Reopen")).toBeNull();
    expect(srv.reads(`/api/v1/tasks/${ONE_OFF.id}/events`)).toBe(0);
  });

  it("is offered for an open repeating task whose last change was a completion, and puts its date back", async () => {
    const advanced = {
      ...WEEKLY,
      due_date: "2026-12-10",
      display_due_date: "2026-12-10",
      updated_at: AT,
    };
    const { srv, user, homes } = await open(advanced, {
      events: [
        event(WEEKLY, { kind: "completed", occurrence_date: "2026-12-03", occurred_at: AT }),
      ],
    });
    await settle(() => homes.length === 1 && button("Reopen") !== null);
    await user.click(button("Reopen")!);
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()).toEqual(["POST reopen"]);
    expect(toastTexts()).toEqual(["Reopened “Water plants” / Due today"]);
    await settle(
      () => screen.queryByRole("button", { name: "Due: Today, Thu 3 Dec, change" }) !== null,
    );
    await settle(() => homes.length === 2);
  });

  it.each([
    ["a skip", "skipped"],
    ["a reopen", "reopened"],
  ])("is not offered for an open repeating task whose last change was %s", async (_n, kind) => {
    const { srv } = await open(
      { ...WEEKLY, updated_at: AT },
      { events: [event(WEEKLY, { kind, occurrence_date: "2026-11-26", occurred_at: AT })] },
    );
    await settle(() => srv.reads(`/api/v1/tasks/${WEEKLY.id}/events`) === 1);
    await settleSteps();
    expect(button("Reopen")).toBeNull();
  });

  it("compares the times as instants, not as text", async () => {
    const advanced = { ...WEEKLY, updated_at: "2026-12-02T10:00:00.1234560Z" };
    await open(advanced, {
      events: [
        event(WEEKLY, {
          kind: "completed",
          occurrence_date: "2026-11-26",
          occurred_at: "2026-12-02T11:00:00.123456+01:00",
        }),
      ],
    });
    await settle(() => button("Reopen") !== null);
  });

  it("is not offered for an open repeating task completed and then edited", async () => {
    const { srv } = await open(
      { ...WEEKLY, updated_at: "2026-12-02T10:00:00.123457Z" },
      {
        events: [
          event(WEEKLY, { kind: "completed", occurrence_date: "2026-11-26", occurred_at: AT }),
        ],
      },
    );
    await settle(() => srv.reads(`/api/v1/tasks/${WEEKLY.id}/events`) === 1);
    await settleSteps();
    expect(button("Reopen")).toBeNull();
  });

  it("is offered for a completed task whose history says nothing, and shows the server's refusal", async () => {
    const { srv, user } = await open(DONE);
    srv.refuseNext("POST reopen", gray(409, "CONFLICT", SERVER.editedAfter));
    await settle(() => button("Reopen") !== null);
    await user.click(button("Reopen")!);
    await settle(() => toastTexts().length === 1);
    expect(toastTexts()).toEqual([SERVER.editedAfter]);
    expect(srv.writes()).toEqual(["POST reopen"]);
  });

  it("is offered for a completed task whose history cannot be read, the server deciding", async () => {
    await open(DONE, {
      events: [event(DONE, { kind: "completed", occurred_at: "2026-12-01T00:00:00Z" })],
      handlers: [
        http.get("/api/v1/tasks/:id/events", () =>
          HttpResponse.json({ error: { code: "DATABASE_ERROR", message: "x" } }, { status: 500 }),
        ),
      ],
    });
    await settle(() => button("Reopen") !== null);
  });

  it("is sent once when pressed twice at once", async () => {
    const { srv, user } = await open(DONE, {
      events: [event(DONE, { kind: "completed", occurred_at: AT })],
    });
    await settle(() => button("Reopen") !== null);
    await user.dblClick(button("Reopen")!);
    await settle(() => toastTexts().length === 1);
    await settleSteps();
    expect(srv.writes()).toEqual(["POST reopen"]);
  });

  it("is sent once on a timeout, saying it may or may not have been made", async () => {
    const { srv, user } = await open(DONE, {
      events: [event(DONE, { kind: "completed", occurred_at: AT })],
    });
    srv.refuseNext("POST reopen", timeout);
    await settle(() => button("Reopen") !== null);
    await user.click(button("Reopen")!);
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()).toEqual(["POST reopen"]);
    expect(toastTexts()).toEqual([
      "Gray didn't confirm it; the task may or may not have been reopened.",
    ]);
  });
});

describe("Delete", () => {
  it("asks first, with Cancel focused and the destructive button not the default", async () => {
    const { srv, user } = await open(ONE_OFF);
    await user.click(button("Delete")!);
    await settle(() => !noDialog());
    expect(confirm()).toHaveAccessibleDescription("“Pay rent” will be deleted.");
    expect(within(confirm()).getByRole("button", { name: "Cancel" })).toHaveFocus();
    expect(within(confirm()).getByRole("button", { name: "Delete" })).toBeInTheDocument();
    expect(srv.writes()).toEqual([]);
  });

  it("sends nothing on Cancel, and gives focus back to Delete", async () => {
    const { srv, user } = await open(ONE_OFF);
    await user.click(button("Delete")!);
    await settle(() => !noDialog());
    await user.click(within(confirm()).getByRole("button", { name: "Cancel" }));
    await settle(noDialog);
    await settleSteps();
    expect(srv.writes()).toEqual([]);
    expect(button("Delete")).toHaveFocus();
    expect(where()).toBe(`/task/${ONE_OFF.id}`);
  });

  it("sends nothing on Enter, which presses Cancel", async () => {
    const { srv, user } = await open(ONE_OFF);
    await user.click(button("Delete")!);
    await settle(() => !noDialog());
    await user.keyboard("{Enter}");
    await settle(noDialog);
    await settleSteps();
    expect(srv.writes()).toEqual([]);
  });

  it("sends nothing on Escape, which closes the dialog and leaves the panel open", async () => {
    const { srv, user } = await open(ONE_OFF);
    await user.click(button("Delete")!);
    await settle(() => !noDialog());
    await user.keyboard("{Escape}");
    await settle(noDialog);
    await settleSteps();
    expect(srv.writes()).toEqual([]);
    expect(where()).toBe(`/task/${ONE_OFF.id}`);
    expect(button("Delete")).toHaveFocus();
  });

  it("deletes once on Delete, closes the panel, says so with no Undo, and reads the lists again", async () => {
    const { srv, user, homes } = await open(ONE_OFF);
    await settle(() => homes.length === 1);
    await user.click(button("Delete")!);
    await settle(() => !noDialog());
    await user.click(within(confirm()).getByRole("button", { name: "Delete" }));
    await settle(() => where() === "/");
    expect(srv.writes()).toEqual(["DELETE"]);
    expect(toastTexts()).toEqual(["Deleted “Pay rent”"]);
    expect(within(screen.getByRole("list", { name: "Toasts" })).queryByRole("button")).toBeNull();
    await settle(() => homes.length === 2);
    await settleSteps();
    expect(srv.writes()).toEqual(["DELETE"]);
    // The task is not read again: it is gone, and the panel has closed
    // without saying so twice.
    expect(srv.reads(`/api/v1/tasks/${ONE_OFF.id}`)).toBe(1);
    expect(toastTexts()).toEqual(["Deleted “Pay rent”"]);
  });

  describe("gives focus, once the panel has closed, to a row that stays", () => {
    // The deleted task's own row goes when the lists are read again, and
    // focus would go with it: it goes to the next row, else the one before.
    it.each([
      ["the row after it", [ONE_OFF, WEEKLY], WEEKLY.title],
      ["the row before it, when it was the last", [WEEKLY, ONE_OFF], WEEKLY.title],
      ["main, when it was the only row", [ONE_OFF], null],
    ] as const)("%s", async (_name, rows, title) => {
      const { user } = await open(ONE_OFF, { rows: [...rows] });
      await user.click(button("Delete")!);
      await settle(() => !noDialog());
      await user.click(within(confirm()).getByRole("button", { name: "Delete" }));
      await settle(() => where() === "/");
      const target = () =>
        title === null ? screen.getByRole("main") : screen.getByRole("link", { name: title });
      await settle(() => document.activeElement === target());
    });

    it("on a phone, once the task's sheet has gone from over the home", async () => {
      const { user } = await open(ONE_OFF, { rows: [ONE_OFF, WEEKLY], layout: "phone" });
      await user.click(button("Delete task")!);
      await settle(() => !noDialog());
      await user.click(within(confirm()).getByRole("button", { name: "Delete" }));
      await settle(() => where() === "/");
      await settle(
        () => document.activeElement === screen.getByRole("link", { name: WEEKLY.title }),
      );
    });

    it("when the delete finds it gone already, too", async () => {
      const { srv, user } = await open(ONE_OFF, { rows: [ONE_OFF, WEEKLY] });
      srv.refuseNext("DELETE", gray(404, "NOT_FOUND", "That task was deleted"));
      await user.click(button("Delete")!);
      await settle(() => !noDialog());
      await user.click(within(confirm()).getByRole("button", { name: "Delete" }));
      await settle(() => where() === "/");
      await settle(
        () => document.activeElement === screen.getByRole("link", { name: WEEKLY.title }),
      );
    });
  });

  it("counts a task not found as deleted already", async () => {
    const { srv, user } = await open(ONE_OFF);
    srv.refuseNext("DELETE", gray(404, "NOT_FOUND", "That task was deleted"));
    await user.click(button("Delete")!);
    await settle(() => !noDialog());
    await user.click(within(confirm()).getByRole("button", { name: "Delete" }));
    await settle(() => where() === "/");
    await settleSteps();
    expect(toastTexts()).toEqual(["Already deleted"]);
  });

  it("sends a delete once on a timeout, says so, and reads the task again, keeping the panel when it is there", async () => {
    const { srv, user, homes } = await open(ONE_OFF);
    await settle(() => homes.length === 1);
    srv.refuseNext("DELETE", timeout);
    await user.click(button("Delete")!);
    await settle(() => !noDialog());
    await user.click(within(confirm()).getByRole("button", { name: "Delete" }));
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()).toEqual(["DELETE"]);
    expect(toastTexts()).toEqual([
      "Gray didn't confirm it; the task may or may not have been deleted.",
    ]);
    await settle(() => homes.length === 2 && srv.reads(`/api/v1/tasks/${ONE_OFF.id}`) === 2);
    expect(where()).toBe(`/task/${ONE_OFF.id}`);
  });

  it("closes the panel, saying the task is gone, when a delete with no answer did land", async () => {
    const { srv, user } = await open(ONE_OFF);
    srv.refuseNext("DELETE", () => {
      srv.task = null;
      return timeout();
    });
    await user.click(button("Delete")!);
    await settle(() => !noDialog());
    await user.click(within(confirm()).getByRole("button", { name: "Delete" }));
    await settle(() => where() === "/");
    await settleSteps();
    expect(toastTexts()).toEqual([
      "Gray didn't confirm it; the task may or may not have been deleted.",
      GONE_MESSAGE,
    ]);
  });

  it("waits for an edit made first", async () => {
    const { srv, user } = await open(ONE_OFF);
    srv.hold("PATCH");
    await user.click(screen.getByRole("button", { name: /^Priority: .*, change$/ }));
    await user.click(
      within(screen.getByRole("listbox", { name: "Priority" })).getByRole("option", { name: "P1" }),
    );
    await settle(() => srv.writes().length === 1);
    await user.click(button("Delete")!);
    await settle(() => !noDialog());
    await user.click(within(confirm()).getByRole("button", { name: "Delete" }));
    await brief();
    expect(srv.writes()).toEqual(['PATCH {"priority":1}']);
    srv.release("PATCH");
    await settle(() => where() === "/");
    expect(srv.writes()).toEqual(['PATCH {"priority":1}', "DELETE"]);
    expect(toastTexts()).toEqual(["Deleted “Pay rent”"]);
  });
});

describe("on a phone", () => {
  it("are in the header, with 44 px targets, and Delete task asks first", async () => {
    const { srv, user } = await open(WEEKLY, { layout: "phone", skipTo: "2026-12-10" });
    const header = screen
      .getByRole("dialog", { name: "Water plants" })
      .querySelector<HTMLElement>("[data-sheet-header]")!;
    expect(within(header).getByRole("button", { name: "Close" })).toBeInTheDocument();
    const skip = within(header).getByRole("button", { name: "Skip this one" });
    const del = within(header).getByRole("button", { name: "Delete task" });
    for (const el of [skip, del]) {
      expect(el.className).toMatch(/\b(?:size|min-h)-11\b/);
    }
    // Nothing in the body: the header holds them.
    expect(screen.queryAllByRole("button", { name: "Skip this one" })).toHaveLength(1);

    await user.click(del);
    await settle(() => !noDialog());
    const dialogButtons = within(confirm()).getAllByRole("button");
    for (const el of dialogButtons) expect(el.className).toMatch(/\bmin-h-11\b/);
    await user.click(within(confirm()).getByRole("button", { name: "Delete" }));
    await settle(() => where() === "/");
    expect(srv.writes()).toEqual(["DELETE"]);
    expect(toastTexts()).toEqual(["Deleted “Water plants”"]);
  });

  it("asks over the sheet, where Escape closes only the question, and Cancel goes back into the sheet", async () => {
    const { srv, user } = await open(WEEKLY, { layout: "phone", skipTo: "2026-12-10" });
    const sheet = screen.getByRole("dialog", { name: "Water plants" });
    await user.click(within(sheet).getByRole("button", { name: "Delete task" }));
    await settle(() => !noDialog());
    expect(within(confirm()).getByRole("button", { name: "Cancel" })).toHaveFocus();
    await user.keyboard("{Escape}");
    await settle(noDialog);
    // The sheet stays, and focus is back on what asked.
    expect(screen.getByRole("dialog", { name: "Water plants" })).toBeInTheDocument();
    expect(where()).toBe(`/task/${WEEKLY.id}`);
    expect(within(sheet).getByRole("button", { name: "Delete task" })).toHaveFocus();
    await user.click(within(sheet).getByRole("button", { name: "Delete task" }));
    await settle(() => !noDialog());
    await user.click(within(confirm()).getByRole("button", { name: "Cancel" }));
    await settle(noDialog);
    await settleSteps();
    expect(srv.writes()).toEqual([]);
    expect(screen.getByRole("dialog", { name: "Water plants" })).toBeInTheDocument();
  });

  it("offers Reopen in the header too", async () => {
    await open(DONE, {
      layout: "phone",
      events: [event(DONE, { kind: "completed", occurred_at: AT })],
    });
    await settle(() => button("Reopen") !== null);
    expect(button("Reopen")!.className).toMatch(/\bmin-h-11\b/);
  });
});

describe("on desktop", () => {
  it("are in the panel's footer, after the comments", async () => {
    await open(WEEKLY);
    const panel = screen.getByRole("complementary", { name: "Water plants" });
    const text = panel.textContent ?? "";
    expect(text.indexOf("Comments")).toBeGreaterThan(-1);
    expect(text.indexOf("Skip this one")).toBeGreaterThan(text.indexOf("Comments"));
    expect(text.indexOf("Delete")).toBeGreaterThan(text.indexOf("Skip this one"));
  });
});
