import { screen, within } from "@testing-library/react";
import { http, HttpResponse, type HttpHandler } from "msw";

import type { Task } from "@/api/types.gen";
import { resetToasts } from "@/features/task/notices";
import { task as makeTask, user as makeUser } from "@/test/fixtures";
import { gray, timeout } from "@/test/http";
import type { Layout } from "@/test/render";
import { fakeClockForScreens, settle, settleSteps } from "@/test/task-panel";
import { brief, comment, openPanel, toastTexts, type PanelServerOptions } from "@/test/task-pieces";

// The comments (web design 6, "Comments: read and add"; plan Task 13): the
// task's comments, oldest first, each with who wrote it and when, in the
// account's time zone (the server sends UTC), its body plain text with
// links as a description's. A comment is added from a field whose text is
// kept as a draft, across a reload or a sign-in, until it is sent; it is
// sent once (POST is not repeatable), so an answer that never came keeps
// the text and says the comment may or may not have been added.

fakeClockForScreens();
afterEach(() => resetToasts());

const ME = makeUser({ timezone: "America/New_York", today: "2026-12-03" });
const OTHER = "0f000000-0000-4000-8000-0000000000ff";
const TASK = makeTask({ title: "Pay rent" });

async function open(
  t: Task = TASK,
  options: Partial<PanelServerOptions> & { layout?: Layout; handlers?: HttpHandler[] } = {},
) {
  const view = await openPanel(t, { me: ME, ...options });
  await settle(() => screen.queryByText("Loading comments…") === null);
  return view;
}

const field = () => screen.getByRole("textbox", { name: "Add a comment" });
const list = () => within(screen.getByRole("region", { name: "Comments" })).queryByRole("list");
const items = () =>
  [...(list()?.querySelectorAll(":scope > li") ?? [])].map((li) => li.textContent);

/** The draft of the comment on t, as this tab's session storage holds it; null when there is none. */
function draftOf(t: Task): string | null {
  const raw = window.sessionStorage.getItem(`gray:draft:comment:${t.id}`);
  return raw === null ? null : (JSON.parse(raw) as { text: string }).text;
}

describe("the list", () => {
  it("shows each comment, oldest first as the server sends them, by who and when, in the account's zone", async () => {
    await open(TASK, {
      comments: [
        comment(TASK, { body: "First", created_at: "2026-12-01T13:12:00Z" }),
        comment(TASK, { body: "Second", author_id: OTHER, created_at: "2026-12-03T04:05:00Z" }),
      ],
    });
    expect(screen.getByRole("heading", { name: "Comments" })).toBeInTheDocument();
    expect(items()).toEqual([
      "You · Tue 1 Dec, 08:12First",
      // 04:05 UTC on 3 Dec is still 2 Dec in New York.
      "Another member · Wed 2 Dec, 23:05Second",
    ]);
    const time = list()!.querySelector("time");
    expect(time).toHaveAttribute("dateTime", "2026-12-01T13:12:00Z");
  });

  it("writes each time as the app's other timestamps are, in the account's zone", async () => {
    await open(TASK, {
      comments: [
        comment(TASK, { body: "Old", created_at: "2025-11-30T15:00:00Z" }),
        comment(TASK, { body: "New", created_at: "2026-12-03T14:30:00Z" }),
      ],
    });
    expect(items()).toEqual(["You · Sun 30 Nov, 10:00Old", "You · Thu 3 Dec, 09:30New"]);
  });

  it("renders a body as text, with its links, never as HTML", async () => {
    await open(TASK, {
      comments: [
        comment(TASK, {
          body: "<script>alert(1)</script> <b>bold</b>\nsee https://bank.test/pay.",
        }),
      ],
    });
    expect(list()).toHaveTextContent("<script>alert(1)</script> <b>bold</b>");
    expect(list()!.querySelector("script, b")).toBeNull();
    const link = within(list()!).getByRole("link", { name: "https://bank.test/pay" });
    expect(link).toHaveAttribute("href", "https://bank.test/pay");
    expect(link).toHaveAttribute("rel", "noopener noreferrer nofollow");
  });

  it("says when there are none", async () => {
    await open();
    expect(screen.getByText("No comments yet.")).toBeInTheDocument();
    expect(list()).toBeNull();
  });

  it("says why it could not read them, and reads them again on Try again", async () => {
    let failed = false;
    const { user } = await open(TASK, {
      comments: [comment(TASK, { body: "Hello" })],
      handlers: [
        http.get("/api/v1/tasks/:id/comments", () => {
          if (failed) return undefined;
          failed = true;
          return HttpResponse.json(
            { error: { code: "DATABASE_ERROR", message: "x" } },
            { status: 500 },
          );
        }),
      ],
    });
    const region = screen.getByRole("region", { name: "Comments" });
    expect(within(region).getByText("Something went wrong on Gray's side.")).toBeInTheDocument();
    await user.click(within(region).getByRole("button", { name: "Try again" }));
    await settle(() => items().length === 1);
  });
});

