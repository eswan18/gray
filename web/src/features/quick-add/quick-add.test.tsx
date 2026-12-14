import { useQuery } from "@tanstack/react-query";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { useLocation } from "react-router";

import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { Label, Task } from "@/api/types.gen";
import {
  LABELS_MAX,
  OFFLINE,
  OUTCOME_UNKNOWN,
  PROJECT_GONE,
  QuickAdd,
  quickAddRef,
  TIME_NEEDS_DATE,
  type QuickAddProps,
} from "@/features/quick-add/quick-add";
import { TOO_LONG } from "@/features/quick-add/title";
import { LONG_DESCRIPTION } from "@/features/task/fields/description-field";
import { DRAFT_PREFIX, readDraft, readDraftEntry, writeDraft } from "@/lib/drafts";
import { runAxe } from "@/test/axe";
import {
  home,
  nextId,
  PERSONAL_PROJECT_ID,
  project,
  task,
  user as makeUser,
} from "@/test/fixtures";
import {
  answers,
  busy,
  deferred,
  gray,
  noAnswer,
  ok,
  timeout,
  until,
  type Reply,
} from "@/test/http";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";
import { server } from "@/test/server";
import { arrowOnClosedSelect } from "@/test/task-panel";
import { control } from "@/ui/control";
import { fieldFrame, framedField } from "@/ui/field-frame";
import { Toaster } from "@/ui/toast";

const DRAFT = "quick-add";

const personal = project({ id: PERSONAL_PROJECT_ID, name: "Personal", is_personal: true });
const errands = project({ name: "Errands" });
const work = project({ name: "Work" });

function label(projectId: string, name: string): Label {
  return {
    id: nextId(),
    project_id: projectId,
    name,
    created_at: "2026-12-01T12:00:00Z",
    updated_at: "2026-12-01T12:00:00Z",
  };
}

const urgent = label(errands.id, "urgent");
const shop = label(errands.id, "shop");
const deep = label(work.id, "deep");
const labelsOf: Record<string, Label[]> = {
  [personal.id]: [],
  [errands.id]: [urgent, shop],
  [work.id]: [deep],
};

/** The home's query, as the home screen holds it, so that a refetch of the lists is seen. */
function HomeQuery() {
  useQuery({ queryKey: keys.home, queryFn: ({ signal }) => api.home(signal) });
  return null;
}

function Where() {
  return <p data-testid="where">{useLocation().pathname}</p>;
}

/**
 * Quick add where the app puts it: the inline field in the home's main;
 * the sheet's in the phone's dialog "Add a task" (add-button.tsx's, stood
 * in for here by a plain one, since the sheet itself is not quick add's).
 */
function Harness(props: QuickAddProps) {
  const quickAdd =
    props.variant === "sheet" ? (
      <div role="dialog" aria-modal="true" aria-label="Add a task">
        <QuickAdd {...props} />
      </div>
    ) : (
      <QuickAdd {...props} />
    );
  return (
    <>
      <main>
        <HomeQuery />
        {quickAdd}
        <Where />
      </main>
      <Toaster />
    </>
  );
}

type Options = Partial<Omit<QuickAddProps, "layout">> & {
  layout?: Layout;
  labels?: Record<string, Label[]>;
};

function setup(options: Options = {}) {
  const { layout = "desktop", labels = labelsOf, ...props } = options;
  const homes = answers("get", "/api/internal/home", ok(home()));
  const projects = answers("get", "/api/v1/projects", ok([personal, errands, work]));
  const labelRequests: string[] = [];
  server.use(
    http.get("/api/v1/projects/:id/labels", ({ params }) => {
      labelRequests.push(String(params.id));
      return HttpResponse.json(labels[String(params.id)] ?? []);
    }),
  );
  const onAdded = vi.fn();
  const user = userEvent.setup();
  const view = renderWithProviders(
    <Harness
      me={makeUser()}
      layout={layout}
      variant={layout === "phone" ? "sheet" : "inline"}
      onAdded={onAdded}
      {...props}
    />,
    { layout },
  );
  return { user, homes, projects, labelRequests, onAdded, ...view };
}

/** Sets up, and waits for the home's first request, so the counts that follow are the test's own. */
async function ready(options: Options = {}) {
  const s = setup(options);
  await waitFor(() => expect(s.homes).toHaveLength(1));
  await waitFor(() => expect(s.queryClient.isFetching()).toBe(0));
  return s;
}

const created = (overrides: Partial<Task> = {}) => task({ title: "Buy milk", ...overrides });
const tasksPosted = (...replies: Reply[]) =>
  answers("post", "/api/v1/tasks", ...(replies.length ? replies : [ok(created())]));
const bodyOf = (seen: { body: string }) => JSON.parse(seen.body) as Record<string, unknown>;

const field = () => screen.getByRole("textbox", { name: "Add a task" });
const details = () => screen.getByRole("textbox", { name: "Details" });
const more = () => screen.getByRole("button", { name: /^More/ });
const add = () => screen.getByRole("button", { name: "Add" });
const dueDate = () => screen.getByLabelText("Due date");
const dueTime = () => screen.getByLabelText("Due time");
const projectSelect = () => screen.getByRole("combobox", { name: "Project" });
const labelGroup = () => screen.getByRole("group", { name: "Labels" });
const notifications = () => screen.getByRole("region", { name: /^Notifications/ });
const where = () => screen.getByTestId("where").textContent;
const enter = (el: HTMLElement, init: KeyboardEventInit = {}) =>
  fireEvent.keyDown(el, { key: "Enter", code: "Enter", ...init });
/** The element's description: the text of every element its aria-describedby names. */
const describedBy = (el: HTMLElement) =>
  (el.getAttribute("aria-describedby") ?? "")
    .split(/\s+/)
    .filter(Boolean)
    .map((id) => document.getElementById(id)?.textContent ?? "")
    .join(" ");

describe("adding", () => {
  it("sends the title to the default project on Enter, and nothing else", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.type(field(), "Buy milk{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(posts[0].body).toBe(`{"title":"Buy milk","project_id":"${PERSONAL_PROJECT_ID}"}`);
    expect(posts[0].headers.get("Content-Type")).toBe("application/json");
  });

  it("sends the title trimmed", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.type(field(), "   Buy milk  {Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0]).title).toBe("Buy milk");
  });

  it("sends nothing for a title that is blank", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.type(field(), "   {Enter}");
    // The next request is the one after: the blank one never left.
    await user.type(field(), "x{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0]).title).toBe("x");
  });

  it("says a title is at most 500 characters, beside the field, and sends nothing; 500 is sent", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.click(field());
    await user.paste("a".repeat(501));
    const alert = screen.getByRole("alert");
    expect(alert).toHaveTextContent(TOO_LONG);
    expect(field()).toHaveAttribute("aria-invalid", "true");
    expect(describedBy(field())).toContain(TOO_LONG);
    enter(field());
    await user.keyboard("{Backspace}");
    expect(screen.queryByRole("alert")).toBeNull();
    enter(field());
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0]).title).toBe("a".repeat(500));
  });

  it("refuses a title holding the NUL character, as the server would", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.click(field());
    await user.paste("Buy\u0000milk");
    enter(field());
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "A title can't contain the NUL character.",
    );
    await user.clear(field());
    await user.type(field(), "x{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0]).title).toBe("x");
  });
});

