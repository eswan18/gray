import { fireEvent, screen, within } from "@testing-library/react";

import { keys } from "@/api/keys";
import type { Task, User } from "@/api/types.gen";
import { TaskPanelHostProvider, type TaskPanelHost } from "@/features/task/task-host";
import { TaskRoute } from "@/features/task/task-route";
import { task as makeTask, user as makeUser } from "@/test/fixtures";
import { gray } from "@/test/http";
import { loadMarkdown } from "@/slots/markdown";
import { renderWithProviders, type Layout } from "@/test/render";
import {
  fakeTaskServer,
  screenUser,
  settle,
  settleSteps,
  fakeClockForScreens,
} from "@/test/task-panel";

// The panel's plain fields: title, description, due
// date and time, ready date or lead, and priority. Each edit shows at
// once, is sent as a PATCH of that field alone, and is put back with the
// server's message beside the field when refused; anything that is not a
// message for the field goes to the app's report (lib/report.ts's toasts).

fakeClockForScreens();

// The description's markdown is a chunk of its own (slots/markdown.tsx):
// loaded first, so that the panel shows it at once, as it does once loaded.
beforeAll(async () => {
  await loadMarkdown();
});

const ME = makeUser({ today: "2026-12-03" });

/** The text of the draft named name, as this tab's session storage holds it; null when there is none. */
function stored(name: string): string | null {
  const raw = window.sessionStorage.getItem(`gray:draft:${name}`);
  return raw === null ? null : (JSON.parse(raw) as { text: string }).text;
}

async function openTask(
  t: Task,
  options: { layout?: Layout; me?: User; host?: Partial<TaskPanelHost> } = {},
) {
  const srv = fakeTaskServer(t, options.me ?? ME);
  const host = {
    ...options.host,
    notify: vi.fn<TaskPanelHost["notify"]>(),
    report: vi.fn<TaskPanelHost["report"]>(),
  };
  const onClose = vi.fn();
  const view = renderWithProviders(
    <TaskPanelHostProvider host={host}>
      <TaskRoute taskId={t.id} layout={options.layout ?? "desktop"} onClose={onClose} />
    </TaskPanelHostProvider>,
    { layout: options.layout },
  );
  await settle(() => screen.queryByRole("button", { name: /^Priority: / }) !== null);
  return { srv, host, onClose, user: screenUser(), ...view };
}

const titleButton = () => screen.getByRole("button", { name: /^Title: .*, change$/ });
const titleInput = () => screen.getByRole("textbox", { name: "Title" });
const valueOf = (label: string) =>
  screen.getByRole("button", { name: new RegExp(`^${label}: .*, change$`) });
const form = (label: string) => screen.getByRole("form", { name: label });
/** The Schedule group's headline for a task with no due date. */
const addDate = () => screen.getByRole("button", { name: "Add a date" });
/** A picker, named by the row it changes. */
const picker = (name: string) => screen.getByRole("dialog", { name });
const grid = (name: string) => screen.getByRole("grid", { name });
/** A calendar's day, by its whole name. */
const day = (name: string) => screen.getByRole("button", { name });
/** A value's name: "<label>: <text>, change", or with its aside after the text. */
const named = (label: string, text: string) =>
  new RegExp(`^${`${label}: ${text}`.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}(, [^,]+)?, change$`);
/** As shows, for a row under an open picker, which hides the page from the accessibility tree. */
const showsBehind = (label: string, text: string) =>
  screen.queryByRole("button", { name: named(label, text), hidden: true }) !== null;
/** Whether the row's value button reads "<label>: <text>[, <aside>], change": what the screen shows now. */
const shows = (label: string, text: string) =>
  screen.queryByRole("button", { name: named(label, text) }) !== null;
/** Opens the Priority row's select from its value, unless it is open, and chooses label. */
async function choosePriority(user: ReturnType<typeof screenUser>, label: string) {
  if (screen.queryByRole("listbox", { name: "Priority" }) === null) {
    await user.click(valueOf("Priority"));
  }
  await user.click(
    within(screen.getByRole("listbox", { name: "Priority" })).getByRole("option", { name: label }),
  );
}
const press = (label: string, button: string) =>
  label === "Description"
    ? screen.getByRole("button", { name: button })
    : within(form(label)).getByRole("button", { name: button });

it("marks a value's button while a mouse rests on it or the keyboard's focus is on it, never after a tap", async () => {
  await openTask(makeTask({ title: "Pay rent", due_date: "2026-12-10", rrule: "FREQ=DAILY" }));
  expect(titleButton()).toHaveClass("mouse-hover:underline", "focus-visible:underline");
  for (const button of [valueOf("Due"), valueOf("Repeats"), valueOf("Priority")]) {
    expect(button).toHaveClass("mouse-hover:bg-chip", "focus-visible:bg-chip");
    expect(button).not.toHaveClass("hover:bg-chip");
  }
});

