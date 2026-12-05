import { act, screen, within } from "@testing-library/react";
import { http, HttpResponse, type HttpHandler } from "msw";
import { useLocation } from "react-router";

import { keys } from "@/api/keys";
import type {
  FilterValidation,
  Label,
  OpenCount,
  Project,
  SavedFilter,
  User,
} from "@/api/types.gen";
import { ManageScreen } from "@/features/manage/manage-screen";
import { byCodePoint, byNameThenId } from "@/lib/order";
import { nameKey } from "@/lib/typed/typed";
import { home, user as makeUser } from "@/test/fixtures";
import { deferred, gray, type Deferred, type Reply, type Seen } from "@/test/http";
import { renderWithProviders, type Layout } from "@/test/render";
import { server } from "@/test/server";
import { screenUser, settle, settleSteps } from "@/test/task-panel";
import { ToastProbe } from "@/test/task-pieces";

/**
 * For the Manage screen's tests: a server holding the caller's projects,
 * every project's live labels, the saved filters and the Overview's open
 * counts, answering every read and write Manage makes as ops answers it.
 * Every request is recorded in order (log); hold(write) keeps each such
 * request waiting until release(write); refuseNext(write, reply) answers
 * the next one with reply instead. A label's name is free among its
 * project's live labels ignoring case (the label-case design), and a
 * refusal names the label that has it, as ops' labelNameTaken does; a
 * filter's name exactly ("already in use").
 */

export type ManageWrite =
  | "POST projects"
  | "PATCH project"
  | "DELETE project"
  | "POST labels"
  | "PATCH label"
  | "DELETE label"
  | "POST filters"
  | "PATCH filter"
  | "DELETE filter";

export type ManageServerOptions = {
  projects: Project[];
  labels?: Label[];
  filters?: SavedFilter[];
  /** The Overview's open counts; a project left out has none. */
  counts?: OpenCount[];
  me?: User;
};

const CREATED = "2026-12-03T09:30:00Z";
let serial = 0;
const fresh = (prefix: string) => {
  serial += 1;
  return `${prefix}-0000-4000-8000-${String(serial).padStart(12, "0")}`;
};

/** ops' labelNameTaken: the label that has the name, ignoring case, as it is spelled. */
export const labelNameTakenOnServer = (existing: string) =>
  `a label named ${JSON.stringify(existing)} already exists in this project`;

const notFound = gray(404, "NOT_FOUND", "Not found");

