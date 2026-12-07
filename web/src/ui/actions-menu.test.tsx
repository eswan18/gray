import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { useRef, useState } from "react";

import { setMedia } from "@/test/media";
import { expectPhoneSheet } from "@/test/sheet";
import { ActionsMenu, MoreButton, type MenuAction } from "@/ui/actions-menu";
import { Button } from "@/ui/button";

// The ⋮ of a row on the Manage screen, and a label's chip: the app's menu
// of a thing's few actions (phase 2 design 6.8). On desktop Radix's
// dropdown on the popover surface; on a phone a sheet of 44 px buttons,
// a dialog of the menu's name. An action runs once the menu has closed,
// so that what it opens (a form, a question) takes focus from there.

const NAME = "Actions for the project “Work”";

function setup({
  layout = "desktop",
  actions,
}: {
  layout?: "desktop" | "phone";
  actions?: MenuAction[];
} = {}) {
  setMedia({ phone: layout === "phone" });
  const rename = vi.fn();
  const remove = vi.fn();
  const given = actions ?? [
    { label: "Rename…", onSelect: rename },
    { label: "Delete project…", onSelect: remove, danger: true },
  ];
  const user = userEvent.setup();
  const view = render(
    <main>
      <p>Work</p>
      <ActionsMenu name={NAME} title="Work" actions={given} layout={layout}>
        <MoreButton name={NAME} layout={layout} />
      </ActionsMenu>
      <button type="button">Elsewhere</button>
    </main>,
  );
  return { user, rename, remove, ...view };
}

const more = () => screen.getByRole("button", { name: NAME });

describe("on desktop", () => {
  it("is a ⋮ named for what it acts on, which says it opens a menu, drawn always at a 32 px target", () => {
    setup();
    expect(more()).toHaveAttribute("aria-haspopup", "menu");
    expect(more()).toHaveAttribute("aria-expanded", "false");
    expect(more()).toHaveClass("size-8");
    expect(more()).not.toHaveClass("opacity-0");
  });

  it("opens a menu of the same name with the actions in order, the dangerous one in the warning colour", async () => {
    const { user } = setup();
    await user.click(more());
    const menu = screen.getByRole("menu", { name: NAME });
    const items = within(menu).getAllByRole("menuitem");
    expect(items.map((i) => i.textContent)).toEqual(["Rename…", "Delete project…"]);
    expect(items[1]).toHaveClass("text-warn");
    expect(items[0]).not.toHaveClass("text-warn");
    expect(more()).toHaveAttribute("aria-expanded", "true");
  });

  it("runs the action chosen once the menu has closed, and gives focus back to nothing of its own", async () => {
    const { user, rename, remove } = setup();
    let open = true;
    rename.mockImplementation(() => {
      open = screen.queryByRole("menu") !== null;
    });
    await user.click(more());
    await user.click(screen.getByRole("menuitem", { name: "Rename…" }));
    expect(rename).toHaveBeenCalledTimes(1);
    expect(open).toBe(false);
    expect(remove).not.toHaveBeenCalled();
    // The action decides where focus goes: the menu does not take it to the ⋮.
    expect(more()).not.toHaveFocus();
  });

  it("is used by the keyboard: Enter opens it on its first item, and Escape closes it, focus back on the ⋮, nothing run", async () => {
    const { user, rename, remove } = setup();
    more().focus();
    await user.keyboard("{Enter}");
    expect(screen.getByRole("menuitem", { name: "Rename…" })).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitem", { name: "Delete project…" })).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).toBeNull();
    expect(more()).toHaveFocus();
    expect(rename).not.toHaveBeenCalled();
    expect(remove).not.toHaveBeenCalled();
  });

  it("takes a trigger of the caller's, a label's chip, keeping its name", async () => {
    setMedia({ phone: false });
    const chosen = vi.fn();
    const user = userEvent.setup();
    render(
      <main>
        <ActionsMenu
          name="Actions for the label “waiting”"
          title="waiting"
          actions={[{ label: "Rename…", onSelect: chosen }]}
          layout="desktop"
        >
          <Button variant="ghost">waiting</Button>
        </ActionsMenu>
      </main>,
    );
    const chip = screen.getByRole("button", { name: "waiting" });
    expect(chip).toHaveAttribute("aria-haspopup", "menu");
    await user.click(chip);
    expect(screen.getByRole("menu", { name: "Actions for the label “waiting”" })).toBeVisible();
    await user.click(screen.getByRole("menuitem", { name: "Rename…" }));
    expect(chosen).toHaveBeenCalledTimes(1);
  });

  it("passes axe, open", async () => {
    const { user, container } = setup();
    await user.click(more());
    const results = await axe.run(container, { rules: { region: { enabled: false } } });
    expect(results.violations).toEqual([]);
  });
});

describe("on a phone", () => {
  it("is a ⋮ of 44 px that opens a dialog of the menu's name, its title the thing's name, with Close", async () => {
    const { user } = setup({ layout: "phone" });
    expect(more()).toHaveAttribute("aria-haspopup", "dialog");
    expect(more()).toHaveClass("size-11");
    await user.click(more());
    const sheet = screen.getByRole("dialog", { name: NAME });
    // A phone's sheet, drawn as every one is (SheetContent).
    expectPhoneSheet(sheet);
    expect(within(sheet).getByRole("heading", { name: "Work" })).toBeInTheDocument();
    const buttons = within(sheet).getAllByRole("button");
    // Close in its header, as a row's sheet has it, then a line for each action.
    expect(buttons.map((b) => b.getAttribute("aria-label") ?? b.textContent)).toEqual([
      "Close",
      "Rename…",
      "Delete project…",
    ]);
    for (const b of buttons) expect(b.className).toMatch(/min-h-11|size-11/);
    expect(within(sheet).getByRole("button", { name: "Rename…" })).toHaveFocus();
    expect(within(sheet).getByRole("button", { name: "Delete project…" })).toHaveClass("text-warn");
  });

  it("runs the action chosen once the sheet has closed", async () => {
    const { user, remove } = setup({ layout: "phone" });
    let open = true;
    remove.mockImplementation(() => {
      open = screen.queryByRole("dialog") !== null;
    });
    await user.click(more());
    await user.click(screen.getByRole("button", { name: "Delete project…" }));
    expect(remove).toHaveBeenCalledTimes(1);
    expect(open).toBe(false);
  });

  it("closes on Close, running nothing, and gives focus back to the ⋮", async () => {
    const { user, rename, remove } = setup({ layout: "phone" });
    await user.click(more());
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(more()).toHaveFocus();
    expect(rename).not.toHaveBeenCalled();
    expect(remove).not.toHaveBeenCalled();
  });
});

it("lets the action put focus where it wants: a form's field, say", async () => {
  setMedia({ phone: false });
  function Row() {
    const [renaming, setRenaming] = useState(false);
    const field = useRef<HTMLInputElement>(null);
    return renaming ? (
      // eslint-disable-next-line jsx-a11y/no-autofocus
      <input aria-label="Project name" ref={field} autoFocus />
    ) : (
      <ActionsMenu
        name={NAME}
        title="Work"
        layout="desktop"
        actions={[{ label: "Rename…", onSelect: () => setRenaming(true) }]}
      >
        <MoreButton name={NAME} layout="desktop" />
      </ActionsMenu>
    );
  }
  const user = userEvent.setup();
  render(
    <main>
      <Row />
    </main>,
  );
  await user.click(more());
  await user.click(screen.getByRole("menuitem", { name: "Rename…" }));
  expect(screen.getByRole("textbox", { name: "Project name" })).toHaveFocus();
});
