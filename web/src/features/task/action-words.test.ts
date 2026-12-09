import {
  completedDetail,
  completedToast,
  reopenedToast,
  skippedText,
} from "@/features/task/action-words";
import { task } from "@/test/fixtures";

// The toasts' words for a task's actions, from the server's
// answer, as the CLI's action lines say them: done's "next due …" or
// "repeats no more", skip's "skipped … next due …", reopen's "due …".

const TODAY = "2026-12-03";
const AT = "2026-12-03T10:00:00Z";

/** A daily task, as the server answers its completion: moved on to date, at time. */
const movedOn = (date: string, time: string | null = null) =>
  task({
    title: "Take vitamin",
    rrule: "FREQ=DAILY",
    repeat_mode: "schedule",
    is_recurring: true,
    due_date: date,
    display_due_date: date,
    due_time: time,
  });

describe("a completion's toast", () => {
  it.each([
    ["today, timed (from an overdue day)", movedOn("2026-12-03", "09:00"), "Next due today, 09:00"],
    ["today, untimed", movedOn("2026-12-03"), "Next due today"],
    ["tomorrow, timed", movedOn("2026-12-04", "09:00"), "Next due Fri 4 Dec, 09:00"],
    ["tomorrow, untimed", movedOn("2026-12-04"), "Next due Fri 4 Dec"],
    ["a later day", movedOn("2026-12-10", "18:30"), "Next due Thu 10 Dec, 18:30"],
    ["a day still past (by its schedule)", movedOn("2026-12-01"), "Next due Tue 1 Dec"],
    ["next year", movedOn("2027-01-04", "07:00"), "Next due 4 Jan 2027, 07:00"],
  ])("says when a repeating task is due next: %s", (_name, done, words) => {
    expect(completedDetail(done, TODAY)).toBe(words);
    expect(completedToast("Take vitamin", done, TODAY)).toEqual({
      title: "Completed “Take vitamin”",
      description: words,
      titleLines: 1,
    });
  });

  it("says a repeating task whose rule has no more dates repeats no more", () => {
    // The server completes it for good, its due date the last one done.
    const ended = { ...movedOn(TODAY), rrule: "FREQ=DAILY;UNTIL=20261203", completed_at: AT };
    expect(completedToast("Take vitamin", ended, TODAY)).toEqual({
      title: "Completed “Take vitamin”",
      description: "Repeats no more",
      titleLines: 1,
    });
  });

  it.each([
    ["dated", task({ title: "Buy milk", due_date: TODAY, completed_at: AT })],
    ["undated", task({ title: "Buy milk", completed_at: AT })],
  ])("says nothing more of a one-off (%s), which keeps the title's three lines", (_name, done) => {
    expect(completedDetail(done, TODAY)).toBeNull();
    expect(completedToast("Buy milk", done, TODAY)).toEqual({ title: "Completed “Buy milk”" });
  });

  it("names the task as pressed, whatever the answer's title", () => {
    const done = { ...movedOn("2026-12-04"), title: "Take vitamin D" };
    expect(completedToast("Take vitamin", done, TODAY).title).toBe("Completed “Take vitamin”");
  });

  it("before today is known, writes the date and never today", () => {
    expect(completedDetail(movedOn("2026-12-03", "09:00"), null)).toBe("Next due Thu 3 Dec, 09:00");
  });
});

describe("a skip's toast", () => {
  it.each([
    [
      "today's, to a later day",
      "2026-12-03",
      movedOn("2026-12-10"),
      "Skipped today; next due Thu 10 Dec",
    ],
    [
      "a bumped task's own day, to today, timed",
      "2026-12-02",
      movedOn("2026-12-03", "09:00"),
      "Skipped Wed 2 Dec; next due today, 09:00",
    ],
    [
      "to another year",
      "2026-12-31",
      movedOn("2027-01-01", "07:00"),
      "Skipped Thu 31 Dec; next due 1 Jan 2027, 07:00",
    ],
  ])(
    "names the day skipped and the next, as a completion does: %s",
    (_name, skipped, next, words) => {
      expect(skippedText(skipped, next, TODAY)).toBe(words);
    },
  );

  it("says what it has when a date is missing", () => {
    expect(skippedText(null, movedOn("2026-12-10"), TODAY)).toBe("Skipped; next due Thu 10 Dec");
    expect(skippedText(TODAY, { due_date: null, due_time: null }, TODAY)).toBe("Skipped today");
  });
});

describe("a reopen's toast", () => {
  it("names the date the task is due on again, its time too", () => {
    expect(reopenedToast(movedOn("2026-12-03", "09:00"), TODAY)).toEqual({
      title: "Reopened “Take vitamin”",
      description: "Due today, 09:00",
      titleLines: 1,
    });
    expect(reopenedToast(movedOn("2026-12-02"), TODAY)).toEqual({
      title: "Reopened “Take vitamin”",
      description: "Due Wed 2 Dec",
      titleLines: 1,
    });
  });

  it("says no date for an undated task, which keeps the title's three lines", () => {
    expect(reopenedToast(task({ title: "Read a book" }), TODAY)).toEqual({
      title: "Reopened “Read a book”",
    });
  });
});