export function fakeManageServer(options: ManageServerOptions) {
  let projects = [...options.projects];
  let labels = [...(options.labels ?? [])];
  let filters = [...(options.filters ?? [])];
  const counts = [...(options.counts ?? [])];
  const me = options.me ?? makeUser();
  const log: Seen[] = [];
  const holds = new Map<ManageWrite, Deferred>();
  const refusals = new Map<ManageWrite, Reply[]>();

  const record = async (request: Request): Promise<Seen> => {
    const seen = {
      method: request.method,
      url: new URL(request.url),
      headers: request.headers,
      body: await request.text(),
    };
    log.push(seen);
    return seen;
  };
  const turn = async (write: ManageWrite): Promise<Reply | undefined> => {
    const hold = holds.get(write);
    if (hold) await hold.promise;
    return refusals.get(write)?.shift();
  };
  const body = <T,>(seen: Seen) => JSON.parse(seen.body) as T;
  const labelsOf = (projectId: unknown) =>
    labels.filter((l) => l.project_id === projectId).sort(byNameThenId);
  const taken = (projectId: string, name: string, not?: string) =>
    labels.find(
      (l) => l.project_id === projectId && l.id !== not && nameKey(l.name) === nameKey(name),
    );
  const refusedName = (message: string) =>
    gray(400, "VALIDATION_ERROR", "Invalid request", { fields: { name: [message] } })();

  server.use(
    http.get("/api/v1/me", async ({ request }) => {
      await record(request);
      return HttpResponse.json(me);
    }),
    http.get("/api/v1/projects", async ({ request }) => {
      await record(request);
      return HttpResponse.json(projects);
    }),
    http.get("/api/internal/home", async ({ request }) => {
      await record(request);
      const live = counts.filter((c) => projects.some((p) => p.id === c.project_id));
      return HttpResponse.json(home([], { open_counts: live }));
    }),
    http.get("/api/v1/projects/:id/labels", async ({ request, params }) => {
      await record(request);
      if (!projects.some((p) => p.id === params.id)) return notFound();
      return HttpResponse.json(labelsOf(params.id));
    }),
    http.get("/api/v1/filters", async ({ request }) => {
      await record(request);
      return HttpResponse.json([...filters].sort((a, b) => byCodePoint(a.name, b.name)));
    }),
    http.post("/api/v1/filters/validate", async ({ request }) => {
      const seen = await record(request);
      const { where } = body<{ where: string }>(seen);
      const at = where.indexOf("nope");
      const answer: FilterValidation =
        at < 0
          ? { valid: true, error: null }
          : {
              valid: false,
              error: { kind: "parse", message: 'column "nope" does not exist', position: at + 1 },
            };
      return HttpResponse.json(answer);
    }),
    // ops.CreateProject: projects may share a name.
    http.post("/api/v1/projects", async ({ request }) => {
      const seen = await record(request);
      const refusal = await turn("POST projects");
      if (refusal) return refusal();
      const p: Project = {
        id: fresh("9e000000"),
        name: body<{ name: string }>(seen).name.trim(),
        is_personal: false,
        created_at: CREATED,
        updated_at: CREATED,
      };
      projects = [...projects, p];
      return HttpResponse.json(p);
    }),
    http.patch("/api/v1/projects/:id", async ({ request, params }) => {
      const seen = await record(request);
      const refusal = await turn("PATCH project");
      if (refusal) return refusal();
      const p = projects.find((x) => x.id === params.id);
      if (!p) return notFound();
      const renamed = { ...p, name: body<{ name: string }>(seen).name.trim() };
      projects = projects.map((x) => (x.id === p.id ? renamed : x));
      return HttpResponse.json(renamed);
    }),
    http.delete("/api/v1/projects/:id", async ({ request, params }) => {
      await record(request);
      const refusal = await turn("DELETE project");
      if (refusal) return refusal();
      const p = projects.find((x) => x.id === params.id);
      if (!p) return notFound();
      if (p.is_personal) {
        return gray(400, "VALIDATION_ERROR", "The personal project cannot be deleted")();
      }
      projects = projects.filter((x) => x.id !== p.id);
      labels = labels.filter((l) => l.project_id !== p.id);
      return new HttpResponse(null, { status: 204 });
    }),
    http.post("/api/v1/projects/:id/labels", async ({ request, params }) => {
      const seen = await record(request);
      const refusal = await turn("POST labels");
      if (refusal) return refusal();
      const p = projects.find((x) => x.id === params.id);
      if (!p) return notFound();
      const name = body<{ name: string }>(seen).name.trim();
      const other = taken(p.id, name);
      if (other) return refusedName(labelNameTakenOnServer(other.name));
      const made: Label = {
        id: fresh("1abe9000"),
        project_id: p.id,
        name,
        created_at: CREATED,
        updated_at: CREATED,
      };
      labels = [...labels, made];
      return HttpResponse.json(made);
    }),
    http.patch("/api/v1/labels/:id", async ({ request, params }) => {
      const seen = await record(request);
      const refusal = await turn("PATCH label");
      if (refusal) return refusal();
      const l = labels.find((x) => x.id === params.id);
      if (!l) return notFound();
      const name = body<{ name: string }>(seen).name.trim();
      const other = taken(l.project_id, name, l.id);
      if (other) return refusedName(labelNameTakenOnServer(other.name));
      const renamed = { ...l, name };
      labels = labels.map((x) => (x.id === l.id ? renamed : x));
      return HttpResponse.json(renamed);
    }),
    http.delete("/api/v1/labels/:id", async ({ request, params }) => {
      await record(request);
      const refusal = await turn("DELETE label");
      if (refusal) return refusal();
      if (!labels.some((x) => x.id === params.id)) return notFound();
      labels = labels.filter((x) => x.id !== params.id);
      return new HttpResponse(null, { status: 204 });
    }),
    http.post("/api/v1/filters", async ({ request }) => {
      const seen = await record(request);
      const refusal = await turn("POST filters");
      if (refusal) return refusal();
      const { name, where } = body<{ name: string; where: string }>(seen);
      if (filters.some((f) => f.name === name.trim())) return refusedName("already in use");
      const made: SavedFilter = {
        id: fresh("f1000000"),
        name: name.trim(),
        where,
        position: null,
        created_at: CREATED,
        updated_at: CREATED,
      };
      filters = [...filters, made];
      return HttpResponse.json(made);
    }),
    http.patch("/api/v1/filters/:id", async ({ request, params }) => {
      const seen = await record(request);
      const refusal = await turn("PATCH filter");
      if (refusal) return refusal();
      const f = filters.find((x) => x.id === params.id);
      if (!f) return notFound();
      const changed = { ...f, ...body<{ name?: string; where?: string }>(seen) };
      filters = filters.map((x) => (x.id === f.id ? changed : x));
      return HttpResponse.json(changed);
    }),
    http.delete("/api/v1/filters/:id", async ({ request, params }) => {
      await record(request);
      const refusal = await turn("DELETE filter");
      if (refusal) return refusal();
      if (!filters.some((x) => x.id === params.id)) return notFound();
      filters = filters.filter((x) => x.id !== params.id);
      return new HttpResponse(null, { status: 204 });
    }),
  );

  /** "<METHOD> <path> <body>" for a write, the path from /api/v1 on. */
  const describe = (s: Seen) =>
    [s.method, s.url.pathname.replace(/^\/api\/v1/, ""), s.body]
      .filter((part) => part !== "")
      .join(" ");

  return {
    get projects() {
      return projects;
    },
    set projects(ps: Project[]) {
      projects = ps;
    },
    get labels() {
      return labels;
    },
    set labels(ls: Label[]) {
      labels = ls;
    },
    get filters() {
      return filters;
    },
    set filters(fs: SavedFilter[]) {
      filters = fs;
    },
    log,
    /** The writes, in the order they arrived: "PATCH /projects/<id> {…}". */
    writes: (): string[] =>
      log.filter((s) => s.method !== "GET" && !s.url.pathname.endsWith("/validate")).map(describe),
    /** How many reads of path there have been. */
    reads: (path: string): number =>
      log.filter((s) => s.method === "GET" && s.url.pathname === path).length,
    hold(write: ManageWrite) {
      holds.set(write, deferred());
    },
    release(write: ManageWrite) {
      holds.get(write)?.resolve();
      holds.delete(write);
    },
    refuseNext(write: ManageWrite, reply: Reply) {
      refusals.set(write, [...(refusals.get(write) ?? []), reply]);
    },
  };
}

