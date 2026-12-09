import { dueAside, howFar, lateText } from "@/lib/due-when";

const TODAY = "2026-12-08";

describe("howFar", () => {
  it("says nothing for today, and tomorrow and yesterday in words", () => {
    expect(howFar(TODAY, TODAY)).toBe("");
    expect(howFar("2026-12-09", TODAY)).toBe("tomorrow");
    expect(howFar("2026-12-07", TODAY)).toBe("yesterday");
  });

  it("counts whole days up to 13, either way", () => {
    expect(howFar("2026-12-11", TODAY)).toBe("in 3 days");
    expect(howFar("2026-12-21", TODAY)).toBe("in 13 days");
    expect(howFar("2026-12-05", TODAY)).toBe("3 days ago");
    expect(howFar("2026-11-25", TODAY)).toBe("13 days ago");
  });

  it("counts whole weeks from 14 days to 8 weeks", () => {
    expect(howFar("2026-12-22", TODAY)).toBe("in 2 weeks");
    expect(howFar("2027-01-15", TODAY)).toBe("in 5 weeks");
    expect(howFar("2027-02-01", TODAY)).toBe("in 7 weeks");
    expect(howFar("2026-11-10", TODAY)).toBe("4 weeks ago");
  });

  it("counts whole calendar months past 8 weeks, then whole years", () => {
    expect(howFar("2027-02-02", TODAY)).toBe("in 1 month");
    expect(howFar("2027-03-07", TODAY)).toBe("in 2 months");
    expect(howFar("2027-03-08", TODAY)).toBe("in 3 months");
    expect(howFar("2027-12-07", TODAY)).toBe("in 11 months");
    expect(howFar("2027-12-08", TODAY)).toBe("in 1 year");
    expect(howFar("2029-06-01", TODAY)).toBe("in 2 years");
    expect(howFar("2026-09-01", TODAY)).toBe("3 months ago");
    expect(howFar("2024-12-08", TODAY)).toBe("2 years ago");
  });

  it("counts across a leap day and at the ends of the dates a task may have", () => {
    expect(howFar("2028-03-01", "2028-02-28")).toBe("in 2 days");
    expect(howFar("2200-12-31", "1900-01-01")).toBe("in 300 years");
  });

  it("says nothing of what is not a date", () => {
    expect(howFar("2026-02-30", TODAY)).toBe("");
    expect(howFar("soon", TODAY)).toBe("");
  });
});

describe("dueAside", () => {
  it("is empty without a due date", () => {
    expect(dueAside({ due_date: null }, TODAY)).toBe("");
  });

  it("is the weekday and date when the date's own words are relative, today", () => {
    expect(dueAside({ due_date: TODAY }, TODAY)).toBe("Tue 8 Dec");
  });

  it("is how far off it is otherwise", () => {
    expect(dueAside({ due_date: "2026-12-11" }, TODAY)).toBe("in 3 days");
    expect(dueAside({ due_date: "2026-12-01" }, TODAY)).toBe("7 days ago");
  });
});

describe("lateText", () => {
  const at = (date: string | null, time: string | null = null) =>
    lateText({ display_due_date: date, due_time: time }, TODAY);

  it("says how late an earlier day is, a day in the singular", () => {
    expect(at("2026-12-07")).toBe("1 day late");
    expect(at("2026-12-06", "09:00")).toBe("2 days late");
    expect(at("2026-11-17")).toBe("3 weeks late");
    expect(at("2026-09-01")).toBe("3 months late");
    expect(at("2024-12-01")).toBe("2 years late");
  });

  it("says a time passed today with its time, and nothing without a date", () => {
    expect(at(TODAY, "09:00")).toBe("Late, 09:00");
    expect(at(TODAY)).toBe("Late");
    expect(at(null)).toBe("");
  });
});
