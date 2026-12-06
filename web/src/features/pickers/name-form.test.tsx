import * as Popover from "@radix-ui/react-popover";
import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";

import { whyNot } from "@/features/keyboard/shortcuts";
import { NameForm, type NameFormProps, type Problem } from "@/features/pickers/name-form";
import {
  LABEL_DATE_SHORTCUT,
  NAME_NUL,
  NAME_REQUIRED,
  NAME_TOO_LONG,
} from "@/features/pickers/names";
import { deferred } from "@/test/http";

// The inline form a picker opens for a new project's or label's name: a
// labelled field, Add and Cancel. It checks the name as the server would
// before anything is sent, sends one at a time, and keeps Escape to
// itself: the popover, sheet or panel around it stays open, and no
// keyboard shortcut hears the key.

function setup(props: Partial<NameFormProps> = {}) {
  const onSubmit = vi.fn<NameFormProps["onSubmit"]>(async () => null);
  const onCancel = vi.fn();
  const user = userEvent.setup();
  const view = render(
    <NameForm what="label" layout="desktop" onSubmit={onSubmit} onCancel={onCancel} {...props} />,
  );
  return { user, onSubmit, onCancel, ...view };
}

const field = () => screen.getByRole("textbox", { name: "Name of the new label" });
const add = () => screen.getByRole("button", { name: "Add label" });