describe("the title", () => {
  it("saves on Enter, showing the new title before the server answers, with only the title sent", async () => {
    const t = makeTask({ title: "Pay rent" });
    const { srv, user } = await openTask(t);
    srv.pause();
    await user.click(titleButton());
    expect(titleInput()).toHaveFocus();
    expect(titleInput()).toHaveValue("Pay rent");
    await user.clear(titleInput());
    await user.type(titleInput(), "New{Enter}");
    // The server has not answered yet.
    await settle(() => srv.patches.length === 1 && shows("Title", "New"));
    expect(srv.bodies()).toEqual(['{"title":"New"}']);
    expect(titleButton()).toHaveAccessibleName("Title: New, change");
    expect(titleButton()).toHaveFocus();

    srv.resume();
    await settle(() => srv.reads.length === 2);
    expect(titleButton()).toHaveAccessibleName("Title: New, change");
  });

  it("sends the title trimmed, and nothing when it is unchanged", async () => {
    const { srv, user } = await openTask(makeTask({ title: "Pay rent" }));
    await user.click(titleButton());
    await user.type(titleInput(), "  {Enter}");
    await user.click(titleButton());
    await user.clear(titleInput());
    await user.type(titleInput(), "  Pay rent  {Enter}");
    await settle(() => true);
    expect(srv.patches).toEqual([]);

    await user.click(titleButton());
    await user.clear(titleInput());
    await user.type(titleInput(), "  Pay the rent {Enter}");
    await settle(() => srv.patches.length === 1);
    expect(srv.bodies()).toEqual(['{"title":"Pay the rent"}']);
  });

  it("saves when it loses focus", async () => {
    const { srv, user } = await openTask(makeTask({ title: "Pay rent" }));
    await user.click(titleButton());
    await user.type(titleInput(), "!");
    await user.click(valueOf("Priority"));
    await settle(() => srv.patches.length === 1);
    expect(srv.bodies()).toEqual(['{"title":"Pay rent!"}']);
    // Focus went where it was put, not back to the title.
    expect(screen.getByRole("listbox", { name: "Priority" })).toHaveFocus();
  });

  it("refuses a blank title and one over 500 characters without a request, and sends 500", async () => {
    const { srv, user } = await openTask(makeTask({ title: "Pay rent" }));
    await user.click(titleButton());
    await user.clear(titleInput());
    await user.type(titleInput(), "   {Enter}");
    const blank = screen.getByRole("alert");
    expect(blank).toHaveTextContent("A title can't be empty.");
    expect(titleInput()).toHaveAttribute("aria-invalid", "true");
    expect(titleInput()).toHaveAccessibleDescription("A title can't be empty.");

    await user.clear(titleInput());
    await user.click(titleInput());
    await user.paste("x".repeat(501));
    await user.keyboard("{Enter}");
    expect(screen.getByRole("alert")).toHaveTextContent("A title is at most 500 characters.");
    expect(titleInput()).toBeInTheDocument();
    await settle(() => true);
    expect(srv.patches).toEqual([]);

    await user.keyboard("{Backspace}{Enter}");
    await settle(() => srv.patches.length === 1);
    expect(srv.bodies()).toEqual([JSON.stringify({ title: "x".repeat(500) })]);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("counts characters, not UTF-16 units, as the server does", async () => {
    const { srv, user } = await openTask(makeTask({ title: "Pay rent" }));
    await user.click(titleButton());
    await user.clear(titleInput());
    await user.click(titleInput());
    await user.paste("😀".repeat(500));
    await user.keyboard("{Enter}");
    await settle(() => srv.patches.length === 1);
    expect(srv.bodies()).toEqual([JSON.stringify({ title: "😀".repeat(500) })]);
  });

  it("edits in a field that wraps as the heading does, one line to assistive technology", async () => {
    const { user } = await openTask(makeTask({ title: "Pay rent" }));
    await user.click(titleButton());
    // A textarea, so that a title the heading wraps wraps the same way in
    // its editor, which takes the heading's place without moving anything;
    // a title has no line breaks, so it is no multi-line field.
    expect(titleInput().tagName).toBe("TEXTAREA");
    expect(titleInput()).toHaveAttribute("aria-multiline", "false");
    expect(titleInput()).toHaveAttribute("rows", "1");
    // The caret after the title, as a one-line field puts it.
    expect(titleInput()).toHaveFocus();
    const field = titleInput() as HTMLTextAreaElement;
    expect([field.selectionStart, field.selectionEnd]).toEqual([8, 8]);
  });

  it("takes a line break put into it as a space, as a one-line field does", async () => {
    const { srv, user } = await openTask(makeTask({ title: "Pay rent" }));
    await user.click(titleButton());
    await user.clear(titleInput());
    await user.click(titleInput());
    await user.paste("Pay\nthe\r\nrent");
    expect(titleInput()).toHaveValue("Pay the rent");
    await user.keyboard("{Shift>}{Enter}{/Shift}");
    await settle(() => srv.patches.length === 1);
    expect(srv.bodies()).toEqual(['{"title":"Pay the rent"}']);
  });

  it("cancels on Escape: nothing is sent, the panel stays open, and focus is back on the title", async () => {
    const { srv, user, onClose } = await openTask(makeTask({ title: "Pay rent" }));
    await user.click(titleButton());
    await user.type(titleInput(), " later{Escape}");
    expect(screen.queryByRole("textbox", { name: "Title" })).toBeNull();
    expect(titleButton()).toHaveAccessibleName("Title: Pay rent, change");
    expect(titleButton()).toHaveFocus();
    expect(onClose).not.toHaveBeenCalled();
    await settle(() => true);
    expect(srv.patches).toEqual([]);
  });

  it("keeps the text being typed on the device, and opens with it again after a reload", async () => {
    const t = makeTask({ title: "Pay rent" });
    const first = await openTask(t);
    await first.user.click(titleButton());
    await first.user.type(titleInput(), " by Friday");
    expect(stored(`title:${t.id}`)).toBe("Pay rent by Friday");
    first.unmount();

    const second = await openTask(t);
    expect(titleInput()).toHaveValue("Pay rent by Friday");
    await second.user.click(titleInput());
    await second.user.keyboard("{Enter}");
    await settle(() => second.srv.patches.length === 1);
    expect(second.srv.bodies()).toEqual(['{"title":"Pay rent by Friday"}']);
    expect(stored(`title:${t.id}`)).toBeNull();
  });

  it("shows the server's message beside the title when it refuses, and the old title again", async () => {
    const { srv, user } = await openTask(makeTask({ title: "Pay rent" }));
    srv.refuseNext(
      gray(400, "VALIDATION_ERROR", "The task is not valid", {
        fields: { title: ["title must be at most 500 characters"] },
      }),
    );
    await user.click(titleButton());
    await user.type(titleInput(), " now{Enter}");
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent("title must be at most 500 characters");
    expect(titleButton()).toHaveAccessibleName("Title: Pay rent, change");
    expect(titleButton()).toHaveAccessibleDescription("title must be at most 500 characters");
  });

  it("keeps what is being typed when the task is read again with a title changed elsewhere", async () => {
    const t = makeTask({ title: "Pay rent" });
    const { srv, user, queryClient } = await openTask(t);
    await user.click(titleButton());
    await user.clear(titleInput());
    await user.type(titleInput(), "Half typ");
    srv.task = { ...t, title: "Renamed in the CLI", updated_at: "2026-12-03T08:00:00Z" };
    void queryClient.refetchQueries({ queryKey: keys.task(t.id) });
    // The new title is on the page (the heading, hidden while editing).
    await settle(
      () => screen.getByRole("heading", { level: 2 }).textContent === "Renamed in the CLI",
    );
    expect(titleInput()).toHaveValue("Half typ");
    await user.type(titleInput(), "ed{Enter}");
    await settle(() => srv.patches.length === 1);
    expect(srv.bodies()).toEqual(['{"title":"Half typed"}']);
  });
});

describe("the description", () => {
  it("is shown as markdown, its line breaks and links kept, never as markup", async () => {
    const description =
      'Pay at https://bank.test/pay.\nNot javascript:alert(1) nor [this](javascript:alert(1)) nor <img src=x onerror="alert(1)"> <b>bold</b> but **this**';
    await openTask(makeTask({ description }));
    const shown = screen.getByText(/Pay at/).closest("[data-description]")!;
    expect(shown.querySelector("p br")).not.toBeNull();
    expect(within(shown as HTMLElement).getByText("this", { selector: "strong" })).toBeVisible();
    expect(shown.textContent).toContain(
      'Not javascript:alert(1) nor this nor <img src=x onerror="alert(1)"> <b>bold</b> but this',
    );
    const links = screen.getAllByRole("link");
    expect(links.map((a) => a.getAttribute("href"))).toEqual(["https://bank.test/pay"]);
    expect(document.querySelector("img, b, script")).toBeNull();
  });

  it("puts its headings under the task's title, at the level of the panel's sections, and its task boxes as marks", async () => {
    for (const layout of ["desktop", "phone"] as const) {
      const { unmount } = await openTask(
        makeTask({ description: "# Steps\n\n- [x] Photos\n- [ ] Form" }),
        { layout },
      );
      // The title is level one in the phone's sheet and two in the panel.
      const level = layout === "phone" ? 2 : 3;
      expect(screen.getByRole("heading", { name: "Steps" })).toBe(
        screen.getByRole("heading", { name: "Steps", level }),
      );
      expect(screen.queryByRole("checkbox", { name: /Photos/ })).toBeNull();
      expect(screen.getByText("Photos", { exact: false }).closest("li")).toHaveTextContent(
        "Done: Photos",
      );
      unmount();
    }
  });

  it("offers Add a description when there is none, and saves with Cmd+Enter or Ctrl+Enter", async () => {
    const { srv, user } = await openTask(makeTask({ description: null }));
    await user.click(screen.getByRole("button", { name: "Add a description" }));
    const box = screen.getByRole("textbox", { name: "Description" });
    expect(box).toHaveFocus();
    await user.type(box, "Line one{Enter}line two");
    // Enter alone is a new line, not a save.
    await settle(() => true);
    expect(srv.patches).toEqual([]);
    await user.keyboard("{Meta>}{Enter}{/Meta}");
    await settle(() => srv.patches.length === 1 && screen.queryByText(/Line one/) !== null);
    expect(srv.bodies()).toEqual(['{"description":"Line one\\nline two"}']);
    expect(screen.getByText(/Line one/).closest("[data-description]")?.textContent).toBe(
      "Line one\nline two",
    );

    await user.click(screen.getByRole("button", { name: "Edit description" }));
    await user.type(screen.getByRole("textbox", { name: "Description" }), "!");
    await user.keyboard("{Control>}{Enter}{/Control}");
    await settle(() => srv.patches.length === 2);
    expect(srv.bodies()[1]).toBe('{"description":"Line one\\nline two!"}');
  });

  it("sends null when emptied, and nothing when unchanged", async () => {
    const { srv, user } = await openTask(makeTask({ description: "Monthly" }));
    await user.click(screen.getByRole("button", { name: "Edit description" }));
    await user.click(press("Description", "Save"));
    await settle(() => true);
    expect(srv.patches).toEqual([]);

    await user.click(screen.getByRole("button", { name: "Edit description" }));
    await user.clear(screen.getByRole("textbox", { name: "Description" }));
    await user.type(screen.getByRole("textbox", { name: "Description" }), "  ");
    await user.click(press("Description", "Save"));
    await settle(
      () =>
        srv.patches.length === 1 &&
        screen.queryByRole("button", { name: "Add a description" }) !== null,
    );
    expect(srv.bodies()).toEqual(['{"description":null}']);
  });

  it("saves when focus leaves it, but not for its own buttons; Cancel and Escape send nothing", async () => {
    const { srv, user, onClose } = await openTask(makeTask({ description: "Monthly" }));
    await user.click(screen.getByRole("button", { name: "Edit description" }));
    await user.type(screen.getByRole("textbox", { name: "Description" }), " rent");
    await user.tab(); // to its Save button: still editing
    expect(press("Description", "Save")).toHaveFocus();
    await user.click(press("Description", "Cancel"));
    expect(screen.queryByRole("textbox", { name: "Description" })).toBeNull();

    await user.click(screen.getByRole("button", { name: "Edit description" }));
    await user.type(screen.getByRole("textbox", { name: "Description" }), " rent{Escape}");
    expect(screen.queryByRole("textbox", { name: "Description" })).toBeNull();
    expect(screen.getByRole("button", { name: "Edit description" })).toHaveFocus();
    expect(onClose).not.toHaveBeenCalled();
    await settle(() => true);
    expect(srv.patches).toEqual([]);

    await user.click(screen.getByRole("button", { name: "Edit description" }));
    await user.type(screen.getByRole("textbox", { name: "Description" }), " rent");
    await user.click(valueOf("Priority"));
    await settle(() => srv.patches.length === 1);
    expect(srv.bodies()).toEqual(['{"description":"Monthly rent"}']);
  });

  it("refuses more than 20,000 characters without a request", async () => {
    const { srv, user } = await openTask(makeTask({ description: null }));
    await user.click(screen.getByRole("button", { name: "Add a description" }));
    await user.click(screen.getByRole("textbox", { name: "Description" }));
    await user.paste("y".repeat(20_001));
    await user.click(press("Description", "Save"));
    expect(screen.getByRole("alert")).toHaveTextContent(
      "A description is at most 20,000 characters.",
    );
    expect(screen.getByRole("textbox", { name: "Description" })).toHaveAccessibleDescription(
      "A description is at most 20,000 characters.",
    );
    await settle(() => true);
    expect(srv.patches).toEqual([]);
  });

  it("keeps the text being typed on the device across a reload", async () => {
    const t = makeTask({ description: null });
    const first = await openTask(t);
    await first.user.click(screen.getByRole("button", { name: "Add a description" }));
    await first.user.type(screen.getByRole("textbox", { name: "Description" }), "Half");
    first.unmount();
    await openTask(t);
    expect(screen.getByRole("textbox", { name: "Description" })).toHaveValue("Half");
  });
});

describe("drafts", () => {
  it("are kept for a field only while what is typed differs from what the task has", async () => {
    const t = makeTask({ title: "Pay rent", description: "Monthly" });
    const { user } = await openTask(t);
    await user.click(titleButton());
    expect(stored(`title:${t.id}`)).toBeNull();
    await user.type(titleInput(), "!");
    expect(stored(`title:${t.id}`)).toBe("Pay rent!");
    await user.type(titleInput(), "{Backspace}");
    expect(stored(`title:${t.id}`)).toBeNull();
    await user.keyboard("{Escape}");

    await user.click(screen.getByRole("button", { name: "Edit description" }));
    expect(stored(`description:${t.id}`)).toBeNull();
    const box = screen.getByRole("textbox", { name: "Description" });
    await user.type(box, " rent");
    expect(stored(`description:${t.id}`)).toBe("Monthly rent");
    await user.type(box, "{Backspace}{Backspace}{Backspace}{Backspace}{Backspace}");
    expect(stored(`description:${t.id}`)).toBeNull();
    await user.keyboard("{Escape}");
    expect(Object.keys(window.sessionStorage)).toEqual([]);
  });

  it("are cleared when the edit is saved or cancelled", async () => {
    const t = makeTask({ title: "Pay rent", description: "Monthly" });
    const { srv, user } = await openTask(t);
    const typed = async (box: () => HTMLElement, text: string) => {
      await user.type(box(), text);
      expect(Object.keys(window.sessionStorage)).toHaveLength(1);
    };
    const descriptionBox = () => screen.getByRole("textbox", { name: "Description" });
    const editDescription = () =>
      user.click(screen.getByRole("button", { name: "Edit description" }));

    // The title: cancelled with Escape, then saved with Enter.
    await user.click(titleButton());
    await typed(titleInput, " later");
    await user.keyboard("{Escape}");
    expect(stored(`title:${t.id}`)).toBeNull();
    await user.click(titleButton());
    await typed(titleInput, " now");
    await user.keyboard("{Enter}");
    expect(stored(`title:${t.id}`)).toBeNull();

    // The description: cancelled with Cancel, saved with Save, and saved by leaving it.
    await editDescription();
    await typed(descriptionBox, " a");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(stored(`description:${t.id}`)).toBeNull();
    await editDescription();
    await typed(descriptionBox, " b");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(stored(`description:${t.id}`)).toBeNull();
    await editDescription();
    await typed(descriptionBox, " c");
    await user.click(valueOf("Priority"));
    expect(stored(`description:${t.id}`)).toBeNull();

    await settle(() => srv.patches.length === 3);
    expect(Object.keys(window.sessionStorage)).toEqual([]);
  });

  it("never put what is typed in a log", async () => {
    const said = (["log", "info", "warn", "error", "debug", "trace"] as const).map((name) =>
      vi.spyOn(console, name),
    );
    const secret = "my bank password is hunter2";
    const t = makeTask({ title: "Pay rent", description: null });
    const first = await openTask(t);
    await first.user.click(titleButton());
    await first.user.type(titleInput(), ` ${secret}`);
    await first.user.click(screen.getByRole("button", { name: "Add a description" }));
    await first.user.type(screen.getByRole("textbox", { name: "Description" }), secret);
    // The title was saved as focus left it.
    await settle(() => first.srv.patches.length === 1);
    first.unmount();
    const second = await openTask(t);
    await second.user.click(screen.getByRole("textbox", { name: "Description" }));
    await second.user.keyboard("{Meta>}{Enter}{/Meta}");
    await settle(() => second.srv.patches.length === 1);
    const logged = said.flatMap((spy) => spy.mock.calls).map((args) => JSON.stringify(args));
    expect(logged.filter((line) => line.includes("hunter2"))).toEqual([]);
  });
});

describe("the due date", () => {
  // The calendar's week starts where the locale's does: Monday, as in the
  // browser suite's en-GB (jsdom says en-US).
  beforeEach(() => {
    vi.spyOn(navigator, "language", "get").mockReturnValue("en-GB");
  });
  afterEach(() => {
    vi.restoreAllMocks();
  });
  it.each([
    [{ due_date: "2026-12-03", due_time: "14:30" }, "Today, 14:30", "Thu 3 Dec"],
    [{ due_date: "2026-12-03", due_time: null }, "Today", "Thu 3 Dec"],
    [{ due_date: "2026-12-18", due_time: null }, "Fri 18 Dec", "in 2 weeks"],
    [{ due_date: "2026-12-18", due_time: "09:05" }, "Fri 18 Dec, 09:05", "in 2 weeks"],
    [{ due_date: "2027-11-27", due_time: null }, "27 Nov 2027", "in 11 months"],
  ])("shows %j as %j, then how far off it is", async (due, text, far) => {
    await openTask(makeTask({ ...due, display_due_date: due.due_date }));
    expect(valueOf("Due")).toHaveTextContent(`${text} ${far}`);
    // The words shown, in their order (WCAG 2.5.3).
    expect(valueOf("Due")).toHaveAccessibleName(`Due: ${text}, ${far}, change`);
  });

  it.each(["desktop", "phone"] as const)(
    "marks an overdue date as a row does, in the warning colour and weight and in words, on %s",
    async (layout) => {
      await openTask(
        makeTask({
          due_date: "2026-12-01",
          display_due_date: "2026-12-01",
          due_time: "09:00",
          is_overdue: true,
        }),
        { layout },
      );
      expect(valueOf("Due")).toHaveAccessibleName(
        "Due: Tue 1 Dec, 09:00, Overdue, 2 days ago, change",
      );
      expect(within(valueOf("Due")).getByText("Tue 1 Dec, 09:00")).toHaveClass(
        "font-bold",
        "text-warn",
      );
    },
  );

  it.each([
    [
      "a date not overdue",
      { due_date: "2026-12-18", is_overdue: false },
      "Fri 18 Dec",
      "in 2 weeks",
    ],
    [
      "a completed task's",
      { due_date: "2026-12-01", is_overdue: false, completed_at: "2026-12-02T10:00:00Z" },
      "Tue 1 Dec",
      "2 days ago",
    ],
  ])("leaves %s as it was", async (_, due, text, far) => {
    await openTask(makeTask({ ...due, display_due_date: due.due_date }));
    expect(valueOf("Due")).toHaveAccessibleName(`Due: ${text}, ${far}, change`);
    expect(within(valueOf("Due")).getByText(text)).not.toHaveClass("text-warn");
  });

  it("offers Add a date and the quick dates for a task with none", async () => {
    const { srv, user } = await openTask(makeTask());
    expect(screen.queryByRole("button", { name: /^Due: / })).toBeNull();
    expect(addDate()).toHaveTextContent("Add a date");
    await user.click(screen.getByRole("button", { name: "Tomorrow Fri 4 Dec" }));
    await settle(() => srv.patches.length === 1 && shows("Due", "Fri 4 Dec"));
    expect(srv.bodies()).toEqual(['{"due_date":"2026-12-04"}']);
  });

  it("opens the Due picker from the date, on the task's day, with today marked", async () => {
    const { user } = await openTask(makeTask({ due_date: "2026-12-10" }));
    expect(valueOf("Due")).toHaveAttribute("aria-haspopup", "dialog");
    await user.click(valueOf("Due"));
    expect(picker("Due")).toBeInTheDocument();
    expect(grid("Due date, December 2026")).toBeInTheDocument();
    expect(day("Thursday 10 December 2026")).toHaveFocus();
    expect(day("Thursday 10 December 2026").closest("td")).toHaveAttribute("aria-selected", "true");
    expect(day("Thursday 3 December 2026")).toHaveAttribute("aria-current", "date");
    // One day in the Tab order: the one the keys are on.
    expect(
      within(grid("Due date, December 2026"))
        .getAllByRole("button")
        .filter((b) => b.tabIndex === 0),
    ).toEqual([day("Thursday 10 December 2026")]);
    // Monday first, the test's locale's week.
    expect(
      within(grid("Due date, December 2026"))
        .getAllByRole("columnheader")
        .map((h) => h.textContent),
    ).toEqual(["Mo", "Tu", "We", "Th", "Fr", "Sa", "Su"]);
  });

  it("saves a day chosen at once, showing it, and stays open", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10" }));
    srv.pause();
    await user.click(valueOf("Due"));
    await user.click(day("Tuesday 15 December 2026"));
    await settle(() => srv.patches.length === 1 && showsBehind("Due", "Tue 15 Dec"));
    expect(srv.bodies()).toEqual(['{"due_date":"2026-12-15"}']);
    expect(picker("Due")).toBeInTheDocument();
    expect(day("Tuesday 15 December 2026").closest("td")).toHaveAttribute("aria-selected", "true");
    srv.resume();
    // The day the task has already sends nothing.
    await user.click(day("Tuesday 15 December 2026"));
    await settleSteps();
    expect(srv.patches).toHaveLength(1);
  });

  it("opens on today from Add a date, the time disabled until a quick date gives one", async () => {
    const { srv, user } = await openTask(makeTask());
    await user.click(addDate());
    expect(day("Thursday 3 December 2026")).toHaveFocus();
    const time = within(picker("Due")).getByLabelText("Due time");
    expect(time).toBeDisabled();
    expect(time).toHaveAccessibleDescription("A time needs a date.");
    expect(within(picker("Due")).queryByRole("button", { name: "No date" })).toBeNull();
    await user.click(within(picker("Due")).getByRole("button", { name: "Tomorrow Fri 4 Dec" }));
    await settle(() => srv.patches.length === 1 && showsBehind("Due", "Fri 4 Dec"));
    expect(srv.bodies()).toEqual(['{"due_date":"2026-12-04"}']);
    // Still open, on the same button, which now names the date.
    expect(picker("Due")).toBeInTheDocument();
    expect(
      within(picker("Due")).getByRole("button", { name: "Tomorrow Fri 4 Dec" }),
    ).toHaveAttribute("aria-pressed", "true");
    expect(within(picker("Due")).getByLabelText("Due time")).toBeEnabled();
  });

  it("moves through the days by the keys, into other months, and chooses on Enter", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10" }));
    await user.click(valueOf("Due"));
    const on = (name: string) => expect(day(name)).toHaveFocus();
    await user.keyboard("{ArrowRight}");
    on("Friday 11 December 2026");
    await user.keyboard("{ArrowDown}");
    on("Friday 18 December 2026");
    await user.keyboard("{Home}");
    on("Monday 14 December 2026");
    await user.keyboard("{End}");
    on("Sunday 20 December 2026");
    await user.keyboard("{ArrowLeft}{ArrowUp}");
    on("Saturday 12 December 2026");
    await user.keyboard("{PageDown}");
    on("Tuesday 12 January 2027");
    expect(grid("Due date, January 2027")).toBeInTheDocument();
    await user.keyboard("{Shift>}{PageUp}{/Shift}");
    on("Monday 12 January 2026");
    await user.keyboard("{PageUp}");
    on("Friday 12 December 2025");
    await settleSteps();
    expect(srv.patches).toEqual([]);
    await user.keyboard("{Enter}");
    await settle(() => srv.patches.length === 1);
    expect(srv.bodies()).toEqual(['{"due_date":"2025-12-12"}']);
  });

  it("keeps the day of a month that has it, and the month's last when it has not", async () => {
    const { user } = await openTask(makeTask({ due_date: "2027-01-31" }));
    await user.click(valueOf("Due"));
    await user.keyboard("{PageDown}");
    expect(day("Sunday 28 February 2027")).toHaveFocus();
  });

  it("turns the month by its buttons, which stop at the dates the server takes", async () => {
    const { user } = await openTask(makeTask({ due_date: "2200-12-15" }));
    await user.click(valueOf("Due"));
    const next = within(picker("Due")).getByRole("button", { name: "Next month" });
    expect(next).toBeDisabled();
    await user.click(within(picker("Due")).getByRole("button", { name: "Previous month" }));
    expect(grid("Due date, November 2200")).toBeInTheDocument();
    expect(next).toBeEnabled();
  });

  it("sends the time on Enter, only what changed, and an emptied time as null", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10" }));
    await user.click(valueOf("Due"));
    const time = within(picker("Due")).getByLabelText("Due time");
    await user.type(time, "09:30");
    await settleSteps();
    expect(srv.patches).toEqual([]);
    await user.keyboard("{Enter}");
    await settle(() => srv.patches.length === 1 && showsBehind("Due", "Thu 10 Dec, 09:30"));
    expect(srv.bodies()).toEqual(['{"due_time":"09:30"}']);
    // Leaving it unchanged sends nothing.
    await user.tab();
    await settleSteps();
    expect(srv.patches).toHaveLength(1);
    await user.clear(time);
    await user.tab();
    await settle(() => srv.patches.length === 2);
    expect(srv.bodies()[1]).toBe('{"due_time":null}');
  });

  it("sends a time typed as the picker closes with focus still in it, and nothing on Escape", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10" }));
    await user.click(valueOf("Due"));
    await user.type(within(picker("Due")).getByLabelText("Due time"), "09:30");
    // Escape closes the picker unsent, whatever was typed.
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Due" }) === null);
    await settleSteps();
    expect(srv.patches).toEqual([]);
    expect(valueOf("Due")).toHaveTextContent("Thu 10 Dec");

    await user.click(valueOf("Due"));
    const time = within(picker("Due")).getByLabelText("Due time");
    expect(time).toHaveValue("");
    await user.type(time, "09:30");
    // A press that takes no focus: the field goes with the picker, never
    // told that it lost focus.
    fireEvent.click(within(picker("Due")).getByRole("button", { name: "Done" }));
    await settle(() => srv.patches.length === 1 && shows("Due", "Thu 10 Dec, 09:30"));
    expect(srv.bodies()).toEqual(['{"due_time":"09:30"}']);
    expect(screen.queryByRole("dialog", { name: "Due" })).toBeNull();
  });

  it("clears both the date and the time on No date, for a one-off", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10", due_time: "09:30" }));
    srv.pause();
    await user.click(valueOf("Due"));
    await user.click(within(picker("Due")).getByRole("button", { name: "No date" }));
    await settle(
      () =>
        srv.patches.length === 1 &&
        screen.queryByRole("button", { name: "Add a date", hidden: true }) !== null,
    );
    expect(srv.bodies()).toEqual(['{"due_date":null,"due_time":null}']);
    srv.resume();
  });

  it("has no No date for a repeating task, which needs its date", async () => {
    const { user } = await openTask(
      makeTask({
        due_date: "2026-12-10",
        rrule: "FREQ=DAILY",
        repeat_mode: "schedule",
        is_recurring: true,
      }),
    );
    await user.click(valueOf("Due"));
    expect(within(picker("Due")).queryByRole("button", { name: "No date" })).toBeNull();
  });

  it("shows the server's message in the picker, and beside the date once it has closed", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10" }));
    srv.refuseNext(
      gray(400, "VALIDATION_ERROR", "The task is not valid", {
        fields: { due_date: ["due_date must be between 1900-01-01 and 2200-12-31"] },
      }),
    );
    await user.click(valueOf("Due"));
    await user.click(day("Friday 11 December 2026"));
    await settle(() => within(picker("Due")).queryByRole("alert") !== null);
    expect(within(picker("Due")).getByRole("alert")).toHaveTextContent(
      "due_date must be between 1900-01-01 and 2200-12-31",
    );
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Due" }) === null);
    expect(valueOf("Due")).toHaveFocus();
    expect(valueOf("Due")).toHaveTextContent("Thu 10 Dec");
    expect(valueOf("Due")).toHaveAccessibleDescription(
      "due_date must be between 1900-01-01 and 2200-12-31",
    );
  });

  it("closes on Escape only itself, focus back on the date, and on Done", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10" }));
    await user.click(valueOf("Due"));
    await user.keyboard("{ArrowRight}{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Due" }) === null);
    expect(valueOf("Due")).toHaveFocus();
    expect(screen.getByRole("complementary")).toBeInTheDocument();
    await user.click(valueOf("Due"));
    await user.click(within(picker("Due")).getByRole("button", { name: "Done" }));
    await settle(() => screen.queryByRole("dialog", { name: "Due" }) === null);
    expect(valueOf("Due")).toHaveFocus();
    expect(srv.patches).toEqual([]);
  });

  it("opens Ready and When overdue in its place from its lines, Back coming back to the line", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10" }));
    await user.click(valueOf("Due"));
    const line = (name: RegExp) => within(picker("Due")).getByRole("button", { name });
    expect(line(/^Repeats: /)).toHaveAccessibleName("Repeats: Doesn't repeat, change");
    await user.click(line(/^Ready: /));
    expect(within(picker("Due")).getByRole("heading", { name: "Ready" })).toBeInTheDocument();
    expect(day("Thursday 3 December 2026")).toHaveFocus();
    await user.click(within(picker("Due")).getByRole("button", { name: "Back" }));
    expect(line(/^Ready: /)).toHaveFocus();

    await user.click(line(/^When overdue: /));
    const list = within(picker("Due")).getByRole("listbox", { name: "When overdue" });
    expect(list).toHaveFocus();
    await user.click(within(list).getByRole("option", { name: "Moves to today" }));
    await settle(
      () =>
        srv.patches.length === 1 &&
        line(/^When overdue: /).getAttribute("aria-label") ===
          "When overdue: Moves to today, change",
    );
    expect(srv.bodies()).toEqual(['{"overdue_mode":"bump_today"}']);
    expect(line(/^When overdue: /)).toHaveFocus();
  });

  it("keeps a time being typed when the task is read again", async () => {
    const t = makeTask({ due_date: "2026-12-10" });
    const { srv, user, queryClient } = await openTask(t);
    await user.click(valueOf("Due"));
    await user.type(within(picker("Due")).getByLabelText("Due time"), "08:15");
    srv.task = { ...t, title: "Renamed in the CLI" };
    void queryClient.refetchQueries({ queryKey: keys.task(t.id) });
    await settle(() => showsBehind("Title", "Renamed in the CLI"));
    expect(within(picker("Due")).getByLabelText("Due time")).toHaveValue("08:15");
    // Unsent: left typed, it would be saved as the test's screen goes.
    await user.keyboard("{Escape}");
    await settleSteps();
    expect(srv.patches).toEqual([]);
  });

  it.each(["desktop", "phone"] as const)(
    "says Cancel, never Done, while it shows the repeat's form, which closing leaves unsent (%s)",
    async (layout) => {
      const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10" }), { layout });
      await user.click(valueOf("Due"));
      const closes = (name: string) => within(picker("Due")).queryByRole("button", { name });
      expect(closes("Done")).not.toBeNull();
      await user.click(within(picker("Due")).getByRole("button", { name: /^Repeats: / }));
      const list = within(picker("Due")).getByRole("listbox", { name: "Repeats" });
      await user.click(within(list).getByRole("option", { name: "Every week" }));
      expect(closes("Done")).toBeNull();
      // The form's own on desktop; a phone's sheet's, at its top.
      expect(closes("Cancel")).not.toBeNull();
      // Back to the date, where everything is saved as it is chosen.
      await user.click(within(picker("Due")).getByRole("button", { name: "Back" }));
      expect(closes("Done")).not.toBeNull();
      if (layout === "phone") expect(closes("Cancel")).toBeNull();

      await user.click(within(picker("Due")).getByRole("button", { name: /^Repeats: / }));
      await user.click(within(picker("Due")).getByRole("button", { name: "Cancel" }));
      await settleSteps();
      // Drafted, never sent.
      expect(srv.patches).toEqual([]);
      if (layout === "phone") expect(screen.queryByRole("dialog", { name: "Due" })).toBeNull();
      else expect(closes("Done")).not.toBeNull();
    },
  );
});