describe("the expander", () => {
  it("is a disclosure button that shows typed, labelled controls", async () => {
    const { user } = await ready();
    expect(more()).toHaveAttribute("aria-expanded", "false");
    const panel = document.getElementById(more().getAttribute("aria-controls") ?? "");
    expect(panel).not.toBeNull();
    expect(panel).not.toBeVisible();

    await user.click(more());
    expect(more()).toHaveAttribute("aria-expanded", "true");
    expect(panel).toBeVisible();
    expect(dueDate()).toHaveAttribute("type", "date");
    expect(dueDate()).toHaveAttribute("min", "1900-01-01");
    expect(dueDate()).toHaveAttribute("max", "2200-12-31");
    expect(dueTime()).toHaveAttribute("type", "time");
    expect(await within(projectSelect()).findByRole("option", { name: "Errands" })).toBeVisible();
    expect(projectSelect()).toHaveValue(PERSONAL_PROJECT_ID);
    expect(await within(labelGroup()).findByText("This project has no labels.")).toBeVisible();

    await user.click(more());
    expect(more()).toHaveAttribute("aria-expanded", "false");
    expect(panel).not.toBeVisible();
  });

  it("asks for projects and labels only once it is opened", async () => {
    const { user, projects, labelRequests } = await ready();
    expect(projects).toHaveLength(0);
    expect(labelRequests).toHaveLength(0);
    await user.click(more());
    await waitFor(() => expect(projects).toHaveLength(1));
    await waitFor(() => expect(labelRequests).toEqual([PERSONAL_PROJECT_ID]));
  });

  it("sends the due date and time, another project and one of its labels", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.click(more());
    fireEvent.change(dueDate(), { target: { value: "2026-12-04" } });
    fireEvent.change(dueTime(), { target: { value: "09:30" } });
    await within(projectSelect()).findByRole("option", { name: "Errands" });
    await user.selectOptions(projectSelect(), "Errands");
    await user.click(await within(labelGroup()).findByRole("checkbox", { name: "urgent" }));
    await user.click(add());
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(posts[0].body).toBe(
      JSON.stringify({
        title: "Buy milk",
        project_id: errands.id,
        due_date: "2026-12-04",
        due_time: "09:30",
        label_ids: [urgent.id],
      }),
    );
  });

  it("clears the chosen labels when the project changes, says so, and lists the new project's", async () => {
    const posts = tasksPosted();
    const { user, labelRequests } = await ready();
    await user.type(field(), "Buy milk");
    await user.click(more());
    await within(projectSelect()).findByRole("option", { name: "Errands" });
    await user.selectOptions(projectSelect(), "Errands");
    await user.click(await within(labelGroup()).findByRole("checkbox", { name: "urgent" }));
    await user.click(within(labelGroup()).getByRole("checkbox", { name: "shop" }));

    await user.selectOptions(projectSelect(), "Work");
    expect(within(labelGroup()).getByRole("status")).toHaveTextContent(
      "Cleared the labels of Errands: urgent, shop.",
    );
    const deepBox = await within(labelGroup()).findByRole("checkbox", { name: "deep" });
    expect(deepBox).not.toBeChecked();
    expect(within(labelGroup()).queryByRole("checkbox", { name: "urgent" })).toBeNull();
    expect(labelRequests).toEqual([PERSONAL_PROJECT_ID, errands.id, work.id]);

    enter(field());
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0])).toEqual({ title: "Buy milk", project_id: work.id });
  });

  it("keeps its choices while closed, and says how many there are", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.click(more());
    fireEvent.change(dueDate(), { target: { value: "2026-12-04" } });
    await user.click(more());
    expect(more()).toHaveAccessibleName("More · 1 set");
    enter(field());
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0]).due_date).toBe("2026-12-04");
  });

  it("refuses a due time without a due date, beside the time", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.click(more());
    fireEvent.change(dueTime(), { target: { value: "09:30" } });
    enter(field());
    expect(await screen.findByRole("alert")).toHaveTextContent(TIME_NEEDS_DATE);
    expect(dueTime()).toHaveAttribute("aria-invalid", "true");
    expect(describedBy(dueTime())).toBe(TIME_NEEDS_DATE);

    fireEvent.change(dueDate(), { target: { value: "2026-12-04" } });
    expect(screen.queryByRole("alert")).toBeNull();
    enter(field());
    await waitFor(() => expect(posts).toHaveLength(1));
  });

  it.each([
    ["1899-12-31", "before 1900"],
    ["2201-01-01", "after 2200"],
  ])("refuses a due date of %s (%s), beside the date", async (date) => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.click(more());
    fireEvent.change(dueDate(), { target: { value: date } });
    enter(field());
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Choose a due date from 1 Jan 1900 to 31 Dec 2200.",
    );
    expect(describedBy(dueDate())).toBe("Choose a due date from 1 Jan 1900 to 31 Dec 2200.");
    fireEvent.change(dueDate(), { target: { value: "" } });
    enter(field());
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0])).not.toHaveProperty("due_date");
  });

  it("refuses a date typed only in part, rather than adding the task with none", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.click(more());
    // A browser's date control holds "" while what is typed is not yet a date.
    Object.defineProperty(dueDate(), "validity", { value: { badInput: true, valid: false } });
    enter(field());
    expect(await screen.findByRole("alert")).toHaveTextContent("Enter a whole date, or clear it.");
    await user.type(field(), "!");
    expect(posts).toHaveLength(0);
  });

  it("refuses more than 50 labels, beside the labels", async () => {
    const posts = tasksPosted();
    const many = Array.from({ length: 51 }, (_, i) => label(errands.id, `l${i}`));
    const { user } = await ready({ labels: { ...labelsOf, [errands.id]: many } });
    await user.type(field(), "Buy milk");
    await user.click(more());
    await within(projectSelect()).findByRole("option", { name: "Errands" });
    await user.selectOptions(projectSelect(), "Errands");
    await within(labelGroup()).findByRole("checkbox", { name: "l0" });
    for (const box of within(labelGroup()).getAllByRole("checkbox")) await user.click(box);
    enter(field());
    expect(await screen.findByRole("alert")).toHaveTextContent(LABELS_MAX);
    expect(describedBy(labelGroup())).toContain(LABELS_MAX);
    await user.click(within(labelGroup()).getByRole("checkbox", { name: "l50" }));
    expect(screen.queryByRole("alert")).toBeNull();
    enter(field());
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0]).label_ids).toHaveLength(50);
  });
});

describe("once added", () => {
  it("clears the field, its draft and the choices, says so, and refetches the lists", async () => {
    const added = created();
    tasksPosted(ok(added));
    const { user, homes, onAdded } = await ready();
    await user.type(field(), "Buy milk");
    expect(readDraft(DRAFT)).toBe("Buy milk");
    await user.click(more());
    fireEvent.change(dueDate(), { target: { value: "2026-12-04" } });
    await user.click(field());
    enter(field());

    await waitFor(() => expect(field()).toHaveValue(""));
    expect(readDraft(DRAFT)).toBe("");
    expect(dueDate()).toHaveValue("");
    expect(onAdded).toHaveBeenCalledExactlyOnceWith(added);
    expect(field()).toHaveFocus();
    await waitFor(() => expect(homes).toHaveLength(2));
    expect(within(notifications()).getByText("Added “Buy milk”")).toBeVisible();
  });

  it("is announced politely, once", async () => {
    tasksPosted();
    const { user } = await ready();
    await user.type(field(), "Buy milk{Enter}");
    await waitFor(() =>
      expect(
        [...document.querySelectorAll('[aria-live="polite"]')].map((e) => e.textContent).join(),
      ).toContain("Added “Buy milk”"),
    );
    const assertive = [...document.querySelectorAll('[aria-live="assertive"], [role="alert"]')];
    expect(assertive.map((e) => e.textContent).join()).not.toContain("Added");
  });

  it("offers to open the task", async () => {
    const added = created();
    tasksPosted(ok(added));
    const { user } = await ready();
    await user.type(field(), "Buy milk{Enter}");
    await user.click(await within(notifications()).findByRole("button", { name: "Open" }));
    expect(where()).toBe(`/task/${added.id}`);
    expect(within(notifications()).queryByText("Added “Buy milk”")).toBeNull();
  });

  it("shows the task when an open undo window closes, not before", async () => {
    tasksPosted();
    const { user, homes, gate } = await ready();
    const release = gate.hold();
    await user.type(field(), "Buy milk{Enter}");
    await waitFor(() => expect(field()).toHaveValue(""));
    expect(homes).toHaveLength(1);
    act(() => release());
    await waitFor(() => expect(homes).toHaveLength(2));
  });

  it("clears the draft even when the field went away while it was sent", async () => {
    const answer = deferred();
    tasksPosted(async () => {
      await answer.promise;
      return Response.json(created());
    });
    const { user, unmount } = await ready();
    await user.type(field(), "Buy milk{Enter}");
    unmount();
    expect(readDraft(DRAFT)).toBe("Buy milk");
    answer.resolve();
    await waitFor(() => expect(readDraft(DRAFT)).toBe(""));
  });
});

