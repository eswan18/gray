import type { QueryClient } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";

import { keys } from "@/api/keys";
import { createApiClients } from "@/api/query-client";
import { api } from "@/api/routes";
import type { Label, Project, SavedFilter } from "@/api/types.gen";
import {
  alreadyDeleted,
  createFilter,
  deleteFilter,
  deleteLabel,
  deleteProject,
  FILTER_CHANGE_UNKNOWN,
  FILTER_CREATE_UNKNOWN,
  filterNameTaken,
  offline,
  renameLabel,
  renameProject,
  renameUnknown,
  updateFilter,
} from "@/features/manage/writes";
import { labelNameTaken } from "@/features/pickers/create";
import { phraseText } from "@/lib/phrase";
import { home, project, projectHome, savedFilter } from "@/test/fixtures";
import {
  answers,
  busy,
  deferred,
  gray,
  noContent,
  ok,
  outcome,
  timeout,
  until,
  type Seen,
} from "@/test/http";
import { server } from "@/test/server";
import { label } from "@/test/task-pieces";
import { toast } from "@/ui/toast-store";

// Each write of the Manage screen (phase 2 design 7): what it sends, what it
// writes in the cache, which task lists it reads again through the gate
// (counted), and how each failure is said (7.6). No write reaches a task
// list's key but through the gate; a deleted project's or filter's own
// list is removed, not read again.

beforeEach(() => {
  vi.useFakeTimers();
});

const personal = project({ name: "Personal", is_personal: true });
const work = project({ name: "Work" });
const side = project({ name: "Side project" });

function setup() {
  const { queryClient: qc, gate } = createApiClients();
  const lists = vi.spyOn(gate, "invalidateLists");
  const toasts = vi.spyOn(toast, "show");
  const shown = () => toasts.mock.calls.map(([t]) => t.title);
  return { qc, gate, lists, shown, clients: { qc, gate } };
}

function projects(qc: QueryClient): Project[] | undefined {
  return qc.getQueryData<Project[]>(keys.projects);
}

/** Whether key's query is marked to be read again. */
const invalidated = (qc: QueryClient, key: readonly unknown[]) =>
  qc.getQueryState(key)?.isInvalidated === true;

async function settled<T>(p: Promise<T>): Promise<T> {
  const r = await outcome(p);
  if (!r.ok) throw r.error;
  return r.value;
}

const takenName = (existing: string) =>
  gray(400, "VALIDATION_ERROR", "Invalid request", {
    fields: { name: [`a label named "${existing}" already exists in this project`] },
  });