describe("when it is ready", () => {
  it("is a date for a one-off task, chosen from its pill's calendar, then the row's, cleared to null", async () => {
    const { srv, user } = await openTask(makeTask({ ready_date: null }));
    expect(screen.queryByRole("button", { name: /^Ready: / })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Add a ready date" }));
    expect(grid("Ready date, December 2026")).toBeInTheDocument();
    expect(day("Thursday 3 December 2026")).toHaveFocus();
    await user.click(day("Tuesday 8 December 2026"));
    // Chosen, it closes, and focus goes to the row the pill gave way to.
    await settle(() => srv.patches.length === 1 && shows("Ready", "Tue 8 Dec"));
    expect(srv.bodies()).toEqual(['{"ready_date":"2026-12-08"}']);
    await settle(() => document.activeElement === valueOf("Ready"));

    await user.click(valueOf("Ready"));
    expect(day("Tuesday 8 December 2026")).toHaveFocus();
    await user.click(within(picker("Ready")).getByRole("button", { name: "Clear" }));
    await settle(
      () =>
        srv.patches.length === 2 &&
        screen.queryByRole("button", { name: "Add a ready date" }) !== null,
    );
    expect(srv.bodies()[1]).toBe('{"ready_date":null}');
  });

  const repeating = makeTask({
    due_date: "2026-12-10",
    rrule: "FREQ=WEEKLY",
    repeat_mode: "schedule",
    is_recurring: true,
    ready_lead_days: 2,
  });
  const leadField = () => screen.getByRole("spinbutton", { name: "Days before due" });
  /**
   * Opens the Ready picker and waits a moment: Radix listens for presses
   * only then, and takes one made in the picker before that (a click in
   * the field, to type) for the next press outside.
   */
  const openReady = async (user: ReturnType<typeof screenUser>) => {
    await user.click(valueOf("Ready"));
    await settleSteps();
  };
  /** A press outside a desktop's picker that takes no focus from it; Radix closes on the press's click. */
  const pressOutside = () => {
    fireEvent.pointerDown(document.body);
    fireEvent.click(document.body);
  };

  it("is a number of days before the due date for a repeating task: 0 accepted, 3,661 refused unsent", async () => {
    const { srv, user } = await openTask(repeating);
    expect(valueOf("Ready")).toHaveTextContent("2 days before");
    expect(valueOf("Ready")).toHaveTextContent("Tue 8 Dec");
    expect(valueOf("Ready")).toHaveAccessibleName("Ready: 2 days before, Tue 8 Dec, change");

    await user.click(valueOf("Ready"));
    const days = screen.getByRole("spinbutton", { name: "Days before due" });
    expect(days).toHaveFocus();
    expect(days).toHaveValue(2);
    // It saves as the due time does, with no Save of its own.
    expect(within(picker("Ready")).queryByRole("button", { name: "Save" })).toBeNull();
    await user.clear(days);
    await user.type(days, "3661{Enter}");
    expect(within(picker("Ready")).getByRole("alert")).toHaveTextContent(
      "Enter a whole number of days from 0 to 3,660.",
    );
    expect(days).toHaveAccessibleDescription("Enter a whole number of days from 0 to 3,660.");
    await settleSteps();
    expect(srv.patches).toEqual([]);

    await user.clear(days);
    await user.type(days, "0{Enter}");
    await settle(() => srv.patches.length === 1 && shows("Ready", "On each due date"));
    expect(srv.bodies()).toEqual(['{"ready_lead_days":0}']);

    await user.click(valueOf("Ready"));
    await user.click(within(picker("Ready")).getByRole("button", { name: "Clear" }));
    await settle(
      () =>
        srv.patches.length === 2 &&
        screen.queryByRole("button", { name: "Add a ready lead" }) !== null,
    );
    expect(srv.bodies()[1]).toBe('{"ready_lead_days":null}');
  });

  it.each(["desktop", "phone"] as const)(
    "saves a lead typed as its picker is closed, with focus in it or not (%s)",
    async (layout) => {
      const { srv, user } = await openTask(repeating, { layout });
      const done = () => within(picker("Ready")).getByRole("button", { name: "Done" });
      await openReady(user);
      await user.clear(leadField());
      await user.type(leadField(), "5");
      await settleSteps();
      expect(srv.patches).toEqual([]);
      // Focus leaves the field first: for a phone's Done, or on its way out.
      if (layout === "phone") await user.click(done());
      else await user.tab();
      await settle(() => srv.patches.length === 1 && showsBehind("Ready", "5 days before"));
      if (layout === "desktop") await user.keyboard("{Escape}");
      await settle(
        () =>
          srv.patches.length === 1 &&
          screen.queryByRole("dialog", { name: "Ready" }) === null &&
          shows("Ready", "5 days before"),
      );
      expect(srv.bodies()).toEqual(['{"ready_lead_days":5}']);

      // A press that takes no focus: the field goes with the picker.
      await openReady(user);
      await user.clear(leadField());
      await user.type(leadField(), "7");
      if (layout === "phone") fireEvent.click(done());
      else pressOutside();
      await settle(
        () =>
          srv.patches.length === 2 &&
          screen.queryByRole("dialog", { name: "Ready" }) === null &&
          shows("Ready", "7 days before"),
      );
      expect(srv.bodies()[1]).toBe('{"ready_lead_days":7}');

      // Left as it was, nothing is sent.
      await openReady(user);
      if (layout === "phone") await user.click(done());
      else pressOutside();
      await settle(() => screen.queryByRole("dialog", { name: "Ready" }) === null);
      await settleSteps();
      expect(srv.patches).toHaveLength(2);
    },
  );

  it("sends nothing for a lead typed when Escape closes its picker", async () => {
    const { srv, user } = await openTask(repeating);
    await openReady(user);
    await user.clear(leadField());
    await user.type(leadField(), "5{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Ready" }) === null);
    await settleSteps();
    expect(srv.patches).toEqual([]);
    expect(valueOf("Ready")).toHaveAccessibleName("Ready: 2 days before, Tue 8 Dec, change");
    expect(valueOf("Ready")).toHaveFocus();
    // And none of it is left in the field.
    await openReady(user);
    expect(leadField()).toHaveValue(2);
    await user.keyboard("{Escape}");
  });

  it("says beside the row why a lead left in a closed picker was not saved, until one is", async () => {
    const { srv, user } = await openTask(repeating);
    await openReady(user);
    await user.clear(leadField());
    await user.type(leadField(), "3661");
    pressOutside();
    await settle(() => screen.queryByRole("dialog", { name: "Ready" }) === null);
    expect(valueOf("Ready")).toHaveAccessibleDescription(
      "Enter a whole number of days from 0 to 3,660.",
    );
    expect(valueOf("Ready")).toHaveAccessibleName("Ready: 2 days before, Tue 8 Dec, change");
    await settleSteps();
    expect(srv.patches).toEqual([]);

    await openReady(user);
    expect(leadField()).toHaveValue(2);
    expect(leadField()).toHaveAccessibleDescription(
      "Enter a whole number of days from 0 to 3,660.",
    );
    await user.clear(leadField());
    expect(leadField()).not.toHaveAccessibleDescription();
    await user.type(leadField(), "4{Enter}");
    await settle(() => srv.patches.length === 1 && shows("Ready", "4 days before"));
    expect(valueOf("Ready")).not.toHaveAccessibleDescription();
  });

  it("takes an emptied field for no lead, and Clear for that alone, whatever was typed", async () => {
    const { srv, user } = await openTask(repeating);
    await openReady(user);
    await user.clear(leadField());
    await user.type(leadField(), "9");
    // Clear takes the place of what was typed: one request, not two.
    await user.click(within(picker("Ready")).getByRole("button", { name: "Clear" }));
    await settle(
      () =>
        srv.patches.length === 1 &&
        screen.queryByRole("button", { name: "Add a ready lead" }) !== null,
    );
    await settleSteps();
    expect(srv.bodies()).toEqual(['{"ready_lead_days":null}']);

    await user.click(screen.getByRole("button", { name: "Add a ready lead" }));
    await user.type(leadField(), "3{Enter}");
    await settle(() => srv.patches.length === 2 && shows("Ready", "3 days before"));
    await openReady(user);
    await user.clear(leadField());
    await user.keyboard("{Enter}");
    await settle(
      () =>
        srv.patches.length === 3 &&
        screen.queryByRole("button", { name: "Add a ready lead" }) !== null,
    );
    expect(srv.bodies()[2]).toBe('{"ready_lead_days":null}');
  });

  it("keeps the pill's picker open when a lead typed in it is saved as focus leaves the field", async () => {
    const { srv, user } = await openTask({ ...repeating, ready_lead_days: null });
    await user.click(screen.getByRole("button", { name: "Add a ready lead" }));
    await user.type(leadField(), "6");
    // Focus leaves for somewhere outside the page.
    fireEvent.blur(leadField());
    await settle(() => srv.patches.length === 1 && showsBehind("Ready", "6 days before"));
    expect(srv.bodies()).toEqual(['{"ready_lead_days":6}']);
    // Still open, and the person's to close: focus then goes to the row the pill gave way to.
    expect(picker("Ready")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Ready" }) === null);
    expect(screen.queryByRole("button", { name: "Add a ready lead" })).toBeNull();
    await settle(() => document.activeElement === valueOf("Ready"));
    await settleSteps();
    expect(srv.patches).toHaveLength(1);
  });

  it("shows the server's message for the lead under its pill once taken back", async () => {
    const { srv, user } = await openTask(
      makeTask({
        due_date: "2026-12-10",
        rrule: "FREQ=WEEKLY",
        repeat_mode: "schedule",
        is_recurring: true,
      }),
    );
    srv.refuseNext(
      gray(400, "VALIDATION_ERROR", "The task is not valid", {
        fields: { ready_lead_days: ["ready_lead_days must be from 0 to 3660"] },
      }),
    );
    await user.click(screen.getByRole("button", { name: "Add a ready lead" }));
    await user.type(screen.getByRole("spinbutton", { name: "Days before due" }), "5{Enter}");
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent("ready_lead_days must be from 0 to 3660");
    expect(screen.getByRole("button", { name: "Add a ready lead" })).toBeInTheDocument();
  });
});