describe("when it fails", () => {
  it("shows the server's message for the title beside the field, and keeps the text", async () => {
    tasksPosted(
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { title: ["title must be at most 500 characters"] },
      }),
    );
    const { user } = await ready();
    await user.type(field(), "Buy milk{Enter}");
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("title must be at most 500 characters");
    expect(field().getAttribute("aria-describedby")).toContain(alert.id);
    expect(field()).toHaveAttribute("aria-invalid", "true");
    expect(field()).toHaveValue("Buy milk");
    expect(readDraft(DRAFT)).toBe("Buy milk");
    expect(within(notifications()).queryAllByRole("status")).toHaveLength(0);

    await user.type(field(), "!");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("opens the expander to show a message about its field", async () => {
    tasksPosted(
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { label_ids: ["a label must belong to the task's project"] },
      }),
    );
    const { user } = await ready();
    await user.type(field(), "Buy milk{Enter}");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "a label must belong to the task's project",
    );
    expect(more()).toHaveAttribute("aria-expanded", "true");
    expect(describedBy(labelGroup())).toContain("a label must belong to the task's project");
  });

  it("shows a refusal about no field it has as a toast", async () => {
    tasksPosted(gray(400, "VALIDATION_ERROR", "Unknown member: colour"));
    const { user } = await ready();
    await user.type(field(), "Buy milk{Enter}");
    expect(await within(notifications()).findByText("Unknown member: colour")).toBeVisible();
    expect(field()).toHaveValue("Buy milk");
  });

  it.each<[string, Reply]>([
    ["a TIMEOUT", timeout],
    ["no answer", noAnswer],
  ])(
    "after %s, says the task may or may not have been added, keeps the text, and refetches",
    async (_, reply) => {
      const posts = tasksPosted(reply);
      const { user, homes } = await ready();
      await user.type(field(), "Buy milk{Enter}");
      const alert = await screen.findByRole("alert");
      expect(alert).toHaveTextContent(OUTCOME_UNKNOWN);
      expect(OUTCOME_UNKNOWN).toBe(
        "Gray didn't confirm the task was added; it may or may not have been. Check the list before adding it again.",
      );
      expect(field().getAttribute("aria-describedby")).toContain(alert.id);
      // Sent once: a create is never repeated (its retry would come before this answer).
      expect(posts).toHaveLength(1);
      expect(field()).toHaveValue("Buy milk");
      expect(readDraft(DRAFT)).toBe("Buy milk");
      await waitFor(() => expect(homes).toHaveLength(2));

      await user.type(field(), "!");
      expect(screen.queryByRole("alert")).toBeNull();
    },
  );

  it.each<[string, Reply, string, number]>([
    [
      "not allowed",
      gray(403, "UNAUTHORIZED", "Not allowed for this user"),
      "Not allowed for this user",
      1,
    ],
    [
      "a server error",
      gray(500, "DATABASE_ERROR", "pq: secret"),
      "Something went wrong on Gray's side.",
      2,
    ],
    ["a conflict", gray(409, "CONFLICT", "Try again"), "Try again", 1],
  ])("shows %s as a toast and keeps the text", async (_, reply, message, homeRequests) => {
    tasksPosted(reply);
    const { user, homes } = await ready();
    await user.type(field(), "Buy milk{Enter}");
    expect(await within(notifications()).findByText(message)).toBeVisible();
    expect(document.body).not.toHaveTextContent("secret");
    expect(field()).toHaveValue("Buy milk");
    expect(readDraft(DRAFT)).toBe("Buy milk");
    await waitFor(() => expect(homes).toHaveLength(homeRequests));
  });

  it("keeps the text for after sign-in when the session has ended, and shows no toast", async () => {
    tasksPosted(gray(401, "UNAUTHORIZED", "Sign in"));
    const { user } = await ready();
    await user.type(field(), "Buy milk{Enter}");
    await waitFor(() => expect(field()).not.toHaveAttribute("readonly"));
    expect(readDraft(DRAFT)).toBe("Buy milk");
    expect(within(notifications()).queryAllByRole("status")).toHaveLength(0);
  });

  it("says when the chosen project is gone, beside it, and reads the projects again", async () => {
    tasksPosted(gray(404, "NOT_FOUND", "Not found"));
    const { user, projects } = await ready();
    await user.type(field(), "Buy milk");
    await user.click(more());
    await within(projectSelect()).findByRole("option", { name: "Errands" });
    await user.selectOptions(projectSelect(), "Errands");
    enter(field());
    expect(await screen.findByRole("alert")).toHaveTextContent(PROJECT_GONE);
    expect(describedBy(projectSelect())).toBe(PROJECT_GONE);
    await waitFor(() => expect(projects).toHaveLength(2));
  });

  it("sends nothing while the browser is offline, and says the task was not added", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    await user.type(field(), "Buy milk{Enter}");
    expect(await screen.findByRole("alert")).toHaveTextContent(OFFLINE);
    expect(field()).toHaveValue("Buy milk");
    expect(readDraft(DRAFT)).toBe("Buy milk");
    vi.restoreAllMocks(); // online again
    enter(field());
    await waitFor(() => expect(posts).toHaveLength(1));
  });

  describe("when Gray is busy (the client sends it again once, after Retry-After)", () => {
    async function sendUnderFakeTime(posts: unknown[], count: number) {
      vi.useFakeTimers();
      enter(field());
      await act(async () => {
        await until(() => posts.length === count);
      });
      vi.useRealTimers();
    }

    it("adds the task when the second attempt is taken", async () => {
      const posts = tasksPosted(busy("1"), ok(created()));
      const { user } = await ready();
      await user.type(field(), "Buy milk");
      await sendUnderFakeTime(posts, 2);
      await waitFor(() => expect(field()).toHaveValue(""));
      expect(posts[1].body).toBe(posts[0].body);
    });

    it("says so when it is busy twice, and keeps the text", async () => {
      const posts = tasksPosted(busy("1"));
      const { user } = await ready();
      await user.type(field(), "Buy milk");
      await sendUnderFakeTime(posts, 2);
      expect(
        await within(notifications()).findByText("Gray is busy; try again in a moment."),
      ).toBeVisible();
      expect(posts).toHaveLength(2);
      expect(field()).toHaveValue("Buy milk");
    });
  });
});

