import { sectionsWithoutGone, withoutGone } from "@/features/complete/completions";
import { homeSection, task } from "@/test/fixtures";

// A row checked off and gone is left out by the screens until the lists
// are read again: each section then says what it shows.

const a = task({ title: "A", due_date: "2026-12-05", display_due_date: "2026-12-05" });
const b = task({ title: "B", due_date: "2026-12-05", display_due_date: "2026-12-05" });
const c = task({ title: "C", due_date: "2026-12-06", display_due_date: "2026-12-06" });

it("leaves out the tasks gone, and is the same list when none is", () => {
  const tasks = [a, b, c];
  expect(withoutGone(tasks, new Set())).toBe(tasks);
  expect(withoutGone(tasks, new Set(["elsewhere"]))).toBe(tasks);
  expect(withoutGone(tasks, new Set([b.id]))).toEqual([a, c]);
});

it("takes the rows gone from each section's count, and from their days', a day left with none dropped", () => {
  const today = homeSection({ key: "today", tasks: [a] });
  const comingUp = homeSection({ key: "coming_up", tasks: [b, c] });
  expect(comingUp.days.map((d) => [d.date, d.count])).toEqual([
    ["2026-12-05", 1],
    ["2026-12-06", 1],
  ]);
  const sections = [today, comingUp];
  expect(sectionsWithoutGone(sections, new Set())).toBe(sections);
  expect(sectionsWithoutGone(sections, new Set(["elsewhere"]))).toBe(sections);

  const shown = sectionsWithoutGone(sections, new Set([b.id]));
  // Untouched sections keep their identity.
  expect(shown[0]).toBe(today);
  expect(shown[1].tasks).toEqual([c]);
  expect(shown[1].count).toBe(1);
  expect(shown[1].days.map((d) => [d.date, d.count])).toEqual([["2026-12-06", 1]]);
});

it("takes only what a section holds from its count: one past its rows keeps the rest", () => {
  const today = homeSection({ key: "today", tasks: [a, b], count: 60 });
  expect(sectionsWithoutGone([today], new Set([a.id]))[0].count).toBe(59);
});
