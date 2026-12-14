import { http } from "msw";

import type { Kind } from "@/api/retry";
import { api, listQuery } from "@/api/routes";
import { task } from "@/test/fixtures";
import { outcome, timeout } from "@/test/http";
import { server } from "@/test/server";

// Every route the app uses, with what it must send. The kind is read back
// from the wire: the server answers every attempt TIMEOUT, and a read or a
// repeatable write is sent twice, a write that is not repeatable once.

const ID = "a3f9c2e0-0000-4000-8000-000000000001";
const DUE = "2026-11-30";
// A bumped task: shown today, stored with its own due date. Complete and
// skip name the stored one, the occurrence the server's guard holds to.
const dated = task({ id: ID, due_date: DUE, display_due_date: "2026-12-03", is_recurring: true });
const undated = task({ id: ID });

beforeEach(() => {
  vi.useFakeTimers();
});

type Sent = { method: string; path: string; query: [string, string][]; body: unknown };

/** Answers every request TIMEOUT and records it. */
function timeouts(): Sent[] {
  const sent: Sent[] = [];
  server.use(
    http.all("/api/*", async ({ request }) => {
      const url = new URL(request.url);
      const text = await request.text();
      sent.push({
        method: request.method,
        path: url.pathname,
        query: [...url.searchParams],
        body: text === "" ? undefined : JSON.parse(text),
      });
      return timeout();
    }),
  );
  return sent;
}

type Row = {
  name: string;
  call: () => Promise<unknown>;
  method: string;
  path: string;
  query?: [string, string][];
  body?: unknown;
  kind: Kind;
};

