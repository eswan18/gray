import type { QueryClient } from "@tanstack/react-query";
import { screen } from "@testing-library/react";
import { HttpResponse } from "msw";
import { useEffect } from "react";

import { isApiError } from "@/api/errors";
import { keys } from "@/api/keys";
import type { Task, TaskPatch } from "@/api/types.gen";
import { applyPatch, useShownTask, useTaskEdit } from "@/features/task/use-task-edit";
import { task } from "@/test/fixtures";
import { answers, gray, ok, started, timeout } from "@/test/http";
import { renderWithProviders } from "@/test/render";
import {
  held,
  type Held,
  HomeProbe,
  settle,
  settled,
  settleSteps,
  fakeClockForScreens,
} from "@/test/task-panel";

// One field's edit (web design 6): on screen before the server answers,
// sent as a PATCH of that field alone, put back exactly if refused, and
// followed by a refetch of the task and the lists through the gate. Edits
// of one task are sent one at a time, in the order made, and each shows
// on top of the server's task until it is answered, so neither a second
// edit nor a read answered meanwhile takes back the first.

fakeClockForScreens();

const T0 = task({
  title: "Pay rent",
  priority: 4,
  description: "Monthly",
  due_date: "2026-12-10",
  display_due_date: "2026-12-10",
  updated_at: "2026-12-01T12:00:00Z",
});
const other = task({ title: "Water plants" });

type Save = (patch: TaskPatch) => Promise<Task>;

function Editing({ shown, onSave }: { shown: Task; onSave(save: Save): void }) {
  const edit = useTaskEdit(shown);
  useEffect(() => {
    onSave(edit.mutateAsync);
  });
  return <pre data-testid="shown">{JSON.stringify(shown)}</pre>;
}

function Probe({ id, onSave }: { id: string; onSave(save: Save): void }) {
  const { shown } = useShownTask(id);
  return shown ? <Editing shown={shown} onSave={onSave} /> : <p>loading</p>;
}

/** The task as the screen shows it. */
const shown = (): Task => JSON.parse(screen.getByTestId("shown").textContent ?? "") as Task;

/** The server's copy of the task: what GET answers. */
let server: Task;

async function setUp(options: { home?: boolean } = {}) {
  server = T0;
  const reads = answers("get", "/api/v1/tasks/:id", () => HttpResponse.json(server));
  const homes = answers("get", "/api/internal/home", ok({}));
  let save!: Save;
  const view = renderWithProviders(
    <>
      {options.home && <HomeProbe />}
      <Probe id={T0.id} onSave={(s) => (save = s)} />
    </>,
  );
  await settle(() => screen.queryByTestId("shown") !== null);
  if (options.home) await settle(() => homes.length === 1);
  return {
    ...view,
    reads,
    homes,
    save: (patch: TaskPatch) => started(save(patch)),
  };
}

/** Answers a held PATCH with t, which the server now holds. */
function answerWith(patch: Held, t: Task) {
  server = t;
  patch.answer(ok(t));
}

/** The task as the server answers a PATCH: the stored fields with the patch, and a later updated_at. */
function saved(base: Task, patch: TaskPatch, at = "2026-12-03T09:00:00Z"): Task {
  return { ...applyPatch(base, patch), updated_at: at };
}

