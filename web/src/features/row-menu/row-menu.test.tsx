import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { http, HttpResponse } from "msw";

import { keys } from "@/api/keys";
import { LONG_PRESS_MS } from "@/features/complete/swipe";
import type { Label, Task } from "@/api/types.gen";
import { home, homeSection, project, task, user as makeUser } from "@/test/fixtures";
import { gray } from "@/test/http";
import { setMedia } from "@/test/media";
import { expectPhoneSheet } from "@/test/sheet";
import { renderApp, type Layout } from "@/test/render";
import { server } from "@/test/server";
import { fakePanelServer, label, SERVER, type PanelServerOptions } from "@/test/task-pieces";

// A row's menu of quick actions in the app
// as it is put together: the shell's one menu, the rows of the home, the
// keyboard, the toasts; each item sent through the panel's own machinery,
// against a server that answers as Gray does.

const TODAY = "2026-12-03";
const ANSWERED_AT = "2026-12-03T10:00:00Z";
const FINANCE = project({ name: "Finance" });
const WORK = project({ name: "Work" });
const ME = makeUser({ today: TODAY });

const rent = task({
  title: "Pay rent",
  project_id: FINANCE.id,
  project_name: "Finance",
  due_date: TODAY,
  display_due_date: TODAY,
});
const plants = task({ title: "Water plants", project_id: FINANCE.id, project_name: "Finance" });
const weekly = {
  ...rent,
  title: "Water the garden",
  rrule: "FREQ=WEEKLY",
  repeat_mode: "schedule",
  is_recurring: true,
};
// A week from 24 December is the 31st, a day some months lack.
const card = {
  ...weekly,
  title: "Pay the card",
  rrule: "FREQ=MONTHLY",
  due_date: "2026-12-24",
  display_due_date: "2026-12-24",
};

/**
 * The server: the panel's fake for t (its projects, labels, events and
 * every write but completion), the home holding t (while it is open, and
 * shown) and Water plants, completion, and how many times each list was
 * read.
 */
function serve(
  t: Task,
  { today = TODAY, ...options }: Partial<PanelServerOptions> & { today?: string } = {},
) {
  const srv = fakePanelServer(t, today === TODAY ? ME : { ...ME, today }, {
    projects: [FINANCE, WORK],
    ...options,
  });
  let shown = true;
  const reads = { home: 0 };
  server.use(
    http.get("/api/internal/home", () => {
      reads.home += 1;
      const now = srv.task;
      const tasks = now !== null && now.completed_at === null && shown ? [now, plants] : [plants];
      return HttpResponse.json(home([homeSection({ key: "today", tasks })], { today }));
    }),
    http.post("/api/v1/tasks/:id/complete", async ({ request, params }) => {
      await request.text();
      if (srv.task === null || params.id !== srv.task.id) {
        return gray(404, "NOT_FOUND", "Not found")();
      }
      srv.task = { ...srv.task, completed_at: ANSWERED_AT, updated_at: ANSWERED_AT };
      srv.events.unshift({
        id: "e0e00000-0000-4000-8000-0000000000ff",
        task_id: srv.task.id,
        actor_id: ME.id,
        kind: "completed",
        occurrence_date: srv.task.due_date,
        occurred_at: ANSWERED_AT,
      });
      return HttpResponse.json(srv.task);
    }),
  );
  return {
    srv,
    reads,
    /** The task leaves the home (done elsewhere), from its next read. */
    hide() {
      shown = false;
    },
  };
}

async function open(
  t: Task = rent,
  options: Partial<PanelServerOptions> & { layout?: Layout; today?: string } = {},
) {
  const { layout = "desktop", ...rest } = options;
  const s = serve(t, rest);
  const view = renderApp("/", { layout });
  await screen.findByRole("link", { name: t.title });
  return { ...s, ...view, user: userEvent.setup() };
}

const rowOf = (t: Pick<Task, "id">) => document.getElementById(`row-${t.id}`)!;
const more = (title: string) => screen.getByRole("button", { name: `More actions for “${title}”` });
const menu = () => screen.getByRole("menu", { name: /^Actions for / });
const noMenu = () => screen.queryByRole("menu") === null;
/** The menu's items as they read, each name and its value run together. */
const items = () =>
  [...menu().querySelectorAll("[role^='menuitem']")].map((el) => el.textContent?.trim());
