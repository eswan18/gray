import {
  filterQuestion,
  labelQuestion,
  projectQuestion,
  taskQuestion,
} from "@/features/manage/questions";

// The words of each delete's question, exactly: Manage's (phase 2 design
// 7.1 to 7.3) say what the server does, and that nothing deleted comes
// back; a task's names it.

describe("a project's question", () => {
  it("states its open tasks, with the completed ones, its labels and comments", () => {
    expect(projectQuestion("Side project", 3)).toEqual({
      title: "Delete the project “Side project”?",
      description:
        "Its 3 open tasks go with it, with any completed ones, its labels and every comment on them. Nothing deleted can be brought back.",
      confirm: "Delete project",
    });
  });

  it("says one open task in the singular", () => {
    expect(projectQuestion("Work", 1).description).toBe(
      "Its open task goes with it, with any completed ones, its labels and every comment on them. Nothing deleted can be brought back.",
    );
  });

  it("says when it has none", () => {
    expect(projectQuestion("Work", 0).description).toBe(
      "It has no open tasks. Any completed ones go with it, with its labels and their comments. Nothing deleted can be brought back.",
    );
  });

  it("says all its tasks go when the count is not known, as gray project rm does", () => {
    expect(projectQuestion("Work", null).description).toBe(
      "All its tasks go with it, with its labels and every comment on them. Nothing deleted can be brought back.",
    );
  });

  it("writes a large count with its thousands marked", () => {
    expect(projectQuestion("Work", 12345).description).toMatch(/^Its 12,345 open tasks go with it/);
  });
});

it("a label's says it comes off its tasks, which stay", () => {
  expect(labelQuestion("waiting", "Work")).toEqual({
    title: "Delete the label “waiting” in Work?",
    description:
      "It comes off every task that has it. The tasks stay. Nothing deleted can be brought back.",
    confirm: "Delete label",
  });
});

it("a task's names it", () => {
  expect(taskQuestion("Pay rent")).toEqual({
    title: "Delete this task?",
    description: "“Pay rent” will be deleted.",
    confirm: "Delete",
  });
});

it("a filter's says no task changes", () => {
  expect(filterQuestion("Waiting on someone")).toEqual({
    title: "Delete the filter “Waiting on someone”?",
    description: "Your tasks are not changed. Nothing deleted can be brought back.",
    confirm: "Delete filter",
  });
});
