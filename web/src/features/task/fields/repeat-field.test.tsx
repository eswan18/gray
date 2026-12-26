import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";

import { ApiError } from "@/api/errors";
import type { Task, TaskPatch, User } from "@/api/types.gen";
import { OverdueField } from "@/features/task/fields/overdue-field";
import {
  CUSTOM_NOTE,
  RepeatField,
  UNDATED_NOTE,
  type FieldLayout,
} from "@/features/task/fields/repeat-field";
import { task as makeTask, user as makeUser } from "@/test/fixtures";

const MONTHS_31 =
  "This task repeats on the 31st, so it skips the months that have no 31st (the first is February 2027). Choose “Last day of the month” to repeat on every month's last day instead.";
const EVERY_3_MONTHS_29 =
  "This task repeats on the 29th, so it skips the months that have no 29th (the first is February 2027). Choose “On the last day of the month” to repeat every 3 months on the last day instead.";

function repeating(rrule: string, overrides: Partial<Task> = {}): Task {
  return makeTask({
    due_date: "2027-01-31",
    display_due_date: "2027-01-31",
    rrule,
    repeat_mode: "schedule",
    is_recurring: true,
    ...overrides,
  });
}

function setup(
  t: Task,
  options: {
    me?: User;
    onSave?: (patch: TaskPatch) => Promise<unknown>;
    layout?: FieldLayout;
  } = {},
) {
  const user = userEvent.setup();
  const onSave = vi.fn(options.onSave ?? (async () => undefined));
  const view = render(
    <RepeatField task={t} me={options.me ?? makeUser()} onSave={onSave} layout={options.layout} />,
  );
  return { user, onSave, ...view };
}

const valueButton = () => screen.getByRole("button", { name: /^Repeats: .*, change$/ });
const presets = () => screen.getByRole("listbox", { name: "Repeats" });
type User_ = ReturnType<typeof userEvent.setup>;
/** Chooses a preset from the list, as a click does. */
async function pick(user: User_, label: string) {
  await user.click(within(presets()).getByRole("option", { name: label }));
}
/** The preset the list has chosen, by its words. */
const chosen = () => within(presets()).getByRole("option", { selected: true }).textContent;
const group = (name: string) => screen.getByRole("radiogroup", { name });
/** Chooses one of a group's (Unit's, Next date's). */
async function choose(user: User_, name: string, label: string) {
  await user.click(within(group(name)).getByRole("radio", { name: label }));
}
/** What a group has chosen, by its words. */
const checked = (name: string) =>
  within(group(name)).getByRole("radio", { checked: true }).textContent;
const saveButton = () => screen.getByRole("button", { name: /^(Save|Saving…)$/ });
const warning = () => screen.getByRole("status");
const lastDay = () => screen.getByRole("checkbox", { name: "On the last day of the month" });
/** Chooses Every… n units. */
async function chooseEvery(user: ReturnType<typeof userEvent.setup>, n: string, unit: string) {
  await pick(user, "Every…");
  const input = screen.getByRole("spinbutton", { name: "Every" });
  await user.clear(input);
  await user.type(input, n);
  await choose(user, "Unit", unit);
}
/** The one patch sent, as the client would send it. */
const sent = (onSave: { mock: { calls: unknown[][] } }) => {
  expect(onSave.mock.calls).toHaveLength(1);
  return JSON.stringify(onSave.mock.calls[0][0]);
};

describe("the value", () => {
  it("shows a one-off as Doesn't repeat, as a button that opens the editor", () => {
    setup(makeTask());
    expect(valueButton()).toHaveAccessibleName("Repeats: Doesn't repeat, change");
    expect(valueButton()).toHaveTextContent("Doesn't repeat");
  });

  it("shows a repeating task's rule in words with its mode", () => {
    setup(
      repeating("FREQ=MONTHLY;INTERVAL=6", {
        due_date: "2026-12-15",
        repeat_mode: "from_completion",
      }),
    );
    expect(valueButton()).toHaveAccessibleName("Repeats: Every 6 months, from completion, change");
    // The mode beside the rule, in small words.
    expect(within(valueButton()).getByText("from completion")).toHaveClass("text-meta");
    expect(valueButton()).toHaveTextContent("Every 6 months");
  });

  it("shows a rule it cannot put into words as it is", () => {
    setup(repeating("FREQ=MONTHLY;BYDAY=-1FR", { repeat_mode: "after_today" }));
    expect(valueButton()).toHaveAccessibleName(
      "Repeats: FREQ=MONTHLY;BYDAY=-1FR, after today, change",
    );
  });

  it("shows the 31st's skipped months in the words themselves", () => {
    setup(repeating("FREQ=MONTHLY"));
    expect(valueButton()).toHaveAccessibleName(
      "Repeats: Every month on the 31st (months without a 31st are skipped), on schedule, change",
    );
  });
});