describe("one request at a time", () => {
  it("sends one request for two Enters in one moment, and for presses while it is sent", async () => {
    const answer = deferred();
    const posts = tasksPosted(async () => {
      await answer.promise;
      return Response.json(created());
    });
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    // Both before React renders again: only the guard, not the rendered state, can stop the second.
    act(() => {
      const press = () =>
        new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true });
      field().dispatchEvent(press());
      field().dispatchEvent(press());
    });
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(field()).toHaveAttribute("readonly");
    expect(field()).toHaveValue("Buy milk");

    await user.click(more());
    expect(add()).toHaveAttribute("aria-disabled", "true");
    expect(field().closest("form")).toHaveAttribute("aria-busy", "true");
    await user.click(add());
    enter(field());

    answer.resolve();
    await waitFor(() => expect(field()).toHaveValue(""));
    expect(posts).toHaveLength(1);
  });

  it("sends nothing for a held Enter's repeats", async () => {
    const posts = tasksPosted(gray(409, "CONFLICT", "No"));
    const { user } = await ready();
    await user.type(field(), "Buy milk{Enter}");
    await within(notifications()).findByText("No");
    // The text is still there: a held Enter must not send it again and again.
    enter(field(), { repeat: true });
    enter(field(), { repeat: true });
    await user.type(field(), "!{Enter}");
    await waitFor(() => expect(posts).toHaveLength(2));
    expect(bodyOf(posts[1]).title).toBe("Buy milk!");
  });

  it.each<[string, KeyboardEventInit]>([
    ["while composing", { isComposing: true }],
    // Safari's: after compositionend, isComposing false but keyCode 229.
    ["just after, as Safari sends it", { keyCode: 229 }],
  ])(
    "sends nothing for the Enter that ends an input method's composition (%s)",
    async (_, init) => {
      const posts = tasksPosted();
      const { user } = await ready();
      await user.type(field(), "かい");
      enter(field(), init);
      // Had that Enter sent "かい", the first request would hold it alone.
      await user.type(field(), "x{Enter}");
      await waitFor(() => expect(posts).toHaveLength(1));
      expect(bodyOf(posts[0]).title).toBe("かいx");
    },
  );
});

describe("pasting", () => {
  it("makes pasted lines one title, each run of white space one space", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.click(field());
    await user.paste("Buy milk\nand eggs\r\n\r\n\tnow\n");
    expect(field()).toHaveValue("Buy milk and eggs now ");
    expect(readDraft(DRAFT)).toBe("Buy milk and eggs now ");
    enter(field());
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0]).title).toBe("Buy milk and eggs now");
  });

  it("puts what is pasted where the caret is, and the caret after it", async () => {
    const { user } = await ready();
    await user.type(field(), "Buy eggs");
    (field() as HTMLInputElement).setSelectionRange(4, 4);
    await user.paste("milk\nand\n");
    expect(field()).toHaveValue("Buy milk and eggs");
    expect((field() as HTMLInputElement).selectionStart).toBe(13);
  });
});

describe("the draft", () => {
  it("is what was typed, written as it is typed", async () => {
    const { user } = await ready();
    await user.type(field(), "half");
    expect(readDraft(DRAFT)).toBe("half");
    expect(window.sessionStorage.getItem(DRAFT_PREFIX + DRAFT)).not.toBeNull();
    await user.clear(field());
    expect(window.sessionStorage.getItem(DRAFT_PREFIX + DRAFT)).toBeNull();
  });

  it("is in the field again after it was unmounted (a reload, a sign-in redirect)", async () => {
    const first = await ready();
    await first.user.type(field(), "half typed");
    first.unmount();
    setup();
    expect(field()).toHaveValue("half typed");
  });

  it("is the same in the phone's sheet", () => {
    writeDraft(DRAFT, "from the desktop");
    setup({ layout: "phone", variant: "sheet" });
    expect(field()).toHaveValue("from the desktop");
  });
});

describe("focus", () => {
  it("is put in the inline field by quickAddRef, which the n key calls", async () => {
    expect(quickAddRef.focus()).toBe(false);
    const { unmount } = await ready();
    expect(field()).not.toHaveFocus();
    act(() => {
      expect(quickAddRef.focus()).toBe(true);
    });
    expect(field()).toHaveFocus();
    unmount();
    expect(quickAddRef.focus()).toBe(false);
  });

  it("takes a whole line from quickAddRef.fill, in place of the text and the words kept, focused, the caret at its end, and sends nothing", async () => {
    expect(quickAddRef.fill("Call the dentist due tom 2pm")).toBe(false);
    const posts = tasksPosted();
    const { user } = await ready();
    await user.type(field(), "Call mum due tom");
    await user.click(await screen.findByRole("button", { name: "Keep “due tom” in the title" }));
    act(() => {
      expect(quickAddRef.fill("Call the dentist due tom 2pm")).toBe(true);
    });
    expect(field()).toHaveValue("Call the dentist due tom 2pm");
    expect(field()).toHaveFocus();
    expect((field() as HTMLInputElement).selectionStart).toBe(28);
    // Read afresh, nothing put back: "due tom 2pm" is a chip.
    expect(await screen.findByText("Due tomorrow at 14:00")).toBeInTheDocument();
    expect(readDraft(DRAFT)).toBe("Call the dentist due tom 2pm");
    expect(posts).toHaveLength(0);
  });

  it("takes no line from quickAddRef.fill while it is sending", async () => {
    const answer = deferred<Task>();
    tasksPosted(async () => Response.json(await answer.promise));
    const { user } = await ready();
    await user.type(field(), "Buy milk{Enter}");
    act(() => {
      expect(quickAddRef.fill("Something else")).toBe(false);
    });
    expect(field()).toHaveValue("Buy milk");
    answer.resolve(created());
    await waitFor(() => expect(field()).toHaveValue(""));
  });

  it("puts the caret at the end of a draft when the sheet opens with it", () => {
    writeDraft(DRAFT, "Renew the passport p1");
    setup({ layout: "phone", variant: "sheet", autoFocus: true });
    expect(field()).toHaveFocus();
    expect((field() as HTMLInputElement).selectionStart).toBe(21);
  });

  it("is not the sheet's to take from quickAddRef: the phone has no n key", () => {
    setup({ layout: "phone", variant: "sheet" });
    expect(quickAddRef.focus()).toBe(false);
    expect(field()).not.toHaveFocus();
  });

  it("starts in the field when asked to, as the phone's sheet does", () => {
    setup({ layout: "phone", variant: "sheet", autoFocus: true });
    expect(field()).toHaveFocus();
  });

  it("can be used from the keyboard alone, end to end", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.tab();
    expect(field()).toHaveFocus();
    await user.keyboard("Buy milk");
    await user.tab();
    expect(details()).toHaveFocus();
    await user.keyboard("Semi-skimmed");
    await user.tab();
    expect(more()).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(more()).toHaveAttribute("aria-expanded", "true");
    await user.tab();
    expect(screen.getByRole("button", { name: "Attach image to details" })).toHaveFocus();
    await user.tab();
    expect(dueDate()).toHaveFocus();
    await user.keyboard("2026-12-04");
    await user.tab();
    expect(dueTime()).toHaveFocus();
    await user.tab();
    expect(projectSelect()).toHaveFocus();
    await within(projectSelect()).findByRole("option", { name: "Errands" });
    await user.selectOptions(projectSelect(), "Errands");
    const box = await within(labelGroup()).findByRole("checkbox", { name: "urgent" });
    await user.tab();
    expect(box).toHaveFocus();
    await user.keyboard(" ");
    expect(box).toBeChecked();
    await user.tab();
    await user.tab();
    expect(within(labelGroup()).getByRole("button", { name: "New label…" })).toHaveFocus();
    await user.tab();
    expect(add()).toHaveFocus();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0])).toEqual({
      title: "Buy milk",
      description: "Semi-skimmed",
      project_id: errands.id,
      due_date: "2026-12-04",
      label_ids: [urgent.id],
    });
    await waitFor(() => expect(field()).toHaveFocus());
  });
});

