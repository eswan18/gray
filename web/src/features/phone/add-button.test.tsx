import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { useEffect } from "react";
import { useLocation, useNavigate, type NavigateFunction } from "react-router";

import { keys } from "@/api/keys";
import { ADD_BUTTON_SPACE, PhoneAddButton } from "@/features/phone/add-button";
import { readDraft } from "@/lib/drafts";
import { useLayout } from "@/lib/use-layout";
import {
  home,
  homeSection,
  PERSONAL_PROJECT_ID,
  project,
  task,
  user as makeUser,
} from "@/test/fixtures";
import { answers, ok } from "@/test/http";
import { setMedia } from "@/test/media";
import { expectPhoneSheet } from "@/test/sheet";
import { renderApp, renderWithProviders, type Layout } from "@/test/render";
import { Toaster } from "@/ui/toast";

const nav: { go: NavigateFunction | null } = { go: null };

/** The router's navigate, for a test to move the address while the sheet holds the page. */
function Navigator() {
  const navigate = useNavigate();
  useEffect(() => {
    nav.go = navigate;
  }, [navigate]);
  return null;
}

function Where() {
  return <p data-testid="where">{useLocation().pathname}</p>;
}

/** The button where the shell puts it: after main, with the layout the window has. */
function Harness() {
  const layout = useLayout();
  return (
    <>
      <main>
        <h1>Home</h1>
        <Where />
        <Navigator />
      </main>
      <PhoneAddButton layout={layout} />
      <Toaster />
    </>
  );
}

function setup(layout: Layout = "phone", url = "/") {
  const me = answers("get", "/api/v1/me", ok(makeUser()));
  const user = userEvent.setup();
  const view = renderWithProviders(<Harness />, { layout, url });
  return { ...view, me, user };
}

const addButton = () => screen.findByRole("button", { name: "Add a task" });
const sheet = () => screen.getByRole("dialog", { name: "Add a task" });
const field = () => within(sheet()).getByRole("textbox", { name: "Add a task" });
const space = () => document.querySelector("[data-add-button-space]");

/** Opens the sheet from the button and waits for focus in its field. */
async function open(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await addButton());
  await waitFor(() => expect(field()).toHaveFocus());
}

