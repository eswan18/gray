import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { QuickAdd } from "@/features/quick-add/quick-add";
import { defaultProjectId } from "@/lib/defaults";
import { PERSONAL_PROJECT_ID, project, task, user as makeUser } from "@/test/fixtures";
import { answers, ok } from "@/test/http";
import { renderWithProviders } from "@/test/render";

// The later setting for a default project (web design 12) will
// change defaultProjectId's body and nothing else. Here that function is
// made to give another project, as the setting would: quick add must follow
// it, in the request and in the expander's choice, without being told
// anything else. On a project's screen it is given the screen's project
// (phase 2 design 8), and quick add follows what it answers for that too.
// lib/defaults.test.ts checks that no other code reads the personal
// project's id.
vi.mock("@/lib/defaults", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/defaults")>()),
  defaultProjectId: vi.fn(
    (_me: unknown, screenProjectId?: string | null) =>
      screenProjectId ?? "0f000000-0000-4000-8000-0000000000dd",
  ),
}));

const CHOSEN = "0f000000-0000-4000-8000-0000000000dd";
const WORK = "0f000000-0000-4000-8000-0000000000ee";

beforeEach(() => {
  answers(
    "get",
    "/api/v1/projects",
    ok([
      project({ id: PERSONAL_PROJECT_ID, name: "Personal", is_personal: true }),
      project({ id: CHOSEN, name: "Inbox" }),
      project({ id: WORK, name: "Work" }),
    ]),
  );
  answers("get", "/api/v1/projects/:id/labels", ok([]));
});

it("sends new tasks to the project defaultProjectId gives, and starts the expander there", async () => {
  const posts = answers("post", "/api/v1/tasks", ok(task({ project_id: CHOSEN })));
  const user = userEvent.setup();
  renderWithProviders(<QuickAdd me={makeUser()} layout="desktop" />);

  const field = screen.getByRole("textbox", { name: "Add a task" });
  await user.click(screen.getByRole("button", { name: "More" }));
  const select = screen.getByRole("combobox", { name: "Project" });
  await within(select).findByRole("option", { name: "Inbox" });
  expect(select).toHaveValue(CHOSEN);

  await user.type(field, "Buy milk{Enter}");
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(JSON.parse(posts[0].body)).toEqual({ title: "Buy milk", project_id: CHOSEN });
});

it("asks defaultProjectId with the screen's project on a project's screen, and follows its answer", async () => {
  const posts = answers("post", "/api/v1/tasks", ok(task({ project_id: WORK })));
  const user = userEvent.setup();
  renderWithProviders(
    <QuickAdd
      me={makeUser()}
      layout="desktop"
      screen={{ kind: "project", projectId: WORK, projectName: "Work" }}
    />,
  );
  expect(vi.mocked(defaultProjectId)).toHaveBeenCalledWith(expect.anything(), WORK);

  await user.click(screen.getByRole("button", { name: "More" }));
  const select = screen.getByRole("combobox", { name: "Project" });
  await within(select).findByRole("option", { name: "Work" });
  expect(select).toHaveValue(WORK);

  await user.type(screen.getByRole("textbox", { name: "Add a task" }), "Buy milk{Enter}");
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(JSON.parse(posts[0].body)).toEqual({ title: "Buy milk", project_id: WORK });
});