describe("making a one-off repeat", () => {
  it("warns of the months without a 31st, naming the first, which Last day of the month avoids, and sends the rule and the mode", async () => {
    const { user, onSave } = setup(makeTask({ due_date: "2027-01-31" }));
    await user.click(valueButton());
    expect(warning()).toBeEmptyDOMElement();

    await pick(user, "Every month");
    expect(warning()).toHaveTextContent(MONTHS_31);
    expect(presets()).toHaveAccessibleDescription(MONTHS_31);

    await pick(user, "Last day of the month");
    expect(warning()).toBeEmptyDOMElement();

    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":"FREQ=MONTHLY;BYMONTHDAY=-1","repeat_mode":"schedule"}');
    expect(presets).toThrow(); // closed
  });

  it("warns of every 3 months from the 29th, which skips February, and offers its last day instead", async () => {
    const { user, onSave } = setup(makeTask({ due_date: "2026-11-29" }));
    await user.click(valueButton());
    await chooseEvery(user, "3", "months");
    expect(warning()).toHaveTextContent(EVERY_3_MONTHS_29);
    expect(presets()).toHaveAccessibleDescription(EVERY_3_MONTHS_29);
    expect(lastDay()).not.toBeChecked();

    await user.click(lastDay());
    expect(warning()).toBeEmptyDOMElement();
    await user.click(saveButton());
    expect(sent(onSave)).toBe(
      '{"rrule":"FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1","repeat_mode":"schedule"}',
    );
  });

  it("does not warn of every 12 months from 31 January, which lands only on Januaries", async () => {
    const { user } = setup(makeTask({ due_date: "2027-01-31" }));
    await user.click(valueButton());
    await chooseEvery(user, "12", "months");
    expect(warning()).toBeEmptyDOMElement();
    await chooseEvery(user, "6", "months"); // January and July
    expect(warning()).toBeEmptyDOMElement();
    await chooseEvery(user, "2", "months"); // March, May, July, September and November
    expect(warning()).toHaveTextContent(
      "This task repeats on the 31st, so it skips the months that have no 31st (the first is September 2027). " +
        "Choose “On the last day of the month” to repeat every 2 months on the last day instead.",
    );
  });

  it("offers the last day of the month for months only, and sends it for months only", async () => {
    const { user, onSave } = setup(makeTask({ due_date: "2027-01-15" }));
    await user.click(valueButton());
    await chooseEvery(user, "4", "months");
    await user.click(lastDay());
    await choose(user, "Unit", "weeks");
    expect(screen.queryByRole("checkbox")).toBeNull();
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":"FREQ=WEEKLY;INTERVAL=4","repeat_mode":"schedule"}');
  });

  // 2027-01-15 is a Friday, which Every week on… starts from; Every… starts at 2 weeks.
  it.each([
    ["Every day", "FREQ=DAILY"],
    ["Every weekday", "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"],
    ["Every week", "FREQ=WEEKLY"],
    ["Every week on…", "FREQ=WEEKLY;BYDAY=FR"],
    ["Every month", "FREQ=MONTHLY"],
    ["Last day of the month", "FREQ=MONTHLY;BYMONTHDAY=-1"],
    ["Every year", "FREQ=YEARLY"],
    ["Every…", "FREQ=WEEKLY;INTERVAL=2"],
  ])("sends %s as %s", async (label, rule) => {
    const { user, onSave } = setup(makeTask({ due_date: "2027-01-15" }));
    await user.click(valueButton());
    await pick(user, label);
    expect(warning()).toBeEmptyDOMElement();
    await user.click(saveButton());
    expect(sent(onSave)).toBe(JSON.stringify({ rrule: rule, repeat_mode: "schedule" }));
  });

  it("sends Every… in days and months", async () => {
    const { user, onSave } = setup(makeTask({ due_date: "2027-01-15" }));
    await user.click(valueButton());
    await pick(user, "Every…");
    const n = screen.getByRole("spinbutton", { name: "Every" });
    await user.clear(n);
    await user.type(n, "1000");
    await choose(user, "Unit", "days");
    await user.click(saveButton());
    await user.click(valueButton());
    await pick(user, "Every…");
    await choose(user, "Unit", "months");
    await user.click(saveButton());
    expect(onSave.mock.calls.map(([p]) => (p as TaskPatch).rrule)).toEqual([
      "FREQ=DAILY;INTERVAL=1000",
      "FREQ=MONTHLY;INTERVAL=2",
    ]);
  });

  it("warns of 29 February", async () => {
    const { user } = setup(makeTask({ due_date: "2028-02-29" }));
    await user.click(valueButton());
    await pick(user, "Every year");
    expect(warning()).toHaveTextContent(
      "This task repeats on 29 February, so it repeats only in leap years (the first year it skips is 2029).",
    );
  });

  it("carries its ready date over into a lead in the same patch, saying so first, and takes the account's mode", async () => {
    const note =
      "Its ready date, 2027-01-10, will become a lead: ready 5 days before each due date, as a repeating task has no ready date.";
    const { user, onSave } = setup(makeTask({ due_date: "2027-01-15", ready_date: "2027-01-10" }), {
      me: makeUser({ new_task_repeat_mode: "after_today" }),
    });
    await user.click(valueButton());
    expect(screen.queryByText(note)).toBeNull();
    await pick(user, "Every day");
    expect(checked("Next date")).toBe("After today");
    expect(presets()).toHaveAccessibleDescription(note);
    expect(screen.getByText(note)).toBeInTheDocument();
    await user.click(saveButton());
    expect(sent(onSave)).toBe(
      '{"rrule":"FREQ=DAILY","repeat_mode":"after_today","ready_date":null,"ready_lead_days":5}',
    );
  });

  it.each([
    [
      "2027-01-16",
      "Its ready date, 2027-01-16, will be removed: it is after the due date, and a repeating task is ready a number of days before each due date.",
    ],
    [
      "2017-01-06",
      "Its ready date, 2017-01-06, will be removed: it is more than 3,660 days before the due date, the longest lead a repeating task may have.",
    ],
  ])("removes a ready date of %s that no lead gives, saying so first", async (ready, note) => {
    const { user, onSave } = setup(makeTask({ due_date: "2027-01-15", ready_date: ready }));
    await user.click(valueButton());
    await pick(user, "Every week");
    expect(presets()).toHaveAccessibleDescription(note);
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":"FREQ=WEEKLY","repeat_mode":"schedule","ready_date":null}');
  });

  it("says what becomes of the ready date while a preset's controls are still being filled in", async () => {
    const { user } = setup(makeTask({ due_date: "2026-12-14", ready_date: "2026-12-14" }));
    await user.click(valueButton());
    await pick(user, "Every week on…");
    await user.click(screen.getByRole("button", { name: "Monday" })); // no day chosen
    expect(
      screen.getByText(
        "Its ready date, 2026-12-14, will become a lead: ready on each due date, as a repeating task has no ready date.",
      ),
    ).toBeInTheDocument();
  });

  it("sends weekly days Monday first, starting from the due date's weekday", async () => {
    // 2026-12-14 is a Monday.
    const { user, onSave } = setup(makeTask({ due_date: "2026-12-14" }));
    await user.click(valueButton());
    await pick(user, "Every week on…");
    const days = screen.getByRole("group", { name: "Days" });
    const day = (name: string) => within(days).getByRole("button", { name });
    expect(day("Monday")).toHaveAttribute("aria-pressed", "true");
    expect(day("Friday")).toHaveAttribute("aria-pressed", "false");

    // By keyboard: Space presses a toggle, as Enter does.
    day("Friday").focus();
    await user.keyboard(" ");
    expect(day("Friday")).toHaveAttribute("aria-pressed", "true");
    day("Wednesday").focus();
    await user.keyboard("{Enter}");
    await user.keyboard("{Enter}");
    expect(day("Wednesday")).toHaveAttribute("aria-pressed", "false");

    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":"FREQ=WEEKLY;BYDAY=MO,FR","repeat_mode":"schedule"}');
  });

  it("sends every 3 weeks", async () => {
    const { user, onSave } = setup(makeTask({ due_date: "2027-01-15" }));
    await user.click(valueButton());
    await pick(user, "Every…");
    const n = screen.getByRole("spinbutton", { name: "Every" });
    await user.clear(n);
    await user.type(n, "3");
    expect(checked("Unit")).toBe("weeks");
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":"FREQ=WEEKLY;INTERVAL=3","repeat_mode":"schedule"}');
  });

  it.each(["1", "1001", "", "2.5"])(
    "refuses an interval of %j beside the field, without a request",
    async (value) => {
      const { user, onSave } = setup(makeTask({ due_date: "2027-01-15" }));
      await user.click(valueButton());
      await pick(user, "Every…");
      const n = screen.getByRole("spinbutton", { name: "Every" });
      await user.clear(n);
      if (value) await user.type(n, value);
      await user.click(saveButton());
      expect(onSave).not.toHaveBeenCalled();
      expect(screen.getByRole("alert")).toHaveTextContent("Enter a whole number from 2 to 1,000.");
      expect(n).toHaveAttribute("aria-invalid", "true");
      expect(n).toHaveAccessibleDescription("Enter a whole number from 2 to 1,000.");
      expect(n).toHaveFocus();
    },
  );

  it("refuses a weekly repeat with no day, without a request", async () => {
    const { user, onSave } = setup(makeTask({ due_date: "2026-12-14" }));
    await user.click(valueButton());
    await pick(user, "Every week on…");
    const days = screen.getByRole("group", { name: "Days" });
    await user.click(within(days).getByRole("button", { name: "Monday" }));
    await user.click(saveButton());
    expect(onSave).not.toHaveBeenCalled();
    expect(within(days).getByRole("alert")).toHaveTextContent("Choose at least one day.");
    expect(days).toHaveAccessibleDescription("Choose at least one day.");
    expect(within(days).getByRole("button", { name: "Monday" })).toHaveFocus();
  });

  it("cannot make an undated task repeat: Save is disabled, with the note", async () => {
    const { user, onSave } = setup(makeTask({ due_date: null, ready_date: "2027-01-10" }));
    await user.click(valueButton());
    expect(saveButton()).toBeEnabled();
    await pick(user, "Every day");
    expect(saveButton()).toBeDisabled();
    expect(saveButton()).toHaveAccessibleDescription(UNDATED_NOTE);
    // Nothing is said of its ready date: there is no due date to count from.
    expect(presets()).toHaveAccessibleDescription(UNDATED_NOTE);
    // Enter in the form does not get round it.
    presets().focus();
    await user.keyboard("{Enter}");
    expect(onSave).not.toHaveBeenCalled();
    await pick(user, "Doesn't repeat");
    expect(saveButton()).toBeEnabled();
    expect(screen.queryByText(UNDATED_NOTE)).toBeNull();
  });
});

