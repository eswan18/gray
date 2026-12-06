import {
  addDays,
  dateText,
  dueLabel,
  dueText,
  dueWords,
  formatDate,
  formatDay,
  formatTimestamp,
  timestampText,
} from "@/lib/dates";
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

  it("gives a later date of this year as its weekday, day and month, without the time", () => {
    expect(dueLabel(task({ due_date: "2026-12-18", display_due_date: "2026-12-18" }), TODAY)).toBe(
      "Fri 18 Dec",
    );
    expect(
      dueLabel(
        task({ due_date: "2026-12-18", display_due_date: "2026-12-18", due_time: "14:00" }),
        TODAY,
      ),
    ).toBe("Fri 18 Dec");
  });

  it("gives an earlier date with its time, when it has one: an overdue row says since when", () => {
    expect(dueLabel(task({ due_date: "2026-11-27", display_due_date: "2026-11-27" }), TODAY)).toBe(
      "Fri 27 Nov",
    );
    expect(
      dueLabel(
        task({ due_date: "2026-12-02", display_due_date: "2026-12-02", due_time: "09:00" }),
        TODAY,
      ),
    ).toBe("Wed 2 Dec, 09:00");
    expect(
      dueLabel(
        task({ due_date: "2025-01-02", display_due_date: "2025-01-02", due_time: "23:59" }),
        TODAY,
      ),
    ).toBe("2 Jan 2025, 23:59");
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
    expect(
      dueLabel(
        task({ due_date: "2026-11-27", display_due_date: "2026-11-27", due_time: "09:00" }),
        TODAY,
      ),
    ).toBe("Fri 27 Nov, 09:00");
    expect(formatDay("2026-12-04")).toBe("Fri 4 Dec");
    expect(addDays("2026-12-31", 1)).toBe("2027-01-01");
  });
});

describe("dueLabel within a day", () => {
  // Inside an open Coming up day, whose heading says the date, a row says
  // only its time, or nothing (the owner's decision, 2026-12-04).
  it("is the time of a timed task, and nothing for one without a time", () => {
    const friday = "2026-12-04";
    const at = task({ due_date: friday, display_due_date: friday, due_time: "11:00" });
    const untimed = task({ due_date: friday, display_due_date: friday });
    expect(dueLabel(at, TODAY, { withinDay: true })).toBe("11:00");
    expect(dueLabel(untimed, TODAY, { withinDay: true })).toBe("");
    // Anywhere else, the date as before.
    expect(dueLabel(at, TODAY)).toBe("Fri 4 Dec");
    expect(dueLabel(untimed, TODAY, { withinDay: false })).toBe("Fri 4 Dec");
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
    // 2026-12-04 is a Friday (today, the 3rd, is the Thursday).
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

describe("timestampText", () => {
  it.each([
    ["2026-12-01T13:12:00Z", "America/New_York", "Tue 1 Dec, 08:12"],
    ["2026-12-03T05:05:00Z", "UTC", "Thu 3 Dec, 05:05"],
    ["2026-12-03T00:05:00+01:00", "UTC", "Wed 2 Dec, 23:05"],
    ["2026-12-02T23:30:00Z", "Asia/Tokyo", "Thu 3 Dec, 08:30"],
    ["2026-12-03T00:00:00.123456789Z", "Europe/London", "Thu 3 Dec, 00:00"],
    ["2026-12-01T13:12:00Z", "Not/AZone", "Tue 1 Dec, 13:12 UTC"],
    ["not a time", "UTC", ""],
  ])("%s in %s is %j", (instant, zone, text) => {
    expect(timestampText(instant, zone)).toBe(text);
  });
});

describe("dateText and dueText, the panel's dates", () => {
  it("are read as YYYY-MM-DD and never through the browser's time zone", () => {
    // Every local-time reading of a Date fails, as does formatting one in
    // the browser's zone: a date would move a day either side of UTC.
    for (const name of [
      "getDate",
      "getDay",
      "getMonth",
      "getFullYear",
      "getHours",
      "getTimezoneOffset",
      "toLocaleDateString",
      "toLocaleString",
      "toDateString",
    ] as const) {
      vi.spyOn(Date.prototype, name).mockImplementation(() => {
        throw new Error(`${name} reads the browser's time zone`);
      });
    }
    vi.spyOn(Intl, "DateTimeFormat").mockImplementation(() => {
      throw new Error("Intl.DateTimeFormat in the browser's time zone");
    });
    expect(dateText("2026-12-03", "2026-12-03")).toBe("Today");
    expect(dateText("2026-01-01", "2026-12-03")).toBe("Thu 1 Jan");
    expect(dateText("2026-12-31", "2026-12-03")).toBe("Thu 31 Dec");
    expect(dateText("2027-01-01", "2026-12-31")).toBe("1 Jan 2027");
    expect(dateText("2028-02-29", "2028-01-01")).toBe("Tue 29 Feb");
    expect(dateText("1900-01-01", "2026-12-03")).toBe("1 Jan 1900");
    expect(dateText("2200-12-31", "2026-12-03")).toBe("31 Dec 2200");
    expect(dueText({ due_date: "2026-12-03", due_time: "00:00" }, "2026-12-03")).toBe(
      "Today, 00:00",
    );
    expect(dueText({ due_date: null, due_time: null }, "2026-12-03")).toBe("None");
  });
});

describe("dueWords, a due date inside a sentence", () => {
  it.each([
    ["today, untimed", "2026-12-03", null, "today"],
    ["today, timed", "2026-12-03", "09:00", "today, 09:00"],
    ["tomorrow, as a row writes it", "2026-12-04", null, "Fri 4 Dec"],
    ["a later day, timed", "2026-12-10", "18:30", "Thu 10 Dec, 18:30"],
    ["an earlier day, timed", "2026-12-01", "07:15", "Tue 1 Dec, 07:15"],
    ["another year", "2027-01-04", "09:00", "4 Jan 2027, 09:00"],
  ])("writes %s as a row does", (_name, date, time, words) => {
    expect(dueWords(date, time, TODAY)).toBe(words);
  });

  it("says no today, and writes no other year, before today is known", () => {
    expect(dueWords("2026-12-03", "09:00", null)).toBe("Thu 3 Dec, 09:00");
    expect(dueWords("2027-01-04", null, null)).toBe("Mon 4 Jan");
  });
});
