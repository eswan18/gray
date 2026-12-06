import { cleanup, fireEvent, render, renderHook, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactElement } from "react";

import {
  namesOf,
  SEQUENCE_MS,
  SHORTCUT_NAMES,
  SHORTCUTS,
  shortcutName,
  useShortcuts,
  whyNot,
  type Binding,
  type ShortcutKey,
} from "@/features/keyboard/shortcuts";

// The one guard every shortcut passes (web design 9: shortcuts never fire
// while typing). Each rule is held here by a case of its own, so that
// taking one rule out of whyNot fails a test that names it.

/** A contenteditable element of the given value, with id "t" (on its child when inner). */
function Editable({ value, inner = false }: { value: string; inner?: boolean }) {
  return (
    <div
      id={inner ? undefined : "t"}
      role="presentation"
      contentEditable={value === "" ? true : (value as "true")}
      suppressContentEditableWarning
    >
      {inner ? <b id="t">x</b> : "x"}
    </div>
  );
}

/** Every key bound, each a spy; and the window's keydown, as useShortcuts listens. */
function bind(enabled = true) {
  const spies = Object.fromEntries(SHORTCUT_NAMES.map((k) => [k, vi.fn<Binding>()])) as Record<
    ShortcutKey,
    ReturnType<typeof vi.fn<Binding>>
  >;
  const hook = renderHook(({ on }) => useShortcuts(spies, on), { initialProps: { on: enabled } });
  const calls = () =>
    Object.entries(spies)
      .filter(([, f]) => f.mock.calls.length > 0)
      .map(([k, f]) => `${k}×${f.mock.calls.length}`);
  return { spies, calls, hook };
}

/** A key pressed on target; whether its default was stopped. */
function press(target: Element, key: string, init: KeyboardEventInit = {}): boolean {
  return !fireEvent.keyDown(target, { key, ...init });
}

