import { act, fireEvent, screen } from "@testing-library/react";
import { http, HttpResponse } from "msw";

import { keys } from "@/api/keys";
import type { FilterValidation, SavedFilter } from "@/api/types.gen";
import { FilterEditor, type FilterEditorProps } from "@/features/manage/filter-editor";
import { readDraft, writeDraft } from "@/lib/drafts";
import { savedFilter } from "@/test/fixtures";
import { answers, deferred, gray, ok, timeout, type Seen } from "@/test/http";
import { renderWithProviders } from "@/test/render";
import { server } from "@/test/server";
import { fakeClockForScreens, screenUser, settle, settleSteps } from "@/test/task-panel";
import { ToastProbe, toastTexts } from "@/test/task-pieces";

// The saved filter's editor (phase 2 design 7.3): a name and a WHERE
// clause, the clause checked by the server 400 ms after the last key
// (POST /filters/validate, which runs nothing and takes no filter turn),
// a check on its way dropped when the text changes, and Save sending only
// a name that passes names.ts and a clause last found valid. The clause is
// a draft while it is edited.

fakeClockForScreens();

const VALID: FilterValidation = { valid: true, error: null };
const refused = (message: string, position: number | null): FilterValidation => ({
  valid: false,
  error: { kind: "parse", message, position },
});

type Checks = { seen: Seen[] };

/** Answers every check by the clause: refused where it holds "nope", valid otherwise. */
function checks(): Checks {
  const out: Checks = { seen: [] };
  server.use(
    http.post("/api/v1/filters/validate", async ({ request }) => {
      const body = await request.text();
      out.seen.push({ method: "POST", url: new URL(request.url), headers: request.headers, body });
      const { where } = JSON.parse(body) as { where: string };
      const at = where.indexOf("nope");
      return HttpResponse.json(at < 0 ? VALID : refused('column "nope" does not exist', at + 1));
    }),
  );
  return out;
}

function setup(props: Partial<FilterEditorProps> = {}, cached: SavedFilter[] = []) {
  const onSaved = vi.fn();
  const onCancel = vi.fn();
  const onGone = vi.fn();
  const view = renderWithProviders(
    <>
      <FilterEditor
        layout="desktop"
        onSaved={onSaved}
        onCancel={onCancel}
        onGone={onGone}
        {...props}
      />
      <ToastProbe />
    </>,
  );
  // Cached as the Manage screen keeps them, which watches them: the fake
  // clock's steps would otherwise let an unwatched list go.
  view.queryClient.setQueryDefaults(keys.filters, { gcTime: Infinity });
  view.queryClient.setQueryData(keys.filters, cached);
  return { user: screenUser(), onSaved, onCancel, onGone, ...view };
}

const nameField = () => screen.getByRole("textbox", { name: "Name of the new filter" });
const clauseField = () => screen.getByRole("textbox", { name: "WHERE clause" });
const saveButton = () => screen.getByRole("button", { name: "Save filter" });
const status = () => screen.getByRole("status");

/** The clock moved past the check's wait, and whatever was asked answered. */
async function pause(ms = 400) {
  await act(() => vi.advanceTimersByTimeAsync(ms));
  await settleSteps(10);
}