describe("applyPatch", () => {
  it("applies each member present, a null clearing it, and leaves every absent member as it was", () => {
    const t = task({
      title: "Pay rent",
      due_date: "2026-12-10",
      display_due_date: "2026-12-10",
      due_time: "09:30",
      ready_date: "2026-12-08",
      description: "x",
    });
    expect(applyPatch(t, {})).toEqual(t);
    expect(applyPatch(t, { due_date: null, due_time: null })).toEqual({
      ...t,
      due_date: null,
      display_due_date: null,
      due_time: null,
    });
    expect(
      applyPatch(t, { title: "New", priority: 2, description: null, ready_date: null }),
    ).toEqual({ ...t, title: "New", priority: 2, description: null, ready_date: null });
    expect(
      applyPatch(t, {
        ready_lead_days: 3,
        rrule: "FREQ=DAILY",
        repeat_mode: "schedule",
        overdue_mode: "bump_today",
      }),
    ).toEqual({
      ...t,
      ready_lead_days: 3,
      rrule: "FREQ=DAILY",
      repeat_mode: "schedule",
      overdue_mode: "bump_today",
    });
  });

  it("moves the date shown with the due date, and leaves the flags the server computes alone", () => {
    const bumped = task({
      due_date: "2026-11-30",
      display_due_date: "2026-12-03",
      is_overdue: true,
      is_ready: true,
    });
    expect(applyPatch(bumped, { due_date: "2026-12-20" })).toEqual({
      ...bumped,
      due_date: "2026-12-20",
      display_due_date: "2026-12-20",
    });
    expect(applyPatch(bumped, { title: "x" }).display_due_date).toBe("2026-12-03");
  });

  it("ignores a member a patch may not carry, and does not change the task it is given", () => {
    const t = task();
    const copy = structuredClone(t);
    const patch = { title: "x", id: "another", completed_at: "2026-12-01T00:00:00Z" } as TaskPatch;
    expect(applyPatch(t, patch)).toEqual({ ...t, title: "x" });
    expect(t).toEqual(copy);
  });
});

describe("an edit", () => {
  it("is on screen before the server answers, sends only its field, and then shows the server's task", async () => {
    const patches = held("patch", "/api/v1/tasks/:id");
    const { save, queryClient } = await setUp();

    const p = save({ title: "Pay the rent" });
    await settle(() => patches.length === 1);
    expect(shown().title).toBe("Pay the rent");
    expect(patches[0].seen.url.pathname).toBe(`/api/v1/tasks/${T0.id}`);
    expect(patches[0].seen.body).toBe('{"title":"Pay the rent"}');
    // The server's own copy is kept apart from what is shown.
    expect(queryClient.getQueryData(keys.task(T0.id))).toEqual(T0);

    const answer = { ...saved(T0, { title: "Pay the rent" }), is_ready: false };
    server = answer;
    patches[0].answer(ok(answer));
    expect(await settled(p)).toEqual({ ok: true, value: answer });
    expect(shown()).toEqual(answer);
    expect(queryClient.getQueryData(keys.task(T0.id))).toEqual(answer);
  });

  it("is put back exactly when refused, and its promise gives the field's message", async () => {
    const refused = answers(
      "patch",
      "/api/v1/tasks/:id",
      gray(400, "VALIDATION_ERROR", "The task is not valid", {
        fields: { title: ["title must be at most 500 characters"] },
      }),
    );
    const { save } = await setUp();

    const r = await settled(save({ title: "too long, as the server sees it" }));
    expect(refused).toHaveLength(1);
    expect(r.ok).toBe(false);
    const err = r.ok ? null : r.error;
    expect(isApiError(err) && err.kind).toBe("validation");
    expect(isApiError(err) && err.fields).toEqual({
      title: ["title must be at most 500 characters"],
    });
    expect(shown()).toEqual(T0);
  });

  it("is put back when no answer says whether it was made, and the task is read again", async () => {
    // A PATCH is repeatable, so it is sent twice; both time out.
    const patches = answers("patch", "/api/v1/tasks/:id", timeout);
    const { save, reads } = await setUp();

    const r = await settled(save({ priority: 1 }));
    expect(patches).toHaveLength(2);
    expect(!r.ok && isApiError(r.error) && r.error.kind).toBe("outcome-unknown");
    expect(shown()).toEqual(T0);
    await settle(() => reads.length === 2);
  });

  it("is followed by a read of the task and of every list", async () => {
    answers("patch", "/api/v1/tasks/:id", () => HttpResponse.json(saved(T0, { priority: 2 })));
    const { save, reads, homes } = await setUp({ home: true });

    server = saved(T0, { priority: 2 });
    await settled(save({ priority: 2 }));
    await settle(() => reads.length === 2 && homes.length === 2);
    expect(shown()).toEqual(server);
  });

  it("is followed by the reads after a refusal too, so the screen shows the server's task", async () => {
    answers("patch", "/api/v1/tasks/:id", gray(409, "CONFLICT", "Changed meanwhile"));
    const { save, reads, homes } = await setUp({ home: true });
    await settled(save({ priority: 2 }));
    await settle(() => reads.length === 2 && homes.length === 2);
  });

  it("waits for the refetch gate: neither the task nor the lists are read until it is released", async () => {
    answers("patch", "/api/v1/tasks/:id", () => HttpResponse.json(saved(T0, { priority: 2 })));
    const { save, reads, homes, gate } = await setUp({ home: true });

    const release = gate.hold();
    await settled(save({ priority: 2 }));
    // Long enough for a read to have arrived, had one been sent.
    await settleSteps();
    expect(reads).toHaveLength(1);
    expect(homes).toHaveLength(1);

    release();
    await settle(() => reads.length === 2 && homes.length === 2);
  });
});

