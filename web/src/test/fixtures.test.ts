import {
  home,
  homeSection,
  PERSONAL_PROJECT_ID,
  project,
  projectHome,
  savedFilter,
  task,
} from "@/test/fixtures";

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

it("builds the home with no open counts unless given them", () => {
  expect(home().open_counts).toEqual([]);
  const counts = [{ project_id: PERSONAL_PROJECT_ID, count: 3 }];
  expect(home([], { open_counts: counts }).open_counts).toBe(counts);
});

it("builds a project's home with the server's five sections, Later last, shown only when not empty", () => {
  const h = projectHome();
  expect(h.today).toBe("2026-12-03");
  expect(h.project).toMatchObject({ name: "Work", is_personal: false });
  expect(h.sections.map((s) => s.key)).toEqual(["overdue", "today", "ready", "coming_up", "later"]);
  // The first four are the Overview's, word for word.
  expect(h.sections.slice(0, 4)).toEqual(home().sections);
  expect(h.sections[4]).toEqual({
    key: "later",
    name: "Later",
    sql: "NOT is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)",
    count: 0,
    limit: 50,
    tasks: [],
    hide_when_empty: true,
    group_by_day: false,
    days: [],
  });
});

it("puts a given section of a project's home in its place, and takes the project given", () => {
  const work = project({ name: "Garden" });
  const later = task({ project_id: work.id, project_name: "Garden", is_ready: false });
  const h = projectHome([homeSection({ key: "later", tasks: [later] })], { project: work });
  expect(h.project).toBe(work);
  expect(h.sections[4]).toMatchObject({ key: "later", count: 1, tasks: [later], days: [] });
});

it("builds a saved filter, with a fresh id each time", () => {
  const a = savedFilter();
  const b = savedFilter({ name: "Waiting", where: "'waiting' = ANY (labels)" });
  expect(Object.keys(a).sort()).toEqual(
    ["created_at", "id", "name", "position", "updated_at", "where"].sort(),
  );
  expect(a.name).not.toBe("");
  expect(a.where).not.toBe("");
  expect(a.id).not.toBe(b.id);
  expect(b).toMatchObject({ name: "Waiting", where: "'waiting' = ANY (labels)", position: null });
});
