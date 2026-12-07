import { act, screen, within } from "@testing-library/react";
import axe from "axe-core";
import { useRef, useState } from "react";

import {
  FEEDBACK_DRAFT,
  FeedbackDialog,
  MAX_FEEDBACK,
  SENT_MESSAGE,
} from "@/features/feedback/feedback-dialog";
import { readDraft, writeDraft } from "@/lib/drafts";
import { answers, busy, gray, noAnswer, noContent, timeout, type Reply } from "@/test/http";
import { renderWithProviders, type Layout } from "@/test/render";
import {
  fakeClockForScreens,
  held,
  screenUser,
  settle,
  settled,
  settleSteps,
} from "@/test/task-panel";

fakeClockForScreens();

const REFERENCE = "0123456789abcdef0123456789abcdef";

function Harness({ layout, reference }: { layout: Layout; reference?: string }) {
  const [open, setOpen] = useState(true);
  const opener = useRef<HTMLButtonElement>(null);
  return (
    <>
      <button ref={opener} type="button" onClick={() => setOpen(true)}>
        Report
      </button>
      <FeedbackDialog
        open={open}
        onOpenChange={setOpen}
        layout={layout}
        reference={reference}
        returnFocusTo={opener}
      />
    </>
  );
}

function setup({
  layout = "desktop",
  reference,
  url = "/today",
}: { layout?: Layout; reference?: string; url?: string } = {}) {
  const user = screenUser();
  const view = renderWithProviders(<Harness layout={layout} reference={reference} />, {
    layout,
    url,
  });
  return { user, ...view };
}

/** axe's violations, run in act under the fake clock (test/task-panel.tsx's settled). */
async function violations(): Promise<axe.Result[]> {
  // jsdom lays nothing out, so contrast is the tokens' test's (tokens.test.ts).
  const r = await settled(
    axe.run(document.body, { rules: { "color-contrast": { enabled: false } } }),
  );
  if (!r.ok) throw r.error;
  return r.value.violations;
}

const dialog = () => screen.getByRole("dialog", { name: "Report a problem" });
const kinds = () => within(dialog()).getByRole("radiogroup", { name: "What is it?" });
const radio = (name: "Bug" | "Idea") => within(kinds()).getByRole("radio", { name });
const field = () => within(dialog()).getByRole("textbox");
const send = () => within(dialog()).getByRole("button", { name: /^(Send|Sending…|Try again)$/ });
const alert = () => within(dialog()).queryByRole("alert");

describe("the form", () => {
  it("asks bug or idea, Bug first and chosen, and names the text by the choice", async () => {
    const { user } = setup();
    expect(
      within(kinds())
        .getAllByRole("radio")
        .map((r) => r.getAttribute("value")),
    ).toEqual(["bug", "idea"]);
    expect(radio("Bug")).toBeChecked();
    expect(field()).toHaveAccessibleName("What happened?");
    expect(field()).toHaveAttribute("maxLength", String(MAX_FEEDBACK));
    await user.click(radio("Idea"));
    expect(radio("Idea")).toBeChecked();
    expect(field()).toHaveAccessibleName("What would you like?");
    expect(within(dialog()).getByRole("button", { name: "Cancel" })).toBeVisible();
    expect(send()).toHaveTextContent("Send");
  });

  it("says what is sent with the report", () => {
    setup();
    expect(dialog()).toHaveAccessibleDescription(
      "Sent with: this screen's name, the app's version, your browser, and your username, so a reply can find you.",
    );
  });

  it("names the error's reference when opened from one", () => {
    setup({ reference: REFERENCE });
    expect(dialog()).toHaveAccessibleDescription(
      "Sent with: this screen's name, the app's version, your browser, and your username, so a reply can find you, and the error's reference, 01234567.",
    );
  });

  it("is accessible", async () => {
    setup();
    expect(await violations()).toEqual([]);
  });

  it("gives a phone 44 px targets, and a desktop 32 px controls", () => {
    setup({ layout: "phone" });
    for (const name of ["Cancel", "Send"]) {
      expect(within(dialog()).getByRole("button", { name }).className).toMatch(/\bmin-h-11\b/);
    }
    for (const r of within(kinds()).getAllByRole("radio")) {
      expect(r.closest("label")?.className).toMatch(/\bmin-h-11\b/);
    }
  });

  it("draws a desktop's controls 32 px tall", () => {
    setup();
    for (const name of ["Cancel", "Send"]) {
      const b = within(dialog()).getByRole("button", { name });
      expect(b.className).toMatch(/\bmin-h-8\b/);
      expect(b.className).not.toMatch(/\bmin-h-11\b/);
    }
  });
});

describe("an empty message", () => {
  it.each<["bug" | "idea", string]>([
    ["bug", "Write what happened first."],
    ["idea", "Write what you would like first."],
  ])("is refused unsent, for a %s", async (kind, words) => {
    const posts = answers("post", "/api/v1/feedback", noContent);
    const { user } = setup();
    if (kind === "idea") await user.click(radio("Idea"));
    await user.type(field(), "   ");
    await user.click(send());
    expect(alert()).toHaveTextContent(words);
    expect(field()).toHaveAttribute("aria-invalid", "true");
    expect(field().getAttribute("aria-describedby")).toBe(alert()?.id);
    await settleSteps();
    expect(posts).toHaveLength(0);
    // Typing clears the refusal.
    await user.type(field(), "x");
    expect(alert()).toBeNull();
  });
});