// A new project or label from quick add's expander: "New project…", the
// Project select's last option, and "New label…" under the labels, each open a field for the name. A project
// made is chosen for the task, clearing the labels chosen for the one
// before, as a choice does; a label made is checked for it. Each create is
// sent once; neither field ever adds the task.
describe("a new project or label", () => {
  const garden = project({ name: "Garden" });
  const errand = label(errands.id, "errand");
  const projectField = () => screen.getByRole("textbox", { name: "Name of the new project" });
  const labelField = () => screen.getByRole("textbox", { name: "Name of the new label" });
  const newLabel = () => within(labelGroup()).getByRole("button", { name: "New label…" });
  const options = () =>
    within(projectSelect())
      .getAllByRole("option")
      .map((o) => o.textContent);

  /** The expander open, with the projects listed. */
  async function opened(options: Options = {}) {
    const s = await ready(options);
    await s.user.click(more());
    await within(projectSelect()).findByRole("option", { name: "New project…" });
    return s;
  }

  it("offers New project… last in the Project select", async () => {
    await opened();
    expect(options()).toEqual(["Personal", "Errands", "Work", "New project…"]);
  });

  it("opens the project's field on a choice of New project…, the project chosen still", async () => {
    const posts = answers("post", "/api/v1/projects", ok(garden));
    const { user } = await opened();
    await user.selectOptions(projectSelect(), "New project…");
    expect(projectField()).toHaveFocus();
    expect(projectSelect()).toHaveValue(PERSONAL_PROJECT_ID);
    expect(posts).toHaveLength(0);
  });

  it("makes the project, once, and chooses it for the task, clearing the labels chosen as a choice does", async () => {
    const posts = answers("post", "/api/v1/projects", ok(garden));
    const tasks = tasksPosted();
    const { user, labelRequests } = await opened();
    await user.type(field(), "Buy milk");
    await user.selectOptions(projectSelect(), "Errands");
    await user.click(await within(labelGroup()).findByRole("checkbox", { name: "urgent" }));

    await user.selectOptions(projectSelect(), "New project…");
    await user.type(projectField(), "  Garden {Enter}");
    await waitFor(() => expect(projectSelect()).toHaveValue(garden.id));
    expect(posts).toHaveLength(1);
    expect(posts[0].body).toBe(`{"name":"Garden"}`);
    expect(options()).toEqual(["Personal", "Errands", "Work", "Garden", "New project…"]);
    expect(within(labelGroup()).getByRole("status")).toHaveTextContent(
      "Cleared the labels of Errands: urgent.",
    );
    // A project just made has no labels: none is asked for.
    expect(within(labelGroup()).getByText("This project has no labels.")).toBeVisible();
    expect(labelRequests).not.toContain(garden.id);
    // The field closes, and focus goes back to the select.
    expect(screen.queryByRole("textbox", { name: "Name of the new project" })).toBeNull();
    expect(projectSelect()).toHaveFocus();
    // The name's Enter added no task; the title's does, to the new project.
    expect(tasks).toHaveLength(0);
    enter(field());
    await waitFor(() => expect(tasks).toHaveLength(1));
    expect(bodyOf(tasks[0])).toEqual({ title: "Buy milk", project_id: garden.id });
  });

  it("passes over New project… with the arrows, opens its field on Enter, and chooses nothing when left", async () => {
    const tasks = tasksPosted();
    const { user } = await opened();
    await user.type(field(), "Buy milk");
    // Leaving the field finishes the word typed last, a change of state.
    act(() => projectSelect().focus());
    arrowOnClosedSelect(projectSelect() as HTMLSelectElement, "ArrowUp"); // stays on Personal
    for (let i = 0; i < 3; i++)
      arrowOnClosedSelect(projectSelect() as HTMLSelectElement, "ArrowDown");
    await waitFor(() => expect(projectSelect()).toHaveDisplayValue("New project…"));
    expect(screen.queryByRole("textbox", { name: "Name of the new project" })).toBeNull();
    // Left showing it: nothing chosen, the project before kept.
    await user.tab();
    await waitFor(() => expect(projectSelect()).toHaveDisplayValue("Work"));
    expect(screen.queryByRole("textbox", { name: "Name of the new project" })).toBeNull();

    projectSelect().focus();
    arrowOnClosedSelect(projectSelect() as HTMLSelectElement, "ArrowDown");
    await waitFor(() => expect(projectSelect()).toHaveDisplayValue("New project…"));
    await user.keyboard("{Enter}");
    expect(projectField()).toHaveFocus();
    expect(tasks).toHaveLength(0);
  });

  it("closes on Escape and Cancel, focus back on the select, the field's text kept and the sheet open", async () => {
    const { user } = await opened({ layout: "phone", variant: "sheet" });
    await user.type(field(), "Buy milk");
    const heard: string[] = [];
    const listener = (e: KeyboardEvent) => heard.push(e.key);
    window.addEventListener("keydown", listener);
    try {
      await user.selectOptions(projectSelect(), "New project…");
      await user.type(projectField(), "Gar");
      await user.keyboard("{Escape}");
      expect(screen.queryByRole("textbox", { name: "Name of the new project" })).toBeNull();
      expect(projectSelect()).toHaveFocus();
      // The form's alone: neither the sheet nor a shortcut heard it.
      expect(heard).not.toContain("Escape");
    } finally {
      window.removeEventListener("keydown", listener);
    }
    expect(screen.getByRole("dialog", { name: "Add a task" })).toBeInTheDocument();
    expect(field()).toHaveValue("Buy milk");

    await user.selectOptions(projectSelect(), "New project…");
    // Nothing typed is kept: a name is not a draft.
    expect(projectField()).toHaveValue("");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(projectSelect()).toHaveFocus();
    expect(readDraft(DRAFT)).toBe("Buy milk");
  });

  it("says when a project's create was not confirmed, chooses nothing, and reads the projects again", async () => {
    const posts = answers("post", "/api/v1/projects", timeout);
    const { user, projects } = await opened();
    await user.selectOptions(projectSelect(), "New project…");
    await user.type(projectField(), "Garden{Enter}");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Gray didn't confirm the project was created; it may or may not have been. Check the list of projects before adding it again.",
    );
    expect(posts).toHaveLength(1);
    expect(projectSelect()).toHaveValue(PERSONAL_PROJECT_ID);
    await waitFor(() => expect(projects).toHaveLength(2));
  });

  it("makes a label in the chosen project, once, and checks it for the task", async () => {
    const posts = answers("post", `/api/v1/projects/${errands.id}/labels`, ok(errand));
    const tasks = tasksPosted();
    const { user } = await opened();
    await user.type(field(), "Buy milk");
    await user.selectOptions(projectSelect(), "Errands");
    await user.click(await within(labelGroup()).findByRole("button", { name: "New label…" }));
    expect(labelField()).toHaveFocus();
    await user.type(labelField(), "errand{Enter}");
    await waitFor(() =>
      expect(within(labelGroup()).getByRole("checkbox", { name: "errand" })).toBeChecked(),
    );
    expect(posts).toHaveLength(1);
    expect(posts[0].body).toBe(`{"name":"errand"}`);
    expect(newLabel()).toHaveFocus();
    expect(
      within(labelGroup()).getByText("Created “errand” and chose it for this task."),
    ).toBeVisible();
    expect(tasks).toHaveLength(0);
    enter(field());
    await waitFor(() => expect(tasks).toHaveLength(1));
    expect(bodyOf(tasks[0])).toEqual({
      title: "Buy milk",
      project_id: errands.id,
      label_ids: [errand.id],
    });
  });

  it("offers a label the project has already rather than making it", async () => {
    const posts = answers("post", `/api/v1/projects/${errands.id}/labels`, ok(errand));
    const { user } = await opened();
    await user.selectOptions(projectSelect(), "Errands");
    await user.click(await within(labelGroup()).findByRole("button", { name: "New label…" }));
    await user.type(labelField(), "urgent{Enter}");
    expect(await within(labelGroup()).findByRole("alert")).toHaveTextContent(
      "Errands already has a label named “urgent”.",
    );
    await user.click(within(labelGroup()).getByRole("button", { name: "Use “urgent”" }));
    expect(within(labelGroup()).getByRole("checkbox", { name: "urgent" })).toBeChecked();
    expect(posts).toHaveLength(0);
  });

  it("offers the label the project has in another case, by its own name, rather than making it", async () => {
    const posts = answers("post", `/api/v1/projects/${errands.id}/labels`, ok(errand));
    const { user } = await opened();
    await user.selectOptions(projectSelect(), "Errands");
    await user.click(await within(labelGroup()).findByRole("button", { name: "New label…" }));
    await user.type(labelField(), "Urgent{Enter}");
    expect(await within(labelGroup()).findByRole("alert")).toHaveTextContent(
      "Errands already has a label named “urgent”.",
    );
    await user.click(within(labelGroup()).getByRole("button", { name: "Use “urgent”" }));
    expect(within(labelGroup()).getByRole("checkbox", { name: "urgent" })).toBeChecked();
    expect(posts).toHaveLength(0);
  });

  it("says when a label's create was not confirmed, checks nothing, and reads the labels again", async () => {
    const posts = answers("post", `/api/v1/projects/${errands.id}/labels`, timeout);
    const { user, labelRequests } = await opened();
    await user.selectOptions(projectSelect(), "Errands");
    await user.click(await within(labelGroup()).findByRole("button", { name: "New label…" }));
    await user.type(labelField(), "errand{Enter}");
    expect(await within(labelGroup()).findByRole("alert")).toHaveTextContent(
      "Gray didn't confirm the label was created; it may or may not have been.",
    );
    expect(posts).toHaveLength(1);
    expect(labelRequests.filter((id) => id === errands.id)).toHaveLength(2);
    expect(
      within(labelGroup())
        .getAllByRole("checkbox")
        .filter((b) => (b as HTMLInputElement).checked),
    ).toEqual([]);
  });

  it("makes no label for a task with 50 chosen: it could not be added", async () => {
    const posts = answers("post", `/api/v1/projects/${errands.id}/labels`, ok(errand));
    const many = Array.from({ length: 50 }, (_, i) => label(errands.id, `l${i}`));
    const { user } = await opened({ labels: { ...labelsOf, [errands.id]: many } });
    await user.selectOptions(projectSelect(), "Errands");
    await within(labelGroup()).findByRole("checkbox", { name: "l0" });
    for (const box of within(labelGroup()).getAllByRole("checkbox")) await user.click(box);
    await user.click(newLabel());
    await user.type(labelField(), "errand{Enter}");
    expect(await within(labelGroup()).findByRole("alert")).toHaveTextContent(LABELS_MAX);
    expect(posts).toHaveLength(0);
  });

  it("keeps one form open at a time", async () => {
    const { user } = await opened();
    await user.click(newLabel());
    expect(labelField()).toHaveFocus();
    await user.selectOptions(projectSelect(), "New project…");
    expect(projectField()).toHaveFocus();
    expect(screen.queryByRole("textbox", { name: "Name of the new label" })).toBeNull();
    await user.click(newLabel());
    expect(screen.queryByRole("textbox", { name: "Name of the new project" })).toBeNull();
    expect(screen.getAllByRole("button", { name: "Cancel" })).toHaveLength(1);
  });

  it("gives a phone 44 px targets", async () => {
    const { user } = await opened({ layout: "phone", variant: "sheet" });
    expect(newLabel()).toHaveClass("min-h-11");
    await user.selectOptions(projectSelect(), "New project…");
    for (const el of [
      projectField(),
      screen.getByRole("button", { name: "Add project" }),
      screen.getByRole("button", { name: "Cancel" }),
    ]) {
      expect(el).toHaveClass("min-h-11");
    }
  });
});