describe("a repeating task", () => {
  it("stops repeating with the three nulls, its lead carried over into a ready date, saying so first", async () => {
    const note =
      "Its lead (ready 2 days before each due date) will become the ready date 2027-01-29, as a one-off task has no lead.";
    const { user, onSave } = setup(repeating("FREQ=DAILY", { ready_lead_days: 2 }));
    await user.click(valueButton());
    await pick(user, "Doesn't repeat");
    expect(screen.queryByRole("radiogroup", { name: "Next date" })).toBeNull();
    expect(presets()).toHaveAccessibleDescription(note);
    await user.click(saveButton());
    expect(sent(onSave)).toBe(
      '{"rrule":null,"repeat_mode":null,"ready_lead_days":null,"ready_date":"2027-01-29"}',
    );
  });

  it("stops repeating with no lead with only the three nulls, saying nothing of a ready date", async () => {
    const { user, onSave } = setup(repeating("FREQ=DAILY"));
    await user.click(valueButton());
    await pick(user, "Doesn't repeat");
    expect(presets()).not.toHaveAccessibleDescription(/ready/);
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":null,"repeat_mode":null,"ready_lead_days":null}');
  });

  it("removes a lead that would fall before 1900-01-01, saying so first", async () => {
    const { user, onSave } = setup(
      repeating("FREQ=DAILY", { due_date: "1900-01-10", ready_lead_days: 10 }),
    );
    await user.click(valueButton());
    await pick(user, "Doesn't repeat");
    expect(presets()).toHaveAccessibleDescription(
      "Its lead (ready 10 days before each due date) will be removed: counted back from the due date, it would fall before 1900-01-01, the first date a task may have.",
    );
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":null,"repeat_mode":null,"ready_lead_days":null}');
  });

  it("keeps its lead when it keeps repeating, saying nothing of it", async () => {
    const { user, onSave } = setup(repeating("FREQ=DAILY", { ready_lead_days: 2 }));
    await user.click(valueButton());
    await pick(user, "Every week");
    expect(presets()).not.toHaveAccessibleDescription(/lead/);
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":"FREQ=WEEKLY"}');
  });

  it("opens every 3 months on the last day as Every… with the box checked, and can uncheck it", async () => {
    const { user, onSave } = setup(repeating("FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1"));
    expect(valueButton()).toHaveAccessibleName(
      "Repeats: Every 3 months on the last day, on schedule, change",
    );
    await user.click(valueButton());
    expect(chosen()).toBe("Every…");
    expect(screen.getByRole("spinbutton", { name: "Every" })).toHaveValue(3);
    expect(checked("Unit")).toBe("months");
    expect(lastDay()).toBeChecked();
    await user.click(saveButton());
    expect(onSave).not.toHaveBeenCalled();

    await user.click(valueButton());
    await user.click(lastDay());
    // Due on the 31st: every 3 months from January skips April.
    expect(warning()).toHaveTextContent(/\(the first is April 2027\)/);
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":"FREQ=MONTHLY;INTERVAL=3"}');
  });

  it("stops a bump_next task's repeat with its overdue mode stay, saying so first", async () => {
    const { user, onSave } = setup(repeating("FREQ=DAILY", { overdue_mode: "bump_next" }));
    await user.click(valueButton());
    await pick(user, "Doesn't repeat");
    expect(presets()).toHaveAccessibleDescription(/When overdue becomes “Stays overdue”/);
    await user.click(saveButton());
    expect(sent(onSave)).toBe(
      '{"rrule":null,"repeat_mode":null,"ready_lead_days":null,"overdue_mode":"stay"}',
    );
  });

  it("sends only the rule when only the preset changes", async () => {
    const { user, onSave } = setup(repeating("FREQ=MONTHLY"));
    await user.click(valueButton());
    expect(chosen()).toBe("Every month");
    await pick(user, "Every week");
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":"FREQ=WEEKLY"}');
  });

  it("sends only the mode when only the mode changes", async () => {
    const { user, onSave } = setup(repeating("FREQ=MONTHLY"), {
      me: makeUser({ new_task_repeat_mode: "after_today" }),
    });
    await user.click(valueButton());
    expect(checked("Next date")).toBe("On schedule"); // the task's, not the account's
    await choose(user, "Next date", "From completion");
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"repeat_mode":"from_completion"}');
  });

  it.each([
    "FREQ=DAILY",
    "FREQ=WEEKLY",
    "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR",
    "FREQ=WEEKLY;BYDAY=MO,WE,FR",
    "FREQ=MONTHLY",
    "FREQ=MONTHLY;BYMONTHDAY=-1",
    "FREQ=YEARLY",
    "FREQ=MONTHLY;INTERVAL=6",
    "FREQ=MONTHLY;INTERVAL=6;BYMONTHDAY=-1",
  ])("opens %s as its preset, and saving it unchanged sends nothing", async (rule) => {
    const { user, onSave } = setup(repeating(rule));
    await user.click(valueButton());
    expect(chosen()).not.toBe("Keep the current rule");
    await user.click(saveButton());
    expect(onSave).not.toHaveBeenCalled();
    expect(valueButton()).toHaveFocus();
  });
});