describe("the repeat", () => {
  it("is made from its pill's picker, focus then on the Repeats row that takes its place", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10" }));
    expect(screen.queryByRole("button", { name: /^Repeats: / })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Add a repeat" }));
    const list = within(picker("Repeats")).getByRole("listbox", { name: "Repeats" });
    expect(list).toHaveFocus();
    // Chosen, it is only drafted.
    await user.click(within(list).getByRole("option", { name: "Every week" }));
    await settleSteps();
    expect(srv.patches).toEqual([]);
    await user.click(within(picker("Repeats")).getByRole("button", { name: "Save" }));
    await settle(() => srv.patches.length === 1 && screen.queryByRole("dialog") === null);
    expect(JSON.parse(srv.bodies()[0])).toMatchObject({ rrule: "FREQ=WEEKLY" });
    await settle(() => document.activeElement === valueOf("Repeats"));
    expect(screen.queryByRole("button", { name: "Add a repeat" })).toBeNull();
  });
});

describe("the priority", () => {
  const list = () => screen.getByRole("listbox", { name: "Priority" });
  const option = (name: string) => within(list()).getByRole("option", { name });
  /** The option the keys are on. */
  const onOption = () => document.getElementById(list().getAttribute("aria-activedescendant")!);

  it("shows its value as a button that opens a picker, the task's checked, and closes it unchanged on Escape", async () => {
    const { srv, user } = await openTask(makeTask({ priority: 4 }));
    expect(shows("Priority", "None")).toBe(true);
    expect(valueOf("Priority")).toHaveAttribute("aria-haspopup", "dialog");
    await user.click(valueOf("Priority"));
    expect(screen.getByRole("dialog", { name: "Priority" })).toBeInTheDocument();
    expect(list()).toHaveFocus();
    expect(
      within(list())
        .getAllByRole("option")
        .map((o) => o.getAttribute("aria-label") ?? o.textContent),
    ).toEqual(["P1", "P2", "P3", "None"]);
    expect(option("None")).toHaveAttribute("aria-selected", "true");
    expect(option("P1")).toHaveAttribute("aria-selected", "false");
    expect(onOption()).toBe(option("None"));
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("listbox", { name: "Priority" }) === null);
    expect(valueOf("Priority")).toHaveFocus();
    expect(screen.getByRole("complementary")).toBeInTheDocument();
    expect(srv.patches).toEqual([]);
  });

  it("sends P2 as 2 and None as 4, showing each at once", async () => {
    const { srv, user } = await openTask(makeTask({ priority: 4 }));
    srv.pause();
    await choosePriority(user, "P2");
    await settle(() => srv.patches.length === 1 && shows("Priority", "P2"));
    // Chosen, the picker closes and focus is back on the value.
    await settle(() => document.activeElement === valueOf("Priority"));
    srv.resume();
    await choosePriority(user, "None");
    await settle(() => srv.patches.length === 2);
    expect(srv.bodies()).toEqual(['{"priority":2}', '{"priority":4}']);
  });

  it("sends nothing for the priority the task has", async () => {
    const { srv, user } = await openTask(makeTask({ priority: 2 }));
    await choosePriority(user, "P2");
    await settle(() => screen.queryByRole("listbox", { name: "Priority" }) === null);
    await settleSteps();
    expect(srv.patches).toEqual([]);
  });

  describe("by keyboard", () => {
    it("opens on Enter, moves with the arrows, saving nothing, and saves the one it is on with Enter, once", async () => {
      const { srv, user } = await openTask(makeTask({ priority: 4 }));
      valueOf("Priority").focus();
      await user.keyboard("{Enter}");
      await settle(() => document.activeElement === screen.queryByRole("listbox"));
      await user.keyboard("{ArrowUp}{ArrowUp}");
      expect(onOption()).toBe(option("P2"));
      expect(option("P2")).toHaveAttribute("data-highlighted");
      await settleSteps();
      expect(srv.patches).toEqual([]);
      await user.keyboard("{Enter}");
      await settle(() => srv.patches.length === 1 && shows("Priority", "P2"));
      expect(srv.bodies()).toEqual(['{"priority":2}']);
      expect(screen.queryByRole("listbox", { name: "Priority" })).toBeNull();
      await settle(() => document.activeElement === valueOf("Priority"));
      expect(valueOf("Priority")).toHaveAccessibleName("Priority: P2, change");
      await settleSteps();
      expect(srv.patches).toHaveLength(1);
    });

    it("goes to the first and the last on Home and End, and chooses on Space", async () => {
      const { srv, user } = await openTask(makeTask({ priority: 2 }));
      await user.click(valueOf("Priority"));
      await user.keyboard("{Home}");
      expect(onOption()).toBe(option("P1"));
      await user.keyboard("{End}");
      expect(onOption()).toBe(option("None"));
      await user.keyboard("{ArrowDown}");
      expect(onOption()).toBe(option("None"));
      await user.keyboard(" ");
      await settle(() => srv.patches.length === 1);
      expect(srv.bodies()).toEqual(['{"priority":4}']);
    });

    it("saves nothing on Escape after the arrows moved", async () => {
      const { srv, user } = await openTask(makeTask({ priority: 4 }));
      await user.click(valueOf("Priority"));
      await user.keyboard("{ArrowUp}{Escape}");
      await settle(() => screen.queryByRole("listbox", { name: "Priority" }) === null);
      expect(valueOf("Priority")).toHaveFocus();
      expect(valueOf("Priority")).toHaveAccessibleName("Priority: None, change");
      await settleSteps();
      expect(srv.patches).toEqual([]);
    });
  });

  it("goes back with the server's message beside it when refused", async () => {
    const { srv, user } = await openTask(makeTask({ priority: 4 }));
    srv.refuseNext(
      gray(400, "VALIDATION_ERROR", "The task is not valid", {
        fields: { priority: ["priority must be 1, 2, 3 or 4"] },
      }),
    );
    await choosePriority(user, "P1");
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent("priority must be 1, 2, 3 or 4");
    await settle(() => shows("Priority", "None"));
    expect(valueOf("Priority")).toHaveAccessibleDescription("priority must be 1, 2, 3 or 4");
  });
});

