import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import type { Task } from "@/api/types.gen";
import { DESCRIPTION_LINE_MAX } from "@/lib/description-line";
import { task } from "@/test/fixtures";
import { RowMenuProvider } from "@/features/row-menu/row-menu";
import { renderWithProviders, type Layout } from "@/test/render";
import { TaskRow, type TaskRowProps } from "@/ui/task-row";

const TODAY = "2026-12-03";

/** The row's line: what holds the checkbox, the title and the date. */
const line = (li: HTMLElement) => within(li).getByRole("checkbox").closest("[data-row-line]")!;

function row(t: Task, layout: Layout = "desktop", props: Partial<TaskRowProps> = {}) {
  const onComplete = vi.fn();
  const view = renderWithProviders(
    <ul>
      <TaskRow task={t} today={TODAY} layout={layout} onComplete={onComplete} {...props} />
    </ul>,
    { layout },
  );
  const li = view.container.querySelector("li")!;
  return { ...view, li, onComplete };
}

const rent = (overrides: Partial<Task> = {}) =>
  task({
    title: "Pay rent",
    project_name: "Finance",
    priority: 1,
    is_recurring: true,
    rrule: "FREQ=MONTHLY",
    repeat_mode: "schedule",
    due_date: "2026-12-18",
    display_due_date: "2026-12-18",
    ...overrides,
  });