describe("a rule set elsewhere", () => {
  it.each([
    ["FREQ=MONTHLY;BYDAY=-1FR", null],
    ["FREQ=YEARLY;INTERVAL=2", "Every 2 years"],
    ["INTERVAL=2;FREQ=WEEKLY", "Every 2 weeks"], // a preset's meaning, written otherwise
    ["FREQ=DAILY;INTERVAL=1", "Every day"],
    ["FREQ=MONTHLY;BYMONTHDAY=-1;INTERVAL=3", "Every 3 months on the last day"],
  ])("shows %s truthfully, and opening and closing never rewrites it", async (rule, words) => {
    const { user, onSave } = setup(repeating(rule, { due_date: "2027-01-15" }));
    await user.click(valueButton());
    expect(chosen()).toBe("Keep the current rule");
    expect(within(presets()).getByRole("option", { selected: true })).toHaveTextContent(
      "Keep the current rule",
    );
    // In the picker, as well as on the value under it.
    const picker = within(screen.getByRole("dialog", { name: "Repeats" }));
    expect(picker.getByText(rule)).toBeInTheDocument();
    expect(picker.getByText(CUSTOM_NOTE)).toBeInTheDocument();
    if (words) expect(screen.getByText(words, { selector: "p" })).toBeInTheDocument();
    expect(presets()).toHaveAccessibleDescription(new RegExp(CUSTOM_NOTE));

    // Save unchanged, Cancel, Escape: nothing is sent.
    await user.click(saveButton());
    await user.click(valueButton());
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await user.click(valueButton());
    await user.keyboard("{Escape}");
    expect(onSave).not.toHaveBeenCalled();

    // Only the mode changed: the rule is not sent at all.
    await user.click(valueButton());
    await choose(user, "Next date", "After today");
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"repeat_mode":"after_today"}');
  });

  it("is replaced only by choosing a preset", async () => {
    const { user, onSave } = setup(repeating("FREQ=MONTHLY;BYDAY=-1FR"));
    await user.click(valueButton());
    await pick(user, "Last day of the month");
    expect(screen.queryByText(CUSTOM_NOTE)).toBeNull();
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":"FREQ=MONTHLY;BYMONTHDAY=-1"}');
  });

  it("gets no skip warning: a rule whose day may not be the due date's is never warned of", async () => {
    // It repeats on the 15th, not on the due date's 31st.
    const { user } = setup(repeating("FREQ=MONTHLY;BYMONTHDAY=15", { due_date: "2027-01-31" }));
    await user.click(valueButton());
    expect(warning()).toBeEmptyDOMElement();
  });

  it("gets no skip warning when kept, its words saying what it skips; a preset chosen instead is warned of", async () => {
    // The CLI warns of this rule when it is set; the editor did not set it,
    // and its warning would point to choices the kept rule is not.
    const { user } = setup(repeating("INTERVAL=3;FREQ=MONTHLY", { due_date: "2026-11-29" }));
    await user.click(valueButton());
    expect(chosen()).toBe("Keep the current rule");
    expect(
      within(screen.getByRole("dialog", { name: "Repeats" })).getByText(
        "Every 3 months on the 29th (months without a 29th are skipped)",
      ),
    ).toBeInTheDocument();
    expect(warning()).toBeEmptyDOMElement();
    await chooseEvery(user, "3", "months");
    expect(warning()).toHaveTextContent(EVERY_3_MONTHS_29);
  });
});

