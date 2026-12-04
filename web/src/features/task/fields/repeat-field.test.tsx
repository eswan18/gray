import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";

import { ApiError } from "@/api/errors";
import type { Task, TaskPatch, User } from "@/api/types.gen";
import {
  CUSTOM_NOTE,
  OverdueField,
  RepeatField,
  UNDATED_NOTE,
  type FieldLayout,
} from "@/features/task/fields/repeat-field";
import { task as makeTask, user as makeUser } from "@/test/fixtures";

const MONTHS_31 =
  "This task repeats on the 31st, so it skips the months that have no 31st. Choose “Last day of the month” to repeat on every month's last day instead.";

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
const presets = () => screen.getByRole("combobox", { name: "Repeats" });
const saveButton = () => screen.getByRole("button", { name: /^(Save|Saving…)$/ });
const warning = () => screen.getByRole("status");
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
    expect(valueButton()).toHaveTextContent("Every 6 months, from completion");
  });

  it("shows a rule it cannot put into words as it is", () => {
    setup(repeating("FREQ=MONTHLY;BYDAY=-1FR", { repeat_mode: "after_today" }));
    expect(valueButton()).toHaveTextContent("FREQ=MONTHLY;BYDAY=-1FR, after today");
  });

  it("shows the 31st's skipped months in the words themselves", () => {
    setup(repeating("FREQ=MONTHLY"));
    expect(valueButton()).toHaveTextContent(
      "Every month on the 31st (months without a 31st are skipped), on schedule",
    );
  });
});

describe("making a one-off repeat", () => {
  it("warns of the months without a 31st, which Last day of the month avoids, and sends the rule, the mode and ready_date null", async () => {
    const { user, onSave } = setup(makeTask({ due_date: "2027-01-31" }));
    await user.click(valueButton());
    expect(warning()).toBeEmptyDOMElement();

    await user.selectOptions(presets(), "Every month");
    expect(warning()).toHaveTextContent(MONTHS_31);
    expect(presets()).toHaveAccessibleDescription(MONTHS_31);

    await user.selectOptions(presets(), "Last day of the month");
    expect(warning()).toBeEmptyDOMElement();

    await user.click(saveButton());
    expect(sent(onSave)).toBe(
      '{"rrule":"FREQ=MONTHLY;BYMONTHDAY=-1","repeat_mode":"schedule","ready_date":null}',
    );
    expect(presets).toThrow(); // closed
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
    await user.selectOptions(presets(), label);
    expect(warning()).toBeEmptyDOMElement();
    await user.click(saveButton());
    expect(sent(onSave)).toBe(
      JSON.stringify({ rrule: rule, repeat_mode: "schedule", ready_date: null }),
    );
  });

  it("sends Every… in days and months", async () => {
    const { user, onSave } = setup(makeTask({ due_date: "2027-01-15" }));
    await user.click(valueButton());
    await user.selectOptions(presets(), "Every…");
    const n = screen.getByRole("spinbutton", { name: "Every" });
    await user.clear(n);
    await user.type(n, "1000");
    await user.selectOptions(screen.getByRole("combobox", { name: "Unit" }), "days");
    await user.click(saveButton());
    await user.click(valueButton());
    await user.selectOptions(presets(), "Every…");
    await user.selectOptions(screen.getByRole("combobox", { name: "Unit" }), "months");
    await user.click(saveButton());
    expect(onSave.mock.calls.map(([p]) => (p as TaskPatch).rrule)).toEqual([
      "FREQ=DAILY;INTERVAL=1000",
      "FREQ=MONTHLY;INTERVAL=2",
    ]);
  });

  it("warns of 29 February", async () => {
    const { user } = setup(makeTask({ due_date: "2028-02-29" }));
    await user.click(valueButton());
    await user.selectOptions(presets(), "Every year");
    expect(warning()).toHaveTextContent(
      "This task repeats on 29 February, so it repeats only in leap years.",
    );
  });

  it("clears its ready date in the same patch, says so first, and takes the account's mode", async () => {
    const { user, onSave } = setup(makeTask({ due_date: "2027-01-15", ready_date: "2027-01-10" }), {
      me: makeUser({ new_task_repeat_mode: "after_today" }),
    });
    await user.click(valueButton());
    await user.selectOptions(presets(), "Every day");
    expect(screen.getByRole("combobox", { name: "Next date" })).toHaveValue("after_today");
    expect(presets()).toHaveAccessibleDescription(/Its ready date will be cleared/);
    await user.click(saveButton());
    expect(sent(onSave)).toBe(
      '{"rrule":"FREQ=DAILY","repeat_mode":"after_today","ready_date":null}',
    );
  });

  it("sends weekly days Monday first, starting from the due date's weekday", async () => {
    // 2026-12-14 is a Monday.
    const { user, onSave } = setup(makeTask({ due_date: "2026-12-14" }));
    await user.click(valueButton());
    await user.selectOptions(presets(), "Every week on…");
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
    expect(sent(onSave)).toBe(
      '{"rrule":"FREQ=WEEKLY;BYDAY=MO,FR","repeat_mode":"schedule","ready_date":null}',
    );
  });

  it("sends every 3 weeks", async () => {
    const { user, onSave } = setup(makeTask({ due_date: "2027-01-15" }));
    await user.click(valueButton());
    await user.selectOptions(presets(), "Every…");
    const n = screen.getByRole("spinbutton", { name: "Every" });
    await user.clear(n);
    await user.type(n, "3");
    expect(screen.getByRole("combobox", { name: "Unit" })).toHaveValue("week");
    await user.click(saveButton());
    expect(sent(onSave)).toBe(
      '{"rrule":"FREQ=WEEKLY;INTERVAL=3","repeat_mode":"schedule","ready_date":null}',
    );
  });

  it.each(["1", "1001", "", "2.5"])(
    "refuses an interval of %j beside the field, without a request",
    async (value) => {
      const { user, onSave } = setup(makeTask({ due_date: "2027-01-15" }));
      await user.click(valueButton());
      await user.selectOptions(presets(), "Every…");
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
    await user.selectOptions(presets(), "Every week on…");
    const days = screen.getByRole("group", { name: "Days" });
    await user.click(within(days).getByRole("button", { name: "Monday" }));
    await user.click(saveButton());
    expect(onSave).not.toHaveBeenCalled();
    expect(within(days).getByRole("alert")).toHaveTextContent("Choose at least one day.");
    expect(days).toHaveAccessibleDescription("Choose at least one day.");
    expect(within(days).getByRole("button", { name: "Monday" })).toHaveFocus();
  });

  it("cannot make an undated task repeat: Save is disabled, with the note", async () => {
    const { user, onSave } = setup(makeTask({ due_date: null }));
    await user.click(valueButton());
    expect(saveButton()).toBeEnabled();
    await user.selectOptions(presets(), "Every day");
    expect(saveButton()).toBeDisabled();
    expect(saveButton()).toHaveAccessibleDescription(UNDATED_NOTE);
    expect(presets()).toHaveAccessibleDescription(UNDATED_NOTE);
    // Enter in the form does not get round it.
    presets().focus();
    await user.keyboard("{Enter}");
    expect(onSave).not.toHaveBeenCalled();
    await user.selectOptions(presets(), "Doesn't repeat");
    expect(saveButton()).toBeEnabled();
    expect(screen.queryByText(UNDATED_NOTE)).toBeNull();
  });
});