describe("renaming a project", () => {
  it("sends the name as a PATCH, puts the answer in place in the projects, and reads every task list again", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.projects, [personal, work, side]);
    const renamed = { ...work, name: "Office", updated_at: "2026-12-03T10:00:00Z" };
    const sent = answers("patch", `/api/v1/projects/${work.id}`, ok(renamed));
    expect(await settled(renameProject(clients, work, "Office"))).toEqual({
      ok: true,
      value: renamed,
    });
    expect(sent.map((s) => s.body)).toEqual([`{"name":"Office"}`]);
    // In place: projects stay in the order they were made.
    expect(projects(qc)).toEqual([personal, renamed, side]);
    expect(lists).toHaveBeenCalledTimes(1);
  });

  it("stops a read of the projects on its way, which would land over the new name", async () => {
    const { qc, clients } = setup();
    qc.setQueryData(keys.projects, [personal, work]);
    const gate = deferred();
    const reads: Seen[] = [];
    server.use(
      http.get("/api/v1/projects", async ({ request }) => {
        reads.push({
          method: "GET",
          url: new URL(request.url),
          headers: request.headers,
          body: "",
        });
        await gate.promise;
        return HttpResponse.json([personal, work]);
      }),
    );
    const reading = qc.fetchQuery({
      queryKey: keys.projects,
      queryFn: ({ signal }) => api.projects(signal),
      staleTime: 0,
    });
    reading.catch(() => {});
    await until(() => reads.length === 1);
    const renamed = { ...work, name: "Office" };
    answers("patch", `/api/v1/projects/${work.id}`, ok(renamed));
    await settled(renameProject(clients, work, "Office"));
    gate.resolve();
    await outcome(reading);
    await until(() => true);
    expect(projects(qc)).toEqual([personal, renamed]);
  });

  it("says the server's refusal of the name beside the field, and changes nothing", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.projects, [personal, work]);
    answers(
      "patch",
      `/api/v1/projects/${work.id}`,
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { name: ["must be at most 100 characters"] },
      }),
    );
    expect(await settled(renameProject(clients, work, "x"))).toEqual({
      ok: false,
      gone: false,
      field: "name",
      message: "must be at most 100 characters",
    });
    expect(projects(qc)).toEqual([personal, work]);
    expect(lists).not.toHaveBeenCalled();
  });

  it("is retried once after TIMEOUT, then says it may or may not have been renamed, and reads the lists again", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.projects, [personal, work]);
    const sent = answers("patch", `/api/v1/projects/${work.id}`, timeout, timeout);
    expect(await settled(renameProject(clients, work, "Office"))).toEqual({
      ok: false,
      gone: false,
      message: renameUnknown("project"),
    });
    expect(renameUnknown("project")).toBe(
      "Gray didn't confirm the project was renamed; it may or may not have been.",
    );
    expect(sent).toHaveLength(2);
    expect(invalidated(qc, keys.projects)).toBe(true);
    expect(lists).toHaveBeenCalledTimes(1);
  });

  it("says when it was already deleted, in a toast, and forgets it", async () => {
    const { qc, lists, shown, clients } = setup();
    qc.setQueryData(keys.projects, [personal, work]);
    qc.setQueryData(keys.labels(work.id), [label("finance", work)]);
    qc.setQueryData(keys.projectHome(work.id), projectHome([], { project: work }));
    answers("patch", `/api/v1/projects/${work.id}`, gray(404, "NOT_FOUND", "Not found"));
    expect(await settled(renameProject(clients, work, "Office"))).toEqual({
      ok: false,
      gone: true,
    });
    expect(shown()).toEqual(["The project “Work” was already deleted."]);
    expect(alreadyDeleted("project", "Work")).toBe("The project “Work” was already deleted.");
    expect(projects(qc)).toEqual([personal]);
    expect(invalidated(qc, keys.projects)).toBe(true);
    expect(qc.getQueryData(keys.labels(work.id))).toBeUndefined();
    expect(qc.getQueryData(keys.projectHome(work.id))).toBeUndefined();
    expect(lists).toHaveBeenCalledTimes(1);
  });

  it("sends nothing offline, and says so", async () => {
    const { clients } = setup();
    vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    const sent = answers("patch", `/api/v1/projects/${work.id}`, ok(work));
    expect(await settled(renameProject(clients, work, "Office"))).toEqual({
      ok: false,
      gone: false,
      message: "You're offline, so the project wasn't renamed.",
    });
    expect(offline("project", "renamed")).toBe("You're offline, so the project wasn't renamed.");
    expect(sent).toEqual([]);
  });

  it("says any other failure in the app's words", async () => {
    const { clients } = setup();
    answers("patch", `/api/v1/projects/${work.id}`, busy(), busy());
    expect(await settled(renameProject(clients, work, "Office"))).toEqual({
      ok: false,
      gone: false,
      message: "Gray is busy; try again in a moment.",
    });
  });
});

