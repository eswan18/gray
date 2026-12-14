import { http, HttpResponse } from "msw";

import { ACCOUNT_RELOAD_MS, queueForTests, send, type Call } from "@/api/client";
import { ApiError, isApiError, messages } from "@/api/errors";
import { api } from "@/api/routes";
import { onSignedOut, reachability } from "@/api/session";
import { browser } from "@/lib/browser";
import { setPageTagForTests, SNAPSHOT_KEY } from "@/lib/snapshot";
import { task } from "@/test/fixtures";
import {
  answers,
  busy,
  deferred,
  failure,
  type Deferred,
  gray,
  noAnswer,
  noContent,
  ok,
  outcome,
  page,
  spyOnSends,
  started,
  timeout,
  until,
  type Reply,
} from "@/test/http";
import { server } from "@/test/server";

// The client is the one way to the server and carries the CLI's retry
// rules (api/internal/cli/client). Every wait runs
// under fake timers: no test waits on the clock or reaches a network.

const ME = { id: "me" };
const TASK_ID = "a3f9c2e0-0000-4000-8000-000000000001";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  reachability.report(true);
  // Whatever a test did, every request released its slot.
  expect(queueForTests()).toMatchObject({ running: 0, queued: 0 });
});

const idle = () => queueForTests().running === 0;

/** An ApiError, or a failure of the test. */
function apiError(e: unknown): ApiError {
  if (!isApiError(e)) throw new Error(`expected an ApiError, got ${String(e)}`);
  return e;
}

/** A handler that holds each request until the test releases it, then answers reply. */
function held(method: "get" | "post", path: string, reply: Reply) {
  const gates: Array<Deferred> = [];
  server.use(
    http[method](path, async () => {
      const gate = deferred();
      gates.push(gate);
      await gate.promise;
      return reply();
    }),
  );
  return gates;
}

describe("what every request carries", () => {
  type Route = [name: string, call: () => Promise<unknown>, method: string, empty: boolean];
  const t = task({ id: TASK_ID, due_date: "2026-12-03" });
  const allRoutes: Route[] = [
    ["me", () => api.me(), "GET", true],
    ["updateMe", () => api.updateMe({ timezone: "UTC" }), "PATCH", false],
    ["logout", () => api.logout(), "POST", true],
    ["home", () => api.home(), "GET", true],
    ["projectHome", () => api.projectHome(TASK_ID), "GET", true],
    ["projects", () => api.projects(), "GET", true],
    ["filters", () => api.filters(), "GET", true],
    ["createProject", () => api.createProject("Garden"), "POST", false],
    ["labels", () => api.labels("p1"), "GET", true],
    ["createLabel", () => api.createLabel("p1", "errand"), "POST", false],
    ["task", () => api.task(TASK_ID), "GET", true],
    ["listTasks", () => api.listTasks({ q: "rent" }), "GET", true],
    ["createTask", () => api.createTask({ title: "Pay rent" }), "POST", false],
    ["updateTask", () => api.updateTask(TASK_ID, { title: "x" }), "PATCH", false],
    ["deleteTask", () => api.deleteTask(TASK_ID), "DELETE", true],
    ["completeTask", () => api.completeTask(t), "POST", false],
    ["skipTask", () => api.skipTask(t), "POST", false],
    ["reopenTask", () => api.reopenTask(TASK_ID), "POST", true],
    ["moveTask", () => api.moveTask(TASK_ID, "p2"), "POST", false],
    ["setLabels", () => api.setLabels(TASK_ID, []), "PUT", false],
    ["events", () => api.events(TASK_ID, 1), "GET", true],
    ["comments", () => api.comments(TASK_ID), "GET", true],
    ["uploadImage", () => api.uploadImage({ data: "abc" }), "POST", false],
    ["addComment", () => api.addComment(TASK_ID, "hi"), "POST", false],
    ["validateFilter", () => api.validateFilter("priority = 1"), "POST", false],
    ["updateProject", () => api.updateProject(TASK_ID, { name: "Garden" }), "PATCH", false],
    ["deleteProject", () => api.deleteProject(TASK_ID), "DELETE", true],
    ["updateLabel", () => api.updateLabel(TASK_ID, { name: "waiting" }), "PATCH", false],
    ["deleteLabel", () => api.deleteLabel(TASK_ID), "DELETE", true],
    [
      "createFilter",
      () => api.createFilter({ name: "Urgent", where: "priority = 1" }),
      "POST",
      false,
    ],
    ["updateFilter", () => api.updateFilter(TASK_ID, { name: "Soon" }), "PATCH", false],
    ["deleteFilter", () => api.deleteFilter(TASK_ID), "DELETE", true],
    ["config", () => api.config(), "GET", true],
    ["sendFeedback", () => api.sendFeedback({ kind: "idea", message: "Dark mode" }), "POST", false],
    ["ownAccess", () => api.ownAccess(), "GET", true],
    ["requestAccess", () => api.requestAccess("It's me."), "POST", false],
    ["accessList", () => api.accessList(), "GET", true],
    ["decideAccess", () => api.decideAccess(TASK_ID, "approve"), "POST", false],
    [
      "reportError",
      () =>
        api.reportError({
          kind: "render",
          name: "Error",
          message: "x",
          stack: "",
          screen: "/",
          layout: "desktop",
          reference: "0123456789abcdef0123456789abcdef",
        }),
      "POST",
      false,
    ],
  ];

  it("names every route function", () => {
    expect(allRoutes.map(([name]) => name).sort()).toEqual(Object.keys(api).sort());
  });

  it.each(allRoutes)(
    "%s sends Content-Type: application/json unless it is a GET",
    async (_name, call, method, empty) => {
      const account = "AbCdEfGhIjKlMnOpQrStUv";
      setPageTagForTests(account);
      const seen: Array<{ method: string; headers: Headers; body: string; url: string }> = [];
      server.use(
        http.all("/api/*", async ({ request }) => {
          seen.push({
            method: request.method,
            headers: request.headers,
            body: await request.text(),
            url: request.url,
          });
          return request.method === "DELETE" || request.url.endsWith("/logout")
            ? new HttpResponse(null, { status: 204 })
            : HttpResponse.json({ id: TASK_ID });
        }),
      );
      const fetchSpy = vi.spyOn(globalThis, "fetch");
      expect((await outcome(call())).ok).toBe(true);

      expect(seen).toHaveLength(1);
      const [req] = seen;
      expect(req.method).toBe(method);
      expect(new URL(req.url).origin).toBe(window.location.origin);
      expect(req.headers.get("Accept")).toBe("application/json");
      expect(req.headers.get("Gray-Account")).toBe(method === "GET" ? null : account);
      if (method === "GET") {
        expect(req.headers.has("Content-Type")).toBe(false);
      } else {
        expect(req.headers.get("Content-Type")).toBe("application/json");
      }
      expect(req.body === "").toBe(empty);
      // Nothing that authenticates but the browser's own cookie.
      expect(req.headers.has("Authorization")).toBe(false);
      expect(req.headers.has("Cookie")).toBe(false);
      const init = fetchSpy.mock.calls[0][1] as RequestInit;
      expect(init.credentials).toBe("same-origin");
      expect(init.redirect).toBe("manual");
      expect(init.cache).toBe("no-store");
    },
  );
});