describe("the server's refusal", () => {
  it("shows a rule's message beside the preset, and keeps the editor open", async () => {
    const { user } = setup(repeating("FREQ=DAILY", { overdue_mode: "bump_next" }), {
      onSave: async () => {
        throw new ApiError("validation", "The task is not valid", 400, "VALIDATION_ERROR", {
          rrule: ["this rule has no occurrence after the due date"],
        });
      },
    });
    await user.click(valueButton());
    await pick(user, "Every…");
    await user.click(saveButton());
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("this rule has no occurrence after the due date");
    expect(presets()).toHaveAttribute("aria-invalid", "true");
    expect(presets()).toHaveAccessibleDescription(/this rule has no occurrence after the due date/);
    expect(saveButton()).toHaveTextContent("Save");
    expect(saveButton()).toBeEnabled();
  });

  it("shows a mode's message beside the mode", async () => {
    const { user } = setup(repeating("FREQ=DAILY"), {
      onSave: async () => {
        throw new ApiError("validation", "The task is not valid", 400, "VALIDATION_ERROR", {
          repeat_mode: ["repeat_mode must be schedule, after_today or from_completion"],
        });
      },
    });
    await user.click(valueButton());
    const mode = group("Next date");
    await choose(user, "Next date", "After today");
    await user.click(saveButton());
    await screen.findByRole("alert");
    expect(mode).toHaveAttribute("aria-invalid", "true");
    expect(mode).toHaveAccessibleDescription(
      "repeat_mode must be schedule, after_today or from_completion",
    );
  });

  it("shows another field's message, or any other failure, below the editor", async () => {
    const answers = [
      new ApiError("validation", "The task is not valid", 400, "VALIDATION_ERROR", {
        due_date: ["a repeating task's due date must be no more than 100 years before today"],
      }),
      new ApiError("conflict", "The task changed meanwhile", 409, "CONFLICT"),
      new Error("not an ApiError"),
    ];
    const { user } = setup(makeTask({ due_date: "2027-01-15" }), {
      onSave: async () => {
        throw answers.shift();
      },
    });
    await user.click(valueButton());
    await pick(user, "Every day");
    await user.click(saveButton());
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "a repeating task's due date must be no more than 100 years before today",
    );
    expect(presets()).toHaveAccessibleDescription(/no more than 100 years/);
    await user.click(saveButton());
    expect(await screen.findByText("The task changed meanwhile")).toHaveAttribute("role", "alert");
    await user.click(saveButton());
    expect(await screen.findByText("Something went wrong on Gray's side.")).toHaveAttribute(
      "role",
      "alert",
    );
  });

  it("says it is saving until the server answers, staying open meanwhile, then closes", async () => {
    let answer: () => void = () => {};
    const { user, onSave } = setup(makeTask({ due_date: "2027-01-15" }), {
      onSave: () => new Promise<void>((resolve) => (answer = resolve)),
    });
    await user.click(valueButton());
    await pick(user, "Every day");
    await user.click(saveButton());
    expect(saveButton()).toHaveTextContent("Saving…");
    expect(saveButton()).toBeDisabled();
    await user.click(saveButton());
    expect(onSave).toHaveBeenCalledTimes(1);
    // A refusal would be shown here, so the editor does not close under it.
    expect(screen.getByRole("button", { name: "Cancel" })).toBeDisabled();
    presets().focus();
    await user.keyboard("{Escape}");
    expect(presets()).toBeInTheDocument();
    answer();
    // The value is back once the save is answered, and takes focus in the
    // effect after it returns (useEditorFocus): wait for that, not only for
    // the button, which a loaded machine has shown a moment before it.
    await waitFor(() => expect(screen.getByRole("button", { name: /^Repeats: / })).toHaveFocus());
  });
});

