import { http, HttpResponse } from "msw";

import { ApiError } from "@/api/errors";
import { createApiClients } from "@/api/query-client";
import type { ErrorReport } from "@/api/types.gen";
import {
  installErrorReports,
  NOT_AN_ERROR_REJECTION,
  NOT_AN_ERROR_THROWN,
  PER_MINUTE,
  PER_PAGE,
  reportError,
  resetErrorReportsForTests,
} from "@/lib/error-reports";
import { answers, gray, noContent, until, type Seen } from "@/test/http";
import { setMedia } from "@/test/media";
import { publicConfig, server } from "@/test/server";

const HEX32 = /^[0-9a-f]{32}$/;

let uninstall: () => void = () => {};

beforeEach(() => {
  vi.useFakeTimers();
  resetErrorReportsForTests();
});

afterEach(() => {
  uninstall();
  resetErrorReportsForTests();
  window.history.replaceState(null, "", "/");
});

/** Reports on (or off), installed on the window, with the errors route answering reply. */
function setup({ on = true, reply = noContent } = {}) {
  const configs = answers("get", "/api/v1/config", () => HttpResponse.json(publicConfig(on)));
  const sent = answers("post", "/api/internal/errors", reply);
  const { queryClient } = createApiClients();
  uninstall = installErrorReports(window, queryClient);
  return { configs, sent };
}

const bodies = (sent: Seen[]) => sent.map((s) => JSON.parse(s.body) as ErrorReport);

/** Runs the clock until what is on its way has landed. */
async function drain() {
  let n = 0;
  await until(() => ++n > 50);
}

/** An Error whose stack names one frame, of its own. */
function errorAt(message: string, frame: string, name = "TypeError"): Error {
  const e = new Error(message);
  e.name = name;
  e.stack = `${name}: ${message}\n    at ${frame} (http://localhost/assets/index-3f9a.js:1:42)`;
  return e;
}

describe("a report", () => {
  it("sends the error's name, message and stack, the screen, the layout and the reference", async () => {
    const { sent } = setup();
    setMedia({ phone: true });
    window.history.replaceState(null, "", "/task/0f000000-0000-4000-8000-000000000002");
    const e = errorAt("x is undefined", "render");
    const reference = reportError(e, "render");
    expect(reference).toMatch(HEX32);
    await until(() => sent.length === 1);
    expect(bodies(sent)).toEqual([
      {
        kind: "render",
        name: "TypeError",
        message: "x is undefined",
        stack: e.stack,
        screen: "/task/:id",
        layout: "phone",
        reference,
      },
    ]);
    expect(sent[0].headers.get("Content-Type")).toBe("application/json");
  });

  it("reads nothing of an error but its name, message and stack: never its cause", async () => {
    const { sent } = setup();
    const e = errorAt("boom", "f");
    Object.assign(e, { title: "TITLE-SENTINEL", detail: { where: "WHERE-SENTINEL" } });
    (e as Error & { cause: unknown }).cause = new Error("CAUSE-SENTINEL");
    reportError(e, "error");
    await until(() => sent.length === 1);
    expect(sent[0].body).not.toMatch(/SENTINEL/);
    expect(Object.keys(bodies(sent)[0]).sort()).toEqual(
      ["kind", "layout", "message", "name", "reference", "screen", "stack"].sort(),
    );
  });

  it.each<[string, unknown]>([
    ["a string", "SECRET-SENTINEL"],
    ["an object", { message: "SECRET-SENTINEL" }],
    ["undefined", undefined],
    ["null", null],
  ])("says, in fixed words, that a rejection's value, %s, is not an Error", async (_, value) => {
    const { sent } = setup();
    expect(reportError(value, "rejection")).toMatch(HEX32);
    await until(() => sent.length === 1);
    expect(bodies(sent)[0]).toMatchObject({
      kind: "rejection",
      name: "Error",
      message: NOT_AN_ERROR_REJECTION,
      stack: "",
    });
    expect(sent[0].body).not.toMatch(/SENTINEL/);
  });

  it("bounds the name, the message and the stack", async () => {
    const { sent } = setup();
    const e = new Error("m".repeat(5_000));
    e.name = "N".repeat(100);
    e.stack = "s".repeat(20_000);
    reportError(e, "error");
    await until(() => sent.length === 1);
    const b = bodies(sent)[0];
    expect([b.name.length, b.message.length, b.stack.length]).toEqual([64, 1_000, 8_000]);
  });

  it.each<[string, unknown]>([
    [
      "the client's ApiError",
      new ApiError("server", "Something went wrong.", 500, "DATABASE_ERROR"),
    ],
    ["an abort", new DOMException("The user aborted a request.", "AbortError")],
  ])("is never made of %s", async (_, err) => {
    const { sent, configs } = setup();
    expect(reportError(err, "rejection")).toBeNull();
    await drain();
    expect(sent).toHaveLength(0);
    expect(configs).toHaveLength(0);
  });

  it("is swallowed when it cannot be sent: nothing shown, nothing thrown", async () => {
    const { sent } = setup({
      reply: gray(503, "UNKNOWN_ERROR", "Reports are turned off on this server."),
    });
    reportError(errorAt("boom", "f"), "error");
    await until(() => sent.length === 1);
    await drain();
    // Sent once: never again by itself.
    expect(sent).toHaveLength(1);
  });
});