describe("whyNot", () => {
  function event(target: EventTarget, init: KeyboardEventInit = {}): KeyboardEvent {
    const e = new KeyboardEvent("keydown", { key: "j", bubbles: true, cancelable: true, ...init });
    Object.defineProperty(e, "target", { value: target });
    return e;
  }
  /** The element with id "t" in what is rendered. */
  const el = (ui: ReactElement) => {
    render(ui);
    return document.getElementById("t")!;
  };

  it("lets through a key pressed on the page, a button, a link or a row", () => {
    expect(whyNot(event(document.body))).toBeNull();
    expect(whyNot(event(el(<button id="t">Close</button>)))).toBeNull();
    cleanup();
    expect(
      whyNot(
        event(
          el(
            <a id="t" href="/task/1">
              Pay rent
            </a>,
          ),
        ),
      ),
    ).toBeNull();
    cleanup();
    const row = (
      <ul>
        <li>
          <a id="t" href="/x">
            x
          </a>
        </li>
      </ul>
    );
    expect(whyNot(event(el(row)))).toBeNull();
    cleanup();
    expect(
      whyNot(
        event(
          el(
            <h2 id="t" tabIndex={-1}>
              Pay rent
            </h2>,
          ),
        ),
      ),
    ).toBeNull();
    expect(whyNot(event(window))).toBeNull();
    expect(whyNot(event(document.body, { key: "?", shiftKey: true }))).toBeNull();
  });

  it.each<[string, ReactElement]>([
    ["an input", <input key="t" id="t" aria-label="t" />],
    ["a checkbox input", <input key="t" id="t" aria-label="t" type="checkbox" />],
    ["a textarea", <textarea key="t" id="t" aria-label="t" />],
    [
      "a select",
      <select key="t" id="t" aria-label="t">
        <option>P1</option>
      </select>,
    ],
    ["contenteditable", <Editable key="t" value="" />],
    ["contenteditable=true", <Editable key="t" value="true" inner />],
    ["contenteditable=plaintext-only", <Editable key="t" value="plaintext-only" />],
    ["a textbox", <div key="t" id="t" role="textbox" aria-label="t" />],
    [
      "a combobox",
      <div key="t" id="t" role="combobox" aria-label="t" aria-expanded="false" aria-controls="t" />,
    ],
    ["a searchbox", <div key="t" id="t" role="searchbox" aria-label="t" />],
    ["a spinbutton", <div key="t" id="t" role="spinbutton" aria-label="t" aria-valuenow={1} />],
  ])("refuses a key typed into %s", (_name, ui) => {
    expect(whyNot(event(el(ui)))).toBe("typing");
  });

  it("does not take contenteditable=false for a field", () => {
    expect(whyNot(event(el(<Editable value="false" />)))).toBeNull();
  });

  it.each([
    ["Ctrl", { ctrlKey: true }],
    ["Cmd", { metaKey: true }],
    ["Alt", { altKey: true }],
    ["Ctrl and Shift", { ctrlKey: true, shiftKey: true }],
  ])("refuses a key pressed with %s", (_name, init) => {
    expect(whyNot(event(document.body, init))).toBe("modifier");
  });

  it("refuses a key composed by an input method, and Safari's 229 after it", () => {
    expect(whyNot(event(document.body, { isComposing: true }))).toBe("composing");
    expect(whyNot(event(document.body, { key: "Process", keyCode: 229 }))).toBe("composing");
  });

  it("refuses a key something has already used", () => {
    const e = event(document.body);
    e.preventDefault();
    expect(whyNot(e)).toBe("handled");
  });

  it("refuses a held key repeating, but j and k, which move on while held", () => {
    for (const key of ["x", "Enter", "n", "/", "?", "Escape"]) {
      expect(whyNot(event(document.body, { key, repeat: true }))).toBe("repeat");
    }
    expect(whyNot(event(document.body, { key: "j", repeat: true }))).toBeNull();
    expect(whyNot(event(document.body, { key: "k", repeat: true }))).toBeNull();
  });

  it.each<[string, ReactElement]>([
    [
      "a dialog",
      <div key="t" role="dialog" aria-label="d">
        <button id="t">Close</button>
      </div>,
    ],
    [
      "an alert dialog",
      <div key="t" role="alertdialog" aria-label="d">
        <button id="t">Cancel</button>
      </div>,
    ],
    [
      "a menu",
      <div key="t" role="menu">
        <div id="t" role="menuitem" tabIndex={-1}>
          Sign out
        </div>
      </div>,
    ],
    [
      "a listbox",
      <div key="t" role="listbox" aria-label="l">
        <div id="t" role="option" aria-selected="false">
          UTC
        </div>
      </div>,
    ],
    [
      "a form (an editor)",
      <form key="t" aria-label="Repeats">
        <button id="t" type="button">
          Monday
        </button>
      </form>,
    ],
  ])("refuses a key pressed inside %s", (_name, ui) => {
    expect(whyNot(event(el(ui)))).toBe("owned");
  });

  it.each<[string, ReactElement]>([
    ["a dialog", <div key="l" role="dialog" aria-label="d" data-state="open" />],
    ["an alert dialog", <div key="l" role="alertdialog" aria-label="d" data-state="open" />],
    ["a menu", <div key="l" role="menu" data-state="open" />],
    ["a modal of any kind", <div key="l" aria-modal="true" />],
  ])("refuses any key on the page while %s is open", (_name, layer) => {
    const row = el(
      <>
        <button id="t">Row</button>
        {layer}
      </>,
    );
    expect(whyNot(event(row))).toBe("layer");
    expect(whyNot(event(document.body))).toBe("layer");
  });

  it.each<[string, ReactElement]>([
    [
      "a row's menu of quick actions, or one of its submenus",
      <div key="l" role="menu" aria-label="Actions for “Pay rent”" data-state="open">
        <div role="menuitem">Open</div>
      </div>,
    ],
    ["a row's menu's sheet, on a phone", <div key="l" role="dialog" data-state="open" />],
    ["the Due editor a row's menu opened", <div key="l" role="dialog" data-state="open" />],
  ])("refuses the row keys while %s is open, wherever focus has gone", (_name, layer) => {
    const row = el(
      <>
        <ul>
          <li id="row-1">
            <a id="t" href="/task/1">
              Pay rent
            </a>
          </li>
        </ul>
        {layer}
      </>,
    );
    for (const key of ["j", "k", "x", "Enter", "."]) {
      expect(whyNot(event(row, { key }))).toBe("layer");
    }
  });

  it("does not count a closed layer", () => {
    render(<div role="dialog" aria-label="d" data-state="closed" hidden />);
    expect(whyNot(event(document.body))).toBeNull();
  });

  it("refuses a key pressed in the notifications, on Undo", () => {
    const undo = el(
      <div role="region" aria-label="Notifications (F8)">
        <ol>
          <li>
            <button id="t">Undo</button>
          </li>
        </ol>
      </div>,
    );
    expect(whyNot(event(undo))).toBe("notifications");
  });
});