describe("a new filter", () => {
  it("is a name and a WHERE clause, focus in the name, then Save filter and Cancel", () => {
    checks();
    setup();
    expect(nameField()).toHaveFocus();
    expect(nameField()).toHaveAttribute("autocomplete", "off");
    expect(clauseField().tagName).toBe("TEXTAREA");
    expect(clauseField()).toHaveClass("font-mono");
    expect(clauseField()).toHaveAttribute("spellcheck", "false");
    const buttons = screen.getAllByRole("button").map((b) => b.textContent);
    expect(buttons).toEqual(["Save filter", "Cancel"]);
  });

  it("checks the clause 400 ms after the last key, and says it is valid", async () => {
    const c = checks();
    const { user } = setup();
    await user.type(clauseField(), "priority = 1");
    await act(() => vi.advanceTimersByTimeAsync(399));
    expect(c.seen).toHaveLength(0);
    await pause(1);
    expect(c.seen.map((s) => s.body)).toEqual([`{"where":"priority = 1"}`]);
    expect(status()).toHaveTextContent("The clause is valid.");
    expect(clauseField()).not.toHaveAttribute("aria-invalid");
  });

  it("shows a refusal with its caret, as the search does, the field invalid and described by it", async () => {
    checks();
    const { user } = setup();
    await user.type(clauseField(), "priority = nope");
    await pause();
    const alert = screen.getByRole("alert");
    expect(alert).toHaveTextContent('column "nope" does not exist');
    expect(alert.querySelector("[data-caret]")).not.toBeNull();
    expect(clauseField()).toHaveAttribute("aria-invalid", "true");
    expect(clauseField()).toHaveAccessibleDescription(/column "nope" does not exist/);
    expect(status()).toHaveTextContent("");
  });

  it("drops a check on its way when the text changes: its answer is never shown", async () => {
    const answer = deferred();
    const seen: string[] = [];
    let firstAborted = false;
    server.use(
      http.post("/api/v1/filters/validate", async ({ request }) => {
        const { where } = (await request.json()) as { where: string };
        seen.push(where);
        if (seen.length > 1) return HttpResponse.json(VALID);
        request.signal.addEventListener("abort", () => (firstAborted = true));
        await answer.promise;
        return HttpResponse.json(refused('column "nope" does not exist', 1));
      }),
    );
    const { user } = setup();
    await user.type(clauseField(), "nope = 1");
    await act(() => vi.advanceTimersByTimeAsync(400));
    await settle(() => seen.length === 1);
    await user.clear(clauseField());
    await user.type(clauseField(), "priority = 1");
    await settle(() => firstAborted);
    answer.resolve();
    await pause();
    expect(seen).toEqual(["nope = 1", "priority = 1"]);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(status()).toHaveTextContent("The clause is valid.");
  });

  it("says a clause over 2,000 bytes is too long at once, and checks nothing", async () => {
    const c = checks();
    const { user } = setup();
    await user.click(clauseField());
    await user.paste("x".repeat(2001));
    expect(screen.getByRole("alert")).toHaveTextContent("The clause is longer than 2,000 bytes.");
    await pause();
    expect(c.seen).toHaveLength(0);
  });

  it("saves the name made one line and the clause exactly as typed, then says so to the caller", async () => {
    checks();
    const made = savedFilter({ name: "Waiting on someone", where: "'waiting' = ANY(labels)\n" });
    const posts = answers("post", "/api/v1/filters", ok(made));
    const { user, onSaved, queryClient } = setup();
    await user.type(nameField(), "  Waiting   on someone ");
    await user.type(clauseField(), "'waiting' = ANY(labels){Enter}");
    await pause();
    await user.click(saveButton());
    await settle(() => onSaved.mock.calls.length > 0);
    expect(posts.map((p) => JSON.parse(p.body))).toEqual([
      { name: "Waiting on someone", where: "'waiting' = ANY(labels)\n" },
    ]);
    expect(onSaved).toHaveBeenCalledWith(made);
    expect(queryClient.getQueryData(keys.filters)).toEqual([made]);
  });

  it("checks a clause not yet checked before saving it, at once", async () => {
    const c = checks();
    const posts = answers("post", "/api/v1/filters", ok(savedFilter()));
    const { user, onSaved } = setup();
    await user.type(nameField(), "Urgent");
    await user.type(clauseField(), "priority = 1");
    await user.keyboard("{Meta>}{Enter}{/Meta}");
    await settle(() => onSaved.mock.calls.length > 0);
    expect(c.seen).toHaveLength(1);
    expect(posts).toHaveLength(1);
  });

  it("sends nothing for a refused clause, and puts focus in it", async () => {
    checks();
    const posts = answers("post", "/api/v1/filters", ok(savedFilter()));
    const { user, onSaved } = setup();
    await user.type(nameField(), "Urgent");
    await user.type(clauseField(), "nope");
    await user.click(saveButton());
    await settleSteps(10);
    expect(screen.getByRole("alert")).toHaveTextContent('column "nope" does not exist');
    expect(clauseField()).toHaveFocus();
    expect(posts).toEqual([]);
    expect(onSaved).not.toHaveBeenCalled();
  });

  it("asks for a name and for a clause when Save is pressed without them, sending nothing", async () => {
    const c = checks();
    const posts = answers("post", "/api/v1/filters", ok(savedFilter()));
    const { user } = setup();
    await user.click(saveButton());
    expect(screen.getByRole("alert")).toHaveTextContent("Give the filter a name.");
    expect(nameField()).toHaveAttribute("aria-invalid", "true");
    expect(nameField()).toHaveFocus();
    await user.type(nameField(), "Urgent");
    await user.click(saveButton());
    expect(screen.getByRole("alert")).toHaveTextContent("Write a WHERE clause.");
    expect(clauseField()).toHaveFocus();
    expect(posts).toEqual([]);
    expect(c.seen).toEqual([]);
  });

  it("refuses a name another filter has beside the name, unsent", async () => {
    checks();
    const posts = answers("post", "/api/v1/filters", ok(savedFilter()));
    const { user } = setup({}, [savedFilter({ name: "Urgent" })]);
    await user.type(nameField(), "Urgent");
    await user.type(clauseField(), "priority = 1");
    await user.keyboard("{Control>}{Enter}{/Control}");
    await settleSteps(10);
    expect(screen.getByRole("alert")).toHaveTextContent(
      "You already have a filter named “Urgent”.",
    );
    expect(nameField()).toHaveAccessibleDescription("You already have a filter named “Urgent”.");
    expect(nameField()).toHaveFocus();
    expect(posts).toEqual([]);
  });

  it("says an answer that does not say, and stays open, sent once", async () => {
    checks();
    const posts = answers("post", "/api/v1/filters", timeout);
    const { user, onSaved } = setup();
    await user.type(nameField(), "Urgent");
    await user.type(clauseField(), "priority = 1");
    await pause();
    await user.click(saveButton());
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Gray didn't confirm the filter was saved; it may or may not have been.",
    );
    expect(posts).toHaveLength(1);
    expect(onSaved).not.toHaveBeenCalled();
    expect(nameField()).toHaveValue("Urgent");
  });

  it("sends once however often Save is pressed while it is on its way", async () => {
    checks();
    const posts = answers("post", "/api/v1/filters", ok(savedFilter()));
    const { user, onSaved } = setup();
    await user.type(nameField(), "Urgent");
    await user.type(clauseField(), "priority = 1");
    await pause();
    fireEvent.click(saveButton());
    fireEvent.click(saveButton());
    fireEvent.keyDown(clauseField(), { key: "Enter", metaKey: true });
    await settle(() => onSaved.mock.calls.length > 0);
    expect(posts).toHaveLength(1);
  });

  it("keeps the clause as a draft while it is edited, opens with it, and lets it go on Cancel", async () => {
    checks();
    const first = setup();
    await first.user.type(clauseField(), "priority = 1");
    expect(readDraft("filter:new")).toBe("priority = 1");
    first.unmount();
    const { user, onCancel } = setup();
    expect(clauseField()).toHaveValue("priority = 1");
    // The name is a name, not a draft.
    expect(nameField()).toHaveValue("");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onCancel).toHaveBeenCalledTimes(1);
    expect(readDraft("filter:new")).toBe("");
  });

  it("lets the draft go once saved", async () => {
    checks();
    answers("post", "/api/v1/filters", ok(savedFilter()));
    const { user, onSaved } = setup();
    await user.type(nameField(), "Urgent");
    await user.type(clauseField(), "priority = 1");
    await user.click(saveButton());
    await settle(() => onSaved.mock.calls.length > 0);
    expect(readDraft("filter:new")).toBe("");
  });

  it("cancels on Escape in either field, and the key goes no further", async () => {
    checks();
    const heard: string[] = [];
    const listener = (e: KeyboardEvent) => heard.push(e.key);
    window.addEventListener("keydown", listener);
    try {
      const { user, onCancel } = setup();
      await user.keyboard("{Escape}");
      await user.click(clauseField());
      await user.keyboard("{Escape}");
      expect(onCancel).toHaveBeenCalledTimes(2);
      expect(heard).toEqual([]);
    } finally {
      window.removeEventListener("keydown", listener);
    }
  });

  it("gives a phone 44 px targets", () => {
    checks();
    setup({ layout: "phone" });
    for (const el of [nameField(), saveButton(), screen.getByRole("button", { name: "Cancel" })]) {
      expect(el).toHaveClass("min-h-11");
    }
  });
});