describe("on desktop", () => {
  it("is one line: the checkbox, the title as a link to the task, the repeat mark, the badge, the project and the date", () => {
    const t = rent();
    const { li } = row(t);
    expect(li.id).toBe("row-" + t.id);

    const check = within(li).getByRole("checkbox", { name: "Complete “Pay rent”" });
    expect(check).not.toBeChecked();

    const link = within(li).getByRole("link", { name: "Pay rent" });
    // The whole id, never the short one, which can grow ambiguous.
    expect(link).toHaveAttribute("href", "/task/" + t.id);
    expect(link).toHaveClass("truncate");
    // Underlined while a mouse rests on it or the keyboard's focus is on it,
    // never left behind by a tap (index.css's mouse-hover).
    expect(link).toHaveClass("mouse-hover:underline", "focus-visible:underline");
    expect(link).not.toHaveClass("hover:underline");
    expect(line(li)).toHaveClass("min-h-[38px]");

    expect(within(li).getByRole("img", { name: "Repeats" })).toBeInTheDocument();
    expect(within(li).getByText("P1")).toBeInTheDocument();
    expect(within(li).getByText("Priority 1")).toBeInTheDocument();
    expect(within(li).getByText("Finance")).toHaveClass("text-meta", "text-muted");

    const due = li.querySelector("time")!;
    expect(due).toHaveAttribute("datetime", "2026-12-18");
    expect(due).toHaveTextContent(/^Fri 18 Dec$/);
    expect(due).toHaveClass("w-[124px]", "text-right", "tabular-nums");
    expect(due).not.toHaveClass("text-warn");

    // In this order, left to right.
    const order = [check, link, within(li).getByRole("img", { name: "Repeats" })];
    for (let i = 1; i < order.length; i++) {
      expect(
        order[i - 1].compareDocumentPosition(order[i]) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    }
  });

  it("has no repeat mark for a one-off and no badge for the default priority", () => {
    const { li } = row(rent({ is_recurring: false, rrule: null, repeat_mode: null, priority: 4 }));
    expect(within(li).queryByRole("img", { name: "Repeats" })).toBeNull();
    expect(within(li).queryByText(/^P\d$/)).toBeNull();
    expect(within(li).queryByText(/Priority/)).toBeNull();
  });

  it.each([2, 3])("shows priority %i as a badge", (priority) => {
    const { li } = row(rent({ priority }));
    expect(within(li).getByText(`P${priority}`)).toBeInTheDocument();
    expect(within(li).getByText(`Priority ${priority}`)).toBeInTheDocument();
  });

  it("puts an overdue date in the warning colour, in bold, said as overdue", () => {
    const { li } = row(
      rent({ due_date: "2026-11-27", display_due_date: "2026-11-27", is_overdue: true }),
    );
    const due = li.querySelector("time")!;
    expect(due).toHaveClass("text-warn", "font-semibold");
    expect(due).toHaveTextContent(/^Overdue, Fri 27 Nov$/);
  });

  it("shows the time of a task due today at a time, and Today for one without", () => {
    const timed = row(rent({ display_due_date: TODAY, due_date: TODAY, due_time: "09:30" }));
    expect(timed.li.querySelector("time")).toHaveTextContent(/^09:30$/);
    expect(timed.li.querySelector("time")).not.toHaveClass("text-warn");
    timed.unmount();
    const untimed = row(rent({ display_due_date: TODAY, due_date: TODAY }));
    expect(untimed.li.querySelector("time")).toHaveTextContent(/^Today$/);
  });

  it("keeps an empty due column for a task with no date, so the columns line up", () => {
    const { li } = row(rent({ due_date: null, display_due_date: null, is_recurring: false }));
    expect(li.querySelector("time")).toBeNull();
    const cell = line(li).lastElementChild!;
    expect(cell).toHaveClass("w-[124px]");
    expect(cell).toHaveTextContent("");
  });

  it("renders a hostile title as its literal text", () => {
    const hostile = `<img src=x onerror=alert(1)>`;
    const { li } = row(rent({ title: hostile, project_name: "<b>bold</b>" }));
    expect(within(li).getByRole("link")).toHaveTextContent(hostile);
    expect(within(li).getByRole("checkbox")).toHaveAccessibleName(`Complete “${hostile}”`);
    expect(li.querySelector("img")).toBeNull();
    expect(li.querySelector("b")).toBeNull();
    expect(li).toHaveTextContent("<b>bold</b>");
  });

  it("keeps a long, right-to-left or emoji title to one cut line beside the rest", () => {
    for (const title of [
      "x".repeat(500),
      "دفع الإيجار قبل نهاية الشهر وإرسال الإيصال إلى المالك",
      "🎉🎂 Birthday 👩‍👩‍👧‍👦 party, with a title long enough to need cutting off at the end",
    ]) {
      const { li, unmount } = row(rent({ title, project_name: "A project name ".repeat(10) }));
      const link = within(li).getByRole("link");
      expect(link).toHaveTextContent(title);
      // One line, cut with an ellipsis, in its own direction, and able to
      // shrink below its text's width (min-w-0) so the row never widens.
      expect(link).toHaveClass("truncate", "min-w-0");
      expect(link).toHaveAttribute("dir", "auto");
      const project = within(li).getByText(/A project name/);
      expect(project).toHaveClass("truncate");
      expect(project).toHaveAttribute("dir", "auto");
      expect(li.querySelector("time")).toHaveClass("shrink-0");
      unmount();
    }
  });

  it("gives the title what it needs first, and the project the room left, from 160 px of it up to 320", () => {
    const name = "Quarterly planning for the household budget review";
    const { li } = row(rent({ title: "Gym", project_name: name }));
    // The title is as wide as its words, and cut only when the line has no
    // room for them beside the project's least; what is left over lies
    // after it, so that the project still ends at the due column.
    const link = within(li).getByRole("link", { name: "Gym" });
    expect(link).not.toHaveClass("flex-1");
    expect(link).toHaveClass("min-w-0", "truncate", "mr-auto");
    // The project takes the room left, up to its own width...
    const text = within(li).getByText(name);
    const project = text.parentElement!;
    expect(project).toHaveClass("flex-[1000000_1_0%]", "max-w-max");
    // ...between the bounds two invisible copies of its name set: 160 px of
    // it at least (all of it, when shorter), 320 px at most. The name shown
    // fills that box, and is cut in it.
    expect(project).toHaveAttribute("data-meta", name);
    expect(project.className).toMatch(/(^| )before:max-w-\[160px\]( |$)/);
    expect(project.className).toMatch(/(^| )after:max-w-\[320px\]( |$)/);
    expect(text).toHaveClass("w-0", "min-w-full", "truncate", "text-meta", "text-muted");
    expect(text).toHaveAttribute("dir", "auto");
  });

  it("calls onComplete with the task when its checkbox is pressed, by mouse or keyboard", async () => {
    const user = userEvent.setup();
    const t = rent();
    const { li, onComplete } = row(t);
    await user.click(within(li).getByRole("checkbox"));
    expect(onComplete).toHaveBeenCalledTimes(1);
    expect(onComplete).toHaveBeenCalledWith(t);
    within(li).getByRole("checkbox").focus();
    await user.keyboard(" ");
    expect(onComplete).toHaveBeenCalledTimes(2);
  });

  it("while completing, checks the box and strikes the title through in muted", () => {
    const { li } = row(rent(), "desktop", { completing: true });
    expect(within(li).getByRole("checkbox")).toBeChecked();
    expect(within(li).getByRole("link")).toHaveClass("line-through", "text-muted");
  });

  it("shows a completed task checked and struck through", () => {
    const { li } = row(rent({ completed_at: "2026-12-03T10:00:00Z" }));
    expect(within(li).getByRole("checkbox")).toBeChecked();
    expect(within(li).getByRole("link")).toHaveClass("line-through");
  });

  it("marks the keyboard's selection and a just-advanced task with the chip background", () => {
    const selected = row(rent(), "desktop", { selected: true });
    expect(selected.li).toHaveClass("bg-chip");
    selected.unmount();
    const advanced = row(rent(), "desktop", { advanced: true });
    expect(advanced.li).toHaveClass("bg-chip");
    advanced.unmount();
    expect(row(rent()).li).not.toHaveClass("bg-chip");
  });
});

describe("on a phone", () => {
  it("is two lines: the title over project, priority and repeat, with a 44 px checkbox", () => {
    const t = rent();
    const { li } = row(t, "phone");
    const check = within(li).getByRole("checkbox", { name: "Complete “Pay rent”" });
    expect(check).toHaveClass("size-11");

    const link = within(li).getByRole("link", { name: "Pay rent" });
    expect(link).toHaveAttribute("href", "/task/" + t.id);

    const meta = screen.getByText("Finance · P1 · repeats");
    expect(meta).toHaveClass("text-meta", "text-muted", "truncate");
    // The title's line holds the date, which takes what it needs from the
    // title; the meta line runs under both, the row's whole width.
    const due = li.querySelector("time")!;
    expect(due).toHaveTextContent(/^Fri 18 Dec$/);
    expect(link.parentElement).toBe(due.parentElement);
    expect(meta.parentElement).toBe(link.parentElement!.parentElement);
    expect(link.parentElement!.nextElementSibling).toBe(meta);
    // No badge and no repeat icon: they are words in the meta line.
    expect(within(li).queryByRole("img", { name: "Repeats" })).toBeNull();
    expect(line(li)).toHaveClass("min-h-[52px]");
  });

  it("leaves out of the meta line what the task does not have", () => {
    const { li } = row(rent({ priority: 4, is_recurring: false }), "phone");
    expect(within(li).getByText("Finance")).toHaveClass("text-meta");
    expect(li).not.toHaveTextContent("·");
  });

  it("completes with the checkbox, and shows completing as on desktop", async () => {
    const user = userEvent.setup();
    const t = rent();
    const open = row(t, "phone");
    await user.click(within(open.li).getByRole("checkbox"));
    expect(open.onComplete).toHaveBeenCalledWith(t);
    open.unmount();

    const { li, onComplete } = row(t, "phone", { completing: true });
    expect(within(li).getByRole("checkbox")).toBeChecked();
    expect(within(li).getByRole("link")).toHaveClass("line-through", "text-muted");
    // Being completed: read only, so a second press asks for nothing.
    expect(within(li).getByRole("checkbox")).toHaveAttribute("aria-readonly", "true");
    await user.click(within(li).getByRole("checkbox"));
    expect(onComplete).not.toHaveBeenCalled();
  });

  it("says an overdue date is overdue", () => {
    const { li } = row(
      rent({ due_date: "2026-11-27", display_due_date: "2026-11-27", is_overdue: true }),
      "phone",
    );
    expect(li.querySelector("time")).toHaveTextContent(/^Overdue, Fri 27 Nov$/);
    expect(li.querySelector("time")).toHaveClass("text-warn", "font-semibold");
  });
});

// On a project's screen every row shares the project, so a row shows its
// labels where the Overview's show its project.
describe("the labels variant, on a project's screen", () => {
  it("shows the first label and how many more where the project would be, on desktop", () => {
    const { li } = row(rent({ labels: ["finance", "urgent", "waiting"] }), "desktop", {
      meta: "labels",
    });
    expect(li).not.toHaveTextContent("Finance");
    const labels = within(li).getByText(
      (_, el) => el?.textContent === "#finance +2" && el.classList.contains("truncate"),
    );
    expect(labels).toHaveClass("text-meta", "text-muted", "truncate");
    // The name takes its own direction, apart from the count after it.
    expect(labels.querySelector("bdi")).toHaveTextContent("#finance");
  });

  it("gives the labels the project's column: the room the title leaves, from 160 px of them up to 320", () => {
    const { li } = row(rent({ title: "Gym", labels: ["finance", "urgent"] }), "desktop", {
      meta: "labels",
    });
    const text = within(li).getByText(
      (_, el) => el?.textContent === "#finance +1" && el.classList.contains("truncate"),
    );
    const cell = text.parentElement!;
    expect(cell).toHaveClass("flex-[1000000_1_0%]", "max-w-max");
    expect(cell).toHaveAttribute("data-meta", "#finance +1");
    expect(cell.className).toMatch(/(^| )before:max-w-\[160px\]( |$)/);
    expect(cell.className).toMatch(/(^| )after:max-w-\[320px\]( |$)/);
    expect(text).toHaveClass("w-0", "min-w-full", "truncate");
    // Then the due column, as on every row.
    expect(cell.nextElementSibling).toHaveClass("w-[124px]");
  });

  it("shows the one label alone, and nothing for a task with none", () => {
    const one = row(rent({ labels: ["finance"] }), "desktop", { meta: "labels" });
    expect(within(one.li).getByText("#finance")).toBeInTheDocument();
    expect(one.li).not.toHaveTextContent("+");
    one.unmount();
    const none = row(rent({ labels: [] }), "desktop", { meta: "labels" });
    expect(none.li).not.toHaveTextContent("#");
    expect(none.li).not.toHaveTextContent("Finance");
  });

  it("puts the labels first on a phone's second line", () => {
    const { li } = row(rent({ labels: ["finance", "urgent"] }), "phone", { meta: "labels" });
    expect(
      within(li).getByText((_, el) => el?.textContent === "#finance +1 · P1 · repeats"),
    ).toHaveClass("text-meta", "text-muted", "truncate");
    expect(li).not.toHaveTextContent("Finance");
  });

  it("leaves a phone's line without labels to priority and repeat", () => {
    const { li } = row(rent({ labels: [] }), "phone", { meta: "labels" });
    expect(within(li).getByText("P1 · repeats")).toBeInTheDocument();
  });
});

describe("a task's description", () => {
  const described = (overrides: Partial<Task> = {}) =>
    rent({
      description: "# Before\nBook **photos** at [the shop](https://photo.test/book)\n- the form",
      ...overrides,
    });
  const preview = (li: HTMLElement) => li.querySelector<HTMLElement>("[data-description-line]");

  it("on desktop, starts after the title as one muted line of plain text, cut in the room left", () => {
    const { li } = row(described());
    const link = within(li).getByRole("link", { name: "Pay rent" });
    const shown = preview(li)!;
    expect(shown).toHaveTextContent(/^Before Book photos at the shop the form$/);
    expect(shown.querySelector("a, h1, h2, h3, strong, li")).toBeNull();
    expect(shown.firstElementChild).toHaveClass("truncate", "text-meta", "text-muted");
    // After the title and before the repeat mark, the badge and the project.
    expect(link.nextElementSibling).toBe(shown);
    expect(shown.nextElementSibling).toBe(within(li).getByRole("img", { name: "Repeats" }));
    // It grows from nothing into the room the title leaves, and gives the
    // line's gap back, so the title is never cut for it...
    expect(shown).toHaveClass("flex-1", "min-w-0", "-ml-3", "overflow-hidden");
    expect(link).toHaveClass("min-w-0", "truncate", "mr-auto");
    // ...and the project outgrows it.
    expect(within(li).getByText("Finance").parentElement).toHaveClass("flex-[1000000_1_0%]");
    // The row's height is unchanged, and the phone's mark is not drawn.
    expect(line(li)).toHaveClass("min-h-[38px]");
    expect(within(li).queryByRole("img", { name: "Has a description" })).toBeNull();
  });

  it("is said once, as the title's description, and is no part of its name", () => {
    const { li } = row(described());
    const link = within(li).getByRole("link", { name: "Pay rent" });
    expect(link).toHaveAccessibleName("Pay rent");
    expect(link).toHaveAccessibleDescription("Before Book photos at the shop the form");
    expect(preview(li)).toHaveAttribute("aria-hidden", "true");
  });

  it("takes its own direction", () => {
    const { li } = row(described({ description: "## שלום\nעולם" }));
    expect(preview(li)).toHaveAttribute("dir", "auto");
    expect(preview(li)).toHaveTextContent("שלום עולם");
  });

  it("keeps hostile text as text", () => {
    const { li } = row(described({ description: "<b>the fee</b> <img src=x onerror=alert(1)>" }));
    expect(preview(li)).toHaveTextContent("<b>the fee</b> <img src=x onerror=alert(1)>");
    expect(li.querySelector("b, img")).toBeNull();
  });

  it("puts only the start of a long one on the page", () => {
    const { li } = row(described({ description: "word ".repeat(4_000) }));
    expect(Array.from(preview(li)!.textContent ?? "")).toHaveLength(DESCRIPTION_LINE_MAX - 1);
  });

  it.each([
    ["none", null],
    ["an empty one", ""],
  ])("with %s, the row is as ever: no preview, no description on the link", (_, description) => {
    const { li } = row(rent({ description }));
    expect(preview(li)).toBeNull();
    expect(within(li).getByRole("link")).not.toHaveAttribute("aria-describedby");
  });

  it("is on a completed task's row too", () => {
    const { li } = row(described({ completed_at: "2026-12-03T10:00:00Z" }));
    expect(preview(li)).toHaveTextContent(/^Before/);
  });

  it("on a phone, is a mark after the title, named, with no preview", () => {
    const { li } = row(described(), "phone");
    const link = within(li).getByRole("link", { name: "Pay rent" });
    const mark = within(li).getByRole("img", { name: "Has a description" });
    expect(link.nextElementSibling).toBe(mark);
    expect(mark.nextElementSibling).toBe(li.querySelector("time"));
    expect(mark).toHaveClass("text-muted", "shrink-0");
    expect(mark).toHaveAttribute("width", "13");
    expect(preview(li)).toBeNull();
    expect(link).not.toHaveAttribute("aria-describedby");
    expect(li).not.toHaveTextContent("photos");
  });

  it("on a phone, has no mark without one", () => {
    const { li } = row(rent({ description: "" }), "phone");
    expect(within(li).queryByRole("img", { name: "Has a description" })).toBeNull();
  });
});

describe("the due cell of an overdue task", () => {
  // Today's section holds what is due today, late or not; Overdue holds
  // earlier days. A row's due cell says which.
  const lateToday = () =>
    rent({ display_due_date: TODAY, due_date: TODAY, due_time: "09:00", is_overdue: true });
  const earlierDay = (due_time: string | null) =>
    rent({ due_date: "2026-12-02", display_due_date: "2026-12-02", due_time, is_overdue: true });

  it.each(["desktop", "phone"] as const)(
    "%s: due today at a time passed, it is the time, marked and said overdue",
    (layout) => {
      const { li } = row(lateToday(), layout);
      const due = li.querySelector("time")!;
      expect(due).toHaveAttribute("datetime", TODAY);
      expect(due).toHaveClass("text-warn", "font-semibold");
      // "Overdue, " is for assistive technology only (VisuallyHidden, clipped
      // to a 1 px box); on screen, the time.
      expect(due).toHaveTextContent(/^Overdue, 09:00$/);
      expect(within(due).getByText("Overdue,", { exact: false })).toHaveClass("sr-only");
    },
  );

  it.each(["desktop", "phone"] as const)(
    "%s: due on an earlier day, it is the date and its time, marked and said overdue",
    (layout) => {
      const timed = row(earlierDay("09:00"), layout);
      const due = timed.li.querySelector("time")!;
      expect(due).toHaveAttribute("datetime", "2026-12-02");
      expect(due).toHaveClass("text-warn", "font-semibold", "whitespace-nowrap", "shrink-0");
      expect(due).toHaveTextContent(/^Overdue, Wed 2 Dec, 09:00$/);
      timed.unmount();
      const untimed = row(earlierDay(null), layout);
      expect(untimed.li.querySelector("time")).toHaveTextContent(/^Overdue, Wed 2 Dec$/);
    },
  );
});

describe("its menu of quick actions (features/row-menu)", () => {
  function inShell(t: Task, layout: Layout) {
    const view = renderWithProviders(
      <RowMenuProvider>
        <main id="main">
          <ul>
            <TaskRow task={t} today={TODAY} layout={layout} onComplete={vi.fn()} />
          </ul>
        </main>
      </RowMenuProvider>,
      { layout },
    );
    return view.container.querySelector("li")!;
  }

  it("is no part of a row outside the shell, which has no menus", () => {
    const { li } = row(rent());
    expect(within(li).queryByRole("button", { name: /^More actions/ })).toBeNull();
  });

  it("is the ⋮ at a desktop row's end, after the date, named for the task", () => {
    const li = inShell(rent(), "desktop");
    const more = within(li).getByRole("button", { name: "More actions for “Pay rent”" });
    expect(more).toHaveAttribute("aria-haspopup", "menu");
    expect(line(li).lastElementChild).toBe(more);
    expect(li).toHaveClass("group/row");
  });

  it("is a finger held on a phone's row, which has no ⋮, and selects no text there nor shows a callout", () => {
    const li = inShell(rent(), "phone");
    expect(within(li).queryByRole("button", { name: /^More actions/ })).toBeNull();
    expect(li.querySelector("[data-swipe-row]")).toHaveClass(
      "select-none",
      "[-webkit-touch-callout:none]",
    );
  });
});
