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
  arrowOnClosedSelect,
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
/** Whether the row's value button reads "<label>: <text>, change": what the screen shows now. */
const shows = (label: string, text: string) =>
  screen.queryByRole("button", { name: `${label}: ${text}, change` }) !== null;
/** Opens the Priority row's select from its value, unless it is open, and chooses label. */
async function choosePriority(user: ReturnType<typeof screenUser>, label: string) {
  if (screen.queryByRole("combobox", { name: "Priority" }) === null) {
    await user.click(valueOf("Priority"));
  }
  await user.selectOptions(screen.getByRole("combobox", { name: "Priority" }), label);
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
    expect(screen.getByRole("combobox", { name: "Priority" })).toHaveFocus();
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
  it.each([
    [{ due_date: "2026-12-03", due_time: "14:30" }, "Today, 14:30"],
    [{ due_date: "2026-12-03", due_time: null }, "Today"],
    [{ due_date: "2026-12-18", due_time: null }, "Fri 18 Dec"],
    [{ due_date: "2026-12-18", due_time: "09:05" }, "Fri 18 Dec, 09:05"],
    [{ due_date: "2027-11-27", due_time: null }, "27 Nov 2027"],
  ])("shows %j as %j", async (due, text) => {
    await openTask(makeTask({ ...due, display_due_date: due.due_date }));
    expect(valueOf("Due")).toHaveTextContent(text);
    expect(valueOf("Due")).toHaveAccessibleName(`Due: ${text}, change`);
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
      expect(valueOf("Due")).toHaveAccessibleName("Due: Overdue, Tue 1 Dec, 09:00, change");
      expect(within(valueOf("Due")).getByText("Tue 1 Dec, 09:00")).toHaveClass(
        "font-semibold",
        "text-warn",
      );
    },
  );

  it.each([
    ["a date not overdue", { due_date: "2026-12-18", is_overdue: false }, "Fri 18 Dec"],
    [
      "a completed task's",
      { due_date: "2026-12-01", is_overdue: false, completed_at: "2026-12-02T10:00:00Z" },
      "Tue 1 Dec",
    ],
  ])("leaves %s as it was", async (_, due, text) => {
    await openTask(makeTask({ ...due, display_due_date: due.due_date }));
    expect(valueOf("Due")).toHaveAccessibleName(`Due: ${text}, change`);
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

  it("sends a date alone, and its time disabled until there is a date", async () => {
    const { srv, user } = await openTask(makeTask());
    srv.pause();
    await user.click(addDate());
    const date = screen.getByLabelText("Due date");
    const time = screen.getByLabelText("Due time");
    expect(date).toHaveFocus();
    expect(time).toBeDisabled();
    expect(time).toHaveAccessibleDescription("A time needs a date.");
    await user.type(date, "2026-12-10");
    expect(time).toBeEnabled();
    await user.click(press("Due", "Save"));
    // On screen before the answer.
    await settle(() => srv.patches.length === 1 && shows("Due", "Thu 10 Dec"));
    expect(srv.bodies()).toEqual(['{"due_date":"2026-12-10"}']);
    srv.resume();
  });

  it("sends a date and a time together, and only what changed", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10" }));
    await user.click(valueOf("Due"));
    await user.type(screen.getByLabelText("Due time"), "09:30");
    await user.keyboard("{Enter}");
    await settle(() => srv.patches.length === 1);
    expect(srv.bodies()).toEqual(['{"due_time":"09:30"}']);
    await settle(() => shows("Due", "Thu 10 Dec, 09:30"));

    await user.click(valueOf("Due"));
    await user.clear(screen.getByLabelText("Due date"));
    await user.type(screen.getByLabelText("Due date"), "2026-12-11");
    await user.click(press("Due", "Save"));
    await settle(() => srv.patches.length === 2);
    expect(srv.bodies()[1]).toBe('{"due_date":"2026-12-11"}');
  });

  it("clears both the date and the time", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10", due_time: "09:30" }));
    await user.click(valueOf("Due"));
    srv.pause();
    await user.click(press("Due", "Clear"));
    await settle(
      () =>
        srv.patches.length === 1 && screen.queryByRole("button", { name: "Add a date" }) !== null,
    );
    expect(srv.bodies()).toEqual(['{"due_date":null,"due_time":null}']);
    srv.resume();
  });

  it("sends nulls for both when the date is emptied, and nothing when unchanged", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10", due_time: "09:30" }));
    await user.click(valueOf("Due"));
    await user.click(press("Due", "Save"));
    await user.click(valueOf("Due"));
    await user.clear(screen.getByLabelText("Due date"));
    await user.click(press("Due", "Save"));
    await settle(() => srv.patches.length === 1);
    expect(srv.bodies()).toEqual(['{"due_date":null,"due_time":null}']);
  });

  it("has no Clear for a repeating task, and refuses an empty date without a request", async () => {
    const { srv, user } = await openTask(
      makeTask({
        due_date: "2026-12-10",
        rrule: "FREQ=DAILY",
        repeat_mode: "schedule",
        is_recurring: true,
      }),
    );
    await user.click(valueOf("Due"));
    expect(within(form("Due")).queryByRole("button", { name: "Clear" })).toBeNull();
    expect(screen.getByLabelText("Due date")).toBeRequired();
    await user.clear(screen.getByLabelText("Due date"));
    await user.click(press("Due", "Save"));
    expect(screen.getByRole("alert")).toHaveTextContent("A repeating task needs a due date.");
    expect(screen.getByLabelText("Due date")).toHaveAccessibleDescription(
      "A repeating task needs a due date.",
    );
    await settle(() => true);
    expect(srv.patches).toEqual([]);
  });

  it("shows the server's message for the date beside Due, with the old date again", async () => {
    const { srv, user } = await openTask(makeTask({ due_date: "2026-12-10" }));
    srv.refuseNext(
      gray(400, "VALIDATION_ERROR", "The task is not valid", {
        fields: { due_date: ["due_date must be between 1900-01-01 and 2200-12-31"] },
      }),
    );
    await user.click(valueOf("Due"));
    await user.clear(screen.getByLabelText("Due date"));
    await user.type(screen.getByLabelText("Due date"), "2201-01-01");
    await user.click(press("Due", "Save"));
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent(
      "due_date must be between 1900-01-01 and 2200-12-31",
    );
    expect(valueOf("Due")).toHaveTextContent("Thu 10 Dec");
    expect(valueOf("Due")).toHaveAccessibleDescription(
      "in 7 days due_date must be between 1900-01-01 and 2200-12-31",
    );
  });

  it("keeps the date being chosen when the task is read again", async () => {
    const t = makeTask({ due_date: "2026-12-10" });
    const { srv, user, queryClient } = await openTask(t);
    await user.click(valueOf("Due"));
    await user.clear(screen.getByLabelText("Due date"));
    await user.type(screen.getByLabelText("Due date"), "2026-12-24");
    srv.task = {
      ...t,
      title: "Renamed in the CLI",
      due_date: "2026-12-12",
      display_due_date: "2026-12-12",
    };
    void queryClient.refetchQueries({ queryKey: keys.task(t.id) });
    await settle(() => shows("Title", "Renamed in the CLI"));
    expect(screen.getByLabelText("Due date")).toHaveValue("2026-12-24");
  });
});