describe("adding a comment", () => {
  it("sends on Enter, clears the field and the draft, and reads the comments again, not the lists", async () => {
    const { srv, user, homes } = await open();
    await settle(() => homes.length === 1);
    await user.type(field(), "  Paid by card  ");
    expect(draftOf(TASK)).toBe("  Paid by card  ");
    await user.keyboard("{Enter}");
    await settle(() => items().length === 1);
    expect(srv.writes()).toEqual(['POST comments {"body":"Paid by card"}']);
    expect(field()).toHaveValue("");
    expect(draftOf(TASK)).toBeNull();
    expect(items()).toEqual(["You · Thu 3 Dec, 04:30Paid by card"]);
    // Said to a screen reader, which the new item in the list is not.
    expect(screen.getByText("Comment added")).toHaveAttribute("role", "status");
    await settle(() => srv.reads(`/api/v1/tasks/${TASK.id}/comments`) === 2);
    await settleSteps();
    expect(homes).toHaveLength(1);
    expect(srv.reads(`/api/v1/tasks/${TASK.id}`)).toBe(1);
  });

  it("makes a new line on Shift+Enter", async () => {
    const { srv, user } = await open();
    await user.type(field(), "One{Shift>}{Enter}{/Shift}Two");
    expect(field()).toHaveValue("One\nTwo");
    expect(srv.writes()).toEqual([]);
    await user.keyboard("{Enter}");
    await settle(() => srv.writes().length === 1);
    expect(srv.writes()).toEqual(['POST comments {"body":"One\\nTwo"}']);
  });

  it.each(["{Control>}{Enter}{/Control}", "{Meta>}{Enter}{/Meta}"])("sends on %s", async (keys) => {
    const { srv, user } = await open();
    await user.type(field(), "Hi");
    await user.keyboard(keys);
    await settle(() => srv.writes().length === 1);
  });

  it("sends with the Add comment button", async () => {
    const { srv, user } = await open();
    await user.type(field(), "Hi");
    await user.click(screen.getByRole("button", { name: "Add comment" }));
    await settle(() => srv.writes().length === 1);
    expect(srv.writes()).toEqual(['POST comments {"body":"Hi"}']);
  });

  it("refuses a blank one and one over 20,000 characters without a request, and sends 20,000", async () => {
    const { srv, user } = await open();
    await user.type(field(), "   {Enter}");
    expect(screen.getByRole("alert")).toHaveTextContent("A comment can't be empty.");
    expect(field()).toHaveAccessibleDescription("A comment can't be empty.");
    expect(field()).toHaveAttribute("aria-invalid", "true");

    await user.clear(field());
    await user.click(field());
    await user.paste(` ${"x".repeat(20_001)} `);
    await user.keyboard("{Enter}");
    expect(screen.getByRole("alert")).toHaveTextContent("A comment is at most 20,000 characters.");
    await settleSteps();
    expect(srv.writes()).toEqual([]);

    await user.keyboard("{Backspace}{Backspace}{Enter}");
    await settle(() => srv.writes().length === 1);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(srv.writes()[0]).toBe(`POST comments {"body":"${"x".repeat(20_000)}"}`);
  });

  it("counts characters, not UTF-16 units, as the server does", async () => {
    const { srv, user } = await open();
    await user.click(field());
    // 20,000 characters, each two UTF-16 units.
    await user.paste("😀".repeat(20_000));
    await user.keyboard("{Enter}");
    await settle(() => srv.writes().length === 1);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("is sent once when Enter is pressed twice at once", async () => {
    const { srv, user } = await open();
    await user.type(field(), "Twice{Enter}{Enter}");
    await settle(() => items().length === 1);
    await settleSteps();
    expect(srv.writes()).toEqual(['POST comments {"body":"Twice"}']);
  });

  it("is sent once while one is on its way, and keeps what is typed meanwhile", async () => {
    const { srv, user } = await open();
    srv.hold("POST comments");
    await user.type(field(), "First{Enter}");
    await settle(() => srv.writes().length === 1);
    await user.keyboard("{Enter}");
    await user.click(screen.getByRole("button", { name: "Add comment" }));
    await user.type(field(), " and more");
    srv.release("POST comments");
    await settle(() => items().length === 1);
    await settleSteps();
    expect(srv.writes()).toHaveLength(1);
    expect(field()).toHaveValue("First and more");
    expect(draftOf(TASK)).toBe("First and more");
  });

  it("keeps the text when no answer came, says the comment may or may not have been added, and reads the comments again", async () => {
    const { srv, user } = await open();
    srv.refuseNext("POST comments", timeout);
    await user.type(field(), "Paid{Enter}");
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()).toHaveLength(1);
    expect(toastTexts()).toEqual([
      "Gray didn't confirm it; the comment may or may not have been added.",
    ]);
    expect(field()).toHaveValue("Paid");
    expect(draftOf(TASK)).toBe("Paid");
    await settle(() => srv.reads(`/api/v1/tasks/${TASK.id}/comments`) === 2);
  });

  it("shows the server's message for the body beside the field", async () => {
    const { srv, user } = await open();
    srv.refuseNext(
      "POST comments",
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { body: ["body must not contain the NUL character"] },
      }),
    );
    await user.type(field(), "Odd{Enter}");
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent("body must not contain the NUL character");
    expect(field()).toHaveValue("Odd");
    expect(toastTexts()).toEqual([]);
  });

  it("keeps the draft across a remount, as across a reload or a sign-in", async () => {
    const first = await open();
    await first.user.type(field(), "Half a thought");
    first.unmount();
    await open();
    expect(field()).toHaveValue("Half a thought");
  });

  it("keeps each task's draft apart", async () => {
    window.sessionStorage.setItem(
      "gray:draft:comment:another",
      JSON.stringify({ text: "Not this one", at: 1 }),
    );
    await open();
    expect(field()).toHaveValue("");
  });
});

describe("on a phone", () => {
  it("gives the field and the button 44 px targets", async () => {
    await open(TASK, { layout: "phone" });
    expect(field().className).toMatch(/\bmin-h-11\b|\bmin-h-\[/);
    expect(screen.getByRole("button", { name: "Add comment" }).className).toMatch(/\bmin-h-11\b/);
  });

  it("makes a new line on Enter, as a touch keyboard's return key, and sends with the button", async () => {
    const { srv, user } = await open(TASK, { layout: "phone" });
    await user.type(field(), "One{Enter}Two{Enter}");
    expect(field()).toHaveValue("One\nTwo\n");
    await brief();
    expect(srv.writes()).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Add comment" }));
    await settle(() => srv.writes().length === 1);
    expect(srv.writes()).toEqual(['POST comments {"body":"One\\nTwo"}']);
  });

  it.each(["{Control>}{Enter}{/Control}", "{Meta>}{Enter}{/Meta}"])(
    "sends on %s, from a keyboard",
    async (keys) => {
      const { srv, user } = await open(TASK, { layout: "phone" });
      await user.type(field(), "Hi");
      await user.keyboard(keys);
      await settle(() => srv.writes().length === 1);
      expect(field()).toHaveValue("");
    },
  );
});