describe("the answers", () => {
  it("returns a success's body, and nothing for 204", async () => {
    answers("get", "/api/v1/me", ok(ME));
    answers("delete", "/api/v1/tasks/:id", noContent);
    await expect(outcome(api.me())).resolves.toEqual({ ok: true, value: ME });
    await expect(outcome(api.deleteTask(TASK_ID))).resolves.toEqual({ ok: true, value: undefined });
  });

  it("signals signed-out on 401 and never retries it", async () => {
    const seen = answers("get", "/api/v1/me", gray(401, "UNAUTHORIZED", "Sign in"));
    const listener = vi.fn();
    const stop = onSignedOut(listener);
    try {
      const e = apiError(await failure(api.me()));
      expect(e.kind).toBe("signed-out");
      expect(e.status).toBe(401);
      expect(seen).toHaveLength(1);
      expect(listener).toHaveBeenCalledTimes(1);
    } finally {
      stop();
    }
  });

  it("keeps the server's message for 403, 404 and 409, and never signals signed-out for 403", async () => {
    const listener = vi.fn();
    const stop = onSignedOut(listener);
    try {
      for (const [status, code, kind] of [
        [403, "UNAUTHORIZED", "forbidden"],
        [404, "NOT_FOUND", "not-found"],
        [409, "CONFLICT", "conflict"],
      ] as const) {
        const seen = answers("get", "/api/v1/me", gray(status, code, `The server's ${status}`));
        const e = apiError(await failure(api.me()));
        expect(e).toMatchObject({ kind, status, code, message: `The server's ${status}` });
        expect(seen).toHaveLength(1);
      }
      expect(listener).not.toHaveBeenCalled();
    } finally {
      stop();
    }
  });

  it("keeps the message and fields of 400 and 405", async () => {
    answers(
      "post",
      "/api/v1/tasks",
      gray(400, "VALIDATION_ERROR", "Invalid request body", {
        fields: { title: ["must not be blank"], due_time: ["needs a due date", "is not HH:MM"] },
      }),
    );
    const e = apiError(await failure(api.createTask({ title: " " })));
    expect(e).toMatchObject({ kind: "validation", status: 400, code: "VALIDATION_ERROR" });
    expect(e.message).toBe("Invalid request body");
    expect(e.fields).toEqual({
      title: ["must not be blank"],
      due_time: ["needs a due date", "is not HH:MM"],
    });

    answers("patch", "/api/v1/me", gray(405, "VALIDATION_ERROR", "Method not allowed"));
    const f = apiError(await failure(api.updateMe({ timezone: "UTC" })));
    expect(f).toMatchObject({ kind: "validation", status: 405, message: "Method not allowed" });
    expect(f.fields).toEqual({});
  });

  it("never retries a 500, and never shows its message", async () => {
    for (const code of ["DATABASE_ERROR", "UNKNOWN_ERROR"] as const) {
      const seen = answers("get", "/api/v1/me", gray(500, code, "pq: relation leaked"));
      const e = apiError(await failure(api.me()));
      expect(e).toMatchObject({ kind: "server", status: 500, code, message: messages.server });
      expect(seen).toHaveLength(1);
    }
  });

  describe("an answer that is not Gray's", () => {
    const MARKER = "<b>BODY-MARKER-QX7</b>";
    type Row = [
      name: string,
      reply: Reply,
      call: "read" | "create",
      kind: ApiError["kind"],
      message: string,
    ];
    const rows: Row[] = [
      ["an HTML 500", page(500, MARKER), "read", "server", messages.server],
      [
        "an HTML 500 to a create",
        page(500, MARKER),
        "create",
        "outcome-unknown",
        messages.outcomeUnknown,
      ],
      [
        "an empty 500",
        () => new HttpResponse(null, { status: 500 }),
        "read",
        "server",
        messages.server,
      ],
      [
        "a 500 that says JSON and is not",
        () =>
          new HttpResponse(MARKER, {
            status: 500,
            headers: { "Content-Type": "application/json" },
          }),
        "read",
        "server",
        messages.server,
      ],
      [
        "JSON that is not the envelope",
        () => HttpResponse.json({ message: MARKER }, { status: 400 }),
        "read",
        "server",
        messages.server,
      ],
      [
        "an envelope with no code",
        () => HttpResponse.json({ error: { code: "", message: MARKER } }, { status: 404 }),
        "read",
        "server",
        messages.server,
      ],
      [
        "an envelope with no message",
        () => HttpResponse.json({ error: { code: "NOT_FOUND" } }, { status: 404 }),
        "read",
        "server",
        messages.server,
      ],
      ["a proxy's HTML 403", page(403, MARKER), "create", "server", messages.server],
      ["a proxy's HTML 429", page(429, MARKER), "create", "busy", messages.busy],
      ["a 200 that is HTML", page(200, MARKER), "read", "server", messages.server],
      [
        "a 200 that is HTML, to a create",
        page(200, MARKER),
        "create",
        "outcome-unknown",
        messages.outcomeUnknown,
      ],
      [
        "a 200 cut short",
        () =>
          new HttpResponse(`{"title":"${MARKER}`, {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        "read",
        "server",
        messages.server,
      ],
      [
        "an empty 200",
        () =>
          new HttpResponse("", { status: 200, headers: { "Content-Type": "application/json" } }),
        "create",
        "outcome-unknown",
        messages.outcomeUnknown,
      ],
      [
        "a redirect",
        () =>
          new HttpResponse(null, {
            status: 302,
            headers: { Location: "https://elsewhere.invalid/" },
          }),
        "read",
        "server",
        messages.server,
      ],
      [
        "a redirect, to a create",
        () =>
          new HttpResponse(null, {
            status: 302,
            headers: { Location: "https://elsewhere.invalid/" },
          }),
        "create",
        "server",
        messages.server,
      ],
    ];

    it.each(rows)("%s is a fixed message, sent once", async (_name, reply, call, kind, message) => {
      const seen =
        call === "read"
          ? answers("get", "/api/v1/me", reply)
          : answers("post", "/api/v1/tasks", reply);
      const e = apiError(
        await failure(call === "read" ? api.me() : api.createTask({ title: "x" })),
      );
      expect(e.kind).toBe(kind);
      expect(e.message).toBe(message);
      expect(JSON.stringify({ ...e, message: e.message })).not.toContain("MARKER");
      expect(seen).toHaveLength(1);
    });
  });
});

describe("browser session renewal", () => {
  const renew = gray(428, "UNAUTHORIZED", "Renew the browser session", {
    headers: { "Gray-Session": "renew" },
  });
  const unavailable = gray(503, "TIMEOUT", "Sign-in unavailable", {
    headers: { "Gray-Session": "unavailable", "Retry-After": "30" },
  });

  it("one independent check survives a cancelled query and resumes the waiting write", async () => {
    const requests = answers("get", "/api/v1/projects", renew);
    const creates = answers("post", "/api/v1/tasks", renew, ok({ id: TASK_ID }, 201));
    const gates = held("post", "/api/internal/session/renew", noContent);
    const fetches = vi.spyOn(globalThis, "fetch");
    const controller = new AbortController();
    const read = started(api.projects(controller.signal));
    await until(() => gates.length === 1);
    const create = started(api.createTask({ title: "Pay rent" }));
    await until(() => creates.length === 1 && queueForTests().running === 1);
    controller.abort();
    gates[0].resolve();
    expect(await outcome(create)).toEqual({ ok: true, value: { id: TASK_ID } });
    expect(await failure(read)).toMatchObject({ name: "AbortError" });
    expect(requests).toHaveLength(1);
    expect(creates).toHaveLength(2);
    expect(gates).toHaveLength(1);
    const checks = fetches.mock.calls.filter(
      ([input]) => new URL(String(input)).pathname === "/api/internal/session/renew",
    );
    expect(checks[0][1]?.keepalive).toBe(true);
    expect(creates[0].headers.get("Gray-Session")).toBe("defer-renewal");
  });

  it("orders sign-out after an in-flight renewal even without Web Locks", async () => {
    // jsdom has no Web Locks, as on an insecure development origin.
    expect(navigator.locks).toBeUndefined();
    answers("get", "/api/v1/projects", renew);
    const checks = held("post", "/api/internal/session/renew", noContent);
    const logouts = answers("post", "/api/v1/logout", noContent);
    const controller = new AbortController();
    const read = started(api.projects(controller.signal));
    await until(() => checks.length === 1);
    controller.abort();
    const logout = started(api.logout());
    await vi.advanceTimersByTimeAsync(1);
    expect(logouts).toHaveLength(0);
    checks[0].resolve();
    expect(await failure(read)).toMatchObject({ name: "AbortError" });
    expect(await outcome(logout)).toEqual({ ok: true, value: undefined });
    expect(logouts).toHaveLength(1);
  });

  it("waits out refresh backoff and recovers without signing out", async () => {
    const seen = answers("get", "/api/v1/me", unavailable, renew, ok(ME));
    answers("post", "/api/internal/session/renew", noContent);
    const ended = vi.fn();
    const stop = onSignedOut(ended);
    try {
      const read = started(api.me());
      await until(() => seen.length === 1 && idle());
      await vi.advanceTimersByTimeAsync(29_999);
      expect(seen).toHaveLength(1);
      await vi.advanceTimersByTimeAsync(1);
      expect(await outcome(read)).toEqual({ ok: true, value: ME });
      expect(ended).not.toHaveBeenCalled();
    } finally {
      stop();
    }
  });

  it("does not replay a create when renewal was rejected", async () => {
    const creates = answers("post", "/api/v1/tasks", renew);
    answers("post", "/api/internal/session/renew", gray(401, "UNAUTHORIZED", "Sign in"));
    expect(await failure(api.createTask({ title: "x" }))).toMatchObject({ kind: "signed-out" });
    expect(creates).toHaveLength(1);
  });
});

describe("the retry rules", () => {
  it("waits Retry-After and sends BUSY again, once, for any request", async () => {
    const seen = answers("post", "/api/v1/tasks", busy("2"), busy("2"));
    const sends = spyOnSends();
    const sending = started(api.createTask({ title: "Pay rent" }));
    await until(idle); // the first answer is read, and the wait begins
    expect(sends()).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1_999);
    expect(sends()).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(sends()).toHaveLength(2);

    const e = apiError(await failure(sending));
    expect(e).toMatchObject({ kind: "busy", status: 429, code: "BUSY", retriedAfter: "BUSY" });
    expect(e.message).toBe("Too many requests at once; try again");
    expect(seen.map((r) => r.body)).toEqual([
      JSON.stringify({ title: "Pay rent" }),
      JSON.stringify({ title: "Pay rent" }),
    ]);
  });

  it("answers a BUSY create with the second attempt's answer: BUSY means the first did nothing", async () => {
    const created = { id: TASK_ID };
    const seen = answers("post", "/api/v1/tasks", busy(), ok(created, 201));
    await expect(outcome(api.createTask({ title: "x" }))).resolves.toEqual({
      ok: true,
      value: created,
    });
    expect(seen).toHaveLength(2);

    const again = answers(
      "post",
      "/api/v1/tasks",
      busy(),
      gray(404, "NOT_FOUND", "No such project"),
    );
    const e = apiError(await failure(api.createTask({ title: "x", project_id: "p" })));
    expect(e).toMatchObject({
      kind: "not-found",
      message: "No such project",
      retriedAfter: "BUSY",
    });
    expect(again).toHaveLength(2);
  });

  it("retries a read once after TIMEOUT, then is unavailable", async () => {
    const seen = answers("get", "/api/v1/me", timeout, timeout);
    const e = apiError(await failure(api.me()));
    expect(e).toMatchObject({
      kind: "unavailable",
      status: 503,
      code: "TIMEOUT",
      retriedAfter: "TIMEOUT",
      message: messages.unavailable,
    });
    expect(seen).toHaveLength(2);

    const twice = answers("get", "/api/v1/me", timeout, ok(ME));
    await expect(outcome(api.me())).resolves.toEqual({ ok: true, value: ME });
    expect(twice).toHaveLength(2);
  });

  it("retries a PATCH once after TIMEOUT, then its outcome is unknown", async () => {
    const seen = answers("patch", "/api/v1/tasks/:id", timeout, timeout);
    const e = apiError(await failure(api.updateTask(TASK_ID, { title: "x" })));
    expect(e).toMatchObject({ kind: "outcome-unknown", message: messages.outcomeUnknown });
    expect(e.message).toMatch(/may or may not/);
    expect(seen).toHaveLength(2);
  });

  it("never sends a create twice: TIMEOUT is at once outcome-unknown", async () => {
    for (const [method, path, call] of [
      ["post", "/api/v1/tasks", () => api.createTask({ title: "x" })],
      ["post", "/api/v1/tasks/:id/comments", () => api.addComment(TASK_ID, "x")],
      ["post", "/api/v1/tasks/:id/reopen", () => api.reopenTask(TASK_ID)],
      ["post", "/api/v1/tasks/:id/move", () => api.moveTask(TASK_ID, "p")],
      ["delete", "/api/v1/tasks/:id", () => api.deleteTask(TASK_ID)],
      ["post", "/api/v1/logout", () => api.logout()],
      ["delete", "/api/v1/projects/:id", () => api.deleteProject(TASK_ID)],
      ["delete", "/api/v1/labels/:id", () => api.deleteLabel(TASK_ID)],
      ["post", "/api/v1/filters", () => api.createFilter({ name: "x", where: "priority = 1" })],
      ["delete", "/api/v1/filters/:id", () => api.deleteFilter(TASK_ID)],
    ] as const) {
      const seen = answers(method, path, timeout, ok({ id: TASK_ID }));
      const e = apiError(await failure(call()));
      expect(e).toMatchObject({ kind: "outcome-unknown", code: "TIMEOUT", retriedAfter: null });
      expect(seen).toHaveLength(1);
    }
  });

  it("retries a read and a PUT labels once after no answer, but never a comment", async () => {
    const reads = answers("get", "/api/v1/me", noAnswer, ok(ME));
    await expect(outcome(api.me())).resolves.toEqual({ ok: true, value: ME });
    expect(reads).toHaveLength(2);

    const labels = answers("put", "/api/v1/tasks/:id/labels", noAnswer, ok({ id: TASK_ID }));
    await expect(outcome(api.setLabels(TASK_ID, ["l1"]))).resolves.toMatchObject({ ok: true });
    expect(labels).toHaveLength(2);

    const comments = answers("post", "/api/v1/tasks/:id/comments", noAnswer, ok({ id: "c" }));
    const e = apiError(await failure(api.addComment(TASK_ID, "hello")));
    expect(e).toMatchObject({ kind: "outcome-unknown", status: 0, code: null, retriedAfter: null });
    expect(comments).toHaveLength(1);
  });

  it("waits one second before sending again after no answer, and gives up after the second", async () => {
    const seen = answers("get", "/api/v1/me", noAnswer);
    const sends = spyOnSends();
    const sending = started(api.me());
    await until(idle);
    expect(sends()).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(999);
    expect(sends()).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(sends()).toHaveLength(2);
    const e = apiError(await failure(sending));
    expect(e).toMatchObject({ kind: "unavailable", status: 0, retriedAfter: "network" });
    expect(seen).toHaveLength(2);
  });

  it("treats an edge's HTML 502 like TIMEOUT", async () => {
    const reads = answers("get", "/api/v1/me", page(502, "<h1>Bad gateway</h1>"), ok(ME));
    await expect(outcome(api.me())).resolves.toEqual({ ok: true, value: ME });
    expect(reads).toHaveLength(2);

    for (const status of [502, 503, 504]) {
      const twice = answers("get", "/api/v1/me", page(status, "<h1>Down</h1>"));
      const e = apiError(await failure(api.me()));
      expect(e).toMatchObject({
        kind: "unavailable",
        status,
        retriedAfter: "network",
        message: messages.unavailable,
      });
      expect(twice).toHaveLength(2);
    }

    const creates = answers("post", "/api/v1/tasks", page(504, "<h1>Gateway timeout</h1>"));
    const e = apiError(await failure(api.createTask({ title: "x" })));
    expect(e).toMatchObject({ kind: "outcome-unknown", status: 504, retriedAfter: null });
    expect(creates).toHaveLength(1);
  });

  it("sends a request at most twice, whatever the answers", async () => {
    for (const replies of [
      [busy(), busy()],
      [timeout, busy()],
      [busy(), timeout],
      [noAnswer, timeout],
      [timeout, noAnswer],
      [page(502, "x"), page(502, "x")],
    ]) {
      const seen = answers("get", "/api/v1/me", ...replies, ok(ME));
      expect((await outcome(api.me())).ok).toBe(false);
      expect(seen).toHaveLength(2);
    }
  });

  it("calls a write's outcome unknown when its first attempt may have landed and the second is refused", async () => {
    // TIMEOUT, then any refusal: the first attempt may have been applied
    // (the CLI's uncertain, api/internal/cli/task_actions.go).
    for (const second of [
      gray(404, "NOT_FOUND", "Task not found"),
      gray(400, "VALIDATION_ERROR", "Invalid"),
      gray(409, "CONFLICT", "Conflict"),
      busy(),
      gray(500, "DATABASE_ERROR", "x"),
    ]) {
      const seen = answers("patch", "/api/v1/tasks/:id", timeout, second);
      const e = apiError(await failure(api.updateTask(TASK_ID, { title: "x" })));
      expect(e).toMatchObject({
        kind: "outcome-unknown",
        retriedAfter: "TIMEOUT",
        message: messages.outcomeUnknown,
      });
      expect(seen).toHaveLength(2);
    }
    const afterNoAnswer = answers(
      "put",
      "/api/v1/tasks/:id/labels",
      noAnswer,
      gray(404, "NOT_FOUND", "Task not found"),
    );
    const e = apiError(await failure(api.setLabels(TASK_ID, [])));
    expect(e).toMatchObject({ kind: "outcome-unknown", retriedAfter: "network" });
    expect(afterNoAnswer).toHaveLength(2);

    // A read changes nothing: its second answer is simply the answer.
    answers("get", "/api/v1/tasks/:id", timeout, gray(404, "NOT_FOUND", "Task not found"));
    const r = apiError(await failure(api.task(TASK_ID)));
    expect(r).toMatchObject({
      kind: "not-found",
      message: "Task not found",
      retriedAfter: "TIMEOUT",
    });
  });

  it("holds no slot while waiting to retry", async () => {
    const seen = answers("get", "/api/v1/projects", busy("5"), busy("5"), busy("5"), ok([]));
    const sends = spyOnSends();
    const waiting = [1, 2, 3].map(() => started(api.projects()));
    await until(() => idle() && seen.length === 3); // three answered BUSY, and waiting

    const me = answers("get", "/api/v1/me", ok(ME));
    const fourth = started(api.me());
    expect(sends()).toEqual([...Array(3).fill("/api/v1/projects"), "/api/v1/me"]);
    await expect(outcome(fourth)).resolves.toEqual({ ok: true, value: ME });
    expect(me).toHaveLength(1);
    expect(seen).toHaveLength(3);

    for (const p of waiting) await expect(outcome(p)).resolves.toEqual({ ok: true, value: [] });
    expect(seen).toHaveLength(6);
  });

  it("gives up on an attempt after 30 seconds without an answer, as the CLI does", async () => {
    const reads = held("get", "/api/v1/me", ok(ME));
    const sends = spyOnSends();
    const start = Date.now();
    const sending = started(api.me());
    await vi.advanceTimersByTimeAsync(29_999);
    expect(reads).toHaveLength(1);
    expect(queueForTests().running).toBe(1);
    await vi.advanceTimersByTimeAsync(1);
    // Given up as no answer: a read is sent again a second later.
    await until(() => sends().length === 2);
    expect(Date.now() - start).toBe(31_000);
    expect(apiError(await failure(sending))).toMatchObject({
      kind: "unavailable",
      retriedAfter: "network",
    });
    expect(Date.now() - start).toBe(61_000);
    for (const gate of reads) gate.resolve();

    const creates = held("post", "/api/v1/tasks", ok({ id: TASK_ID }));
    const e = apiError(await failure(api.createTask({ title: "x" })));
    expect(e).toMatchObject({ kind: "outcome-unknown", status: 0 });
    expect(creates).toHaveLength(1);
    for (const gate of creates) gate.resolve();
  });
});

describe("the request cap", () => {
  it("keeps at most three in flight, and sends the rest in order", async () => {
    const gates = new Map<string, Deferred>();
    server.use(
      http.get("/api/v1/tasks/:id", async ({ params }) => {
        const gate = deferred();
        gates.set(String(params.id), gate);
        await gate.promise;
        return HttpResponse.json({ id: params.id });
      }),
    );
    const sends = spyOnSends();
    const path = (id: string) => `/api/v1/tasks/${id}`;
    const results = ["a", "b", "c", "d", "e"].map((id) => started(api.task(id)));
    expect(sends()).toEqual(["a", "b", "c"].map(path));
    expect(queueForTests()).toMatchObject({ running: 3, queued: 2 });
    await until(() => gates.size === 3);

    gates.get("b")!.resolve();
    await until(() => sends().length === 4);
    expect(sends()).toEqual(["a", "b", "c", "d"].map(path));
    expect(queueForTests()).toMatchObject({ running: 3, queued: 1 });
    gates.get("a")!.resolve();
    await until(() => sends().length === 5);
    expect(sends()).toEqual(["a", "b", "c", "d", "e"].map(path));
    expect(queueForTests()).toMatchObject({ running: 3, queued: 0 });

    await until(() => gates.size === 5);
    for (const id of ["c", "d", "e"]) gates.get(id)!.resolve();
    for (const p of results) expect((await outcome(p)).ok).toBe(true);
  });

  it("releases a slot when a request fails, is aborted, or answers what cannot be read", async () => {
    const gates = new Map<string, Deferred>();
    server.use(
      http.post("/api/v1/tasks/:id/comments", async ({ params }) => {
        const id = String(params.id);
        const gate = deferred();
        gates.set(id, gate);
        await gate.promise;
        if (id === "fails") return HttpResponse.error();
        if (id === "garbled")
          return new HttpResponse("{not json", {
            status: 201,
            headers: { "Content-Type": "application/json" },
          });
        return HttpResponse.json({ id });
      }),
      http.get("/api/v1/tasks/:id/comments", async () => {
        await new Promise(() => {}); // never answers; the caller aborts
        return HttpResponse.json([]);
      }),
    );
    const sends = spyOnSends();
    const controller = new AbortController();
    const fails = started(api.addComment("fails", "x"));
    const aborted = started(api.comments("aborted", controller.signal));
    const garbled = started(api.addComment("garbled", "x"));
    const queued = ["q1", "q2", "q3"].map((id) => started(api.addComment(id, "x")));
    const comments = (ids: string[]) => ids.map((id) => `/api/v1/tasks/${id}/comments`);
    expect(sends()).toEqual(comments(["fails", "aborted", "garbled"]));
    await until(() => gates.has("fails") && gates.has("garbled"));

    gates.get("fails")!.resolve(); // no answer: a comment is not sent again
    await until(() => sends().length === 4);
    expect(sends()).toEqual(comments(["fails", "aborted", "garbled", "q1"]));
    controller.abort();
    await until(() => sends().length === 5);
    expect(sends()).toEqual(comments(["fails", "aborted", "garbled", "q1", "q2"]));
    gates.get("garbled")!.resolve(); // JSON that does not parse
    await until(() => sends().length === 6);
    expect(sends()).toEqual(comments(["fails", "aborted", "garbled", "q1", "q2", "q3"]));

    expect(apiError(await failure(fails)).kind).toBe("outcome-unknown");
    expect(await failure(aborted)).toMatchObject({ name: "AbortError" });
    expect(apiError(await failure(garbled)).kind).toBe("outcome-unknown");
    await until(() => ["q1", "q2", "q3"].every((id) => gates.has(id)));
    for (const id of ["q1", "q2", "q3"]) gates.get(id)!.resolve();
    for (const p of queued) expect((await outcome(p)).ok).toBe(true);
  });
});

describe("cancellation", () => {
  it("does not count an abort as a failure", async () => {
    const reads = held("get", "/api/v1/me", ok(ME));
    const controller = new AbortController();
    const reported = vi.fn();
    const stop = reachability.subscribe(reported);
    const sending = started(api.me(controller.signal));
    await until(() => reads.length === 1);
    controller.abort();
    const error = await failure(sending);
    expect(isApiError(error)).toBe(false);
    expect(error).toMatchObject({ name: "AbortError" });
    expect(reads).toHaveLength(1); // not sent again
    expect(reported).not.toHaveBeenCalled();
    stop();
    for (const gate of reads) gate.resolve();
  });

  it("never sends a read aborted while it is queued", async () => {
    const blockers = held("get", "/api/v1/tasks/:id", ok({ id: TASK_ID }));
    const sends = spyOnSends();
    const first = [1, 2, 3].map(() => started(api.task(TASK_ID)));

    const controller = new AbortController();
    const queued = started(api.me(controller.signal));
    expect(queueForTests().queued).toBe(1);
    controller.abort();
    await expect(queued).rejects.toMatchObject({ name: "AbortError" });
    expect(queueForTests().queued).toBe(0);

    await until(() => blockers.length === 3);
    for (const gate of blockers) gate.resolve();
    for (const p of first) expect((await outcome(p)).ok).toBe(true);
    expect(sends()).not.toContain("/api/v1/me");
  });

  it("stops waiting to retry when the caller aborts", async () => {
    answers("get", "/api/v1/me", busy("5"), ok(ME));
    const sends = spyOnSends();
    const controller = new AbortController();
    const sending = started(api.me(controller.signal));
    await until(idle);
    controller.abort();
    await expect(sending).rejects.toMatchObject({ name: "AbortError" });
    await vi.advanceTimersByTimeAsync(10_000);
    expect(sends()).toHaveLength(1);
  });
});

describe("reachability", () => {
  it("reports no answer as unreachable, and any answer of Gray's as reachable", async () => {
    const heard: boolean[] = [];
    const stop = reachability.subscribe((ok) => heard.push(ok));
    try {
      answers("get", "/api/v1/me", noAnswer);
      await failure(api.me());
      expect(reachability.reachable).toBe(false);
      answers("get", "/api/v1/me", gray(404, "NOT_FOUND", "x"));
      await failure(api.me());
      expect(reachability.reachable).toBe(true);
      answers("get", "/api/v1/me", page(502, "x"));
      await failure(api.me());
      expect(reachability.reachable).toBe(false);
      answers("get", "/api/v1/me", ok(ME));
      await outcome(api.me());
      expect(heard).toEqual([false, true, false, true]);
    } finally {
      stop();
    }
  });
});

describe("send", () => {
  it("builds a same-origin URL with each query value that is set", async () => {
    const seen = answers("get", "/api/v1/tasks", ok([]));
    const call: Call = {
      method: "GET",
      path: "/api/v1/tasks",
      query: { where: "a = 1 & b", limit: 5, offset: undefined },
      kind: "read",
    };
    await outcome(send(call));
    expect(seen[0].url.origin).toBe(window.location.origin);
    expect([...seen[0].url.searchParams]).toEqual([
      ["where", "a = 1 & b"],
      ["limit", "5"],
    ]);
  });

  it("refuses, unsent, a path that is not the server's API", async () => {
    for (const path of [
      "//elsewhere.test/api/v1/me",
      "https://elsewhere.test/api/v1/me",
      "/oauth/login",
      "/api/v2/me",
      "api/v1/me",
    ]) {
      await expect(send({ method: "GET", path, kind: "read" })).rejects.toThrow(/not a path/);
    }
  });
});

describe("one account a page", () => {
  const OURS = "AbCdEfGhIjKlMnOpQrStUv";
  const THEIRS = "ZyXwVuTsRqPoNmLkJiHgFe";
  const answerAs = (tag: string | null) =>
    server.use(
      http.get("/api/v1/me", () =>
        HttpResponse.json(ME, { headers: tag === null ? {} : { "Gray-Account": tag } }),
      ),
    );
  const read = () => send({ method: "GET", path: "/api/v1/me", kind: "read" });

  it("hands on an answer of the page's account, or one that names none", async () => {
    setPageTagForTests(OURS);
    answerAs(OURS);
    await expect(outcome(read())).resolves.toEqual({ ok: true, value: ME });
    answerAs(null);
    await expect(outcome(read())).resolves.toEqual({ ok: true, value: ME });
  });

  it("pins writes to the observed account when the page opened without an account cookie", async () => {
    const reload = vi.spyOn(browser, "reload").mockImplementation(() => {});
    answerAs(THEIRS);
    await expect(outcome(read())).resolves.toEqual({ ok: true, value: ME });
    const writes = answers("post", "/api/v1/tasks", ok({ id: TASK_ID }, 201));
    await api.createTask({ title: "Pay rent" });
    expect(writes[0].headers.get("Gray-Account")).toBe(THEIRS);
    expect(reload).not.toHaveBeenCalled();
  });

  it("never hands on another account's answer: the snapshot goes and the page reloads", async () => {
    const reload = vi.spyOn(browser, "reload").mockImplementation(() => {});
    window.localStorage.setItem(SNAPSHOT_KEY, "{}");
    setPageTagForTests(OURS);
    answerAs(THEIRS);
    let settled = false;
    void read().then(
      () => (settled = true),
      () => (settled = true),
    );
    await until(() => reload.mock.calls.length > 0);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(settled).toBe(false);
    expect(reload).toHaveBeenCalledOnce();
    expect(window.localStorage.getItem(SNAPSHOT_KEY)).toBeNull();
  });

  it("reloads at most once in ten seconds; a second is the session's end", async () => {
    const reload = vi.spyOn(browser, "reload").mockImplementation(() => {});
    const signedOut = vi.fn();
    const stop = onSignedOut(signedOut);
    setPageTagForTests(OURS);
    answerAs(THEIRS);
    void read();
    await until(() => reload.mock.calls.length === 1);
    const e = apiError(await failure(read()));
    expect(e.kind).toBe("signed-out");
    expect(signedOut).toHaveBeenCalledOnce();
    expect(reload).toHaveBeenCalledOnce();
    // Ten seconds on, another account's answer reloads again.
    await vi.advanceTimersByTimeAsync(ACCOUNT_RELOAD_MS);
    void read();
    await until(() => reload.mock.calls.length === 2);
    stop();
  });
});