describe("the keyboard", () => {
  it("moves focus into the editor, and back to the value on Cancel, Escape and Save", async () => {
    const { user } = setup(repeating("FREQ=DAILY"));
    valueButton().focus();
    await user.keyboard("{Enter}");
    expect(presets()).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(valueButton()).toHaveFocus();

    await user.keyboard(" ");
    expect(presets()).toHaveFocus();
    await user.tab(); // the mode's group
    await user.tab(); // Save
    await user.tab(); // Cancel
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(valueButton()).toHaveFocus();
  });

  it("stops the Escape it handles from reaching the panel", async () => {
    const outer = vi.fn();
    const user = userEvent.setup();
    render(
      // eslint-disable-next-line jsx-a11y/no-static-element-interactions
      <div onKeyDown={(e) => e.key === "Escape" && outer()}>
        <RepeatField task={repeating("FREQ=DAILY")} me={makeUser()} onSave={async () => {}} />
      </div>,
    );
    await user.click(valueButton());
    await user.keyboard("{Escape}");
    expect(outer).not.toHaveBeenCalled();
  });

  it("reaches every control by Tab", async () => {
    const { user } = setup(makeTask({ due_date: "2026-12-14" }));
    await user.click(valueButton());
    await pick(user, "Every week on…");
    expect(presets()).toHaveFocus();
    const reached: string[] = [];
    for (let i = 0; i < 10; i++) {
      await user.tab();
      const el = document.activeElement as HTMLElement;
      reached.push(el.getAttribute("aria-label") ?? el.textContent ?? "");
    }
    expect(reached).toEqual([
      "Monday",
      "Tuesday",
      "Wednesday",
      "Thursday",
      "Friday",
      "Saturday",
      "Sunday",
      "On schedule", // the mode's group, by its chosen
      "Save",
      "Cancel",
    ]);
  });
});