// The browser suite (api/internal/webtest) finds these by role and name
// (docs/web-accessible-names.md): a change here breaks it.
describe("the names the end-to-end suite finds", () => {
  it("names the field “Add a task”, and the expander's dates “Due date” and “Due time”", async () => {
    const { user } = setup();
    expect(screen.getByRole("textbox", { name: "Add a task" })).toBe(field());
    await user.click(screen.getByRole("button", { name: "More" }));
    expect(screen.getByRole("textbox", { name: "Add a task" })).toBeVisible();
    expect(screen.getByLabelText("Due date")).toHaveAttribute("type", "date");
    expect(screen.getByLabelText("Due time")).toHaveAttribute("type", "time");
    expect(screen.getByRole("button", { name: "Add" })).toHaveAttribute("type", "submit");
  });

  it("gives the phone's sheet its own “Add a task” field and an “Add” button that submits", async () => {
    const posts = tasksPosted();
    const { user } = await ready({ layout: "phone", variant: "sheet" });
    await user.type(screen.getByRole("textbox", { name: "Add a task" }), "Buy milk");
    const button = screen.getByRole("button", { name: "Add" });
    expect(button).toHaveAttribute("type", "submit");
    await user.click(button);
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0]).title).toBe("Buy milk");
  });

  it("keeps the “Add” name while sending: its state is aria-disabled, not new words", async () => {
    const answer = deferred();
    tasksPosted(async () => {
      await answer.promise;
      return Response.json(created());
    });
    const { user } = await ready({ layout: "phone", variant: "sheet" });
    await user.type(field(), "Buy milk{Enter}");
    await waitFor(() => expect(add()).toHaveAttribute("aria-disabled", "true"));
    expect(screen.getByRole("button", { name: "Add" })).toBe(add());
    answer.resolve();
    await waitFor(() => expect(add()).not.toHaveAttribute("aria-disabled"));
  });

  it("leaves the inline field on Escape", async () => {
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.keyboard("{Escape}");
    expect(field()).not.toHaveFocus();
    expect(field()).toHaveValue("Buy milk");
    expect(document.activeElement).toBe(document.body);
  });

  it("leaves Escape to the phone's sheet, whose dialog closes on it, so focus stays inside", async () => {
    const { user } = setup({ layout: "phone", variant: "sheet", autoFocus: true });
    const seen: boolean[] = [];
    const listener = (e: KeyboardEvent) => seen.push(e.defaultPrevented);
    window.addEventListener("keydown", listener);
    try {
      await user.keyboard("{Escape}");
    } finally {
      window.removeEventListener("keydown", listener);
    }
    expect(seen).toEqual([false]);
    expect(field()).toHaveFocus();
  });
});

