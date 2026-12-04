import { ApiError, messages, type FailureKind } from "@/api/errors";
import {
  describeFailure,
  messageOf,
  NOT_FOUND_MESSAGE,
  report,
  UNEXPECTED_MESSAGE,
} from "@/lib/report";
import { subscribeToToasts, toast } from "@/ui/toast-store";

const fail = (kind: FailureKind, message = "The server's own words", fields = {}) =>
  new ApiError(kind, message, 400, null, fields);

/** Every toast shown while f runs. */
function shown(f: () => void) {
  const show = vi.spyOn(toast, "show");
  f();
  return show.mock.calls.map(([t]) => t);
}

describe("describeFailure", () => {
  it.each([
    ["validation", { title: "The server's own words" }],
    ["conflict", { title: "The server's own words" }],
    ["forbidden", { title: "The server's own words" }],
    ["not-found", { title: "That task was deleted, or the link is out of date." }],
    ["busy", { title: "Gray is busy; try again in a moment." }],
    [
      "outcome-unknown",
      { title: "Gray didn't confirm it; the task may or may not have been completed." },
    ],
    ["unavailable", { title: "Gray can't be reached right now." }],
    ["server", { title: "Something went wrong on Gray's side." }],
  ] as const)("%s is %j", (kind, want) => {
    expect(describeFailure(fail(kind), "completed")).toEqual(want);
  });

  it("is nothing for signed-out: the screen changes instead", () => {
    expect(describeFailure(fail("signed-out"), "completed")).toBeNull();
  });

  it("names what may or may not have been done, and to what", () => {
    expect(describeFailure(fail("outcome-unknown"), "added", "the comment")).toEqual({
      title: "Gray didn't confirm it; the comment may or may not have been added.",
    });
  });

  it("never shows the message of a server error, busy or unavailable answer", () => {
    for (const kind of ["server", "busy", "unavailable", "not-found", "outcome-unknown"] as const) {
      const t = describeFailure(fail(kind, "<secret body of a proxy page>"), "moved");
      expect(JSON.stringify(t)).not.toContain("secret");
    }
  });

  it("adds a validation's field messages to the server's", () => {
    const err = fail("validation", "Invalid request", {
      timezone: ["not a recognised timezone"],
      due_date: ["a due date is required", "must be a date"],
    });
    expect(describeFailure(err, "saved")).toEqual({
      title: "Invalid request",
      description:
        "timezone: not a recognised timezone. due date: a due date is required; must be a date.",
    });
  });

  it("is a fixed message for anything that is not the client's error, never its text", () => {
    expect(describeFailure(new Error("TypeError: x is undefined at <file>"), "saved")).toEqual({
      title: UNEXPECTED_MESSAGE,
    });
    expect(describeFailure("a string", "saved")).toEqual({ title: UNEXPECTED_MESSAGE });
  });

  it("is nothing for the caller's own cancellation", () => {
    expect(describeFailure(new DOMException("Aborted", "AbortError"), "saved")).toBeNull();
  });
});

describe("messageOf", () => {
  it.each([
    ["validation", "The server's own words"],
    ["conflict", "The server's own words"],
    ["forbidden", "The server's own words"],
    ["not-found", NOT_FOUND_MESSAGE],
    ["busy", messages.busy],
    ["outcome-unknown", messages.outcomeUnknown],
    ["unavailable", messages.unavailable],
    ["server", messages.server],
    ["signed-out", messages.signedOut],
  ] as const)("%s is %j", (kind, want) => {
    expect(messageOf(fail(kind))).toBe(want);
  });

  it("is the first field message of a validation that has one", () => {
    const err = fail("validation", "Invalid request", { timezone: ["not a recognised timezone"] });
    expect(messageOf(err)).toBe("not a recognised timezone");
  });

  it("is a fixed message for anything else", () => {
    expect(messageOf(new Error("internal detail"))).toBe(UNEXPECTED_MESSAGE);
  });
});

describe("report", () => {
  const gate = () => ({ invalidateLists: vi.fn() });

  it.each(["outcome-unknown", "not-found", "server"] as const)(
    "shows %s and refetches the lists through the gate",
    (kind) => {
      const g = gate();
      const toasts = shown(() => report(fail(kind), "deleted", g));
      expect(toasts).toEqual([describeFailure(fail(kind), "deleted")]);
      expect(g.invalidateLists).toHaveBeenCalledTimes(1);
    },
  );

  it.each(["validation", "conflict", "forbidden", "busy", "unavailable"] as const)(
    "shows %s and refetches nothing",
    (kind) => {
      const g = gate();
      const toasts = shown(() => report(fail(kind), "deleted", g));
      expect(toasts).toHaveLength(1);
      expect(g.invalidateLists).not.toHaveBeenCalled();
    },
  );

  it("shows nothing for signed-out", () => {
    const g = gate();
    expect(shown(() => report(fail("signed-out"), "deleted", g))).toEqual([]);
    expect(g.invalidateLists).not.toHaveBeenCalled();
  });

  it("returns the toast's id, for a caller that updates it", () => {
    const seen: string[] = [];
    const stop = subscribeToToasts(() => seen.push("changed"));
    const id = report(fail("conflict"), "moved", gate());
    stop();
    expect(id).toMatch(/^toast-/);
    expect(seen).toEqual(["changed"]);
    expect(report(fail("signed-out"), "moved", gate())).toBeNull();
  });
});