const rows: Row[] = [
  {
    name: "uploadImage",
    call: () => api.uploadImage({ data: "abc" }),
    method: "POST",
    path: "/api/internal/images",
    kind: "once",
    body: { data: "abc" },
  },
  { name: "me", call: () => api.me(), method: "GET", path: "/api/v1/me", kind: "read" },
  {
    name: "updateMe",
    call: () => api.updateMe({ timezone: "Europe/London" }),
    method: "PATCH",
    path: "/api/v1/me",
    body: { timezone: "Europe/London" },
    kind: "repeatable",
  },
  {
    name: "logout",
    call: () => api.logout(),
    method: "POST",
    path: "/api/v1/logout",
    kind: "once",
  },
  {
    name: "config",
    call: () => api.config(),
    method: "GET",
    path: "/api/v1/config",
    kind: "read",
  },
  // A report is sent once, never again by itself: the server passes it on
  // to Sentry.
  {
    name: "sendFeedback",
    call: () =>
      api.sendFeedback({
        kind: "bug",
        message: "The button did nothing",
        context: { client: "web", screen: "/today", layout: "desktop" },
      }),
    method: "POST",
    path: "/api/v1/feedback",
    body: {
      kind: "bug",
      message: "The button did nothing",
      context: { client: "web", screen: "/today", layout: "desktop" },
    },
    kind: "once",
  },
  {
    name: "reportError",
    call: () =>
      api.reportError({
        kind: "error",
        name: "TypeError",
        message: "x is undefined",
        stack: "TypeError: x is undefined\n    at f (/assets/index.js:1:2)",
        screen: "/",
        layout: "phone",
        reference: "0123456789abcdef0123456789abcdef",
      }),
    method: "POST",
    path: "/api/internal/errors",
    body: {
      kind: "error",
      name: "TypeError",
      message: "x is undefined",
      stack: "TypeError: x is undefined\n    at f (/assets/index.js:1:2)",
      screen: "/",
      layout: "phone",
      reference: "0123456789abcdef0123456789abcdef",
    },
    kind: "once",
  },
  {
    name: "ownAccess",
    call: () => api.ownAccess(),
    method: "GET",
    path: "/api/internal/access/mine",
    kind: "read",
  },
  // Asking again changes nothing, so a request may be sent again; a blank
  // note is none.
  {
    name: "requestAccess",
    call: () => api.requestAccess("It's me."),
    method: "POST",
    path: "/api/internal/access/mine",
    body: { note: "It's me." },
    kind: "repeatable",
  },
  {
    name: "requestAccess",
    call: () => api.requestAccess("  "),
    method: "POST",
    path: "/api/internal/access/mine",
    body: {},
    kind: "repeatable",
  },
  {
    name: "accessList",
    call: () => api.accessList(),
    method: "GET",
    path: "/api/internal/access",
    kind: "read",
  },
  {
    name: "decideAccess",
    call: () => api.decideAccess(ID, "approve"),
    method: "POST",
    path: `/api/internal/access/${ID}/decision`,
    body: { decision: "approve" },
    kind: "repeatable",
  },
  {
    name: "projects",
    call: () => api.projects(),
    method: "GET",
    path: "/api/v1/projects",
    query: [["limit", "1000"]],
    kind: "read",
  },
  {
    name: "home",
    call: () => api.home(),
    method: "GET",
    path: "/api/internal/home",
    kind: "read",
  },
  {
    name: "projectHome",
    call: () => api.projectHome(ID),
    method: "GET",
    path: `/api/internal/projects/${ID}/home`,
    kind: "read",
  },
  {
    name: "filters",
    call: () => api.filters(),
    method: "GET",
    path: "/api/v1/filters",
    query: [["limit", "1000"]],
    kind: "read",
  },
  {
    name: "createProject",
    call: () => api.createProject("Garden"),
    method: "POST",
    path: "/api/v1/projects",
    body: { name: "Garden" },
    kind: "once",
  },
  {
    name: "createLabel",
    call: () => api.createLabel("p1", "errand"),
    method: "POST",
    path: "/api/v1/projects/p1/labels",
    body: { name: "errand" },
    kind: "once",
  },
  {
    name: "labels",
    call: () => api.labels("p1"),
    method: "GET",
    path: "/api/v1/projects/p1/labels",
    query: [["limit", "1000"]],
    kind: "read",
  },
  // Managing: a rename is a PATCH, repeatable; a
  // create and a delete are sent once, as the CLI sends them.
  {
    name: "updateProject",
    call: () => api.updateProject(ID, { name: "Garden" }),
    method: "PATCH",
    path: `/api/v1/projects/${ID}`,
    body: { name: "Garden" },
    kind: "repeatable",
  },
  {
    name: "deleteProject",
    call: () => api.deleteProject(ID),
    method: "DELETE",
    path: `/api/v1/projects/${ID}`,
    kind: "once",
  },
  {
    name: "updateLabel",
    call: () => api.updateLabel(ID, { name: "waiting" }),
    method: "PATCH",
    path: `/api/v1/labels/${ID}`,
    body: { name: "waiting" },
    kind: "repeatable",
  },
  {
    name: "deleteLabel",
    call: () => api.deleteLabel(ID),
    method: "DELETE",
    path: `/api/v1/labels/${ID}`,
    kind: "once",
  },
  {
    name: "createFilter",
    call: () => api.createFilter({ name: "Urgent", where: "priority = 1" }),
    method: "POST",
    path: "/api/v1/filters",
    body: { name: "Urgent", where: "priority = 1" },
    kind: "once",
  },
  {
    name: "updateFilter",
    call: () => api.updateFilter(ID, { where: "priority <= 2" }),
    method: "PATCH",
    path: `/api/v1/filters/${ID}`,
    body: { where: "priority <= 2" },
    kind: "repeatable",
  },
  {
    name: "updateFilter, name and clause",
    call: () => api.updateFilter(ID, { name: "Soon", where: "due_date < CURRENT_DATE + 3" }),
    method: "PATCH",
    path: `/api/v1/filters/${ID}`,
    body: { name: "Soon", where: "due_date < CURRENT_DATE + 3" },
    kind: "repeatable",
  },
  {
    name: "deleteFilter",
    call: () => api.deleteFilter(ID),
    method: "DELETE",
    path: `/api/v1/filters/${ID}`,
    kind: "once",
  },
  {
    name: "task",
    call: () => api.task(ID),
    method: "GET",
    path: `/api/v1/tasks/${ID}`,
    kind: "read",
  },
  {
    name: "listTasks",
    call: () => api.listTasks({ where: "priority = 1", limit: 1000 }),
    method: "GET",
    path: "/api/v1/tasks",
    query: [
      ["limit", "1000"],
      ["where", "priority = 1"],
    ],
    kind: "read",
  },
  {
    name: "createTask",
    call: () => api.createTask({ title: "Pay rent", project_id: "p1" }),
    method: "POST",
    path: "/api/v1/tasks",
    body: { title: "Pay rent", project_id: "p1" },
    kind: "once",
  },
  {
    name: "updateTask",
    call: () => api.updateTask(ID, { due_date: null, priority: 2 }),
    method: "PATCH",
    path: `/api/v1/tasks/${ID}`,
    body: { due_date: null, priority: 2 },
    kind: "repeatable",
  },
  {
    name: "deleteTask",
    call: () => api.deleteTask(ID),
    method: "DELETE",
    path: `/api/v1/tasks/${ID}`,
    kind: "once",
  },
  {
    name: "completeTask, dated",
    call: () => api.completeTask(dated),
    method: "POST",
    path: `/api/v1/tasks/${ID}/complete`,
    body: { occurrence_date: DUE },
    kind: "repeatable",
  },
  {
    name: "completeTask, undated",
    call: () => api.completeTask(undated),
    method: "POST",
    path: `/api/v1/tasks/${ID}/complete`,
    body: {},
    kind: "once",
  },
  {
    name: "skipTask, dated",
    call: () => api.skipTask(dated),
    method: "POST",
    path: `/api/v1/tasks/${ID}/skip`,
    body: { occurrence_date: DUE },
    kind: "repeatable",
  },
  {
    name: "skipTask, undated",
    call: () => api.skipTask(undated),
    method: "POST",
    path: `/api/v1/tasks/${ID}/skip`,
    body: {},
    kind: "once",
  },
  {
    name: "reopenTask",
    call: () => api.reopenTask(ID),
    method: "POST",
    path: `/api/v1/tasks/${ID}/reopen`,
    kind: "once",
  },
  {
    name: "moveTask",
    call: () => api.moveTask(ID, "p2"),
    method: "POST",
    path: `/api/v1/tasks/${ID}/move`,
    body: { project_id: "p2" },
    kind: "once",
  },
  {
    name: "setLabels",
    call: () => api.setLabels(ID, ["l1", "l2"]),
    method: "PUT",
    path: `/api/v1/tasks/${ID}/labels`,
    body: { label_ids: ["l1", "l2"] },
    kind: "repeatable",
  },
  {
    name: "setLabels, none",
    call: () => api.setLabels(ID, []),
    method: "PUT",
    path: `/api/v1/tasks/${ID}/labels`,
    body: { label_ids: [] },
    kind: "repeatable",
  },
  {
    name: "events",
    call: () => api.events(ID, 1),
    method: "GET",
    path: `/api/v1/tasks/${ID}/events`,
    query: [["limit", "1"]],
    kind: "read",
  },
  {
    name: "comments",
    call: () => api.comments(ID),
    method: "GET",
    path: `/api/v1/tasks/${ID}/comments`,
    query: [["limit", "1000"]],
    kind: "read",
  },
  {
    name: "addComment",
    call: () => api.addComment(ID, "Called the landlord"),
    method: "POST",
    path: `/api/v1/tasks/${ID}/comments`,
    body: { body: "Called the landlord" },
    kind: "once",
  },
  {
    name: "validateFilter",
    call: () => api.validateFilter("due_date < CURRENT_DATE"),
    method: "POST",
    path: "/api/v1/filters/validate",
    body: { where: "due_date < CURRENT_DATE" },
    kind: "repeatable",
  },
];