// The details: the new task's description, under the title.
describe("the details", () => {
  const noDetails = () => screen.queryByRole("textbox", { name: "Details" });

  it("show under the title once it holds a word, named “Details”, and stay while they hold anything", async () => {
    const { user } = await ready();
    expect(noDetails()).toBeNull();
    await user.type(field(), "   ");
    expect(noDetails()).toBeNull();
    await user.type(field(), "Buy milk");
    expect(details()).toHaveAttribute("placeholder", "Add details…");
    expect(details().tagName).toBe("TEXTAREA");
    expect(details()).toHaveAttribute("rows", "1");
    await user.type(details(), "Semi-skimmed");
    await user.clear(field());
    expect(details()).toHaveValue("Semi-skimmed");
    await user.clear(details());
    expect(noDetails()).toBeNull();
  });

  it("are next after the title in Tab's order, both ways, and More after them", async () => {
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.tab();
    expect(details()).toHaveFocus();
    await user.tab({ shift: true });
    expect(field()).toHaveFocus();
    await user.tab();
    await user.tab();
    expect(more()).toHaveFocus();
    // The title's row, then the details, in the document's order too.
    expect(
      field().compareDocumentPosition(details()) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      details().compareDocumentPosition(more()) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("come before the chips, in the inline field and in the phone's sheet", async () => {
    for (const layout of ["desktop", "phone"] as const) {
      const { user, unmount } = await ready({ layout });
      await user.type(field(), "Buy milk p2");
      const chips = await screen.findByRole("list", { name: "Read from the title" });
      expect(
        details().compareDocumentPosition(chips) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      unmount();
      window.sessionStorage.clear();
    }
  });

  it("add the task on Enter, as the title's description, and make a new line on Shift+Enter", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.type(details(), "Semi-skimmed{Shift>}{Enter}{/Shift}two pints");
    expect(details()).toHaveValue("Semi-skimmed\ntwo pints");
    expect(posts).toHaveLength(0);
    await user.keyboard("{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0])).toEqual({
      title: "Buy milk",
      project_id: PERSONAL_PROJECT_ID,
      description: "Semi-skimmed\ntwo pints",
    });
  });

  it("send what they hold as it is, pasted line breaks kept, and nothing when they hold only white space", async () => {
    const posts = tasksPosted(ok(created()), ok(created()));
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.click(details());
    await user.paste("  Line one\n\n\tline two  ");
    expect(details()).toHaveValue("  Line one\n\n\tline two  ");
    // Typed entry reads nothing in them: no chip for "p1".
    await user.type(details(), " p1");
    expect(screen.queryByRole("list", { name: "Read from the title" })).toBeNull();
    enter(details());
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0]).description).toBe("  Line one\n\n\tline two   p1");

    await waitFor(() => expect(field()).toHaveValue(""));
    await user.type(field(), "Buy eggs");
    await user.click(details());
    await user.paste(" \n\u00a0\t");
    enter(details());
    await waitFor(() => expect(posts).toHaveLength(2));
    expect(bodyOf(posts[1])).not.toHaveProperty("description");
  });

  it("send nothing for a held Enter's repeats or the Enter that ends an input method's composition", async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.type(details(), "かい");
    enter(details(), { repeat: true });
    enter(details(), { isComposing: true });
    enter(details(), { keyCode: 229 });
    await user.type(details(), "x{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0]).description).toBe("かいx");
  });

  it("make a new line on a phone's return key, where Add adds", async () => {
    const posts = tasksPosted();
    const { user } = await ready({ layout: "phone", variant: "sheet" });
    await user.type(field(), "Buy milk");
    await user.type(details(), "One{Enter}two");
    expect(details()).toHaveValue("One\ntwo");
    expect(posts).toHaveLength(0);
    await user.click(add());
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0]).description).toBe("One\ntwo");
  });

  it(`say a description is at most 20,000 characters, under them, and send nothing; 20,000 code points are sent`, async () => {
    const posts = tasksPosted();
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.click(details());
    await user.paste("😀".repeat(20_000));
    expect(screen.queryByRole("alert")).toBeNull();
    await user.paste("a");
    const alert = screen.getByRole("alert");
    expect(alert).toHaveTextContent(LONG_DESCRIPTION);
    expect(details()).toHaveAttribute("aria-invalid", "true");
    expect(describedBy(details())).toBe(LONG_DESCRIPTION);
    enter(details());
    enter(field());
    await user.keyboard("{Backspace}");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(details()).not.toHaveAttribute("aria-invalid");
    expect(posts).toHaveLength(0);
    enter(details());
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(Array.from(bodyOf(posts[0]).description as string)).toHaveLength(20_000);
  });

  it("are read-only while the task is sent, then cleared with the title, focus back in the title", async () => {
    const answer = deferred();
    tasksPosted(async () => {
      await answer.promise;
      return Response.json(created());
    });
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.type(details(), "Semi-skimmed{Enter}");
    await waitFor(() => expect(details()).toHaveAttribute("readonly"));
    expect(field()).toHaveAttribute("readonly");
    expect(details()).toHaveFocus();
    answer.resolve();
    await waitFor(() => expect(field()).toHaveValue(""));
    expect(noDetails()).toBeNull();
    expect(field()).toHaveFocus();
    expect(window.sessionStorage.getItem(DRAFT_PREFIX + DRAFT)).toBeNull();
  });

  it("are kept with the title when the create fails or its outcome is unknown", async () => {
    tasksPosted(gray(409, "CONFLICT", "No"), timeout);
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.type(details(), "Semi-skimmed{Enter}");
    await within(notifications()).findByText("No");
    expect(details()).toHaveValue("Semi-skimmed");
    expect(details()).not.toHaveAttribute("readonly");
    enter(details());
    await screen.findByText(OUTCOME_UNKNOWN);
    expect(field()).toHaveValue("Buy milk");
    expect(details()).toHaveValue("Semi-skimmed");
    expect(readDraftEntry(DRAFT)).toMatchObject({ text: "Buy milk", details: "Semi-skimmed" });
  });

  it("show the server's message about the description under them", async () => {
    tasksPosted(
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { description: ["description must not contain the NUL character"] },
      }),
    );
    const { user } = await ready();
    await user.type(field(), "Buy milk");
    await user.type(details(), "x{Enter}");
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("description must not contain the NUL character");
    expect(details().getAttribute("aria-describedby")).toBe(alert.id);
    expect(details()).toHaveAttribute("aria-invalid", "true");
    expect(more()).toHaveAttribute("aria-expanded", "false");
    await user.type(details(), "y");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("are the draft's, in the title's own entry, and back with it after a reload; the phone's sheet reads them too", async () => {
    const first = await ready();
    await first.user.type(field(), "Buy milk p2");
    await first.user.click(await screen.findByRole("button", { name: "Keep “p2” in the title" }));
    await first.user.type(details(), "Semi-skimmed");
    expect(readDraftEntry(DRAFT)).toEqual({
      text: "Buy milk p2",
      kept: ["p2"],
      details: "Semi-skimmed",
    });
    expect(Object.keys(window.sessionStorage).filter((k) => k.startsWith(DRAFT_PREFIX))).toEqual([
      DRAFT_PREFIX + DRAFT,
    ]);
    // Typed in the title after, they are written again with it.
    await first.user.type(field(), "!");
    expect(readDraftEntry(DRAFT).details).toBe("Semi-skimmed");
    first.unmount();
    const second = setup();
    expect(field()).toHaveValue("Buy milk p2!");
    expect(details()).toHaveValue("Semi-skimmed");
    second.unmount();
    setup({ layout: "phone", variant: "sheet" });
    expect(details()).toHaveValue("Semi-skimmed");
  });

  it("stay when quickAddRef.fill puts a line in the title", async () => {
    const { user } = await ready();
    await user.type(field(), "Call mum");
    await user.type(details(), "About Sunday");
    act(() => {
      expect(quickAddRef.fill("Call the dentist")).toBe(true);
    });
    expect(field()).toHaveValue("Call the dentist");
    expect(details()).toHaveValue("About Sunday");
    expect(readDraftEntry(DRAFT)).toMatchObject({
      text: "Call the dentist",
      details: "About Sunday",
    });
  });

  it("are left on Escape in the inline field, and leave Escape to the phone's sheet", async () => {
    const { user, unmount } = await ready();
    await user.type(field(), "Buy milk");
    await user.click(details());
    await user.keyboard("{Escape}");
    expect(document.activeElement).toBe(document.body);
    unmount();

    setup({ layout: "phone", variant: "sheet" });
    await user.click(field());
    await user.keyboard("Buy milk");
    await user.click(details());
    const seen: boolean[] = [];
    const listener = (e: KeyboardEvent) => seen.push(e.defaultPrevented);
    window.addEventListener("keydown", listener);
    try {
      await user.keyboard("{Escape}");
    } finally {
      window.removeEventListener("keydown", listener);
    }
    expect(seen).toEqual([false]);
    expect(details()).toHaveFocus();
  });

  it("are framed with the title inline, and their own box in the phone's sheet, a 44 px target", async () => {
    const { user, unmount } = await ready();
    await user.type(field(), "Buy milk");
    expect(details()).toHaveAttribute("data-framed-field");
    expect(details()).toHaveClass(
      ...framedField.split(" "),
      "[field-sizing:content]",
      "resize-none",
    );
    expect(details().closest("form")).toHaveClass(...fieldFrame.split(" "));
    unmount();

    setup({ layout: "phone", variant: "sheet" });
    await user.type(field(), "Buy milk");
    expect(details()).not.toHaveAttribute("data-framed-field");
    expect(details()).toHaveClass("rounded-md", "border", "border-control", "min-h-11");
    expect(outlines(details())).toEqual(outlines(control));
  });

  it("pass axe, shown and refused, in either layout", async () => {
    for (const layout of ["desktop", "phone"] as const) {
      const { user, unmount } = await ready({ layout });
      await user.type(field(), "Buy milk");
      await user.type(details(), "Semi-skimmed");
      expect((await runAxe(document.body)).violations).toEqual([]);
      await user.click(details());
      await user.paste("a".repeat(20_000));
      await screen.findByText(LONG_DESCRIPTION);
      expect((await runAxe(document.body)).violations).toEqual([]);
      unmount();
      window.sessionStorage.clear();
    }
  });
});