describe("a refusal with no message for the field", () => {
  it.each([
    ["a conflict", gray(409, "CONFLICT", "The task changed meanwhile")],
    ["a server error", gray(500, "DATABASE_ERROR", "database error")],
    ["a message for no field", gray(400, "VALIDATION_ERROR", "Something else is wrong")],
  ])("goes to the app's report, not beside the field (%s)", async (_name, reply) => {
    const { srv, user, host } = await openTask(makeTask({ priority: 4 }));
    srv.refuseNext(reply);
    await choosePriority(user, "P3");
    await settle(() => host.report.mock.calls.length === 1);
    expect(host.report.mock.calls[0][1]).toBe("saved");
    expect(screen.queryByRole("alert")).toBeNull();
    await settle(() => shows("Priority", "None"));
  });
});

describe("two edits in a row", () => {
  it("both show at once, and are sent one after the other in the order made", async () => {
    const { srv, user } = await openTask(makeTask({ title: "Pay rent", priority: 4 }));
    srv.pause();
    await user.click(titleButton());
    await user.type(titleInput(), " now{Enter}");
    await choosePriority(user, "P1");
    await settle(
      () => srv.patches.length === 1 && shows("Title", "Pay rent now") && shows("Priority", "P1"),
    );
    expect(titleButton()).toHaveAccessibleName("Title: Pay rent now, change");

    srv.resume();
    await settle(() => srv.patches.length === 2 && srv.reads.length === 2);
    expect(srv.bodies()).toEqual(['{"title":"Pay rent now"}', '{"priority":1}']);
    expect(titleButton()).toHaveAccessibleName("Title: Pay rent now, change");
    expect(shows("Priority", "P1")).toBe(true);
  });
});
