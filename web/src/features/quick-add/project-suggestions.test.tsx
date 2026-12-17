import { screen } from "@testing-library/react";
import { http, HttpResponse } from "msw";

import { QuickAdd } from "./quick-add";
import { answers, ok } from "@/test/http";
import { project, task } from "@/test/fixtures";
import { renderWithProviders } from "@/test/render";
import { server } from "@/test/server";
import { fakeClockForScreens, screenUser, settle } from "@/test/task-panel";
import { home, personal, TODAY, typist } from "@/test/typed-world";

fakeClockForScreens();

async function setup(phone = false) {
  const layout = phone ? "phone" : "desktop";
  server.use(
    http.get("/api/v1/projects", () =>
      HttpResponse.json([
        personal,
        home,
        project({ name: "Home Repairs" }),
        project({ name: "House" }),
        project({ name: "HOUSE" }),
      ]),
    ),
  );
  renderWithProviders(
    <QuickAdd me={typist()} today={TODAY} layout={layout} variant={phone ? "sheet" : "inline"} />,
    { layout },
  );
  const field = screen.getByRole<HTMLInputElement>("textbox", { name: "Add a task" });
  const user = screenUser();
  await user.click(field);
  return { field, user };
}

const menu = () => screen.queryByRole("listbox", { name: "Projects" });
it("cycles through unambiguous projects and completes a quoted name with Tab", async () => {
  const { field, user } = await setup();
  await user.keyboard("Fix sink /");
  expect(menu()).toBeNull();
  await user.keyboard("h");
  await settle(() => !!menu());
  const options = screen.getAllByRole("option");
  expect(options).toHaveLength(2);
  expect(options[0]).toHaveAttribute("aria-selected", "true");
  await user.keyboard("{ArrowUp}");
  expect(field).toHaveAttribute("aria-activedescendant", options[1].id);
  await user.keyboard("{ArrowDown}");
  expect(field).toHaveAttribute("aria-activedescendant", options[0].id);
  await user.keyboard("{ArrowDown}{Tab}");
  expect(field).toHaveFocus();
  expect(field).toHaveValue('Fix sink /"Home Repairs" ');
  expect(menu()).toBeNull();
  expect(screen.getByText("Project: Home Repairs")).toBeVisible();
  await user.tab();
  expect(screen.getByRole("textbox", { name: "Details" })).toHaveFocus();
});

it("clicks a match inside a line and resumes typing after the completed word", async () => {
  const { field, user } = await setup(true);
  await user.keyboard("🏠 Fix  sink");
  field.setSelectionRange(7, 7);
  await user.keyboard("/ho");
  await settle(() => !!menu());
  await user.click(screen.getByRole("option", { name: "Home" }));
  expect(field).toHaveFocus();
  await user.keyboard("the ");
  expect(field).toHaveValue("🏠 Fix /Home the sink");
});

it("ignores paths and escaped words and lets Escape dismiss without leaving the field", async () => {
  const { field, user } = await setup();
  await user.keyboard("/ho");
  await settle(() => !!menu());
  await user.keyboard("{Escape}");
  expect(menu()).toBeNull();
  expect(field).toHaveFocus();
  await user.keyboard(" x/ho");
  expect(menu()).toBeNull();
  await user.keyboard(" \\/ho");
  expect(menu()).toBeNull();
});

it("uses Return to accept the highlighted project and only submits on a second press", async () => {
  const posts = answers("post", "/api/v1/tasks", ok(task()));
  const { field, user } = await setup();
  await user.keyboard("Fix sink /ho");
  await settle(() => !!menu());
  await user.keyboard("{ArrowDown}{Enter}");
  expect(field).toHaveValue('Fix sink /"Home Repairs" ');
  expect(menu()).toBeNull();
  expect(posts).toHaveLength(0);
  await user.keyboard("{Enter}");
  await settle(() => field.value === "");
  expect(posts).toHaveLength(1);
  expect(JSON.parse(posts[0].body).title).toBe("Fix sink");
});