describe("accessibility", () => {
  const axeOptions: axe.RunOptions = {
    // jsdom lays nothing out, so contrast is the tokens' test's (tokens.test.ts).
    rules: { "color-contrast": { enabled: false } },
  };

  it.each(["desktop", "phone"] as const)(
    "has no violations axe can find, closed and open with each part shown (%s)",
    async (layout) => {
      const { user, container } = setup(makeTask({ due_date: "2027-01-31" }), {
        layout,
        onSave: async () => {
          throw new ApiError("validation", "The task is not valid", 400, "VALIDATION_ERROR", {
            rrule: ["refused"],
            due_date: ["also refused"],
          });
        },
      });
      expect((await axe.run(container, axeOptions)).violations).toEqual([]);
      await user.click(valueButton());
      await pick(user, "Every month");
      expect((await axe.run(container, axeOptions)).violations).toEqual([]);
      await pick(user, "Every week on…");
      await user.click(screen.getByRole("button", { name: "Monday" }));
      await user.click(saveButton());
      expect((await axe.run(container, axeOptions)).violations).toEqual([]);
      await pick(user, "Every…");
      await choose(user, "Unit", "months");
      expect(lastDay()).toBeInTheDocument();
      await user.clear(screen.getByRole("spinbutton", { name: "Every" }));
      await user.click(saveButton());
      expect((await axe.run(container, axeOptions)).violations).toEqual([]);
      await pick(user, "Every day");
      await user.click(saveButton());
      await screen.findAllByRole("alert");
      expect((await axe.run(container, axeOptions)).violations).toEqual([]);
    },
  );

  it("gives a phone 44 px targets", async () => {
    const { user } = setup(makeTask({ due_date: "2026-12-14" }), { layout: "phone" });
    expect(valueButton()).toHaveClass("min-h-11");
    await user.click(valueButton());
    await pick(user, "Every week on…");
    for (const option of within(presets()).getAllByRole("option")) {
      expect(option).toHaveClass("min-h-12");
    }
    expect(screen.getByRole("button", { name: "Monday" })).toHaveClass("min-h-11", "min-w-11");
    for (const radio of within(group("Next date")).getAllByRole("radio")) {
      expect(radio).toHaveClass("min-h-11");
    }
    expect(saveButton()).toHaveClass("min-h-11");
    await chooseEvery(user, "2", "months");
    expect(lastDay().closest("label")).toHaveClass("min-h-11");
  });
});