describe("shortcutName", () => {
  it("is the key's own, but Shift+F10, which names no character of its own", () => {
    expect(shortcutName({ key: ".", shiftKey: false })).toBe(".");
    expect(shortcutName({ key: "?", shiftKey: true })).toBe("?");
    expect(shortcutName({ key: "F10", shiftKey: true })).toBe("Shift+F10");
    expect(shortcutName({ key: "F10", shiftKey: false })).toBe("F10");
    expect(shortcutName({ key: "ContextMenu", shiftKey: false })).toBe("ContextMenu");
  });
});

describe("useShortcuts", () => {
  it("binds Shift+F10 and the menu key by their names, and F10 alone to nothing", () => {
    const { calls } = bind();
    expect(press(document.body, "F10")).toBe(false);
    expect(press(document.body, "F10", { shiftKey: true })).toBe(true);
    expect(press(document.body, "ContextMenu")).toBe(true);
    expect(calls()).toEqual(["Shift+F10×1", "ContextMenu×1"]);
  });

  it("calls the binding of a key pressed on the page, once, and stops its default", () => {
    const { spies, calls } = bind();
    expect(press(document.body, "j")).toBe(true);
    expect(calls()).toEqual(["j×1"]);
    expect(press(document.body, "?", { shiftKey: true })).toBe(true);
    expect(spies["?"]).toHaveBeenCalledTimes(1);
  });

  it("types every bound key into a field, binding nothing", async () => {
    const { calls } = bind();
    render(<input aria-label="Add a task" />);
    const user = userEvent.setup();
    await user.type(screen.getByRole("textbox"), "jkxn/?");
    await user.keyboard("{Enter}{Escape}");
    expect(screen.getByRole("textbox")).toHaveValue("jkxn/?");
    expect(calls()).toEqual([]);
  });

  it("types them into a textarea, and binds nothing in a contenteditable", async () => {
    const { calls } = bind();
    render(
      <>
        <textarea aria-label="Add a comment" />
        <Editable value="true" />
      </>,
    );
    const user = userEvent.setup();
    await user.type(screen.getByRole("textbox", { name: "Add a comment" }), "jx/");
    expect(screen.getByRole("textbox", { name: "Add a comment" })).toHaveValue("jx/");
    for (const key of ["j", "x", "/", "n"]) press(document.getElementById("t")!, key);
    expect(calls()).toEqual([]);
  });

  it("binds nothing with a modifier, nor stops the browser's own key", () => {
    const { calls } = bind();
    expect(press(document.body, "k", { metaKey: true })).toBe(false);
    expect(press(document.body, "n", { ctrlKey: true })).toBe(false);
    expect(press(document.body, "/", { altKey: true })).toBe(false);
    expect(calls()).toEqual([]);
  });

  it("binds nothing while an input method composes", () => {
    const { calls } = bind();
    expect(press(document.body, "x", { isComposing: true })).toBe(false);
    expect(press(document.body, "Process", { keyCode: 229 })).toBe(false);
    expect(calls()).toEqual([]);
  });

  it("binds nothing for a key an element used first: the panel's Escape is not acted on again", () => {
    const { calls } = bind();
    render(
      // A stand-in for the task panel's own Escape (open-task.tsx's closeOnEscape).
      // eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions
      <aside
        aria-label="Task"
        onKeyDown={(e) => {
          if (e.key === "Escape") e.preventDefault();
        }}
      >
        <button>Close</button>
      </aside>,
    );
    const close = screen.getByRole("button", { name: "Close" });
    press(close, "Escape");
    expect(calls()).toEqual([]);
    press(close, "j");
    expect(calls()).toEqual(["j×1"]);
  });

  it("binds nothing while a dialog is open, nor in the notifications", () => {
    const { calls } = bind();
    const view = render(
      <div role="region" aria-label="Notifications (F8)">
        <button>Undo</button>
      </div>,
    );
    const undo = screen.getByRole("button", { name: "Undo" });
    press(undo, "x");
    press(undo, "Enter");
    view.rerender(
      <>
        <div role="region" aria-label="Notifications (F8)" />
        <div role="dialog" aria-label="Keyboard shortcuts" data-state="open" />
      </>,
    );
    press(document.body, "j");
    expect(calls()).toEqual([]);
    view.rerender(<div role="region" aria-label="Notifications (F8)" />);
    press(document.body, "j");
    expect(calls()).toEqual(["j×1"]);
  });

  it("acts once for a held x, and on and on for a held j", () => {
    const { calls } = bind();
    press(document.body, "x");
    press(document.body, "x", { repeat: true });
    press(document.body, "x", { repeat: true });
    press(document.body, "j");
    press(document.body, "j", { repeat: true });
    expect(calls()).toEqual(["j×2", "x×1"]);
  });

  it("leaves the default alone when a binding declines", () => {
    const { spies } = bind();
    spies.Enter.mockReturnValue(false);
    expect(press(document.body, "Enter")).toBe(false);
    expect(spies.Enter).toHaveBeenCalledTimes(1);
  });

  it("listens only while enabled", () => {
    const { calls, hook } = bind(false);
    press(document.body, "j");
    expect(calls()).toEqual([]);
    hook.rerender({ on: true });
    press(document.body, "j");
    hook.rerender({ on: false });
    press(document.body, "j");
    hook.unmount();
    press(document.body, "j");
    expect(calls()).toEqual(["j×1"]);
  });
});

