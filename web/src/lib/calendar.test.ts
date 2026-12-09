import {
  addMonths,
  clampDate,
  dayName,
  isoWeekday,
  monthTitle,
  monthWeeks,
  moveDays,
  moveMonths,
  weekdaysFrom,
  weekEdge,
  weekStart,
} from "@/lib/calendar";

describe("a month's calendar", () => {
  it("knows each date's weekday, across the epoch and far from it", () => {
    expect(isoWeekday("1970-01-01")).toBe(4); // Thursday
    expect(isoWeekday("1969-12-29")).toBe(1); // Monday
    expect(isoWeekday("2026-12-08")).toBe(2); // Tuesday
    expect(isoWeekday("1900-01-01")).toBe(1);
    expect(isoWeekday("2200-12-31")).toBe(3);
  });

  it("names a day in full", () => {
    expect(dayName("2026-12-15")).toBe("Tuesday 15 December 2026");
    expect(dayName("2028-02-29")).toBe("Tuesday 29 February 2028");
  });

  it("lays a month out in weeks from Monday or from Sunday, blank outside it", () => {
    const monday = monthWeeks({ year: 2026, month: 12 }, 1);
    expect(monday[0]).toEqual([
      null,
      "2026-12-01",
      "2026-12-02",
      "2026-12-03",
      "2026-12-04",
      "2026-12-05",
      "2026-12-06",
    ]);
    expect(monday.at(-1)).toEqual([
      "2026-12-28",
      "2026-12-29",
      "2026-12-30",
      "2026-12-31",
      null,
      null,
      null,
    ]);
    expect(monday).toHaveLength(5);
    const sunday = monthWeeks({ year: 2026, month: 12 }, 7);
    expect(sunday[0]).toEqual([
      null,
      null,
      "2026-12-01",
      "2026-12-02",
      "2026-12-03",
      "2026-12-04",
      "2026-12-05",
    ]);
    // February 2027 starts on a Monday and fills four weeks exactly.
    expect(monthWeeks({ year: 2027, month: 2 }, 1)).toHaveLength(4);
    expect(weekdaysFrom(7)).toEqual([7, 1, 2, 3, 4, 5, 6]);
  });

  it("moves by days, months and years, keeping the day where the month has it", () => {
    expect(moveDays("2026-12-31", 1)).toBe("2027-01-01");
    expect(moveDays("2026-03-01", -1)).toBe("2026-02-28");
    expect(moveMonths("2026-01-31", 1)).toBe("2026-02-28");
    expect(moveMonths("2028-01-31", 1)).toBe("2028-02-29");
    expect(moveMonths("2026-12-15", -12)).toBe("2025-12-15");
    expect(addMonths({ year: 2026, month: 12 }, 1)).toEqual({ year: 2027, month: 1 });
    expect(addMonths({ year: 2026, month: 1 }, -1)).toEqual({ year: 2025, month: 12 });
    expect(monthTitle({ year: 2026, month: 12 })).toBe("December 2026");
  });

  it("finds a week's first and last day as the week runs", () => {
    expect(weekEdge("2026-12-09", 1, "start")).toBe("2026-12-07");
    expect(weekEdge("2026-12-09", 1, "end")).toBe("2026-12-13");
    expect(weekEdge("2026-12-09", 7, "start")).toBe("2026-12-06");
    expect(weekEdge("2026-12-06", 7, "end")).toBe("2026-12-12");
  });

  it("keeps a date within its range", () => {
    expect(clampDate("1899-12-31", "1900-01-01", "2200-12-31")).toBe("1900-01-01");
    expect(clampDate("2201-01-01", "1900-01-01", "2200-12-31")).toBe("2200-12-31");
    expect(clampDate("2026-12-08", "1900-01-01", "2200-12-31")).toBe("2026-12-08");
  });
});

describe("the first day of the week", () => {
  it("is the locale's, Monday where it says none", () => {
    expect(weekStart("en-GB")).toBe(1);
    expect(weekStart("en-US")).toBe(7);
    expect(weekStart("not a locale!")).toBe(1);
  });
});