/** The classes of el (an element, or a class list) that touch its outline: its own ring, if any. */
const outlines = (el: HTMLElement | string) =>
  (typeof el === "string" ? el : el.className).split(/\s+/).filter((c) => c.includes("outline"));

describe("layout", () => {
  it("shows the n key on desktop, and names it as the field's shortcut", () => {
    setup();
    expect(screen.getByText("n", { selector: "kbd" })).toBeVisible();
    expect(field()).toHaveAttribute("aria-keyshortcuts", "n");
  });

  it("has no key hint on a phone, a visible Add, and 44 px targets", async () => {
    const { user } = setup({ layout: "phone", variant: "sheet" });
    expect(screen.queryByText("n", { selector: "kbd" })).toBeNull();
    expect(field()).not.toHaveAttribute("aria-keyshortcuts");
    expect(add()).toBeVisible();
    await user.click(more());
    await within(labelGroup()).findByText("This project has no labels.");
    await user.selectOptions(
      projectSelect(),
      await within(projectSelect()).findByRole("option", { name: "Errands" }),
    );
    await within(labelGroup()).findByRole("checkbox", { name: "urgent" });
    for (const el of [field(), more(), add(), dueDate(), dueTime(), projectSelect()]) {
      expect(el).toHaveClass("min-h-11");
    }
    for (const box of within(labelGroup()).getAllByRole("checkbox")) {
      expect(box.closest("label")).toHaveClass("min-h-11");
    }
  });

  it("shows Add on desktop after More on the title's line, and at the end of More's fields once open", async () => {
    const { user } = setup();
    expect(add()).toBeVisible();
    expect(add()).toHaveClass("bg-inverse", "text-on-inverse", "rounded-full");
    expect(more().compareDocumentPosition(add()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(more().parentElement).toBe(add().parentElement);
    await user.click(more());
    expect(add()).toBeVisible();
    expect(screen.getAllByRole("button", { name: "Add" })).toHaveLength(1);
    // Last in More's fields, after the project's select.
    expect(
      projectSelect().compareDocumentPosition(add()) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("puts the due date and time in one row, “Due”, each still named by its own label", async () => {
    const { user } = setup();
    await user.click(more());
    const due = screen.getByRole("group", { name: "Due" });
    expect(within(due).getByLabelText("Due date")).toBe(dueDate());
    expect(within(due).getByLabelText("Due time")).toBe(dueTime());
  });

  it("draws the project's select as the app's control, not the platform's, the same select still", async () => {
    const { user } = setup();
    await user.click(more());
    expect(projectSelect().tagName).toBe("SELECT");
    expect(projectSelect()).toHaveClass("appearance-none", "min-h-8", "border-control");
  });

  it("hints at Enter beside Add on desktop, a hint outside its name", async () => {
    const { user } = setup();
    await user.click(more());
    expect(add()).toHaveAccessibleName("Add");
    expect(add().querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  });

  it("gives a phone's Add no key hint", () => {
    setup({ layout: "phone", variant: "sheet" });
    expect(add()).toHaveAccessibleName("Add");
    expect(add().querySelector("svg")).toBeNull();
  });

  it("draws the inline field's focus on its frame, which leaves More its own ring (ui/field-frame.ts)", async () => {
    const { user } = setup();
    const frame = field().closest("form")!;
    expect(frame).toHaveClass(...fieldFrame.split(" "), "rounded-2xl");
    expect(field()).toHaveAttribute("data-framed-field");
    expect(field()).toHaveClass(...framedField.split(" "));
    expect(more()).not.toHaveAttribute("data-framed-field");
    expect(more().className).not.toMatch(/outline/);
    // The expander's controls, in the frame too, are each their own box,
    // ringed: the frame answers its one field only.
    await user.click(more());
    await within(projectSelect()).findByRole("option", { name: "Errands" });
    const framed = frame.querySelectorAll("[data-framed-field]");
    expect(framed).toHaveLength(1);
    expect(framed[0]).toBe(field());
    // The global ring: a field's laid over its border, as every field that
    // is its own box has it (ui/control.ts), and Add's as it is.
    for (const el of [dueDate(), dueTime(), projectSelect()]) {
      expect(outlines(el)).toEqual(outlines(control));
    }
    expect(outlines(add())).toEqual([]);
  });

  it("gives the phone's sheet field its own box and ring: no frame", () => {
    setup({ layout: "phone", variant: "sheet" });
    expect(field()).not.toHaveAttribute("data-framed-field");
    expect(field()).toHaveClass("rounded-md", "border", "border-control");
    expect(outlines(field())).toEqual(outlines(control));
    expect(field().closest("form")!.className).not.toMatch(/has-\[/);
  });
});

for (const theme of ["light", "dark"] as const) {
  for (const layout of ["desktop", "phone"] as const) {
    it(`has no violations axe can find in any state (${theme}, ${layout})`, async () => {
      setMedia({ dark: theme === "dark" });
      const check = async (state: string) => {
        const { violations } = await runAxe(document.body, {
          rules: { "color-contrast": { enabled: false } },
        });
        expect(violations, state).toEqual([]);
      };
      tasksPosted(
        gray(400, "VALIDATION_ERROR", "Invalid request", { fields: { title: ["title is bad"] } }),
        timeout,
        ok(created()),
      );
      const { user } = await ready({ layout });
      expect(document.documentElement).toHaveAttribute("data-theme", theme);
      await check("empty");

      await user.type(field(), "Buy milk");
      await user.click(more());
      await within(projectSelect()).findByRole("option", { name: "Errands" });
      await user.selectOptions(projectSelect(), "Errands");
      await user.click(await within(labelGroup()).findByRole("checkbox", { name: "urgent" }));
      await user.selectOptions(projectSelect(), "Work");
      await within(labelGroup()).findByRole("checkbox", { name: "deep" });
      await check("open, with labels cleared");

      // A new project's field, and a name refused beside it.
      await user.selectOptions(projectSelect(), "New project…");
      await check("a new project's field");
      await user.click(screen.getByRole("button", { name: "Add project" }));
      await screen.findByText("Give the project a name.");
      await check("a new project's name refused");
      await user.click(screen.getByRole("button", { name: "Cancel" }));
      // A new label's field, a name the project has, offered, and chosen.
      await user.click(within(labelGroup()).getByRole("button", { name: "New label…" }));
      await user.type(
        screen.getByRole("textbox", { name: "Name of the new label" }),
        "deep{Enter}",
      );
      await within(labelGroup()).findByRole("button", { name: "Use “deep”" });
      await check("a new label's name the project has");
      await user.click(within(labelGroup()).getByRole("button", { name: "Use “deep”" }));
      await within(labelGroup()).findByText("Chose “deep” for this task.");
      await check("a label offered, chosen");

      fireEvent.change(dueTime(), { target: { value: "09:30" } });
      enter(field());
      await screen.findByText(TIME_NEEDS_DATE);
      await check("a field's error");
      fireEvent.change(dueTime(), { target: { value: "" } });

      await user.click(more());
      expect(more()).toHaveAttribute("aria-expanded", "false");
      await check("closed, with choices");

      enter(field());
      await screen.findByText("title is bad");
      await check("the server's message");

      enter(field());
      await screen.findByText(OUTCOME_UNKNOWN);
      await check("outcome unknown");

      enter(field());
      await within(notifications()).findByText("Added “Buy milk”");
      await check("added");
    });
  }
}