describe("a sequence", () => {
  beforeEach(() => vi.useFakeTimers());

  it.each(["o", "t", "u", "p", "f"])(
    "g then %s calls its binding once, and stops both keys' defaults",
    (second) => {
      const { calls } = bind();
      expect(press(document.body, "g")).toBe(true);
      expect(press(document.body, second)).toBe(true);
      expect(calls()).toEqual([`g ${second}×1`]);
    },
  );

  it("waits 1,500 ms for the second key, and then forgets the g", () => {
    expect(SEQUENCE_MS).toBe(1_500);
    const { calls } = bind();
    press(document.body, "g");
    vi.advanceTimersByTime(SEQUENCE_MS - 1);
    press(document.body, "t");
    expect(calls()).toEqual(["g t×1"]);
    press(document.body, "g");
    vi.advanceTimersByTime(SEQUENCE_MS);
    // Alone, t is no shortcut: nothing acts, and its default is left alone.
    expect(press(document.body, "t")).toBe(false);
    expect(calls()).toEqual(["g t×1"]);
  });

  it("lets a second key that ends no sequence do what it does alone: g then j moves the selection", () => {
    const { calls } = bind();
    press(document.body, "g");
    expect(press(document.body, "j")).toBe(true);
    press(document.body, "g");
    press(document.body, "x");
    expect(calls()).toEqual(["j×1", "x×1"]);
  });

  it("waits again after a second g", () => {
    const { calls } = bind();
    press(document.body, "g");
    press(document.body, "g");
    press(document.body, "o");
    expect(calls()).toEqual(["g o×1"]);
  });

  it("is ended by one key only: the next o is o alone", () => {
    const { calls } = bind();
    press(document.body, "g");
    press(document.body, "o");
    expect(press(document.body, "o")).toBe(false);
    expect(calls()).toEqual(["g o×1"]);
  });

  it("passes over a key that is only a modifier", () => {
    const { calls } = bind();
    press(document.body, "g");
    press(document.body, "Shift", { shiftKey: true });
    press(document.body, "u");
    expect(calls()).toEqual(["g u×1"]);
  });

  it("forgets the g when either key is refused", () => {
    const { calls } = bind();
    render(<input aria-label="Add a task" />);
    const field = screen.getByRole("textbox");
    // g typed in a field starts nothing.
    press(field, "g");
    press(document.body, "o");
    // The second key in a field, or with a modifier, or repeating.
    press(document.body, "g");
    press(field, "o");
    press(document.body, "o");
    press(document.body, "g");
    press(document.body, "t", { ctrlKey: true });
    press(document.body, "t");
    press(document.body, "g");
    press(document.body, "g", { repeat: true });
    press(document.body, "u");
    expect(calls()).toEqual([]);
  });

  it("binds nothing while a layer is open", () => {
    const { calls } = bind();
    const view = render(<div role="dialog" aria-label="Keyboard shortcuts" data-state="open" />);
    press(document.body, "g");
    press(document.body, "o");
    press(document.body, "[");
    view.unmount();
    press(document.body, "o");
    expect(calls()).toEqual([]);
  });

  it("is forgotten when the keys stop listening", () => {
    const { calls, hook } = bind();
    press(document.body, "g");
    hook.rerender({ on: false });
    hook.rerender({ on: true });
    press(document.body, "o");
    expect(calls()).toEqual([]);
  });

  it("leaves the default alone when its binding declines", () => {
    const { spies } = bind();
    spies["g f"].mockReturnValue(false);
    press(document.body, "g");
    expect(press(document.body, "f")).toBe(false);
    expect(spies["g f"]).toHaveBeenCalledTimes(1);
  });
});