describe("two edits", () => {
  it("of different fields both show, and the second is sent only once the first is answered", async () => {
    const patches = held("patch", "/api/v1/tasks/:id");
    const { save, reads } = await setUp();

    const first = save({ title: "Pay the rent" });
    await settle(() => patches.length === 1);
    const second = save({ priority: 1 });
    await settle(() => shown().priority === 1);
    expect(shown().title).toBe("Pay the rent");
    expect(patches).toHaveLength(1);

    // The first answer knows nothing of the second edit, which still shows.
    const afterFirst = saved(T0, { title: "Pay the rent" }, "2026-12-03T09:00:00Z");
    answerWith(patches[0], afterFirst);
    await settled(first);
    expect(shown()).toEqual({ ...afterFirst, priority: 1 });

    await settle(() => patches.length === 2);
    expect(patches[1].seen.body).toBe('{"priority":1}');
    // No read while an edit of the task is still to be answered.
    expect(reads).toHaveLength(1);

    const afterSecond = saved(afterFirst, { priority: 1 }, "2026-12-03T09:00:01Z");
    answerWith(patches[1], afterSecond);
    await settled(second);
    expect(shown()).toEqual(afterSecond);
    await settle(() => reads.length === 2);
  });

  it("of one field are sent in the order made, and the later one is what shows", async () => {
    const patches = held("patch", "/api/v1/tasks/:id");
    const { save } = await setUp();

    const first = save({ title: "A" });
    const second = save({ title: "B" });
    await settle(() => patches.length === 1);
    expect(shown().title).toBe("B");
    expect(patches[0].seen.body).toBe('{"title":"A"}');

    answerWith(patches[0], saved(T0, { title: "A" }));
    await settled(first);
    expect(shown().title).toBe("B");

    await settle(() => patches.length === 2);
    expect(patches[1].seen.body).toBe('{"title":"B"}');
    answerWith(patches[1], saved(T0, { title: "B" }));
    await settled(second);
    expect(shown().title).toBe("B");
  });

  it("when the first is refused, take back only the first, and the second is still sent", async () => {
    const patches = held("patch", "/api/v1/tasks/:id");
    const { save } = await setUp();

    const first = save({ title: "Refused" });
    const second = save({ priority: 3 });
    await settle(() => patches.length === 1);
    patches[0].answer(gray(400, "VALIDATION_ERROR", "Not valid", { fields: { title: ["no"] } }));
    expect((await settled(first)).ok).toBe(false);
    expect(shown()).toEqual({ ...T0, priority: 3 });

    await settle(() => patches.length === 2);
    expect(patches[1].seen.body).toBe('{"priority":3}');
    answerWith(patches[1], saved(T0, { priority: 3 }));
    await settled(second);
    expect(shown()).toEqual(saved(T0, { priority: 3 }));
  });
});