describe("when it is ready", () => {
  it("is a date for a one-off task, cleared to null", async () => {
    const { srv, user } = await openTask(makeTask({ ready_date: null }));
    expect(screen.queryByRole("button", { name: /^Ready: / })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Add a ready date" }));
    await user.type(screen.getByLabelText("Ready date"), "2026-12-08");
    await user.click(press("Ready", "Save"));
    await settle(() => srv.patches.length === 1 && shows("Ready", "Tue 8 Dec"));
    expect(srv.bodies()).toEqual(['{"ready_date":"2026-12-08"}']);

    await user.click(valueOf("Ready"));
    await user.click(press("Ready", "Clear"));
    await settle(
      () =>
        srv.patches.length === 2 &&
        screen.queryByRole("button", { name: "Add a ready date" }) !== null,
    );
    expect(srv.bodies()[1]).toBe('{"ready_date":null}');
  });

  it("is a number of days before the due date for a repeating task: 0 accepted, 3,661 refused unsent", async () => {
    const repeating = makeTask({
      due_date: "2026-12-10",
      rrule: "FREQ=WEEKLY",
      repeat_mode: "schedule",
      is_recurring: true,
      ready_lead_days: 2,
    });
    const { srv, user } = await openTask(repeating);
    expect(valueOf("Ready")).toHaveTextContent("2 days before");
    expect(valueOf("Ready")).toHaveTextContent("Tue 8 Dec");
    expect(valueOf("Ready")).toHaveAccessibleName("Ready: 2 days before each due date, change");
    expect(screen.queryByLabelText("Ready date")).toBeNull();

    await user.click(valueOf("Ready"));
    const days = screen.getByRole("spinbutton", { name: "Days before due" });
    expect(days).toHaveValue(2);
    await user.clear(days);
    await user.type(days, "3661");
    await user.click(press("Ready", "Save"));
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Enter a whole number of days from 0 to 3,660.",
    );
    expect(days).toHaveAccessibleDescription("Enter a whole number of days from 0 to 3,660.");
    await settle(() => true);
    expect(srv.patches).toEqual([]);

    await user.clear(days);
    await user.type(days, "0");
    await user.click(press("Ready", "Save"));
    await settle(() => srv.patches.length === 1 && shows("Ready", "On each due date"));
    expect(srv.bodies()).toEqual(['{"ready_lead_days":0}']);

    await user.click(valueOf("Ready"));
    await user.click(press("Ready", "Clear"));
    await settle(
      () =>
        srv.patches.length === 2 &&
        screen.queryByRole("button", { name: "Add a ready lead" }) !== null,
    );
    expect(srv.bodies()[1]).toBe('{"ready_lead_days":null}');
  });

  it("shows the server's message for the lead beside Ready", async () => {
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
    await user.type(screen.getByRole("spinbutton", { name: "Days before due" }), "5");
    await user.keyboard("{Enter}");
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent("ready_lead_days must be from 0 to 3660");
  });
});