describe("the config", () => {
  it("is asked for once, and nothing is sent while it says reports are off", async () => {
    const { sent, configs } = setup({ on: false });
    reportError(errorAt("one", "a"), "error");
    reportError(errorAt("two", "b"), "error");
    await drain();
    expect(configs).toHaveLength(1);
    expect(sent).toHaveLength(0);
  });

  it("is asked for once while reports are on", async () => {
    const { sent, configs } = setup();
    reportError(errorAt("one", "a"), "error");
    reportError(errorAt("two", "b"), "error");
    await until(() => sent.length === 2);
    expect(configs).toHaveLength(1);
  });

  it("is read from the query client's cache when the page has it", async () => {
    const configs = answers("get", "/api/v1/config", () => HttpResponse.json(publicConfig(true)));
    const sent = answers("post", "/api/internal/errors", noContent);
    const { queryClient } = createApiClients();
    queryClient.setQueryData(["config"], publicConfig(true));
    uninstall = installErrorReports(window, queryClient);
    reportError(errorAt("one", "a"), "error");
    await until(() => sent.length === 1);
    expect(configs).toHaveLength(0);
  });

  it("sends nothing before the app installs the reports", async () => {
    const seen: string[] = [];
    server.use(
      http.all("/api/*", ({ request }) => {
        seen.push(request.url);
        return new HttpResponse(null, { status: 204 });
      }),
    );
    expect(reportError(errorAt("one", "a"), "render")).toMatch(HEX32);
    await drain();
    expect(seen).toEqual([]);
  });
});

describe("the caps", () => {
  it("sends one error once a page, and gives the reference it was sent with", async () => {
    const { sent } = setup();
    const first = reportError(errorAt("same", "f"), "error");
    const again = reportError(errorAt("same", "f"), "render");
    await until(() => sent.length === 1);
    await drain();
    expect(sent).toHaveLength(1);
    expect(again).toBe(first);
    // Another frame is another error.
    reportError(errorAt("same", "g"), "error");
    await until(() => sent.length === 2);
  });

  it(`sends at most ${PER_MINUTE} a minute and ${PER_PAGE} in all`, async () => {
    const { sent } = setup();
    let n = 0;
    const burst = (count: number) => {
      for (let i = 0; i < count; i++) reportError(errorAt(`error ${n++}`, "f"), "error");
    };
    burst(PER_MINUTE + 3);
    await drain();
    expect(sent).toHaveLength(PER_MINUTE);

    for (let minute = 1; minute <= 6; minute++) {
      await vi.advanceTimersByTimeAsync(60_000);
      burst(PER_MINUTE + 3);
      await drain();
    }
    expect(sent).toHaveLength(PER_PAGE);
    expect(new Set(bodies(sent).map((b) => b.message)).size).toBe(PER_PAGE);
  });
});

describe("the window's listeners", () => {
  it("report an uncaught error and an unhandled rejection", async () => {
    const { sent } = setup();
    window.dispatchEvent(
      new ErrorEvent("error", { error: errorAt("uncaught", "f"), message: "uncaught" }),
    );
    const rejection = new Event("unhandledrejection");
    Object.assign(rejection, { reason: errorAt("rejected", "g", "RangeError") });
    window.dispatchEvent(rejection);
    await until(() => sent.length === 2);
    expect(bodies(sent).map((b) => [b.kind, b.name, b.message])).toEqual([
      ["error", "TypeError", "uncaught"],
      ["rejection", "RangeError", "rejected"],
    ]);
  });

  it("say, in fixed words, that a thrown value is not an Error, and never quote it", async () => {
    const { sent } = setup();
    window.dispatchEvent(
      new ErrorEvent("error", { error: "SECRET-SENTINEL", message: "SECRET-SENTINEL" }),
    );
    await until(() => sent.length === 1);
    expect(bodies(sent)[0]).toMatchObject({
      kind: "error",
      name: "Error",
      message: NOT_AN_ERROR_THROWN,
    });
    expect(sent[0].body).not.toMatch(/SENTINEL/);
  });

  it("stop listening once uninstalled", async () => {
    const { sent } = setup();
    uninstall();
    // A rejection: Vitest takes an error event no listener of the page's
    // hears for the test's own uncaught error.
    const rejection = new Event("unhandledrejection");
    Object.assign(rejection, { reason: errorAt("late", "f") });
    window.dispatchEvent(rejection);
    await drain();
    expect(sent).toHaveLength(0);
  });
});