describe("a saved filter changed", () => {
  const waiting = savedFilter({ name: "Waiting on someone", where: "'waiting' = ANY(labels)" });
  const name = () => screen.getByRole("textbox", { name: "Name" });
  const save = () => screen.getByRole("button", { name: "Save" });

  it("holds its name and clause, says a valid clause still leaves the saved list below, and saves with Save", async () => {
    checks();
    setup({ filter: waiting }, [waiting]);
    expect(name()).toHaveValue("Waiting on someone");
    expect(clauseField()).toHaveValue("'waiting' = ANY(labels)");
    expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual(["Save", "Cancel"]);
    await pause();
    expect(status()).toHaveTextContent(
      "The clause is valid. Save runs it; the list below is still the saved one.",
    );
  });

  it("sends only what changed as a PATCH, and the lists run again", async () => {
    checks();
    const changed = { ...waiting, where: "'waiting' = ANY(labels) AND priority = 1" };
    const patches = answers("patch", `/api/v1/filters/${waiting.id}`, ok(changed));
    const { user, onSaved, gate } = setup({ filter: waiting }, [waiting]);
    const lists = vi.spyOn(gate, "invalidateLists");
    await user.type(clauseField(), " AND priority = 1");
    await pause();
    await user.click(save());
    await settle(() => onSaved.mock.calls.length > 0);
    expect(patches.map((p) => p.body)).toEqual([
      `{"where":"'waiting' = ANY(labels) AND priority = 1"}`,
    ]);
    expect(onSaved).toHaveBeenCalledWith(changed);
    expect(lists).toHaveBeenCalledTimes(1);
  });

  it("keeps a changed clause as the filter's own draft, and none while it is the saved one", async () => {
    checks();
    const first = setup({ filter: waiting }, [waiting]);
    await first.user.type(clauseField(), " OR true");
    expect(readDraft(`filter:${waiting.id}`)).toBe("'waiting' = ANY(labels) OR true");
    for (let i = 0; i < " OR true".length; i++) await first.user.type(clauseField(), "{Backspace}");
    expect(readDraft(`filter:${waiting.id}`)).toBe("");
    first.unmount();
    writeDraft(`filter:${waiting.id}`, "priority = 2");
    setup({ filter: waiting }, [waiting]);
    expect(clauseField()).toHaveValue("priority = 2");
  });

  it("sends nothing when nothing changed, and is saved all the same", async () => {
    checks();
    const patches = answers("patch", `/api/v1/filters/${waiting.id}`, ok(waiting));
    const { user, onSaved } = setup({ filter: waiting }, [waiting]);
    await user.click(save());
    await settle(() => onSaved.mock.calls.length > 0);
    expect(patches).toEqual([]);
    expect(onSaved).toHaveBeenCalledWith(waiting);
  });

  it("tells the caller when the filter was already deleted elsewhere", async () => {
    checks();
    answers("patch", `/api/v1/filters/${waiting.id}`, gray(404, "NOT_FOUND", "Not found"));
    const { user, onGone, onSaved } = setup({ filter: waiting }, [waiting]);
    await user.clear(name());
    await user.type(name(), "Blocked");
    await user.click(save());
    await settle(() => onGone.mock.calls.length > 0);
    expect(onSaved).not.toHaveBeenCalled();
    expect(toastTexts()).toEqual(["The filter “Waiting on someone” was already deleted."]);
  });
});
