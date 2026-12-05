import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { keys } from "@/api/keys";
import { PhoneAddButton } from "@/features/phone/add-button";
import { QuickAddSlot } from "@/slots/quick-add";
import { home, task } from "@/test/fixtures";
import { answers, ok } from "@/test/http";
import { renderWithProviders } from "@/test/render";
import { serveWorld, typist } from "@/test/typed-world";

/**
 * Typed dates are read against the account's newest today (typed entry
 * design 6): the home's, which the app reads again as the day turns, not
 * me's, read once at sign-in. Both places quick add is mounted pass it: the
 * home's inline field and the phone's add sheet.
 */

// Signed in on the 3rd; the home, read since, says it is the 4th.
const me = typist({ today: "2026-12-03" });
const HOME_TODAY = "2026-12-04";

function setup(ui: React.ReactElement, layout: "desktop" | "phone") {
  answers("get", "/api/v1/me", ok(me));
  const posts = answers("post", "/api/v1/tasks", ok(task()));
  serveWorld();
  const view = renderWithProviders(ui, { layout });
  view.queryClient.setQueryData(keys.home, home([], { today: HOME_TODAY }));
  return { posts, ...view };
}

const typeAndEnter = (field: HTMLElement, text: string) => {
  fireEvent.change(field, { target: { value: text } });
  fireEvent.keyDown(field, { key: "Enter", code: "Enter" });
};

it("reads the home's inline field against the home's today (M7)", async () => {
  const { posts } = setup(
    <main>
      <QuickAddSlot layout="desktop" />
    </main>,
    "desktop",
  );
  const field = await screen.findByRole("textbox", { name: "Add a task" });
  typeAndEnter(field, "Wrap gifts due tom");
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(JSON.parse(posts[0].body)).toMatchObject({ title: "Wrap gifts", due_date: "2026-12-05" });
});

it("reads the phone's add sheet against the home's today (M7b)", async () => {
  const { posts } = setup(
    <>
      <main />
      <PhoneAddButton layout="phone" />
    </>,
    "phone",
  );
  await userEvent.setup().click(await screen.findByRole("button", { name: "Add a task" }));
  const sheet = screen.getByRole("dialog", { name: "Add a task" });
  typeAndEnter(within(sheet).getByRole("textbox", { name: "Add a task" }), "Wrap gifts due tom");
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(JSON.parse(posts[0].body)).toMatchObject({ title: "Wrap gifts", due_date: "2026-12-05" });
});