describe("the priority", () => {
  it("shows its value as a button that opens a select, focused, and closes it unchanged on Escape", async () => {
    const { srv, user } = await openTask(makeTask({ priority: 4 }));
    expect(shows("Priority", "None")).toBe(true);
    expect(screen.queryByRole("combobox", { name: "Priority" })).toBeNull();
    await user.click(valueOf("Priority"));
    expect(screen.getByRole("combobox", { name: "Priority" })).toHaveFocus();
    expect(screen.getByRole("combobox", { name: "Priority" })).toHaveDisplayValue("None");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("combobox", { name: "Priority" })).toBeNull();
    expect(valueOf("Priority")).toHaveFocus();
    expect(srv.patches).toEqual([]);
  });

  it("sends P2 as 2 and None as 4, showing each at once", async () => {
    const { srv, user } = await openTask(makeTask({ priority: 4 }));
    srv.pause();
    await choosePriority(user, "P2");
    await settle(() => srv.patches.length === 1 && shows("Priority", "P2"));
    // Chosen, the select closes and focus is back on the value.
    expect(valueOf("Priority")).toHaveFocus();
    srv.resume();
    await choosePriority(user, "None");
    await settle(() => srv.patches.length === 2);
    expect(srv.bodies()).toEqual(['{"priority":2}', '{"priority":4}']);
  });

  describe("by keyboard", () => {
    const select = () => screen.getByRole<HTMLSelectElement>("combobox", { name: "Priority" });

    it("moves through the options with the arrows, saving nothing, and saves the one shown on Enter, once", async () => {
      const { srv, user } = await openTask(makeTask({ priority: 4 }));
      await user.click(valueOf("Priority"));
      arrowOnClosedSelect(select(), "ArrowDown"); // P1
      arrowOnClosedSelect(select(), "ArrowDown"); // P2
      await settleSteps();
      // Still open, on P2, with focus, and nothing sent.
      expect(select()).toHaveFocus();
      expect(select()).toHaveDisplayValue("P2");
      expect(srv.patches).toEqual([]);
      await user.keyboard("{Enter}");
      await settle(() => srv.patches.length === 1 && shows("Priority", "P2"));
      expect(srv.bodies()).toEqual(['{"priority":2}']);
      expect(screen.queryByRole("combobox", { name: "Priority" })).toBeNull();
      expect(valueOf("Priority")).toHaveFocus();
      expect(valueOf("Priority")).toHaveAccessibleName("Priority: P2, change");
      await settleSteps();
      expect(srv.patches).toHaveLength(1);
    });

    it("saves the option the arrows reached when focus leaves it", async () => {
      const { srv, user } = await openTask(makeTask({ priority: 4 }));
      await user.click(valueOf("Priority"));
      arrowOnClosedSelect(select(), "ArrowDown");
      arrowOnClosedSelect(select(), "ArrowDown");
      arrowOnClosedSelect(select(), "ArrowDown"); // P3
      await settleSteps();
      expect(srv.patches).toEqual([]);
      await user.tab();
      await settle(() => srv.patches.length === 1 && shows("Priority", "P3"));
      expect(srv.bodies()).toEqual(['{"priority":3}']);
      expect(screen.queryByRole("combobox", { name: "Priority" })).toBeNull();
    });

    it("takes back the options moved through on Escape, saving nothing", async () => {
      const { srv, user } = await openTask(makeTask({ priority: 4 }));
      await user.click(valueOf("Priority"));
      arrowOnClosedSelect(select(), "ArrowDown");
      await user.keyboard("{Escape}");
      expect(screen.queryByRole("combobox", { name: "Priority" })).toBeNull();
      expect(valueOf("Priority")).toHaveFocus();
      expect(valueOf("Priority")).toHaveAccessibleName("Priority: None, change");
      await settleSteps();
      expect(srv.patches).toEqual([]);
    });

    it("closes on Enter or on leaving with nothing moved, saving nothing", async () => {
      const { srv, user } = await openTask(makeTask({ priority: 2 }));
      await user.click(valueOf("Priority"));
      arrowOnClosedSelect(select(), "ArrowDown");
      arrowOnClosedSelect(select(), "ArrowUp"); // back on P2
      await user.keyboard("{Enter}");
      expect(screen.queryByRole("combobox", { name: "Priority" })).toBeNull();
      expect(valueOf("Priority")).toHaveFocus();
      await user.click(valueOf("Priority"));
      await user.tab();
      expect(screen.queryByRole("combobox", { name: "Priority" })).toBeNull();
      await settleSteps();
      expect(srv.patches).toEqual([]);
    });

    it("saves at once a choice made in the open list, after the key that opened it", async () => {
      const { srv, user } = await openTask(makeTask({ priority: 4 }));
      await user.click(valueOf("Priority"));
      // macOS: the arrow opens the list, which has the keys until a choice.
      fireEvent.keyDown(select(), { key: "ArrowDown" });
      fireEvent.keyUp(select(), { key: "ArrowDown" });
      await settleSteps(2);
      fireEvent.change(select(), { target: { value: "1" } });
      await settle(() => srv.patches.length === 1 && shows("Priority", "P1"));
      expect(srv.bodies()).toEqual(['{"priority":1}']);
      expect(screen.queryByRole("combobox", { name: "Priority" })).toBeNull();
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