describe("When overdue", () => {
  it.each([
    ["stay", "Stays overdue"],
    ["bump_today", "Moves to today"],
    ["bump_next", "Moves to the next occurrence"],
    ["expire", "Expires"],
  ])("shows %s as %j, as an editable value", (mode, words) => {
    render(
      <OverdueField
        task={makeTask({ overdue_mode: mode })}
        layout="desktop"
        overdue={{ send: vi.fn(), error: undefined, refuse: vi.fn() }}
      />,
    );
    expect(screen.getByText("When overdue")).toBeInTheDocument();
    expect(screen.getByText(words)).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: `When overdue: ${words}, change` }),
    ).toBeInTheDocument();
  });

  it.each([false, true])(
    "allows moving to the next occurrence only when repeating (%s)",
    async (repeats) => {
      const user = userEvent.setup();
      const save = vi.fn(async () => undefined);
      const task = repeats ? repeating("FREQ=DAILY") : makeTask();
      render(
        <OverdueField
          task={task}
          layout="phone"
          overdue={{ send: save, error: undefined, refuse: vi.fn() }}
        />,
      );

      await user.click(screen.getByRole("button", { name: "When overdue: Stays overdue, change" }));
      const list = screen.getByRole("listbox", { name: "When overdue" });
      expect(within(list).getByRole("option", { name: "Stays overdue" })).toHaveAttribute(
        "aria-selected",
        "true",
      );
      const next = within(list).getByRole("option", { name: "Moves to the next occurrence" });
      if (repeats) {
        expect(next).not.toHaveAttribute("aria-disabled");
      } else {
        // Not chosen by a click, and saying why.
        expect(next).toHaveAttribute("aria-disabled", "true");
        expect(next).toHaveAccessibleDescription("Repeating tasks only");
        await user.click(next);
        expect(save).not.toHaveBeenCalled();
      }
      const words = repeats ? "Moves to the next occurrence" : "Moves to today";
      await user.click(within(list).getByRole("option", { name: words }));
      const mode = repeats ? "bump_next" : "bump_today";
      expect(save).toHaveBeenCalledExactlyOnceWith({ overdue_mode: mode });
    },
  );
});