const item = (name: string | RegExp) => within(menu()).getByRole("menuitem", { name });
const writes = (s: { srv: { writes(): string[] } }) => s.srv.writes();
type User = ReturnType<typeof userEvent.setup>;

/**
 * Opens the submenu of the item named name from the keyboard, and returns
 * its group, named group. Not by the pointer: Radix keeps a submenu open
 * while the pointer travels to it by the boxes' geometry, which jsdom has
 * none of (the browser suite takes the pointer's way).
 */
async function sub(user: User, name: string, group = name) {
  // In act: an item's focus is state of Radix's (the item's, the menu's
  // roving focus).
  act(() => item(name).focus());
  await user.keyboard("{ArrowRight}");
  return screen.findByRole("group", { name: group });
}

/** Chooses el, an item of a submenu, from the keyboard. */
async function choose(user: User, el: HTMLElement) {
  act(() => el.focus());
  await user.keyboard("{Enter}");
}

async function openFullDue(user: User) {
  await sub(user, "Due");
  await choose(user, screen.getByRole("menuitem", { name: "More…" }));
}

beforeEach(() => {
  Element.prototype.scrollIntoView = vi.fn();
});
afterEach(() => {
  delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
});

describe("the ⋮ (desktop)", () => {
  it("is at each row's end, named for its task, a menu button taking its room whether shown or not", async () => {
    await open();
    const button = more("Pay rent");
    expect(rowOf(rent)).toContainElement(button);
    expect(button).toHaveAttribute("aria-haspopup", "menu");
    expect(button).toHaveAttribute("aria-expanded", "false");
    // Hidden only where a pointer can hover, and shown on hover, focus or open.
    expect(button).toHaveClass(
      "[@media(hover:hover)_and_(not_(any-pointer:coarse))]:opacity-0",
      "group-hover/row:opacity-100",
      "group-focus-within/row:opacity-100",
      "aria-expanded:opacity-100",
      "size-7",
    );
    expect(rowOf(rent)).toHaveClass("group/row");
  });

  it("opens the row's menu, which names the task and offers what an open one-off can do", async () => {
    const { user } = await open();
    await user.click(more("Pay rent"));
    expect(menu()).toHaveAccessibleName("Actions for “Pay rent”");
    expect(items()).toEqual([
      "Open",
      "Complete",
      "DueToday",
      "PriorityNone",
      "ProjectFinance",
      "LabelsNone",
      "Delete…",
    ]);
    expect(item("Due")).toHaveAccessibleDescription("Today");
    expect(item("Priority")).toHaveAccessibleDescription("None");
    expect(more("Pay rent")).toHaveAttribute("aria-expanded", "true");
    // The row shows current while it is open.
    expect(rowOf(rent)).toHaveClass("bg-chip");
    expect(rowOf(plants)).not.toHaveClass("bg-chip");
  });

  it("closes on Escape, giving focus back to the ⋮, and a second press closes it too", async () => {
    const { user } = await open();
    await user.click(more("Pay rent"));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(more("Pay rent")).toHaveFocus());
    expect(noMenu()).toBe(true);
    expect(rowOf(rent)).not.toHaveClass("bg-chip");
    await user.click(more("Pay rent"));
    expect(menu()).toBeInTheDocument();
    await user.click(more("Pay rent"));
    await waitFor(() => expect(noMenu()).toBe(true));
  });

  it("opened by Enter, starts on its first item; the arrows, Home and End move; focus comes back", async () => {
    const { user } = await open();
    more("Pay rent").focus();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(item("Open")).toHaveFocus());
    await user.keyboard("{ArrowDown}");
    expect(item("Complete")).toHaveFocus();
    await user.keyboard("{End}");
    expect(item("Delete…")).toHaveFocus();
    await user.keyboard("{Home}");
    expect(item("Open")).toHaveFocus();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(more("Pay rent")).toHaveFocus());
  });

  it("is one menu at a time: another row's closes the first", async () => {
    const { user } = await open();
    await user.click(more("Pay rent"));
    await user.click(more("Water plants"));
    await waitFor(() => expect(menu()).toHaveAccessibleName("Actions for “Water plants”"));
    expect(screen.getAllByRole("menu")).toHaveLength(1);
    expect(rowOf(rent)).not.toHaveClass("bg-chip");
    expect(rowOf(plants)).toHaveClass("bg-chip");
  });
});