describe("deleting a project", () => {
  it("sends one DELETE, takes the project out, removes its labels and its screen, and reads every task list again", async () => {
    const { qc, lists, shown, clients } = setup();
    qc.setQueryData(keys.projects, [personal, work, side]);
    qc.setQueryData(keys.labels(work.id), [label("finance", work)]);
    qc.setQueryData(keys.projectHome(work.id), projectHome([], { project: work }));
    qc.setQueryData(keys.home, home([], { open_counts: [{ project_id: work.id, count: 3 }] }));
    const sent = answers("delete", `/api/v1/projects/${work.id}`, noContent);
    expect(await settled(deleteProject(clients, work))).toEqual({ ok: true });
    expect(sent).toHaveLength(1);
    expect(projects(qc)).toEqual([personal, side]);
    expect(qc.getQueryData(keys.labels(work.id))).toBeUndefined();
    expect(qc.getQueryData(keys.projectHome(work.id))).toBeUndefined();
    expect(lists).toHaveBeenCalledTimes(1);
    // The Overview (its open counts) is a task list: the gate's to read again.
    expect(qc.getQueryData(keys.home)).toBeDefined();
    expect(shown()).toEqual([]);
  });

  it("leaves its screen first, given leave, before its caches forget it: deleted now or already", async () => {
    for (const reply of [noContent, gray(404, "NOT_FOUND", "Not found")]) {
      const { qc, clients } = setup();
      qc.setQueryData(keys.projects, [personal, work]);
      qc.setQueryData(keys.projectHome(work.id), projectHome([], { project: work }));
      answers("delete", `/api/v1/projects/${work.id}`, reply);
      const seen: { projects: unknown; screen: unknown; already: boolean }[] = [];
      const leave = vi.fn((already: boolean) => {
        seen.push({
          projects: qc.getQueryData(keys.projects),
          screen: qc.getQueryData(keys.projectHome(work.id)),
          already,
        });
      });
      expect(await settled(deleteProject(clients, work, leave))).toEqual({ ok: true });
      expect(leave).toHaveBeenCalledTimes(1);
      expect(seen[0].projects).toEqual([personal, work]);
      expect(seen[0].screen).toBeDefined();
      expect(seen[0].already).toBe(reply !== noContent);
      expect(projects(qc)).toEqual([personal]);
    }
  });

  it("never leaves when the project is not deleted", async () => {
    const { qc, clients } = setup();
    qc.setQueryData(keys.projects, [personal, work]);
    answers("delete", `/api/v1/projects/${work.id}`, timeout);
    const leave = vi.fn();
    expect(await settled(deleteProject(clients, work, leave))).toEqual({ ok: false });
    expect(leave).not.toHaveBeenCalled();
  });

  it("says the server's refusal of the personal project in a toast, and changes nothing", async () => {
    const { qc, lists, shown, clients } = setup();
    qc.setQueryData(keys.projects, [personal, work]);
    answers(
      "delete",
      `/api/v1/projects/${personal.id}`,
      gray(400, "VALIDATION_ERROR", "The personal project cannot be deleted"),
    );
    expect(await settled(deleteProject(clients, personal))).toEqual({ ok: false });
    expect(shown()).toEqual(["The personal project cannot be deleted"]);
    expect(projects(qc)).toEqual([personal, work]);
    expect(lists).not.toHaveBeenCalled();
  });

  it("is never sent again after TIMEOUT: it may or may not have been deleted, and the lists are read again", async () => {
    const { qc, lists, shown, clients } = setup();
    qc.setQueryData(keys.projects, [personal, work]);
    const sent = answers("delete", `/api/v1/projects/${work.id}`, timeout, noContent);
    expect(await settled(deleteProject(clients, work))).toEqual({ ok: false });
    expect(sent).toHaveLength(1);
    expect(shown()).toEqual([
      "Gray didn't confirm it; the project may or may not have been deleted.",
    ]);
    expect(projects(qc)).toEqual([personal, work]);
    expect(invalidated(qc, keys.projects)).toBe(true);
    expect(lists).toHaveBeenCalledTimes(1);
  });

  it("forgets a project already deleted elsewhere, and says so", async () => {
    const { qc, lists, shown, clients } = setup();
    qc.setQueryData(keys.projects, [personal, work]);
    answers("delete", `/api/v1/projects/${work.id}`, gray(404, "NOT_FOUND", "Not found"));
    expect(await settled(deleteProject(clients, work))).toEqual({ ok: true });
    expect(shown()).toEqual(["The project “Work” was already deleted."]);
    expect(projects(qc)).toEqual([personal]);
    expect(invalidated(qc, keys.projects)).toBe(true);
    expect(lists).toHaveBeenCalledTimes(1);
  });

  it("sends nothing offline, and says so in a toast", async () => {
    const { qc, shown, clients } = setup();
    qc.setQueryData(keys.projects, [personal, work]);
    vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    const sent = answers("delete", `/api/v1/projects/${work.id}`, noContent);
    expect(await settled(deleteProject(clients, work))).toEqual({ ok: false });
    expect(sent).toEqual([]);
    expect(shown()).toEqual(["You're offline, so the project wasn't deleted."]);
    expect(projects(qc)).toEqual([personal, work]);
  });
});