describe("a read of the task", () => {
  it("answered while an edit waits shows the server's news with the edit still on top", async () => {
    const patches = held("patch", "/api/v1/tasks/:id");
    const { save, queryClient } = await setUp();

    const p = save({ title: "Pay the rent" });
    await settle(() => patches.length === 1);
    // Changed elsewhere, and read again (the app regained focus).
    server = { ...T0, description: "Changed in the CLI", updated_at: "2026-12-03T08:00:00Z" };
    void queryClient.refetchQueries({ queryKey: keys.task(T0.id) });
    await settle(() => shown().description === "Changed in the CLI");
    expect(shown().title).toBe("Pay the rent");

    answerWith(patches[0], saved(server, { title: "Pay the rent" }));
    await settled(p);
    expect(shown().title).toBe("Pay the rent");
    expect(shown().description).toBe("Changed in the CLI");
  });

  it("sent before an edit and answered after it does not take the edit back", async () => {
    const reads = held("get", "/api/v1/tasks/:id");
    const patches = held("patch", "/api/v1/tasks/:id");
    let save!: Save;
    const { queryClient, gate } = renderWithProviders(
      <Probe id={T0.id} onSave={(s) => (save = s)} />,
    );
    await settle(() => reads.length === 1);
    reads[0].answer(ok(T0));
    await settle(() => screen.queryByTestId("shown") !== null);

    // An undo window is open (the gate is held), so the edit's own refetch
    // waits, and cannot stand in for dropping the stale read.
    const release = gate.hold();
    // A read goes out (the app regained focus); then the edit, answered first.
    void queryClient.refetchQueries({ queryKey: keys.task(T0.id) });
    await settle(() => reads.length === 2);
    const p = started(save({ title: "Pay the rent" }));
    await settle(() => patches.length === 1);
    const answer = saved(T0, { title: "Pay the rent" });
    patches[0].answer(ok(answer));
    await settled(p);
    expect(shown()).toEqual(answer);

    // The stale read's answer comes last, and is not shown.
    reads[1].answer(ok(T0));
    await settleSteps();
    expect(shown()).toEqual(answer);
    expect(queryClient.getQueryData(keys.task(T0.id))).toEqual(answer);

    release();
    await settle(() => reads.length === 3);
    reads[2].answer(ok(answer));
    await settleSteps();
    expect(shown()).toEqual(answer);
  });
});

describe("the lists", () => {
  type Home = { sections: { key: string; tasks: Task[]; count: number }[] };
  const home = (t: Task): Home => ({
    sections: [
      { key: "today", tasks: [other], count: 1 },
      { key: "ready", tasks: [t, other], count: 2 },
    ],
  });

  function seed(qc: QueryClient) {
    qc.setQueryData(keys.home, home(T0));
    qc.setQueryData(keys.search("q", "rent", null), [T0]);
    qc.setQueryData(keys.search("where", "priority = 1", null), [other]);
  }

  it("show the edit in the task's rows at once, and nothing else changes", async () => {
    const patches = held("patch", "/api/v1/tasks/:id");
    const { save, queryClient } = await setUp();
    seed(queryClient);
    const untouched = queryClient.getQueryData(keys.search("where", "priority = 1", null));

    const p = save({ title: "Pay the rent" });
    await settle(() => patches.length === 1);
    const edited = { ...T0, title: "Pay the rent" };
    expect(queryClient.getQueryData(keys.home)).toEqual(home(edited));
    expect(queryClient.getQueryData(keys.search("q", "rent", null))).toEqual([edited]);
    expect(queryClient.getQueryData(keys.search("where", "priority = 1", null))).toBe(untouched);

    const answer = saved(T0, { title: "Pay the rent" });
    patches[0].answer(ok(answer));
    await settled(p);
    expect(queryClient.getQueryData(keys.home)).toEqual(home(answer));
    expect(queryClient.getQueryData(keys.search("q", "rent", null))).toEqual([answer]);
  });

  it("put the task's rows back when the edit is refused", async () => {
    const patches = held("patch", "/api/v1/tasks/:id");
    const { save, queryClient } = await setUp();
    seed(queryClient);

    const p = save({ title: "Pay the rent" });
    await settle(() => patches.length === 1);
    patches[0].answer(gray(400, "VALIDATION_ERROR", "Not valid"));
    await settled(p);
    expect(queryClient.getQueryData(keys.home)).toEqual(home(T0));
    expect(queryClient.getQueryData(keys.search("q", "rent", null))).toEqual([T0]);
  });
});