it("covers every route function", () => {
  const named = new Set(rows.map((r) => r.name.split(",")[0]));
  expect([...named].sort()).toEqual(Object.keys(api).sort());
});

it.each(rows)("$name sends what it must, as a $kind request", async (row) => {
  const sent = timeouts();
  expect((await outcome(row.call())).ok).toBe(false);
  expect(sent).toHaveLength(row.kind === "once" ? 1 : 2);
  for (const s of sent) {
    expect(s).toEqual({
      method: row.method,
      path: row.path,
      query: row.query ?? [],
      body: row.body,
    });
  }
});

it("encodes ids as one path segment", async () => {
  const sent = timeouts();
  await outcome(api.task("a/b?c#d"));
  await outcome(api.labels("p/1"));
  await outcome(api.projectHome("p/1?home#x"));
  expect(sent.map((s) => s.path)).toEqual([
    "/api/v1/tasks/a%2Fb%3Fc%23d",
    "/api/v1/tasks/a%2Fb%3Fc%23d",
    "/api/v1/projects/p%2F1/labels",
    "/api/v1/projects/p%2F1/labels",
    "/api/internal/projects/p%2F1%3Fhome%23x/home",
    "/api/internal/projects/p%2F1%3Fhome%23x/home",
  ]);
  // Nothing of the id reached a query.
  const homes = sent.filter((s) => s.path.startsWith("/api/internal/"));
  expect(homes.map((s) => s.query)).toEqual([[], []]);
});