describe("renaming a label", () => {
  const finance = label("finance", work);
  const meetings = label("meetings", work);
  const waiting = label("waiting", work);

  it("sends the name as a PATCH, puts the answer in its project's labels by name, and reads every task list again", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.labels(work.id), [finance, meetings, waiting]);
    const renamed: Label = { ...waiting, name: "blocked" };
    const sent = answers("patch", `/api/v1/labels/${waiting.id}`, ok(renamed));
    expect(await settled(renameLabel(clients, waiting, "Work", "blocked"))).toEqual({
      ok: true,
      value: renamed,
    });
    expect(sent.map((s) => s.body)).toEqual([`{"name":"blocked"}`]);
    expect(qc.getQueryData(keys.labels(work.id))).toEqual([renamed, finance, meetings]);
    expect(lists).toHaveBeenCalledTimes(1);
  });

  it("names the label that has the name, in any case, once the labels are read again", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.labels(work.id), [finance, waiting]);
    const elsewhere = label("Urgent", work);
    answers("patch", `/api/v1/labels/${waiting.id}`, takenName("Urgent"));
    const reads = answers(
      "get",
      `/api/v1/projects/${work.id}/labels`,
      ok([finance, elsewhere, waiting]),
    );
    expect(await settled(renameLabel(clients, waiting, "Work", "urgent"))).toEqual({
      ok: false,
      gone: false,
      field: "name",
      message: labelNameTaken("Work", "Urgent"),
    });
    expect(phraseText(labelNameTaken("Work", "Urgent"))).toBe(
      "Work already has a label named “Urgent”.",
    );
    expect(reads).toHaveLength(1);
    expect(qc.getQueryData(keys.labels(work.id))).toEqual([finance, elsewhere, waiting]);
    expect(lists).not.toHaveBeenCalled();
  });

  it("reads a 409 for the name as the name in use", async () => {
    const { qc, clients } = setup();
    qc.setQueryData(keys.labels(work.id), [finance, waiting]);
    const other = label("Finance2", work);
    answers(
      "patch",
      `/api/v1/labels/${waiting.id}`,
      gray(409, "CONFLICT", "a label of this name, ignoring case, already exists in this project"),
    );
    answers("get", `/api/v1/projects/${work.id}/labels`, ok([finance, other, waiting]));
    expect(await settled(renameLabel(clients, waiting, "Work", "FINANCE"))).toEqual({
      ok: false,
      gone: false,
      field: "name",
      message: labelNameTaken("Work", "finance"),
    });
  });

  it("says the server's words when the labels read again hold no such label", async () => {
    const { qc, clients } = setup();
    qc.setQueryData(keys.labels(work.id), [finance, waiting]);
    answers("patch", `/api/v1/labels/${waiting.id}`, takenName("Urgent"));
    answers("get", `/api/v1/projects/${work.id}/labels`, gray(500, "DATABASE_ERROR", "x"));
    expect(await settled(renameLabel(clients, waiting, "Work", "urgent"))).toEqual({
      ok: false,
      gone: false,
      field: "name",
      message: 'a label named "Urgent" already exists in this project',
    });
  });

  it("does not take the label itself for another of its name: a label may take its own name in another case", async () => {
    const { qc, clients } = setup();
    qc.setQueryData(keys.labels(work.id), [waiting]);
    answers(
      "patch",
      `/api/v1/labels/${waiting.id}`,
      gray(400, "VALIDATION_ERROR", "Invalid request", { fields: { name: ["is refused"] } }),
    );
    answers("get", `/api/v1/projects/${work.id}/labels`, ok([waiting]));
    expect(await settled(renameLabel(clients, waiting, "Work", "Waiting"))).toMatchObject({
      message: "is refused",
    });
  });

  it("says it may or may not have been renamed after two TIMEOUTs, and reads the labels and the lists again", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.labels(work.id), [waiting]);
    const sent = answers("patch", `/api/v1/labels/${waiting.id}`, timeout, timeout);
    expect(await settled(renameLabel(clients, waiting, "Work", "blocked"))).toEqual({
      ok: false,
      gone: false,
      message: "Gray didn't confirm the label was renamed; it may or may not have been.",
    });
    expect(sent).toHaveLength(2);
    expect(invalidated(qc, keys.labels(work.id))).toBe(true);
    expect(lists).toHaveBeenCalledTimes(1);
  });

  it("forgets a label already deleted, and says so in a toast", async () => {
    const { qc, shown, clients } = setup();
    qc.setQueryData(keys.labels(work.id), [finance, waiting]);
    answers("patch", `/api/v1/labels/${waiting.id}`, gray(404, "NOT_FOUND", "Not found"));
    expect(await settled(renameLabel(clients, waiting, "Work", "blocked"))).toEqual({
      ok: false,
      gone: true,
    });
    expect(shown()).toEqual(["The label “waiting” was already deleted."]);
    expect(qc.getQueryData(keys.labels(work.id))).toEqual([finance]);
    expect(invalidated(qc, keys.labels(work.id))).toBe(true);
  });

  it("sends nothing offline", async () => {
    const { clients } = setup();
    vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    const sent = answers("patch", `/api/v1/labels/${waiting.id}`, ok(waiting));
    expect(await settled(renameLabel(clients, waiting, "Work", "blocked"))).toMatchObject({
      message: "You're offline, so the label wasn't renamed.",
    });
    expect(sent).toEqual([]);
  });
});