describe("the add button", () => {
  it("is a 56 px pill, + and Add, named “Add a task” on a phone, fixed above the safe area", async () => {
    setup();
    const button = await addButton();
    expect(button.tagName).toBe("BUTTON");
    expect(button).toHaveAttribute("aria-haspopup", "dialog");
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(button).toHaveClass(
      "fixed",
      "h-14",
      "rounded-full",
      "bg-inverse",
      "text-on-inverse",
      "right-[18px]",
      "bottom-[calc(26px+env(safe-area-inset-bottom))]",
      "shadow-[0_4px_14px_rgba(0,0,0,0.22)]",
    );
    expect(button.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    expect(button).toHaveTextContent(/^Add$/);
    expect(button).toHaveAccessibleName("Add a task");
  });

  it("keeps room after main, so the last row scrolls clear of it", async () => {
    setup();
    await addButton();
    const block = space()!;
    expect(block).toHaveAttribute("aria-hidden", "true");
    expect(block).toHaveClass(ADD_BUTTON_SPACE, "shrink-0");
    expect(ADD_BUTTON_SPACE).toBe("h-[calc(96px+env(safe-area-inset-bottom))]");
    expect(block.previousElementSibling?.tagName).toBe("MAIN");
  });

  it("is not on desktop, nor its room", async () => {
    const { me } = setup("desktop");
    await waitFor(() => expect(me).toHaveLength(1));
    await act(async () => {});
    expect(screen.queryByRole("button", { name: "Add a task" })).toBeNull();
    expect(space()).toBeNull();
  });

  it("stays under a task's sheet, with its room, out of reach", async () => {
    setup("phone", "/task/0123abcd-0000-4000-8000-000000000000");
    const button = await addButton();
    // Where it was, so that nothing behind the sheet moves; inert, as the
    // page behind the sheet is (the shell).
    expect(button).toHaveAttribute("inert");
    expect(space()).not.toBeNull();
    act(() => void nav.go!("/"));
    expect(button).not.toHaveAttribute("inert");
  });
});

describe("the sheet", () => {
  it("opens as a dialog named “Add a task” with its field focused, its own Add, and the button hidden", async () => {
    const { user } = setup();
    await open(user);
    expect(within(sheet()).getByRole("button", { name: "Add" })).toBeInTheDocument();
    // A phone's sheet, drawn as every one is (SheetContent).
    expectPhoneSheet(sheet());
    // Hidden by the dialog itself (aria-hidden), so nameless to a query.
    const button = screen
      .getAllByRole("button", { hidden: true })
      .find((b) => b.getAttribute("aria-label") === "Add a task")!;
    expect(button).toHaveClass("invisible");
    expect(button).toHaveAttribute("aria-expanded", "true");
  });

  it("adds with Add: the inline field's request; then closes, and focus returns to the button", async () => {
    const posts = answers("post", "/api/v1/tasks", ok(task({ title: "Buy milk" })));
    const { user } = setup();
    await open(user);
    await user.type(field(), "Buy milk");
    await user.click(within(sheet()).getByRole("button", { name: "Add" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(posts).toHaveLength(1);
    expect(posts[0].body).toBe(`{"title":"Buy milk","project_id":"${PERSONAL_PROJECT_ID}"}`);
    expect(posts[0].headers.get("Content-Type")).toBe("application/json");
    const button = await addButton();
    await waitFor(() => expect(button).toHaveFocus());
    expect(button).not.toHaveClass("invisible");
    expect(readDraft("quick-add")).toBe("");
    expect(await screen.findByText("Added “Buy milk”")).toBeInTheDocument();
  });

  it("adds with Enter too", async () => {
    const posts = answers("post", "/api/v1/tasks", ok(task({ title: "Call the bank" })));
    const { user } = setup();
    await open(user);
    await user.type(field(), "Call the bank{Enter}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(posts).toHaveLength(1);
  });

  it("closes on Escape, returns focus to the button, and keeps what was typed", async () => {
    const { user } = setup();
    await open(user);
    await user.type(field(), "Half a thought");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const button = await addButton();
    await waitFor(() => expect(button).toHaveFocus());
    expect(readDraft("quick-add")).toBe("Half a thought");
    await open(user);
    expect(field()).toHaveValue("Half a thought");
  });

  it("closes on a tap outside it, sending nothing", async () => {
    const posts = answers("post", "/api/v1/tasks", ok(task()));
    const { user } = setup();
    await open(user);
    await user.type(field(), "Kept");
    const overlay = document.querySelector<HTMLElement>("[data-state='open'].fixed.inset-0")!;
    expect(overlay).not.toBeNull();
    await user.click(overlay);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(async () => expect(await addButton()).toHaveFocus());
    expect(posts).toHaveLength(0);
    expect(readDraft("quick-add")).toBe("Kept");
  });

  it("closes on Close", async () => {
    const { user } = setup();
    await open(user);
    await user.click(within(sheet()).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(async () => expect(await addButton()).toHaveFocus());
  });

  it("stops the page behind from scrolling while open, and only then", async () => {
    const { user } = setup();
    await addButton();
    expect(document.body).not.toHaveAttribute("data-scroll-locked");
    await open(user);
    expect(document.body).toHaveAttribute("data-scroll-locked");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.body).not.toHaveAttribute("data-scroll-locked"));
  });

  it("rises from the bottom only where motion is welcome", async () => {
    const { user } = setup();
    await open(user);
    const moving = (el: Element) =>
      el.className
        .split(/\s+/)
        .filter((c) => /transition|translate|starting|duration|ease/.test(c))
        // Turning transitions off with less motion moves nothing.
        .filter((c) => c !== "motion-reduce:transition-none");
    const content = moving(sheet());
    expect(content.length).toBeGreaterThan(0);
    expect(content.every((c) => c.startsWith("motion-safe:"))).toBe(true);
    expect(content).toContain("motion-safe:starting:translate-y-full");
    const overlay = document.querySelector("[data-state='open'].fixed.inset-0")!;
    expect(moving(overlay).every((c) => c.startsWith("motion-safe:"))).toBe(true);
  });

  it("gives every control in it a 44 px target", async () => {
    const { user } = setup();
    await open(user);
    expect(within(sheet()).getByRole("button", { name: "Close" })).toHaveClass("size-11");
    expect(field()).toHaveClass("min-h-11");
    expect(within(sheet()).getByRole("button", { name: "Add" })).toHaveClass("min-h-11");
    expect(within(sheet()).getByRole("button", { name: /^More/ })).toHaveClass("min-h-11");
  });

  it("stays open on Escape in a new project's or label's field, which that Escape closes, focus back where it came from", async () => {
    answers(
      "get",
      "/api/v1/projects",
      ok([project({ id: PERSONAL_PROJECT_ID, name: "Personal" })]),
    );
    answers("get", `/api/v1/projects/${PERSONAL_PROJECT_ID}/labels`, ok([]));
    const { user } = setup();
    await open(user);
    await user.type(field(), "Kept");
    await user.click(within(sheet()).getByRole("button", { name: /^More/ }));
    const select = within(sheet()).getByRole("combobox", { name: "Project" });
    await within(select).findByRole("option", { name: "New project…" });

    await user.selectOptions(select, "New project…");
    expect(within(sheet()).getByRole("textbox", { name: "Name of the new project" })).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(sheet()).toBeInTheDocument();
    expect(within(sheet()).queryByRole("textbox", { name: "Name of the new project" })).toBeNull();
    // Back on the select, not on the sheet's container, where its focus trap
    // puts focus that falls to the page.
    await waitFor(() => expect(select).toHaveFocus());

    const newLabel = await within(sheet()).findByRole("button", { name: "New label…" });
    await user.click(newLabel);
    expect(within(sheet()).getByRole("textbox", { name: "Name of the new label" })).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(sheet()).toBeInTheDocument();
    await waitFor(() =>
      expect(within(sheet()).getByRole("button", { name: "New label…" })).toHaveFocus(),
    );

    // The sheet's own Escape is untouched, and the draft is kept.
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(readDraft("quick-add")).toBe("Kept");
  });

  it("closes when a task opens over it, and does not come back by itself", async () => {
    const { user } = setup();
    await open(user);
    act(() => void nav.go!("/task/0123abcd-0000-4000-8000-000000000000"));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(await addButton()).toHaveAttribute("inert");
    act(() => void nav.go!("/"));
    expect(await addButton()).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("closes when the window widens to desktop, keeps the draft, and stays closed back on a phone", async () => {
    const { user } = setup();
    await open(user);
    await user.type(field(), "Wide");
    act(() => setMedia({ phone: false }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(readDraft("quick-add")).toBe("Wide");
    act(() => setMedia({ phone: true }));
    expect(await addButton()).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});

// The sheet takes the defaults of the screen it opens over, read from the
// address.
describe("the sheet on each screen", () => {
  const WORK = project({ name: "Work" });

  function onScreen(url: string) {
    answers(
      "get",
      "/api/v1/projects",
      ok([project({ id: PERSONAL_PROJECT_ID, name: "Personal", is_personal: true }), WORK]),
    );
    const posts = answers("post", "/api/v1/tasks", ok(task({ title: "Buy milk" })));
    const view = setup("phone", url);
    return { posts, ...view };
  }

  it("adds to the project on a project's screen, which its placeholder names", async () => {
    const { posts, user, queryClient } = onScreen(`/projects/${WORK.id}`);
    // The projects as the screen beneath has read them.
    queryClient.setQueryData(keys.projects, [WORK]);
    await open(user);
    expect(field()).toHaveAttribute("placeholder", "Add a task to \u2068Work\u2069");
    await user.type(field(), "Buy milk{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(JSON.parse(posts[0].body)).toEqual({ title: "Buy milk", project_id: WORK.id });
  });

  it("dates the task today on Today's screen", async () => {
    const { posts, user } = onScreen("/today");
    await open(user);
    expect(field()).toHaveAttribute("placeholder", "Add a task for today");
    await user.type(field(), "Buy milk{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(JSON.parse(posts[0].body)).toEqual({
      title: "Buy milk",
      project_id: PERSONAL_PROJECT_ID,
      due_date: "2026-12-03",
    });
  });

  it.each(["/", "/upcoming", "/filters/0a0b0c0d-0000-4000-8000-000000000003"])(
    "adds to the personal project with no date at %s",
    async (url) => {
      const { posts, user } = onScreen(url);
      await open(user);
      expect(field()).toHaveAttribute("placeholder", "Add a task");
      await user.type(field(), "Buy milk{Enter}");
      await waitFor(() => expect(posts).toHaveLength(1));
      expect(JSON.parse(posts[0].body)).toEqual({
        title: "Buy milk",
        project_id: PERSONAL_PROJECT_ID,
      });
    },
  );
});

describe("the on-screen keyboard", () => {
  type FakeViewport = EventTarget & {
    height: number;
    offsetTop: number;
    pageTop: number;
    scale: number;
  };
  function visualViewport(height: number, offsetTop = 0): FakeViewport {
    const vv = Object.assign(new EventTarget(), {
      height,
      offsetTop,
      pageTop: offsetTop,
      scale: 1,
      width: 390,
    });
    Object.defineProperty(window, "visualViewport", { configurable: true, value: vv });
    return vv;
  }
  afterEach(() => {
    Object.defineProperty(window, "visualViewport", { configurable: true, value: undefined });
  });

  it("moves nothing: the sheet keeps its box, laid out from its top, and pads what scrolls by what the keyboard covers", async () => {
    // jsdom's window is 768 px tall; the keyboard takes 368 of them.
    const vv = visualViewport(400);
    const { user } = setup();
    await open(user);
    const box = sheet().className;
    expect(sheet()).toHaveClass("fixed", "bottom-0", "top-[calc(44px+env(safe-area-inset-top))]");
    expect(sheet()).toHaveAttribute("data-sheet-body");
    expect(sheet()).toHaveClass(
      "overflow-y-auto",
      "pb-[calc(16px+env(safe-area-inset-bottom)+var(--sheet-covered,0px))]",
    );
    expect(sheet().style.getPropertyValue("--sheet-covered")).toBe("368px");
    expect(sheet().style.bottom).toBe("");
    expect(sheet().style.maxHeight).toBe("");

    // The browser scrolls the visual viewport down 100 px to show the field.
    act(() => {
      vv.offsetTop = 100;
      vv.pageTop = 100;
      vv.dispatchEvent(new Event("scroll"));
    });
    expect(sheet().className).toBe(box);
    expect(sheet().style.getPropertyValue("--sheet-covered")).toBe("268px");

    // The keyboard goes.
    act(() => {
      vv.height = 768;
      vv.offsetTop = 0;
      vv.pageTop = 0;
      vv.dispatchEvent(new Event("resize"));
    });
    expect(sheet().className).toBe(box);
    expect(sheet().style.getPropertyValue("--sheet-covered")).toBe("0px");
  });

  it("has the same box where there is no visualViewport", async () => {
    const { user } = setup();
    await open(user);
    expect(sheet()).toHaveClass("fixed", "bottom-0", "top-[calc(44px+env(safe-area-inset-top))]");
    expect(sheet().style.getPropertyValue("--sheet-covered")).toBe("0px");
  });
});

for (const theme of ["light", "dark"] as const) {
  it(`has no violations axe can find, with the sheet closed and open (${theme})`, async () => {
    setMedia({ dark: theme === "dark" });
    answers(
      "get",
      "/api/v1/projects",
      ok([project({ id: PERSONAL_PROJECT_ID, name: "Personal", is_personal: true })]),
    );
    answers("get", "/api/v1/projects/:id/labels", ok([]));
    const { user } = setup();
    await addButton();
    expect(document.documentElement).toHaveAttribute("data-theme", theme);
    const run = async () =>
      (await axe.run(document.body, { rules: { "color-contrast": { enabled: false } } }))
        .violations;
    expect(await run()).toEqual([]);
    await open(user);
    await user.type(field(), "Something");
    await user.click(within(sheet()).getByRole("button", { name: /^More/ }));
    await within(sheet()).findByRole("option", { name: "Personal" });
    await within(sheet()).findByText("This project has no labels.");
    expect(await run()).toEqual([]);
  });
}

describe("in the app", () => {
  const ID = "0123abcd-0000-4000-8000-000000000000";
  function signedIn() {
    answers("get", "/api/v1/me", ok(makeUser()));
    answers(
      "get",
      "/api/internal/home",
      ok(home([homeSection({ key: "today", tasks: [task({ title: "Read a book" })] })])),
    );
  }

  it("is on the phone's home, after main", async () => {
    signedIn();
    renderApp("/", { layout: "phone" });
    const button = await addButton();
    await screen.findByRole("link", { name: "Read a book" });
    expect(screen.getByRole("main").compareDocumentPosition(button)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    expect(space()).not.toBeNull();
  });

  it("is not on desktop's home", async () => {
    signedIn();
    renderApp("/");
    await screen.findByRole("link", { name: "Read a book" });
    expect(screen.queryByRole("button", { name: "Add a task" })).toBeNull();
  });

  it("is under the phone's task sheet, out of reach, its room kept", async () => {
    signedIn();
    const reading = task({ id: ID, title: "Read a book" });
    answers("get", `/api/v1/tasks/${ID}`, ok(reading));
    answers("get", `/api/v1/tasks/${ID}/comments`, ok([]));
    answers("get", "/api/v1/projects", ok([project({ id: reading.project_id })]));
    answers("get", "/api/v1/projects/:id/labels", ok([]));
    renderApp("/task/" + ID, { layout: "phone" });
    const taskSheet = await screen.findByRole("dialog", { name: "Read a book" });
    await within(taskSheet).findByRole("heading", { name: "Comments" });
    // Behind the sheet, hidden from assistive technology and inert.
    expect(screen.queryByRole("button", { name: "Add a task" })).toBeNull();
    const button = screen
      .getAllByRole("button", { hidden: true })
      .find((b) => b.getAttribute("aria-label") === "Add a task");
    expect(button).toHaveAttribute("inert");
    expect(space()).not.toBeNull();
  });

  it("opens the sheet over the phone's home, whose rows swipe", async () => {
    signedIn();
    const user = userEvent.setup();
    renderApp("/", { layout: "phone" });
    const link = await screen.findByRole("link", { name: "Read a book" });
    expect(link.closest("[data-swipe-row]")).toHaveClass("touch-pan-y", "touch-pinch-zoom");
    await open(user);
    // The home behind is out of reach while the sheet is open.
    expect(screen.queryByRole("link", { name: "Read a book" })).toBeNull();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByRole("link", { name: "Read a book" })).toBeInTheDocument();
  });
});