describe("the form", () => {
  it("is a labelled field, with Add and Cancel, and focus in the field", () => {
    setup();
    expect(field()).toHaveFocus();
    expect(field()).toHaveAttribute("type", "text");
    expect(field()).toHaveAttribute("autocomplete", "off");
    expect(add()).toHaveAttribute("type", "button");
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveAttribute("type", "button");
  });

  it("puts Add first and Cancel after it, as the panel's editors put Save and Cancel, and Tab follows them", async () => {
    const { user } = setup();
    const buttons = screen.getAllByRole("button").map((b) => b.textContent);
    expect(buttons).toEqual(["Add label", "Cancel"]);
    await user.tab();
    expect(add()).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveFocus();
  });

  it("brings itself whole into view as it opens, its buttons too, not the field alone", () => {
    const scrolled = vi.spyOn(Element.prototype, "scrollIntoView");
    const focus = vi.spyOn(HTMLElement.prototype, "focus");
    setup();
    expect(scrolled).toHaveBeenCalledTimes(1);
    expect(scrolled.mock.contexts[0]).toContainElement(add());
    expect(scrolled.mock.contexts[0]).toContainElement(field());
    expect(scrolled).toHaveBeenCalledWith({ block: "nearest" });
    expect(focus).toHaveBeenCalledWith({ preventScroll: true });
  });

  it("brings itself into view again when a message comes, and the label it offers", async () => {
    const { user } = setup({
      onSubmit: async () => ({
        message: "There's already one.",
        use: { name: "errand", onUse: async () => null },
      }),
    });
    const scrolled = vi.spyOn(Element.prototype, "scrollIntoView");
    await user.type(field(), "errand{Enter}");
    await screen.findByRole("button", { name: "Use “errand”" });
    expect(scrolled).toHaveBeenCalled();
    expect(scrolled.mock.contexts.at(-1)).toContainElement(
      screen.getByRole("button", { name: "Use “errand”" }),
    );
  });

  it("names a project's field and button for a project", () => {
    setup({ what: "project" });
    expect(screen.getByRole("textbox", { name: "Name of the new project" })).toHaveFocus();
    expect(screen.getByRole("button", { name: "Add project" })).toBeInTheDocument();
  });

  it("sends the name trimmed, each run of white space one space, on Add and on Enter", async () => {
    const { user, onSubmit } = setup();
    await user.type(field(), "  Home   errand ");
    await user.click(add());
    expect(onSubmit).toHaveBeenCalledWith("Home errand");
    await user.type(field(), "{Enter}");
    expect(onSubmit).toHaveBeenCalledTimes(2);
  });

  it("asks for a name when Add is pressed with none, and sends nothing", async () => {
    const { user, onSubmit } = setup();
    await user.type(field(), "   ");
    expect(screen.queryByRole("alert")).toBeNull();
    await user.click(add());
    expect(screen.getByRole("alert")).toHaveTextContent(NAME_REQUIRED.label);
    expect(field()).toHaveAttribute("aria-invalid", "true");
    expect(field()).toHaveAccessibleDescription(NAME_REQUIRED.label);
    expect(onSubmit).not.toHaveBeenCalled();
    await user.type(field(), "x");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("says a name is too long as it is typed, and sends nothing until it is not", async () => {
    const { user, onSubmit } = setup();
    await user.click(field());
    await user.paste("a".repeat(101));
    expect(screen.getByRole("alert")).toHaveTextContent(NAME_TOO_LONG.label);
    await user.keyboard("{Enter}");
    expect(onSubmit).not.toHaveBeenCalled();
    await user.keyboard("{Backspace}{Enter}");
    expect(onSubmit).toHaveBeenCalledWith("a".repeat(100));
  });

  it("refuses the NUL character, as the server does", async () => {
    const { user, onSubmit } = setup();
    await user.click(field());
    await user.paste("a\u0000b");
    expect(screen.getByRole("alert")).toHaveTextContent(NAME_NUL);
    await user.click(add());
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("refuses a label named like a date shortcut when Add is pressed, in the server's words, and sends nothing", async () => {
    const { user, onSubmit } = setup();
    await user.type(field(), " 3d ");
    // Not while typing: a longer name, 3days, passes through 3d.
    expect(screen.queryByRole("alert")).toBeNull();
    await user.keyboard("{Enter}");
    expect(screen.getByRole("alert")).toHaveTextContent(LABEL_DATE_SHORTCUT);
    expect(field()).toHaveAttribute("aria-invalid", "true");
    expect(field()).toHaveAccessibleDescription(LABEL_DATE_SHORTCUT);
    await user.click(add());
    expect(onSubmit).not.toHaveBeenCalled();
    // Said until the name changes.
    await user.click(field());
    await user.keyboard("{Backspace}ays");
    expect(screen.queryByRole("alert")).toBeNull();
    await user.keyboard("{Enter}");
    expect(onSubmit).toHaveBeenCalledWith("3days");
  });

  it("sends a project named like a date shortcut: only a label's name is restricted", async () => {
    const { user, onSubmit } = setup({ what: "project" });
    await user.type(screen.getByRole("textbox", { name: "Name of the new project" }), "3d{Enter}");
    expect(onSubmit).toHaveBeenCalledWith("3d");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("shows what the caller says beside the field, as text, until the name changes", async () => {
    // The server's refusal names the label the name clashes with, which
    // may hold anything a person typed.
    const refusal = 'a label named "<b>Errand</b>" already exists in this project';
    const { user } = setup({
      onSubmit: async () => ({ message: refusal }),
    });
    await user.type(field(), "errand{Enter}");
    expect(await screen.findByRole("alert")).toHaveTextContent(refusal);
    expect(document.querySelector("b")).toBeNull();
    expect(field()).toHaveAccessibleDescription(refusal);
    await user.type(field(), "s");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("offers the caller's other way, and goes on with what it answers", async () => {
    const onUse = vi.fn(async (): Promise<Problem | null> => ({ message: "Couldn't" }));
    const { user } = setup({
      onSubmit: async () => ({
        message: "There's already a label “errand” in this project.",
        use: { name: "errand", onUse },
      }),
    });
    await user.type(field(), "errand{Enter}");
    await user.click(await screen.findByRole("button", { name: "Use “errand”" }));
    expect(onUse).toHaveBeenCalledTimes(1);
    expect(await screen.findByRole("alert")).toHaveTextContent("Couldn't");
    expect(screen.queryByRole("button", { name: "Use “errand”" })).toBeNull();
  });
});

describe("one at a time", () => {
  it("sends once for two Enters, a held Enter and Add pressed while it is sent", async () => {
    const answer = deferred<Problem | null>();
    const onSubmit = vi.fn(() => answer.promise);
    const { user } = setup({ onSubmit });
    await user.type(field(), "errand");
    fireEvent.keyDown(field(), { key: "Enter" });
    fireEvent.keyDown(field(), { key: "Enter" });
    fireEvent.keyDown(field(), { key: "Enter", repeat: true });
    await user.click(add());
    expect(onSubmit).toHaveBeenCalledTimes(1);
    expect(add()).toHaveAttribute("aria-disabled", "true");
    expect(field()).toHaveAttribute("readonly");
    answer.resolve({ message: "No" });
    await screen.findByRole("alert");
    expect(add()).not.toHaveAttribute("aria-disabled");
    await user.click(add());
    expect(onSubmit).toHaveBeenCalledTimes(2);
  });

  it("sends nothing for the Enter that ends an input method's composition", async () => {
    const { user, onSubmit } = setup();
    await user.type(field(), "errand");
    fireEvent.keyDown(field(), { key: "Enter", isComposing: true });
    fireEvent.keyDown(field(), { key: "Enter", keyCode: 229 });
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("cancels nothing while a name is on its way: Cancel and Escape wait", async () => {
    const answer = deferred<Problem | null>();
    const { user, onCancel } = setup({ onSubmit: () => answer.promise });
    await user.type(field(), "errand{Enter}");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await user.keyboard("{Escape}");
    expect(onCancel).not.toHaveBeenCalled();
    await act(async () => answer.resolve(null));
  });
});

describe("Escape", () => {
  it("cancels the form, and goes no further: not to the page, nor to a shortcut", async () => {
    const heard: string[] = [];
    const listener = (e: KeyboardEvent) => heard.push(e.key);
    window.addEventListener("keydown", listener);
    document.addEventListener("keydown", listener, true);
    try {
      const { user, onCancel } = setup();
      await user.keyboard("{Escape}");
      expect(onCancel).toHaveBeenCalledTimes(1);
      expect(heard).toEqual([]);
      // Another key still passes, as it would anywhere.
      await user.keyboard("a");
      expect(heard).toEqual(["a", "a"]);
    } finally {
      window.removeEventListener("keydown", listener);
      document.removeEventListener("keydown", listener, true);
    }
  });

  it("leaves the popover around it open", async () => {
    const onCancel = vi.fn();
    function InPopover() {
      const [open, setOpen] = useState(true);
      return (
        <Popover.Root open={open} onOpenChange={setOpen} modal>
          <Popover.Trigger>Labels</Popover.Trigger>
          <Popover.Portal>
            <Popover.Content aria-label="Labels">
              <NameForm
                what="label"
                layout="desktop"
                onSubmit={async () => null}
                onCancel={onCancel}
              />
            </Popover.Content>
          </Popover.Portal>
        </Popover.Root>
      );
    }
    const user = userEvent.setup();
    render(<InPopover />);
    expect(field()).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(onCancel).toHaveBeenCalledTimes(1);
    expect(screen.getByRole("dialog", { name: "Labels" })).toBeInTheDocument();
  });

  it("is the page's again once the form is gone", async () => {
    const heard: string[] = [];
    const listener = (e: KeyboardEvent) => heard.push(e.key);
    window.addEventListener("keydown", listener);
    try {
      const { user, unmount } = setup();
      unmount();
      await user.keyboard("{Escape}");
      expect(heard).toEqual(["Escape"]);
    } finally {
      window.removeEventListener("keydown", listener);
    }
  });
});

describe("the keyboard's shortcuts", () => {
  it("leave the field alone: every key typed in it is typing", async () => {
    const seen: (string | null)[] = [];
    const listener = (e: KeyboardEvent) => seen.push(whyNot(e));
    window.addEventListener("keydown", listener);
    try {
      const { user } = setup();
      await user.keyboard("n?x/");
      expect(seen).toEqual(["typing", "typing", "typing", "typing"]);
      expect(field()).toHaveValue("n?x/");
    } finally {
      window.removeEventListener("keydown", listener);
    }
  });
});

describe("layout", () => {
  it("gives a phone 44 px targets", () => {
    setup({ layout: "phone" });
    for (const el of [field(), add(), screen.getByRole("button", { name: "Cancel" })]) {
      expect(el).toHaveClass("min-h-11");
    }
  });
});

describe("renaming", () => {
  const projectField = () => screen.getByRole("textbox", { name: "Project name" });
  const save = () => screen.getByRole("button", { name: "Save" });

  it("holds the name, selected, in a field named for what it renames, with Save and then Cancel", () => {
    setup({ what: "project", current: "Side project" });
    expect(projectField()).toHaveFocus();
    expect(projectField()).toHaveValue("Side project");
    const input = projectField() as HTMLInputElement;
    expect([input.selectionStart, input.selectionEnd]).toEqual([0, "Side project".length]);
    expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual(["Save", "Cancel"]);
    expect(screen.queryByRole("textbox", { name: /new/ })).toBeNull();
  });

  it("names a label's field Label name", () => {
    setup({ what: "label", current: "waiting" });
    expect(screen.getByRole("textbox", { name: "Label name" })).toHaveValue("waiting");
  });

  it("sends the new name, made one line, on Save and on Enter", async () => {
    const { user, onSubmit } = setup({ what: "project", current: "Side project" });
    await user.clear(projectField());
    await user.type(projectField(), "  Garden   shed ");
    await user.click(save());
    expect(onSubmit).toHaveBeenCalledWith("Garden shed");
    await user.type(projectField(), "{Enter}");
    expect(onSubmit).toHaveBeenCalledTimes(2);
  });

  it("sends nothing for the name it already has, and closes as Cancel does", async () => {
    const { user, onSubmit, onCancel } = setup({ what: "project", current: "Side project" });
    await user.click(save());
    await user.type(projectField(), " {Enter}");
    expect(onSubmit).not.toHaveBeenCalled();
    expect(onCancel).toHaveBeenCalledTimes(2);
  });

  it("sends the same name in another case: a label may take its own name so", async () => {
    const { user, onSubmit } = setup({ what: "label", current: "waiting" });
    const field = screen.getByRole("textbox", { name: "Label name" });
    await user.clear(field);
    await user.type(field, "Waiting{Enter}");
    expect(onSubmit).toHaveBeenCalledWith("Waiting");
  });

  it("asks for a name when Save is pressed with none, and checks a label's as a new one's", async () => {
    const { user, onSubmit } = setup({ what: "label", current: "waiting" });
    const field = screen.getByRole("textbox", { name: "Label name" });
    await user.clear(field);
    await user.click(save());
    expect(screen.getByRole("alert")).toHaveTextContent(NAME_REQUIRED.label);
    await user.type(field, "2w");
    await user.click(save());
    expect(screen.getByRole("alert")).toHaveTextContent(LABEL_DATE_SHORTCUT);
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("cancels on Escape and on Cancel", async () => {
    const { user, onCancel } = setup({ what: "project", current: "Work" });
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onCancel).toHaveBeenCalledTimes(2);
  });

  it("gives a phone 44 px targets", () => {
    setup({ what: "project", current: "Work", layout: "phone" });
    for (const el of [projectField(), save(), screen.getByRole("button", { name: "Cancel" })]) {
      expect(el).toHaveClass("min-h-11");
    }
  });
});

describe("a hint beside the field", () => {
  const hint = (name: string) =>
    name.toLowerCase() === "work" ? (
      <>
        You have another project named “<bdi>Work</bdi>”.
      </>
    ) : null;

  it("says it quietly as the name is typed, describing the field, and still sends the name", async () => {
    const { user, onSubmit } = setup({ what: "project", hint });
    const field = screen.getByRole("textbox", { name: "Name of the new project" });
    const status = screen.getByRole("status");
    expect(status).toHaveTextContent("");
    await user.type(field, "wor");
    expect(status).toHaveTextContent("");
    expect(field).not.toHaveAttribute("aria-describedby");
    await user.type(field, "k");
    expect(status).toHaveTextContent("You have another project named “Work”.");
    expect(status.querySelector("bdi")).toHaveTextContent("Work");
    expect(field).toHaveAccessibleDescription("You have another project named “Work”.");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(field).not.toHaveAttribute("aria-invalid");
    await user.keyboard("{Enter}");
    expect(onSubmit).toHaveBeenCalledWith("work");
  });

  it("is read from the name as it is sent, made one line", async () => {
    const seen: string[] = [];
    const { user } = setup({
      what: "project",
      hint: (name) => {
        seen.push(name);
        return null;
      },
    });
    await user.type(screen.getByRole("textbox", { name: "Name of the new project" }), "  a  b");
    expect(seen.at(-1)).toBe("a b");
  });
});