describe("deleting a label", () => {
  const finance = label("finance", work);
  const waiting = label("waiting", work);

  it("sends one DELETE, takes the label out of its project's, and reads every task list again", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.labels(work.id), [finance, waiting]);
    const sent = answers("delete", `/api/v1/labels/${waiting.id}`, noContent);
    expect(await settled(deleteLabel(clients, waiting))).toEqual({ ok: true });
    expect(sent).toHaveLength(1);
    expect(qc.getQueryData(keys.labels(work.id))).toEqual([finance]);
    expect(lists).toHaveBeenCalledTimes(1);
  });

  it("is sent once after TIMEOUT, and says it may or may not have been deleted", async () => {
    const { qc, lists, shown, clients } = setup();
    qc.setQueryData(keys.labels(work.id), [finance, waiting]);
    const sent = answers("delete", `/api/v1/labels/${waiting.id}`, timeout, noContent);
    expect(await settled(deleteLabel(clients, waiting))).toEqual({ ok: false });
    expect(sent).toHaveLength(1);
    expect(shown()).toEqual([
      "Gray didn't confirm it; the label may or may not have been deleted.",
    ]);
    expect(qc.getQueryData(keys.labels(work.id))).toEqual([finance, waiting]);
    expect(invalidated(qc, keys.labels(work.id))).toBe(true);
    expect(lists).toHaveBeenCalledTimes(1);
  });

  it("forgets a label already deleted, and says so", async () => {
    const { qc, shown, clients } = setup();
    qc.setQueryData(keys.labels(work.id), [finance, waiting]);
    answers("delete", `/api/v1/labels/${waiting.id}`, gray(404, "NOT_FOUND", "Not found"));
    expect(await settled(deleteLabel(clients, waiting))).toEqual({ ok: true });
    expect(shown()).toEqual(["The label “waiting” was already deleted."]);
    expect(qc.getQueryData(keys.labels(work.id))).toEqual([finance]);
  });

  it("sends nothing offline", async () => {
    const { shown, clients } = setup();
    vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    const sent = answers("delete", `/api/v1/labels/${waiting.id}`, noContent);
    expect(await settled(deleteLabel(clients, waiting))).toEqual({ ok: false });
    expect(sent).toEqual([]);
    expect(shown()).toEqual(["You're offline, so the label wasn't deleted."]);
  });
});