it("encodes the managed things' ids as one path segment, and sends a delete once", async () => {
  const sent = timeouts();
  await outcome(api.updateProject("p/1?x#y", { name: "Garden" }));
  await outcome(api.deleteProject("p/1?x#y"));
  await outcome(api.updateLabel("l/1", { name: "waiting" }));
  await outcome(api.deleteLabel("l/1"));
  await outcome(api.updateFilter("f/1", { name: "Soon" }));
  await outcome(api.deleteFilter("f/1"));
  expect(sent.map((s) => `${s.method} ${s.path}`)).toEqual([
    "PATCH /api/v1/projects/p%2F1%3Fx%23y",
    "PATCH /api/v1/projects/p%2F1%3Fx%23y",
    "DELETE /api/v1/projects/p%2F1%3Fx%23y",
    "PATCH /api/v1/labels/l%2F1",
    "PATCH /api/v1/labels/l%2F1",
    "DELETE /api/v1/labels/l%2F1",
    "PATCH /api/v1/filters/f%2F1",
    "PATCH /api/v1/filters/f%2F1",
    "DELETE /api/v1/filters/f%2F1",
  ]);
  expect(sent.every((s) => s.query.length === 0)).toBe(true);
});

it("refuses, unsent, an id that would name another route", async () => {
  const sent = timeouts();
  for (const bad of ["", ".", ".."]) {
    await expect(api.task(bad)).rejects.toThrow(/not an id/);
    await expect(api.deleteTask(bad)).rejects.toThrow(/not an id/);
    await expect(api.completeTask(task({ id: bad }))).rejects.toThrow(/not an id/);
    await expect(api.createLabel(bad, "errand")).rejects.toThrow(/not an id/);
    await expect(api.projectHome(bad)).rejects.toThrow(/not an id/);
    await expect(api.updateProject(bad, { name: "x" })).rejects.toThrow(/not an id/);
    await expect(api.deleteProject(bad)).rejects.toThrow(/not an id/);
    await expect(api.updateLabel(bad, { name: "x" })).rejects.toThrow(/not an id/);
    await expect(api.deleteLabel(bad)).rejects.toThrow(/not an id/);
    await expect(api.updateFilter(bad, { name: "x" })).rejects.toThrow(/not an id/);
    await expect(api.deleteFilter(bad)).rejects.toThrow(/not an id/);
  }
  expect(sent).toEqual([]);
});

it("stops a filter's check when its signal aborts", async () => {
  const sent = timeouts();
  const controller = new AbortController();
  controller.abort();
  const r = await outcome(api.validateFilter("priority = 1", controller.signal));
  expect(r.ok).toBe(false);
  expect(r.ok ? null : r.error).toMatchObject({ name: "AbortError" });
  expect(sent).toEqual([]);
});

describe("listQuery", () => {
  it("leaves out what is not set", () => {
    expect(listQuery({})).toEqual({});
    expect(
      listQuery({
        limit: 0,
        offset: 0,
        sort: "",
        order: "",
        where: null,
        filter_id: null,
        project_id: null,
        q: null,
      }),
    ).toEqual({});
    expect(listQuery({ where: "", q: "" })).toEqual({});
  });

  it("puts in what is", () => {
    expect(
      listQuery({
        limit: 50,
        offset: 100,
        sort: "due_date",
        order: "desc",
        where: "priority = 1",
        filter_id: "f1",
        project_id: "p1",
        q: "rent",
      }),
    ).toEqual({
      limit: 50,
      offset: 100,
      sort: "due_date",
      order: "desc",
      where: "priority = 1",
      filter_id: "f1",
      project_id: "p1",
      q: "rent",
    });
  });
});
