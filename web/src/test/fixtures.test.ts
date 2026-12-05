import { home, homeSection, task } from "@/test/fixtures";

it("builds the home with the server's four sections, in its order", () => {
  const h = home();
  expect(h.today).toBe("2026-12-03");
  expect(h.sections.map((s) => s.key)).toEqual(["overdue", "today", "ready", "coming_up"]);
  for (const s of h.sections) {
    expect(s).toMatchObject({ count: 0, limit: 50, tasks: [], days: [] });
    expect(s.sql).not.toBe("");
    expect(s.hide_when_empty).toBe(s.key === "overdue");
    expect(s.group_by_day).toBe(s.key === "coming_up");
  }
});

it("puts a given section in its place, counting its tasks and, for Coming up, their days", () => {
  const a = task({ display_due_date: "2026-12-05" });
  const b = task({ display_due_date: "2026-12-05" });
  const c = task({ display_due_date: "2026-12-07" });
  const h = home([
    homeSection({ key: "coming_up", tasks: [a, b, c] }),
    homeSection({ key: "today", count: 60 }),
  ]);
  expect(h.sections.map((s) => s.key)).toEqual(["overdue", "today", "ready", "coming_up"]);
  expect(h.sections[1].count).toBe(60);
  expect(h.sections[3]).toMatchObject({
    count: 3,
    tasks: [a, b, c],
    days: [
      { date: "2026-12-05", count: 2 },
      { date: "2026-12-07", count: 1 },
    ],
  });
});