describe("saving a new filter", () => {
  const apple = savedFilter({ name: "apple" });
  const zebra = savedFilter({ name: "Zebra" });

  it("sends one POST and puts the answer in the filters in the server's order, by code point, reading no task list", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.filters, [zebra, apple]);
    const made: SavedFilter = savedFilter({ name: "Waiting", where: "priority = 1" });
    const sent = answers("post", "/api/v1/filters", ok(made));
    expect(await settled(createFilter(clients, "Waiting", "priority = 1"))).toEqual({
      ok: true,
      value: made,
    });
    expect(sent.map((s) => s.body)).toEqual([`{"name":"Waiting","where":"priority = 1"}`]);
    expect(qc.getQueryData(keys.filters)).toEqual([made, zebra, apple]);
    expect(lists).not.toHaveBeenCalled();
  });

  it("keeps the clause exactly as given", async () => {
    const { clients } = setup();
    const where = "  priority = 1\n  AND completed_at IS NULL ";
    const sent = answers("post", "/api/v1/filters", ok(savedFilter({ where })));
    await settled(createFilter(clients, "Soon", where));
    expect(JSON.parse(sent[0].body)).toEqual({ name: "Soon", where });
  });

  it("refuses, unsent, a name another of the filters has", async () => {
    const { qc, clients } = setup();
    qc.setQueryData(keys.filters, [zebra]);
    const sent = answers("post", "/api/v1/filters", ok(zebra));
    expect(await settled(createFilter(clients, "Zebra", "priority = 1"))).toEqual({
      ok: false,
      gone: false,
      field: "name",
      message: "You already have a filter named “Zebra”.",
    });
    expect(filterNameTaken("Zebra")).toBe("You already have a filter named “Zebra”.");
    expect(sent).toEqual([]);
  });

  it("says the server's in use in the app's words, and its words on the clause beside the clause", async () => {
    const { clients } = setup();
    answers(
      "post",
      "/api/v1/filters",
      gray(400, "VALIDATION_ERROR", "Invalid request", { fields: { name: ["already in use"] } }),
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { where: ['column "nope" does not exist'] },
      }),
    );
    expect(await settled(createFilter(clients, "Soon", "priority = 1"))).toEqual({
      ok: false,
      gone: false,
      field: "name",
      message: "You already have a filter named “Soon”.",
    });
    expect(await settled(createFilter(clients, "Soon", "nope = 1"))).toEqual({
      ok: false,
      gone: false,
      field: "where",
      message: 'column "nope" does not exist',
    });
  });

  it("is sent once after TIMEOUT: it may or may not have been saved, and the filters are read again", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.filters, [apple]);
    const sent = answers("post", "/api/v1/filters", timeout, ok(apple));
    expect(await settled(createFilter(clients, "Soon", "priority = 1"))).toEqual({
      ok: false,
      gone: false,
      message: FILTER_CREATE_UNKNOWN,
    });
    expect(FILTER_CREATE_UNKNOWN).toBe(
      "Gray didn't confirm the filter was saved; it may or may not have been. Check your saved filters before saving it again.",
    );
    expect(sent).toHaveLength(1);
    expect(invalidated(qc, keys.filters)).toBe(true);
    expect(lists).not.toHaveBeenCalled();
  });

  it("sends nothing offline", async () => {
    const { clients } = setup();
    vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    const sent = answers("post", "/api/v1/filters", ok(apple));
    expect(await settled(createFilter(clients, "Soon", "priority = 1"))).toMatchObject({
      message: "You're offline, so the filter wasn't saved.",
    });
    expect(sent).toEqual([]);
  });
});

