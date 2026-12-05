import { http, HttpResponse } from "msw";

import type { Label, User } from "@/api/types.gen";
import { nextId, PERSONAL_PROJECT_ID, project, user } from "@/test/fixtures";
import { deferred } from "@/test/http";
import { server } from "@/test/server";

/**
 * Typed entry's world for quick add's tests, after the cases' (typed entry
 * cases, "The world every row assumes"): today is Friday 4 December 2026
 * in the account's America/Chicago, and the account has the projects
 * Personal (the default), Home and Work, with a few labels each.
 */

export const TODAY = "2026-12-04";
export const ZONE = "America/Chicago";

/** The signed-in account, in Chicago on the cases' Friday. */
export function typist(overrides: Partial<User> = {}): User {
  return user({ timezone: ZONE, today: TODAY, ...overrides });
}

export const personal = project({ id: PERSONAL_PROJECT_ID, name: "Personal", is_personal: true });
export const home = project({ name: "Home" });
export const work = project({ name: "Work" });
/** A project whose name holds a right-to-left override (U+202E), which must not reorder a sentence it is in. */
export const reversed = project({ name: "Ho\u202eme" });

function label(projectId: string, name: string): Label {
  return {
    id: nextId(),
    project_id: projectId,
    name,
    created_at: "2026-12-01T12:00:00Z",
    updated_at: "2026-12-01T12:00:00Z",
  };
}

export const errand = label(personal.id, "errand");
export const health = label(personal.id, "health");
export const plumbing = label(home.id, "plumbing");
export const deep = label(work.id, "deep");

const labelsOf: Record<string, Label[]> = {
  [personal.id]: [errand, health],
  [home.id]: [plumbing],
  [work.id]: [deep],
  [reversed.id]: [],
};

/**
 * A text matcher for a whole sentence whose names and typed words are in
 * <bdi> elements of their own: the innermost element shown whose text is
 * text (the field's hidden description says it too).
 */
export function sentence(text: string) {
  return (_: string, el: Element | null) =>
    el !== null &&
    el.textContent === text &&
    el.closest("[hidden]") === null &&
    ![...el.children].some((child) => child.textContent === text);
}

/** How serveWorld answers a list: at once, held until released, or with the server's 500. */
type Answer = "now" | "hold" | "fail";

/**
 * Serves the projects and each project's labels, recording each request
 * ("projects", "labels:<project id>") in order. A held list answers once
 * released; release everything a test holds before it ends.
 */
export function serveWorld(options: { projects?: Answer; labels?: Answer } = {}) {
  const requests: string[] = [];
  const projectsHeld = deferred();
  const labelsHeld = deferred();
  const reply = async (answer: Answer | undefined, held: Promise<void>, body: unknown) => {
    if (answer === "hold") await held;
    if (answer === "fail") {
      return HttpResponse.json(
        { error: { code: "DATABASE_ERROR", message: "The database refused the request" } },
        { status: 500 },
      );
    }
    return HttpResponse.json(body as never);
  };
  server.use(
    http.get("/api/v1/projects", () => {
      requests.push("projects");
      return reply(options.projects, projectsHeld.promise, [personal, home, work, reversed]);
    }),
    http.get("/api/v1/projects/:id/labels", ({ params }) => {
      requests.push(`labels:${String(params.id)}`);
      return reply(options.labels, labelsHeld.promise, labelsOf[String(params.id)] ?? []);
    }),
  );
  return {
    requests,
    releaseProjects: () => projectsHeld.resolve(),
    releaseLabels: () => labelsHeld.resolve(),
  };
}