describe("a right-click", () => {
  it("opens the row's menu in place of the browser's", async () => {
    await open();
    const link = screen.getByRole("link", { name: "Pay rent" });
    const browsers = fireEvent.contextMenu(link, { clientX: 40, clientY: 20 });
    expect(browsers).toBe(false);
    expect(menu()).toHaveAccessibleName("Actions for “Pay rent”");
    expect(rowOf(rent)).toHaveClass("bg-chip");
  });

  it("leaves the browser's own menu with Shift held, and over text selected in the row", async () => {
    await open();
    const link = screen.getByRole("link", { name: "Pay rent" });
    expect(fireEvent.contextMenu(link, { shiftKey: true })).toBe(true);
    expect(noMenu()).toBe(true);
    const range = document.createRange();
    range.selectNodeContents(link);
    window.getSelection()!.removeAllRanges();
    window.getSelection()!.addRange(range);
    expect(fireEvent.contextMenu(link)).toBe(true);
    expect(noMenu()).toBe(true);
    window.getSelection()!.removeAllRanges();
    expect(fireEvent.contextMenu(link)).toBe(false);
    expect(menu()).toBeInTheDocument();
  });

  it("inside the open menu turns the browser's down, but for Shift", async () => {
    await open();
    fireEvent.contextMenu(screen.getByRole("link", { name: "Pay rent" }));
    expect(fireEvent.contextMenu(item("Open"))).toBe(false);
    expect(fireEvent.contextMenu(item("Open"), { shiftKey: true })).toBe(true);
  });
});

describe("the keyboard", () => {
  it(". opens the selected row's menu on its first item, and Escape gives focus back to its link", async () => {
    const { user } = await open();
    await user.keyboard("j");
    const link = screen.getByRole("link", { name: "Pay rent" });
    expect(link).toHaveFocus();
    await user.keyboard(".");
    await waitFor(() => expect(item("Open")).toHaveFocus());
    expect(menu()).toHaveAccessibleName("Actions for “Pay rent”");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(link).toHaveFocus());
  });

  it("Shift+F10 and the menu key open the focused row's, focus going back to what had it", async () => {
    const { user } = await open();
    const check = screen.getByRole("checkbox", { name: "Complete “Water plants”" });
    check.focus();
    await user.keyboard("{Shift>}{F10}{/Shift}");
    await waitFor(() => expect(item("Open")).toHaveFocus());
    expect(menu()).toHaveAccessibleName("Actions for “Water plants”");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(check).toHaveFocus());
    await user.keyboard("{ContextMenu}");
    await waitFor(() => expect(item("Open")).toHaveFocus());
    await user.keyboard("{Escape}");
    await user.keyboard("{F10}");
    expect(noMenu()).toBe(true);
  });

  it("does nothing with no row focused or selected", async () => {
    const { user } = await open();
    await user.keyboard(".");
    expect(noMenu()).toBe(true);
  });

  it("acts on no row while the menu is open: j, k, x and n are the menu's (typed to find an item)", async () => {
    const { user, srv } = await open();
    await user.click(more("Pay rent"));
    await user.keyboard("jxn");
    expect(menu()).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Add a task", hidden: true })).not.toHaveFocus();
    expect(writes({ srv })).toEqual([]);
  });
});