/** Where the router is, and the address's state: what Manage's links and "Edit…" go to. */
function Where() {
  const location = useLocation();
  return (
    <p data-testid="where">
      {location.pathname}
      {location.state === null ? "" : ` ${JSON.stringify(location.state)}`}
    </p>
  );
}

/** Where the router is now, as Where shows it. */
export const where = () => screen.getByTestId("where").textContent;

/**
 * The Manage screen at /manage against fakeManageServer, inside a main as
 * the shell puts it, with the toasts shown as text; waits until its three
 * lists are read.
 */
export async function renderManage(
  options: ManageServerOptions,
  {
    layout = "desktop",
    handlers = [],
  }: {
    layout?: Layout;
    /** Handlers that answer before the fake server's. */
    handlers?: HttpHandler[];
  } = {},
) {
  const srv = fakeManageServer(options);
  if (handlers.length > 0) server.use(...handlers);
  const view = renderWithProviders(
    <>
      <main aria-label="Tasks">
        <ManageScreen />
      </main>
      <footer>
        <Where />
        <ToastProbe />
      </footer>
    </>,
    { url: "/manage", layout },
  );
  // The three lists, and the Overview's data read alongside for the counts.
  await settle(
    () =>
      screen.queryAllByText(/^Loading/).length === 0 &&
      view.queryClient.getQueryState(keys.home)?.status !== "pending",
  );
  await settleSteps(2);
  return { srv, user: screenUser(), ...view };
}

/**
 * Opens the menu named menu (a ⋮, or a label's chip, by its button's name)
 * and chooses the action named action: a menu item on desktop, a line of
 * the sheet on a phone. The action runs once the menu has closed, which
 * Radix's focus scope tells on a timer of its own: the clock is moved on.
 */
export async function choose(
  user: ReturnType<typeof screenUser>,
  button: string,
  action: string,
): Promise<void> {
  await user.click(screen.getByRole("button", { name: button }));
  const item =
    screen.queryByRole("menuitem", { name: action }) ??
    within(screen.getByRole("dialog")).getByRole("button", { name: action });
  await user.click(item);
  await act(() => vi.advanceTimersByTimeAsync(0));
}