describe("sending", () => {
  it("sends the kind, the text and where it was written, once, and says it arrived", async () => {
    const posts = held("post", "/api/v1/feedback");
    const { user } = setup();
    await user.click(radio("Idea"));
    await user.type(field(), "A dark theme for the rail");
    await user.click(send());
    await settle(() => posts.length === 1);
    expect(send()).toHaveTextContent("Sending…");
    expect(send()).toHaveAttribute("aria-disabled", "true");
    // Pressed again while it sends: nothing more.
    await user.click(send());
    await settleSteps();
    expect(posts).toHaveLength(1);
    expect(JSON.parse(posts[0].seen.body)).toEqual({
      kind: "idea",
      message: "A dark theme for the rail",
      context: { client: "web", screen: "/today", layout: "desktop" },
    });
    expect(posts[0].seen.headers.get("Content-Type")).toBe("application/json");

    act(() => posts[0].answer(noContent));
    await settle(() => screen.queryByText(SENT_MESSAGE) !== null);
    const close = within(dialog()).getByRole("button", { name: "Close" });
    expect(close).toHaveFocus();
    expect(close).toHaveAccessibleDescription(SENT_MESSAGE);
    expect(field).toThrow();
    expect(readDraft(FEEDBACK_DRAFT)).toBe("");
    expect(await violations()).toEqual([]);

    await user.click(close);
    expect(screen.queryByRole("dialog")).toBeNull();
    // Radix gives focus back on its next tick.
    const opener = screen.getByRole("button", { name: "Report" });
    await settle(() => document.activeElement === opener);
    expect(opener).toHaveFocus();
  });

  it("sends the reference and a phone's layout, a screen by its route, never the address", async () => {
    const posts = answers("post", "/api/v1/feedback", noContent);
    const { user } = setup({
      layout: "phone",
      reference: REFERENCE,
      url: "/task/0f000000-0000-4000-8000-000000000002",
    });
    await user.type(field(), "It broke");
    await user.click(send());
    await settle(() => screen.queryByText(SENT_MESSAGE) !== null);
    expect(posts).toHaveLength(1);
    expect(JSON.parse(posts[0].body)).toEqual({
      kind: "bug",
      message: "It broke",
      context: { client: "web", screen: "/task/:id", layout: "phone", reference: REFERENCE },
    });
  });

  it.each<[string, Reply, number, string, string]>([
    [
      "Sentry refused it",
      gray(503, "UNKNOWN_ERROR", "Your report was not sent."),
      1,
      "Your report was not sent.",
      "Gray's server could not pass it on.",
    ],
    [
      "Sentry did not answer",
      timeout,
      1,
      "Your report may or may not have been sent.",
      "Gray couldn't tell whether it arrived; sending again may send it twice.",
    ],
    [
      "no answer came",
      noAnswer,
      1,
      "Your report may or may not have been sent.",
      "Gray couldn't tell whether it arrived; sending again may send it twice.",
    ],
    [
      "the server is busy, twice",
      busy("1"),
      2,
      "Your report was not sent.",
      "Gray is busy; try again in a moment.",
    ],
    [
      "the server refused the text",
      gray(400, "VALIDATION_ERROR", "The feedback is not valid.", {
        fields: { message: ["must be at most 4,000 characters"] },
      }),
      1,
      "Your report was not sent.",
      "The message must be at most 4,000 characters.",
    ],
  ])("when %s, says so, keeps the text, and offers Try again", async (_, reply, n, first, why) => {
    const posts = answers("post", "/api/v1/feedback", reply);
    const { user } = setup();
    await user.type(field(), "The rail flickers");
    await user.click(send());
    await settle(() => alert() !== null);
    expect(posts).toHaveLength(n);
    const lines = within(alert()!)
      .getAllByText(/./)
      .map((p) => p.textContent);
    expect(lines).toEqual([first, why]);
    expect(field()).toHaveValue("The rail flickers");
    expect(send()).toHaveTextContent("Try again");
    expect(send()).not.toHaveAttribute("aria-disabled");
    expect(readDraft(FEEDBACK_DRAFT)).toBe("The rail flickers");
  });

  it("sends the same text again on Try again", async () => {
    const posts = answers(
      "post",
      "/api/v1/feedback",
      gray(503, "UNKNOWN_ERROR", "Your report was not sent."),
      noContent,
    );
    const { user } = setup();
    await user.type(field(), "Twice");
    await user.click(send());
    await settle(() => alert() !== null);
    await user.click(send());
    await settle(() => screen.queryByText(SENT_MESSAGE) !== null);
    expect(posts.map((p) => JSON.parse(p.body).message)).toEqual(["Twice", "Twice"]);
  });
});

describe("the draft", () => {
  it("keeps the text when the dialog is closed, and gives it back when it opens again", async () => {
    const { user } = setup();
    await user.type(field(), "Half a thought");
    expect(readDraft(FEEDBACK_DRAFT)).toBe("Half a thought");
    await user.click(within(dialog()).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Report" }));
    expect(field()).toHaveValue("Half a thought");
  });

  it("starts from a draft kept earlier", () => {
    writeDraft(FEEDBACK_DRAFT, "From before a reload");
    setup();
    expect(field()).toHaveValue("From before a reload");
  });
});