describe("changing a filter", () => {
  const waiting = savedFilter({ name: "Waiting", where: "priority = 1" });
  const apple = savedFilter({ name: "apple" });

  it("sends only what changed, puts the answer in its place by name, and runs the lists again when the clause changed", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.filters, [waiting, apple]);
    const changed = { ...waiting, where: "priority <= 2" };
    const sent = answers("patch", `/api/v1/filters/${waiting.id}`, ok(changed));
    expect(
      await settled(updateFilter(clients, waiting, { name: "Waiting", where: "priority <= 2" })),
    ).toEqual({ ok: true, value: changed });
    expect(sent.map((s) => s.body)).toEqual([`{"where":"priority <= 2"}`]);
    expect(qc.getQueryData(keys.filters)).toEqual([changed, apple]);
    expect(lists).toHaveBeenCalledTimes(1);
  });

  it("renames without reading any task list again, and keeps the server's order", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.filters, [waiting, apple]);
    const renamed = { ...waiting, name: "blocked" };
    const sent = answers("patch", `/api/v1/filters/${waiting.id}`, ok(renamed));
    await settled(updateFilter(clients, waiting, { name: "blocked", where: waiting.where }));
    expect(sent.map((s) => s.body)).toEqual([`{"name":"blocked"}`]);
    expect(qc.getQueryData(keys.filters)).toEqual([apple, renamed]);
    expect(lists).not.toHaveBeenCalled();
  });

  it("sends nothing when nothing changed", async () => {
    const { clients } = setup();
    const sent = answers("patch", `/api/v1/filters/${waiting.id}`, ok(waiting));
    expect(
      await settled(updateFilter(clients, waiting, { name: "Waiting", where: waiting.where })),
    ).toEqual({ ok: true, value: waiting });
    expect(sent).toEqual([]);
  });

  it("refuses, unsent, a name another filter has, but not the filter's own", async () => {
    const { qc, clients } = setup();
    qc.setQueryData(keys.filters, [waiting, apple]);
    const sent = answers("patch", `/api/v1/filters/${waiting.id}`, ok(waiting));
    expect(
      await settled(updateFilter(clients, waiting, { name: "apple", where: waiting.where })),
    ).toMatchObject({ field: "name", message: "You already have a filter named “apple”." });
    expect(sent).toEqual([]);
  });

  it("forgets a filter already deleted, its list too, and says so", async () => {
    const { qc, shown, lists, clients } = setup();
    qc.setQueryData(keys.filters, [waiting, apple]);
    qc.setQueryData(keys.filterTasks(waiting.id), { pages: [[]], pageParams: [0] });
    answers("patch", `/api/v1/filters/${waiting.id}`, gray(404, "NOT_FOUND", "Not found"));
    expect(
      await settled(updateFilter(clients, waiting, { name: "Waiting", where: "priority = 2" })),
    ).toEqual({ ok: false, gone: true });
    expect(shown()).toEqual(["The filter “Waiting” was already deleted."]);
    expect(qc.getQueryData(keys.filters)).toEqual([apple]);
    expect(qc.getQueryData(keys.filterTasks(waiting.id))).toBeUndefined();
    expect(invalidated(qc, keys.filters)).toBe(true);
    expect(lists).not.toHaveBeenCalled();
  });

  it("says it may or may not have been changed after two TIMEOUTs", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.filters, [waiting]);
    const sent = answers("patch", `/api/v1/filters/${waiting.id}`, timeout, timeout);
    expect(
      await settled(updateFilter(clients, waiting, { name: "Waiting", where: "priority = 2" })),
    ).toEqual({ ok: false, gone: false, message: FILTER_CHANGE_UNKNOWN });
    expect(FILTER_CHANGE_UNKNOWN).toBe(
      "Gray didn't confirm the filter was changed; it may or may not have been.",
    );
    expect(sent).toHaveLength(2);
    expect(invalidated(qc, keys.filters)).toBe(true);
    expect(lists).toHaveBeenCalledTimes(1);
  });
});