describe("the items", () => {
  it("Open opens the task, as its title does", async () => {
    const { user, router } = await open();
    await user.click(more("Pay rent"));
    await user.click(item("Open"));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/task/${rent.id}`));
    await screen.findByRole("complementary", { name: "Pay rent" });
  });

  it("Complete completes it as its checkbox does, with Undo", async () => {
    const { user, srv } = await open();
    await user.click(more("Pay rent"));
    await user.click(item("Complete"));
    expect(screen.getByRole("checkbox", { name: "Complete “Pay rent”" })).toBeChecked();
    await screen.findByText("Completed “Pay rent”");
    await user.click(await screen.findByRole("button", { name: "Undo" }));
    await screen.findByText("Reopened “Pay rent”");
    expect(srv.task?.completed_at).toBeNull();
  });

  it("Skip this one, for a repeating task with a date, skips the occurrence shown", async () => {
    const s = await open(weekly, { skipTo: "2026-12-10" });
    await s.user.click(more("Water the garden"));
    expect(items()).toContain("Skip this one");
    await s.user.click(item("Skip this one"));
    await screen.findByText("Skipped today; next due Thu 10 Dec");
    expect(writes(s)).toEqual(['POST skip {"occurrence_date":"2026-12-03"}']);
  });

  it("Priority is P1, P2, P3 and None, the task's checked; one chosen is sent at once", async () => {
    const s = await open();
    await s.user.click(more("Pay rent"));
    const group = await sub(s.user, "Priority");
    const radios = within(group).getAllByRole("menuitemradio");
    expect(radios.map((r) => r.textContent)).toEqual(["P1", "P2", "P3", "None"]);
    expect(within(group).getByRole("menuitemradio", { name: "None" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    await choose(s.user, within(group).getByRole("menuitemradio", { name: "P2" }));
    await waitFor(() => expect(noMenu()).toBe(true));
    // Shown at once, as the panel's edit is.
    expect(within(rowOf(rent)).getByText("P2")).toBeInTheDocument();
    await waitFor(() => expect(writes(s)).toEqual(['PATCH {"priority":2}']));
  });

  it("Project lists the projects, read at most once more as it opens, and moves a task without labels at once", async () => {
    const s = await open();
    const projectReads = () => s.srv.reads("/api/v1/projects");
    await s.user.click(more("Pay rent"));
    // On desktop the rail has read them already; the
    // submenu reads them again only if they have gone stale meanwhile.
    const before = projectReads();
    expect(before).toBeGreaterThanOrEqual(1);
    const group = await sub(s.user, "Project");
    expect(projectReads()).toBeLessThanOrEqual(before + 1);
    expect(within(group).getByRole("menuitemradio", { name: "Finance" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    await choose(s.user, within(group).getByRole("menuitemradio", { name: "Work" }));
    await screen.findByText("Moved to Work");
    expect(writes(s)).toEqual([`POST move {"project_id":"${WORK.id}"}`]);
  });

  it("Project asks first for a task with labels, naming them, as the panel's does", async () => {
    const urgent = label("urgent", FINANCE);
    const labelled = { ...rent, labels: ["urgent"], label_ids: [urgent.id] };
    const s = await open(labelled, { labels: [urgent] });
    await s.user.click(more("Pay rent"));
    const group = await sub(s.user, "Project");
    await choose(s.user, within(group).getByRole("menuitemradio", { name: "Work" }));
    const ask = await screen.findByRole("alertdialog", { name: "Move to Work?" });
    expect(ask).toHaveTextContent("Its labels (urgent) will be removed");
    expect(within(ask).getByRole("button", { name: "Cancel" })).toHaveFocus();
    expect(writes(s)).toEqual([]);
    await s.user.click(within(ask).getByRole("button", { name: "Move" }));
    await screen.findByText("Removed labels: urgent");
    await waitFor(() => expect(more("Pay rent")).toHaveFocus());
  });

  it("Labels toggle with the menu open, read only once it opens; a refusal is a toast, and the labels are read again", async () => {
    const urgent = label("urgent", FINANCE);
    const home_ = label("home", FINANCE);
    const s = await open(rent, { labels: [urgent, home_] });
    const labelReads = () => s.srv.reads(`/api/v1/projects/${FINANCE.id}/labels`);
    await s.user.click(more("Pay rent"));
    expect(labelReads()).toBe(0);
    const group = await sub(s.user, "Labels");
    expect(labelReads()).toBe(1);
    await choose(s.user, within(group).getByRole("menuitemcheckbox", { name: "urgent" }));
    // Still open, and checked at once.
    expect(within(group).getByRole("menuitemcheckbox", { name: "urgent" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    await waitFor(() => expect(writes(s)).toEqual([`PUT labels {"label_ids":["${urgent.id}"]}`]));
    s.srv.refuseNext(
      "PUT labels",
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { label_ids: [SERVER.labelNotInProject] },
      }),
    );
    await choose(s.user, within(group).getByRole("menuitemcheckbox", { name: "home" }));
    await screen.findByText(SERVER.labelNotInProject);
    expect(screen.getByText("Couldn't change the labels")).toBeInTheDocument();
    await waitFor(() => expect(labelReads()).toBe(2));
    expect(menu()).toBeInTheDocument();
  });

  it("Labels says so when the project has none", async () => {
    const s = await open();
    await s.user.click(more("Pay rent"));
    act(() => item("Labels").focus());
    await s.user.keyboard("{ArrowRight}");
    await screen.findByText("This project has no labels yet.");
  });

  it("Labels offers no more than 50: the rest are disabled, saying why", async () => {
    const many: Label[] = Array.from({ length: 51 }, (_, i) =>
      label(`l${String(i).padStart(2, "0")}`, FINANCE),
    );
    const full = {
      ...rent,
      labels: many.slice(0, 50).map((l) => l.name),
      label_ids: many.slice(0, 50).map((l) => l.id),
    };
    const s = await open(full, { labels: many });
    await s.user.click(more("Pay rent"));
    await sub(s.user, "Labels");
    expect(screen.getByText("A task has at most 50 labels.")).toBeInTheDocument();
    expect(screen.getByRole("menuitemcheckbox", { name: "l50" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    expect(screen.getByRole("menuitemcheckbox", { name: "l00" })).not.toHaveAttribute(
      "aria-disabled",
    );
  });

  it("Delete… asks first, then deletes and says so; focus goes to a row that stays", async () => {
    const s = await open();
    await s.user.click(more("Pay rent"));
    await s.user.click(item("Delete…"));
    const ask = await screen.findByRole("alertdialog", { name: "Delete this task?" });
    expect(ask).toHaveTextContent("“Pay rent” will be deleted.");
    expect(within(ask).getByRole("button", { name: "Cancel" })).toHaveFocus();
    await s.user.click(within(ask).getByRole("button", { name: "Delete" }));
    await screen.findByText("Deleted “Pay rent”");
    expect(writes(s)).toEqual(["DELETE"]);
    await waitFor(() => expect(document.getElementById(`row-${rent.id}`)).toBeNull());
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole("link", { name: "Water plants" })),
    );
  });

  it("More… in Due opens the panel's picker under the row, on the task's day", async () => {
    const s = await open();
    await s.user.click(more("Pay rent"));
    await openFullDue(s.user);
    const due = await screen.findByRole("dialog", { name: "Due date of “Pay rent”" });
    await waitFor(() =>
      expect(within(due).getByRole("button", { name: "Thursday 3 December 2026" })).toHaveFocus(),
    );
    expect(within(due).getByRole("grid", { name: "Due date, December 2026" })).toBeInTheDocument();
    expect(
      within(due).getByRole("button", { name: "Repeats: Doesn't repeat, change" }),
    ).toBeInTheDocument();
    expect(
      within(due).getByRole("button", { name: "When overdue: Stays overdue, change" }),
    ).toBeInTheDocument();
    const quick = within(within(due).getByRole("group", { name: "Quick dates" }))
      .getAllByRole("button")
      .map((b) => b.textContent);
    expect(quick).toEqual([
      "Today Thu 3 Dec",
      "Tomorrow Fri 4 Dec",
      "In a week Thu 10 Dec",
      "No date",
    ]);
    // A day chosen saves as the panel's does, and the picker stays open.
    await s.user.click(within(due).getByRole("button", { name: "Tuesday 8 December 2026" }));
    await waitFor(() => expect(writes(s)).toEqual(['PATCH {"due_date":"2026-12-08"}']));
    expect(screen.getByRole("dialog", { name: "Due date of “Pay rent”" })).toBe(due);
    // The repeat's form is only drafted: no Done while it shows, which closing leaves unsent.
    await s.user.click(within(due).getByRole("button", { name: /^Repeats: / }));
    expect(within(due).getByRole("button", { name: "Save" })).toBeInTheDocument();
    expect(within(due).queryByRole("button", { name: "Done" })).toBeNull();
    await s.user.click(within(due).getByRole("button", { name: "Cancel" }));
    await s.user.click(within(due).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(more("Pay rent")).toHaveFocus());
  });

  it("Due marks the current date, keeps its time when rescheduled and clears both with No date", async () => {
    const s = await open({ ...rent, due_time: "09:30" });
    const choices = async () => {
      await s.user.click(more("Pay rent"));
      return within(await sub(s.user, "Due"));
    };
    const first = await choices();
    expect(first.getByRole("menuitemradio", { name: /^Today\b/ })).toBeChecked();
    expect(first.getByRole("menuitemradio", { name: /^In a week\b/ })).not.toBeChecked();
    await choose(s.user, first.getByRole("menuitemradio", { name: /^Today\b/ }));
    await waitFor(() => expect(noMenu()).toBe(true));
    expect(writes(s)).toEqual([]);

    const second = await choices();
    await choose(s.user, second.getByRole("menuitemradio", { name: /^Tomorrow\b/ }));
    await waitFor(() => expect(noMenu()).toBe(true));
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(writes(s)).toEqual(['PATCH {"due_date":"2026-12-04"}']));
    expect(s.srv.task?.due_time).toBe("09:30");

    const third = await choices();
    expect(third.getByRole("menuitemradio", { name: /^Tomorrow\b/ })).toBeChecked();
    await choose(s.user, screen.getByRole("menuitem", { name: "No date" }));
    await waitFor(() =>
      expect(writes(s)).toEqual([
        'PATCH {"due_date":"2026-12-04"}',
        'PATCH {"due_date":null,"due_time":null}',
      ]),
    );
    await waitFor(() => expect(more("Pay rent")).toHaveFocus());
    await choices();
    expect(screen.queryByRole("menuitem", { name: "No date" })).toBeNull();
  });

  it("a direct date choice warns about skipped months once the server saves the new date", async () => {
    const s = await open(card, { today: card.due_date });
    await s.user.click(more(card.title));
    const group = await sub(s.user, "Due");
    const title = "Rescheduled “Pay the card”";
    s.srv.hold("PATCH");
    try {
      await choose(s.user, within(group).getByRole("menuitemradio", { name: /^In a week\b/ }));
      await waitFor(() => expect(noMenu()).toBe(true));
      await waitFor(() => expect(writes(s)).toEqual(['PATCH {"due_date":"2026-12-31"}']));
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(screen.queryByText(title)).toBeNull();
    } finally {
      s.srv.release("PATCH");
    }
    const notices = within(await screen.findByRole("region", { name: /^Notifications/ }));
    expect(await notices.findByText(title)).toBeVisible();
    expect(
      notices.getByText("Repeats every month on the 31st (months without a 31st are skipped)"),
    ).toBeVisible();
  });

  it("the full picker's Repeats line says when a date moves the repeat onto a day some months lack", async () => {
    const s = await open(card, { today: card.due_date });
    await s.user.click(more("Pay the card"));
    await openFullDue(s.user);
    const due = await screen.findByRole("dialog", { name: "Due date of “Pay the card”" });
    await s.user.click(within(due).getByRole("button", { name: /^In a week/ }));
    await waitFor(() => expect(writes(s)).toEqual(['PATCH {"due_date":"2026-12-31"}']));
    await waitFor(() =>
      expect(
        within(due).getByRole("button", {
          name: "Repeats: Every month on the 31st (months without a 31st are skipped), on schedule, change",
        }),
      ).toBeInTheDocument(),
    );
  });

  it("Due offers a repeating task no No date: it needs one", async () => {
    const s = await open(weekly);
    await s.user.click(more("Water the garden"));
    await sub(s.user, "Due");
    expect(screen.queryByRole("menuitem", { name: "No date" })).toBeNull();
    await choose(s.user, screen.getByRole("menuitem", { name: "More…" }));
    const due = await screen.findByRole("dialog", { name: "Due date of “Water the garden”" });
    expect(within(due).queryByRole("button", { name: "No date" })).toBeNull();
    expect(within(due).getByRole("button", { name: /^Repeats: / })).toBeInTheDocument();
  });
});

describe("in each state", () => {
  it("a completed task offers Open, Reopen and Delete…", async () => {
    const s = await open();
    await s.user.click(screen.getByRole("checkbox", { name: "Complete “Pay rent”" }));
    await screen.findByText("Completed “Pay rent”");
    await s.user.click(more("Pay rent"));
    await waitFor(() => expect(items()).toEqual(["Open", "Reopen", "Delete…"]));
  });

  it("a task being completed, unanswered, offers Open alone", async () => {
    const s = await open();
    s.srv.hold("POST reopen"); // not what is held: completion is
    server.use(http.post("/api/v1/tasks/:id/complete", () => new Promise<Response>(() => {})));
    await s.user.click(screen.getByRole("checkbox", { name: "Complete “Pay rent”" }));
    // Sent once its ring has gone round.
    await screen.findByText("Completed “Pay rent”");
    await s.user.click(more("Pay rent"));
    expect(items()).toEqual(["Open"]);
    s.srv.release("POST reopen");
  });
});

describe("a task that goes", () => {
  it("from every list read while its menu is open closes the menu, saying so", async () => {
    const s = await open();
    await s.user.click(more("Pay rent"));
    s.hide();
    await act(() => s.gate.invalidateLists());
    await screen.findByText("“Pay rent” is no longer in this list.");
    await waitFor(() => expect(noMenu()).toBe(true));
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole("link", { name: "Water plants" })),
    );
  });

  it("answered not found closes everything, saying the task is gone", async () => {
    const urgent = label("urgent", FINANCE);
    const s = await open(rent, { labels: [urgent] });
    await s.user.click(more("Pay rent"));
    const group = await sub(s.user, "Labels");
    // Deleted elsewhere: the next change of it is answered not found.
    s.srv.task = null;
    await choose(s.user, within(group).getByRole("menuitemcheckbox", { name: "urgent" }));
    await screen.findByText("That task was deleted, or the link is out of date.");
    await waitFor(() => expect(noMenu()).toBe(true));
    await waitFor(() => expect(document.getElementById(`row-${rent.id}`)).toBeNull());
    expect(s.queryClient.getQueryData(keys.home)).toBeDefined();
  });
});

describe("on a phone", () => {
  /**
   * A finger held on the row's title for the long press: the clock faked
   * for the hold alone (nothing else is on its way meanwhile), so that no
   * test waits on the wall clock.
   */
  async function hold(title: string) {
    const link = screen.getByRole("link", { name: title });
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    try {
      fireEvent.pointerDown(link, {
        pointerId: 7,
        pointerType: "touch",
        isPrimary: true,
        button: 0,
        clientX: 100,
        clientY: 20,
      });
      act(() => vi.advanceTimersByTime(LONG_PRESS_MS));
    } finally {
      vi.useRealTimers();
    }
    fireEvent.pointerUp(link, { pointerId: 7, pointerType: "touch", clientX: 100, clientY: 20 });
  }
  const sheet = () => screen.getByRole("dialog", { name: /^Actions for / });

  it("has no ⋮; a finger held on a row opens its actions in a sheet, the row current", async () => {
    await open(rent, { layout: "phone" });
    expect(screen.queryByRole("button", { name: /^More actions/ })).toBeNull();
    await hold("Pay rent");
    expect(sheet()).toHaveAccessibleName("Actions for “Pay rent”");
    // A phone's sheet, drawn as every one is (SheetContent).
    expectPhoneSheet(sheet());
    await waitFor(() =>
      expect(within(sheet()).getByRole("button", { name: "Open" })).toHaveFocus(),
    );
    const lines = within(sheet())
      .getAllByRole("button")
      .map((b) => b.getAttribute("aria-label") ?? b.textContent);
    expect(lines).toEqual([
      "Close",
      "Open",
      "Complete",
      "DueToday",
      "P1",
      "P2",
      "P3",
      "None",
      "ProjectFinance",
      "LabelsNone",
      "Delete…",
    ]);
    expect(rowOf(rent)).toHaveClass("bg-chip");
    expect(within(sheet()).getByRole("button", { name: "None" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
  });

  it("a contextmenu with no finger down (a mouse's, a key's) leaves the next tap alone", async () => {
    // Windows sends a mouse's contextmenu after its button is up, and a
    // key's has no pointer at all: nothing is lifting, and the sheet's
    // first tap must act.
    const s = await open(rent, { layout: "phone" });
    fireEvent.contextMenu(screen.getByRole("link", { name: "Pay rent" }));
    await s.user.click(within(sheet()).getByRole("button", { name: "P3" }));
    await waitFor(() => expect(writes(s)).toEqual(['PATCH {"priority":3}']));
  });

  it("Android's contextmenu opens it too, the browser's turned down", async () => {
    await open(rent, { layout: "phone" });
    expect(fireEvent.contextMenu(screen.getByRole("link", { name: "Pay rent" }))).toBe(false);
    expect(sheet()).toBeInTheDocument();
  });

  it("a priority chosen is sent and closes the sheet, focus back on the row", async () => {
    const s = await open(rent, { layout: "phone" });
    await hold("Pay rent");
    await s.user.click(within(sheet()).getByRole("button", { name: "P1" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(writes(s)).toEqual(['PATCH {"priority":1}']));
    await waitFor(() => expect(screen.getByRole("link", { name: "Pay rent" })).toHaveFocus());
  });

  it("Due expands in the actions sheet and a quick date saves and closes it", async () => {
    const s = await open(rent, { layout: "phone" });
    await hold("Pay rent");
    const line = within(sheet()).getByRole("button", { name: "Due" });
    expect(line).toHaveAttribute("aria-expanded", "false");
    await s.user.click(line);
    expect(line).toHaveAttribute("aria-expanded", "true");
    const choices = within(sheet()).getByRole("group", { name: "Due" });
    expect(within(choices).getByRole("button", { name: /^Today\b/ })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await s.user.click(within(choices).getByRole("button", { name: /^In a week\b/ }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(writes(s)).toEqual(['PATCH {"due_date":"2026-12-10"}']));
    await waitFor(() => expect(screen.getByRole("link", { name: "Pay rent" })).toHaveFocus());
  });

  it("More… opens the full date, repeat and ready editor in the phone sheet", async () => {
    const s = await open({ ...weekly, ready_lead_days: 2 }, { layout: "phone" });
    await hold(weekly.title);
    await s.user.click(within(sheet()).getByRole("button", { name: "Due" }));
    await s.user.click(within(sheet()).getByRole("button", { name: "More…" }));
    const due = await screen.findByRole("dialog", { name: "Due date of “Water the garden”" });
    expectPhoneSheet(due);
    const editor = within(due);
    const button = (name: string | RegExp) => editor.getByRole("button", { name });
    await waitFor(() => expect(button("Thursday 3 December 2026")).toHaveFocus());
    expect(editor.getByLabelText("Due time")).toBeVisible();

    await s.user.click(button(/^Repeats: /));
    const repeats = editor.getByRole("listbox", { name: "Repeats" });
    expect(
      within(repeats).getByRole("option", { name: "Every week", selected: true }),
    ).toBeVisible();
    await s.user.click(button("Back"));
    expect(button(/^Repeats: /)).toHaveFocus();

    await s.user.click(button(/^Ready: /));
    const days = () => editor.getByRole("spinbutton", { name: "Days before due" });
    expect(days()).toHaveValue(2);
    await s.user.click(button("Back"));
    expect(button(/^Ready: /)).toHaveFocus();
    await s.user.click(button(/^Ready: /));
    await s.user.clear(days());
    await s.user.type(days(), "3");
    // Saved as it is left, with no Save of its own.
    await s.user.click(button("Back"));
    await waitFor(() => expect(writes(s)).toEqual(['PATCH {"ready_lead_days":3}']));
    expect(button(/^Ready: 3 days before,/)).toHaveFocus();
    expect(editor.getByRole("grid", { name: "Due date, December 2026" })).toBeVisible();
  });

  it("Project and Labels open in place, read only then; the labels are the panel's own picker", async () => {
    const urgent = label("urgent", FINANCE);
    const s = await open(rent, { layout: "phone", labels: [urgent] });
    await hold("Pay rent");
    const projectLine = within(sheet()).getByRole("button", { name: "Project" });
    expect(projectLine).toHaveAttribute("aria-expanded", "false");
    expect(s.srv.reads(`/api/v1/projects/${FINANCE.id}/labels`)).toBe(0);
    await s.user.click(within(sheet()).getByRole("button", { name: "Labels" }));
    const box = await within(sheet()).findByRole("checkbox", { name: "urgent" });
    await s.user.click(box);
    await waitFor(() => expect(writes(s)).toEqual([`PUT labels {"label_ids":["${urgent.id}"]}`]));
    expect(sheet()).toBeInTheDocument();
    expect(within(sheet()).getByRole("button", { name: "New label…" })).toBeInTheDocument();
    await s.user.click(projectLine);
    const group = await within(sheet()).findByRole("group", { name: "Project" });
    await s.user.click(within(group).getByRole("button", { name: "Work" }));
    // A task with labels: asked first.
    await screen.findByRole("alertdialog", { name: "Move to Work?" });
  });

  it("every target is 44 px at least, and axe finds nothing", async () => {
    await open(rent, { layout: "phone" });
    await hold("Pay rent");
    for (const b of within(sheet()).getAllByRole("button")) {
      expect(b.className).toMatch(/min-h-11|size-11/);
    }
    const results = await axe.run(sheet());
    expect(results.violations).toEqual([]);
  });
});

describe("accessibility", () => {
  it("axe finds nothing with the menu open", async () => {
    const { user } = await open();
    await user.click(more("Pay rent"));
    const results = await axe.run(document.body, { rules: { region: { enabled: false } } });
    expect(results.violations).toEqual([]);
  });

  afterEach(() => setMedia({ phone: false }));
});