describe("a repeating task", () => {
  it("stops repeating with the three nulls", async () => {
    const { user, onSave } = setup(repeating("FREQ=DAILY", { ready_lead_days: 2 }));
    await user.click(valueButton());
    await user.selectOptions(presets(), "Doesn't repeat");
    expect(screen.queryByRole("combobox", { name: "Next date" })).toBeNull();
    expect(presets()).toHaveAccessibleDescription(/Its ready lead will be cleared/);
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":null,"repeat_mode":null,"ready_lead_days":null}');
  });

  it("stops a bump_next task's repeat with its overdue mode stay, saying so first", async () => {
    const { user, onSave } = setup(repeating("FREQ=DAILY", { overdue_mode: "bump_next" }));
    await user.click(valueButton());
    await user.selectOptions(presets(), "Doesn't repeat");
    expect(presets()).toHaveAccessibleDescription(/When overdue becomes “Stays overdue”/);
    await user.click(saveButton());
    expect(sent(onSave)).toBe(
      '{"rrule":null,"repeat_mode":null,"ready_lead_days":null,"overdue_mode":"stay"}',
    );
  });

  it("sends only the rule when only the preset changes", async () => {
    const { user, onSave } = setup(repeating("FREQ=MONTHLY"));
    await user.click(valueButton());
    expect(presets()).toHaveValue("monthly");
    await user.selectOptions(presets(), "Every week");
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":"FREQ=WEEKLY"}');
  });

  it("sends only the mode when only the mode changes", async () => {
    const { user, onSave } = setup(repeating("FREQ=MONTHLY"), {
      me: makeUser({ new_task_repeat_mode: "after_today" }),
    });
    await user.click(valueButton());
    const mode = screen.getByRole("combobox", { name: "Next date" });
    expect(mode).toHaveValue("schedule"); // the task's, not the account's
    await user.selectOptions(mode, "From completion");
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
  ])("opens %s as its preset, and saving it unchanged sends nothing", async (rule) => {
    const { user, onSave } = setup(repeating(rule));
    await user.click(valueButton());
    expect(presets()).not.toHaveValue("custom");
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
  ])("shows %s truthfully, and opening and closing never rewrites it", async (rule, words) => {
    const { user, onSave } = setup(repeating(rule, { due_date: "2027-01-15" }));
    await user.click(valueButton());
    expect(presets()).toHaveValue("custom");
    expect(within(presets()).getByRole("option", { selected: true })).toHaveTextContent(
      "Keep the current rule",
    );
    expect(screen.getByText(rule)).toBeInTheDocument();
    expect(screen.getByText(CUSTOM_NOTE)).toBeInTheDocument();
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
    await user.selectOptions(screen.getByRole("combobox", { name: "Next date" }), "After today");
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"repeat_mode":"after_today"}');
  });

  it("is replaced only by choosing a preset", async () => {
    const { user, onSave } = setup(repeating("FREQ=MONTHLY;BYDAY=-1FR"));
    await user.click(valueButton());
    await user.selectOptions(presets(), "Last day of the month");
    expect(screen.queryByText(CUSTOM_NOTE)).toBeNull();
    await user.click(saveButton());
    expect(sent(onSave)).toBe('{"rrule":"FREQ=MONTHLY;BYMONTHDAY=-1"}');
  });

  it("gets no skip warning, which could say what is not so of it", async () => {
    // The CLI's SkipWarning would say this repeats on the 31st; it repeats on the 15th.
    const { user } = setup(repeating("FREQ=MONTHLY;BYMONTHDAY=15", { due_date: "2027-01-31" }));
    await user.click(valueButton());
    expect(warning()).toBeEmptyDOMElement();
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
    await user.selectOptions(presets(), "Every…");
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
    const mode = screen.getByRole("combobox", { name: "Next date" });
    await user.selectOptions(mode, "After today");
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
    await user.selectOptions(presets(), "Every day");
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
    await user.selectOptions(presets(), "Every day");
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
    expect(await screen.findByRole("button", { name: /^Repeats: / })).toHaveFocus();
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
    await user.tab(); // the mode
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
    await user.selectOptions(presets(), "Every week on…");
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
      "On scheduleAfter todayFrom completion", // the mode's select, by its options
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
      await user.selectOptions(presets(), "Every month");
      expect((await axe.run(container, axeOptions)).violations).toEqual([]);
      await user.selectOptions(presets(), "Every week on…");
      await user.click(screen.getByRole("button", { name: "Monday" }));
      await user.click(saveButton());
      expect((await axe.run(container, axeOptions)).violations).toEqual([]);
      await user.selectOptions(presets(), "Every…");
      await user.clear(screen.getByRole("spinbutton", { name: "Every" }));
      await user.click(saveButton());
      expect((await axe.run(container, axeOptions)).violations).toEqual([]);
      await user.selectOptions(presets(), "Every day");
      await user.click(saveButton());
      await screen.findAllByRole("alert");
      expect((await axe.run(container, axeOptions)).violations).toEqual([]);
    },
  );

  it("gives a phone 44 px targets", async () => {
    const { user } = setup(makeTask({ due_date: "2026-12-14" }), { layout: "phone" });
    expect(valueButton()).toHaveClass("min-h-11");
    await user.click(valueButton());
    await user.selectOptions(presets(), "Every week on…");
    expect(presets()).toHaveClass("min-h-11");
    expect(screen.getByRole("button", { name: "Monday" })).toHaveClass("min-h-11", "min-w-11");
    expect(saveButton()).toHaveClass("min-h-11");
  });
});

describe("When overdue", () => {
  it.each([
    ["stay", "Stays overdue"],
    ["bump_today", "Moves to today"],
    ["bump_next", "Moves to the next occurrence"],
    ["expire", "Expires"],
  ])("shows %s as %j, with nothing to press", (mode, words) => {
    render(<OverdueField task={{ overdue_mode: mode }} />);
    expect(screen.getByText("When overdue")).toBeInTheDocument();
    expect(screen.getByText(words)).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });
});