describe("deleting a filter", () => {
  const waiting = savedFilter({ name: "Waiting" });
  const apple = savedFilter({ name: "apple" });

  it("leaves its screen first, given leave, before its caches forget it", async () => {
    const { qc, clients } = setup();
    qc.setQueryData(keys.filters, [waiting, apple]);
    qc.setQueryData(keys.filterTasks(waiting.id), { pages: [[]], pageParams: [0] });
    answers("delete", `/api/v1/filters/${waiting.id}`, noContent);
    const seen: unknown[] = [];
    const leave = vi.fn(() => {
      seen.push(qc.getQueryData(keys.filterTasks(waiting.id)));
    });
    expect(await settled(deleteFilter(clients, waiting, leave))).toEqual({ ok: true });
    expect(leave).toHaveBeenCalledWith(false);
    expect(seen[0]).toBeDefined();
    expect(qc.getQueryData(keys.filterTasks(waiting.id))).toBeUndefined();
  });

  it("sends one DELETE, takes it out and removes its list, reading no task list again", async () => {
    const { qc, lists, clients } = setup();
    qc.setQueryData(keys.filters, [waiting, apple]);
    qc.setQueryData(keys.filterTasks(waiting.id), { pages: [[]], pageParams: [0] });
    const sent = answers("delete", `/api/v1/filters/${waiting.id}`, noContent);
    expect(await settled(deleteFilter(clients, waiting))).toEqual({ ok: true });
    expect(sent).toHaveLength(1);
    expect(qc.getQueryData(keys.filters)).toEqual([apple]);
    expect(qc.getQueryData(keys.filterTasks(waiting.id))).toBeUndefined();
    expect(lists).not.toHaveBeenCalled();
  });

  it("is sent once after TIMEOUT, and says it may or may not have been deleted", async () => {
    const { qc, shown, clients } = setup();
    qc.setQueryData(keys.filters, [waiting, apple]);
    const sent = answers("delete", `/api/v1/filters/${waiting.id}`, timeout, noContent);
    expect(await settled(deleteFilter(clients, waiting))).toEqual({ ok: false });
    expect(sent).toHaveLength(1);
    expect(shown()).toEqual([
      "Gray didn't confirm it; the filter may or may not have been deleted.",
    ]);
    expect(qc.getQueryData(keys.filters)).toEqual([waiting, apple]);
    expect(invalidated(qc, keys.filters)).toBe(true);
  });

  it("forgets a filter already deleted, and says so", async () => {
    const { qc, shown, clients } = setup();
    qc.setQueryData(keys.filters, [waiting, apple]);
    answers("delete", `/api/v1/filters/${waiting.id}`, gray(404, "NOT_FOUND", "Not found"));
    expect(await settled(deleteFilter(clients, waiting))).toEqual({ ok: true });
    expect(shown()).toEqual(["The filter “Waiting” was already deleted."]);
    expect(qc.getQueryData(keys.filters)).toEqual([apple]);
  });

  it("sends nothing offline", async () => {
    const { shown, clients } = setup();
    vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    const sent = answers("delete", `/api/v1/filters/${waiting.id}`, noContent);
    expect(await settled(deleteFilter(clients, waiting))).toEqual({ ok: false });
    expect(sent).toEqual([]);
    expect(shown()).toEqual(["You're offline, so the filter wasn't deleted."]);
  });
});