describe("[", () => {
  it("is bound by its key", () => {
    const { calls } = bind();
    expect(press(document.body, "[")).toBe(true);
    expect(calls()).toEqual(["[×1"]);
  });

  it("is refused typed with AltGr, which reports Ctrl and Alt", () => {
    const { calls } = bind();
    expect(press(document.body, "[", { ctrlKey: true, altKey: true })).toBe(false);
    expect(calls()).toEqual([]);
  });
});

describe("the one list", () => {
  it("binds each of its names once", () => {
    expect(new Set(SHORTCUT_NAMES).size).toBe(SHORTCUT_NAMES.length);
    expect([...SHORTCUT_NAMES].sort()).toEqual([
      ".",
      "/",
      "?",
      "ContextMenu",
      "Enter",
      "Escape",
      "Shift+F10",
      "[",
      "g f",
      "g m",
      "g o",
      "g p",
      "g t",
      "g u",
      "j",
      "k",
      "n",
      "x",
    ]);
  });

  it("names each entry by its keys, a sequence by its keys joined by a space", () => {
    expect(SHORTCUTS.flatMap((s) => namesOf(s))).toEqual(SHORTCUT_NAMES);
    expect(namesOf({ sequence: ["g", "o"], does: "" })).toEqual(["g o"]);
    expect(namesOf({ keys: ["j", "k"], does: "" })).toEqual(["j", "k"]);
  });

  it("takes no single key a sequence's second key needs, and g alone binds nothing", () => {
    const singles = new Set<string>(SHORTCUTS.flatMap((s) => ("keys" in s ? [...s.keys] : [])));
    const seconds = SHORTCUTS.flatMap((s) => ("sequence" in s ? [s.sequence[1]] : []));
    for (const key of seconds) expect(singles.has(key)).toBe(false);
    expect(singles.has("g")).toBe(false);
  });
});
