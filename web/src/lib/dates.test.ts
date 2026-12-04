import { addDays, dueLabel, formatDate, formatDay, formatTimestamp } from "@/lib/dates";
import { task } from "@/test/fixtures";

const TODAY = "2026-12-03";

describe("dueLabel", () => {
  it("is empty for a task with no date", () => {
    expect(dueLabel(task(), TODAY)).toBe("");
  });

  it("says Today for an untimed task due today, and its time for a timed one", () => {
    const today = { due_date: TODAY, display_due_date: TODAY };
    expect(dueLabel(task(today), TODAY)).toBe("Today");
    expect(dueLabel(task({ ...today, due_time: "09:30" }), TODAY)).toBe("09:30");
  });

  it("gives another date of this year as its weekday, day and month, without the time", () => {
    expect(dueLabel(task({ due_date: "2026-11-27", display_due_date: "2026-11-27" }), TODAY)).toBe(
      "Fri 27 Nov",
    );
    expect(
      dueLabel(
        task({ due_date: "2026-12-18", display_due_date: "2026-12-18", due_time: "14:00" }),
        TODAY,
      ),
    ).toBe("Fri 18 Dec");
  });

  it("gives a date of another year with its year and no weekday", () => {
    expect(dueLabel(task({ due_date: "2027-11-27", display_due_date: "2027-11-27" }), TODAY)).toBe(
      "27 Nov 2027",
    );
    expect(dueLabel(task({ due_date: "2025-01-02", display_due_date: "2025-01-02" }), TODAY)).toBe(
      "2 Jan 2025",
    );
  });

  it("reads the date shown, not the stored one: a bumped task is due today", () => {
    const bumped = task({
      due_date: "2026-11-30",
      display_due_date: TODAY,
      overdue_mode: "bump_today",
    });
    expect(dueLabel(bumped, TODAY)).toBe("Today");
  });

  it("never reads the browser's time zone", () => {
    // The dates are calendar dates: read at noon UTC and written in UTC, so
    // a browser far east or west of the account's zone cannot move them.
    // Every method of Date that reads the local zone fails here.
    const local = [
      "getDate",
      "getDay",
      "getMonth",
      "getFullYear",
      "getHours",
      "getMinutes",
      "getTimezoneOffset",
      "setDate",
      "setHours",
      "toLocaleDateString",
      "toLocaleString",
      "toString",
      "toDateString",
    ] as const;
    for (const m of local) {
      vi.spyOn(Date.prototype, m).mockImplementation(() => {
        throw new Error(`the local zone was read: Date.prototype.${m}`);
      });
    }
    expect(dueLabel(task({ due_date: "2026-11-27", display_due_date: "2026-11-27" }), TODAY)).toBe(
      "Fri 27 Nov",
    );
    expect(dueLabel(task({ due_date: "2027-11-27", display_due_date: "2027-11-27" }), TODAY)).toBe(
      "27 Nov 2027",
    );
    expect(formatDay("2026-12-04")).toBe("Fri 4 Dec");
    expect(addDays("2026-12-31", 1)).toBe("2027-01-01");
  });
});

describe("formatDate", () => {
  it("leaves out the year only when it is today's", () => {
    expect(formatDate("2026-01-01", TODAY)).toBe("Thu 1 Jan");
    expect(formatDate("2026-12-31", TODAY)).toBe("Thu 31 Dec");
    expect(formatDate("2027-01-01", TODAY)).toBe("1 Jan 2027");
    expect(formatDate("1900-01-01", TODAY)).toBe("1 Jan 1900");
    expect(formatDate("2200-12-31", TODAY)).toBe("31 Dec 2200");
  });
});

describe("formatDay", () => {
  it("is a day of Coming up: weekday, day and month", () => {
    // The plan has "Thu 4 Dec", but 2026-12-04 is a Friday (today, the 3rd,
    // is the Thursday).
    expect(formatDay("2026-12-04")).toBe("Fri 4 Dec");
    expect(formatDay("2026-12-10")).toBe("Thu 10 Dec");
    expect(formatDay("2027-01-01")).toBe("Fri 1 Jan");
  });
});

describe("formatTimestamp", () => {
  it("writes an instant in the account's time zone", () => {
    expect(formatTimestamp("2026-12-01T08:12:00Z", "Europe/London")).toBe("Tue 1 Dec, 08:12");
    expect(formatTimestamp("2026-12-01T08:12:00Z", "America/New_York")).toBe("Tue 1 Dec, 03:12");
    // Past midnight UTC, still the evening before in New York.
    expect(formatTimestamp("2026-12-02T01:05:00Z", "America/New_York")).toBe("Tue 1 Dec, 20:05");
    expect(formatTimestamp("2026-12-01T00:00:00Z", "UTC")).toBe("Tue 1 Dec, 00:00");
  });
});

describe("addDays", () => {
  it("counts calendar days, across months, years and leap days", () => {
    expect(addDays("2026-12-31", 1)).toBe("2027-01-01");
    expect(addDays("2026-12-03", 7)).toBe("2026-12-10");
    expect(addDays("2028-02-28", 1)).toBe("2028-02-29");
    expect(addDays("2027-02-28", 1)).toBe("2027-03-01");
    expect(addDays("2026-03-01", -1)).toBe("2026-02-28");
    expect(addDays("2026-12-03", 0)).toBe("2026-12-03");
  });

  it("is not moved by a change of daylight saving time in the browser's zone", () => {
    // 2026-03-29 is the day the clocks go forward in Europe.
    expect(addDays("2026-03-28", 1)).toBe("2026-03-29");
    expect(addDays("2026-03-29", 1)).toBe("2026-03-30");
  });
});
