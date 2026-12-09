import { act, screen } from "@testing-library/react";
import { http, HttpResponse, type HttpHandler } from "msw";
import { useMemo, type ReactNode } from "react";
import { Link, useLocation } from "react-router";

import { useRefetchGate } from "@/api/refetch-gate";
import type {
  Comment,
  DateString,
  Label,
  MoveResult,
  Project,
  Task,
  TaskEvent,
  TaskPatch,
  User,
} from "@/api/types.gen";
import { report, toast, useToasts } from "@/features/task/notices";
import { taskLink } from "@/features/task/task-entry";
import { taskPieces } from "@/features/task/task-pieces";
import { TaskPanelHostProvider, type TaskPanelHost } from "@/features/task/task-host";
import { TaskRoute } from "@/features/task/task-route";
import { applyPatch } from "@/features/task/use-task-edit";
import { nameKey } from "@/lib/typed/typed";
import { answers, deferred, gray, ok, type Deferred, type Reply, type Seen } from "@/test/http";
import { renderWithProviders, type Layout } from "@/test/render";
import { server } from "@/test/server";
import { HomeProbe, screenUser, settle } from "@/test/task-panel";

/**
 * Helpers for the tests of the panel's pieces (task-pieces.ts: labels, project,
 * the actions and the comments): a fake server that holds one task, its
 * projects, labels, history and comments and answers as Gray does, and the
 * panel rendered as the shell will render it, with the pieces in its host
 * and the toasts shown as text.
 */

/** The task's writes, by method and route: what hold and refuseNext name. */
export type Write =
  | "PATCH"
  | "PUT labels"
  | "POST move"
  | "POST skip"
  | "POST reopen"
  | "DELETE"
  | "POST comments"
  // The creates the pickers send: POST /projects, POST /projects/:id/labels.
  | "POST projects"
  | "POST project labels";

export type PanelServerOptions = {
  /** The caller's projects, the task's own among them. */
  projects?: Project[];
  /** The live labels of every project. */
  labels?: Label[];
  comments?: Comment[];
  /** The task's history, newest first. */
  events?: TaskEvent[];
  /** Where a skip moves the due date; without it a skip is refused, the rule having no later occurrence. */
  skipTo?: DateString;
};

const CREATED = "2026-12-01T12:00:00Z";
let serial = 0;

/** A label of project, named name. */
export function label(name: string, project: Pick<Project, "id">): Label {
  serial += 1;
  return {
    id: `1abe1000-0000-4000-8000-${String(serial).padStart(12, "0")}`,
    project_id: project.id,
    name,
    created_at: CREATED,
    updated_at: CREATED,
  };
}

/** A comment on t. */
export function comment(
  t: Pick<Task, "id">,
  overrides: Partial<Comment> & { body: string },
): Comment {
  serial += 1;
  return {
    id: `c0bbe000-0000-4000-8000-${String(serial).padStart(12, "0")}`,
    task_id: t.id,
    author_id: overrides.author_id ?? "0f000000-0000-4000-8000-000000000001",
    created_at: CREATED,
    updated_at: CREATED,
    ...overrides,
  };
}

/** An event of t's history. */
export function event(
  t: Pick<Task, "id">,
  overrides: Pick<TaskEvent, "kind" | "occurred_at"> & Partial<TaskEvent>,
): TaskEvent {
  serial += 1;
  return {
    id: `e0e00000-0000-4000-8000-${String(serial).padStart(12, "0")}`,
    task_id: t.id,
    actor_id: "0f000000-0000-4000-8000-000000000001",
    occurrence_date: null,
    ...overrides,
  };
}

/** The server's messages the pieces meet (api/internal/ops). */
export const SERVER = {
  guard: "This occurrence was already completed or the task has changed",
  noLater:
    "This task's rule has no later occurrence to skip to; complete or delete the task instead",
  notCompleted: "Nothing to undo: the task is not completed",
  editedAfter: "This task was edited after it was completed; reopen is no longer possible",
  labelNotInProject: "a label must belong to the task's project",
  tooManyLabels: "a task may have at most 50 labels",
  // ops' labelNameTaken: the label the name clashes with, ignoring case, as
  // it is spelled, quoted as Go's %q quotes it (JSON.stringify quotes the
  // tests' plain names alike).
  labelNameTaken: (existing: string) =>
    `a label named ${JSON.stringify(existing)} already exists in this project`,
  // api/internal/rules, DateShortcutNameMessage.
  dateShortcutName:
    "a label cannot be named like a date shortcut, such as 3d or 2w (digits and then d, w, m or y)",
} as const;

const notFound = gray(404, "NOT_FOUND", "Not found");

/** a before b as Postgres orders text under C.UTF-8: by code point. */
function byCodePoint(a: string, b: string): number {
  const x = [...a];
  const y = [...b];
  for (let i = 0; i < Math.min(x.length, y.length); i++) {
    const d = x[i].codePointAt(0)! - y[i].codePointAt(0)!;
    if (d !== 0) return d;
  }
  return x.length - y.length;
}

/**
 * A server holding one task and the signed-in user, and what the panel's
 * pieces read and write: GET /me, /projects, /projects/:id/labels, the task,
 * its events and its comments; PATCH, PUT labels, move, skip, reopen,
 * DELETE and POST comments, and the pickers' POST /projects and POST
 * /projects/:id/labels, each answered as ops answers it. Every request
 * is recorded in order (log); hold(write) keeps each such request waiting
 * until release(write); refuseNext(write, reply) answers the next one with
 * reply instead.
 */
export function fakePanelServer(initial: Task, me: User, options: PanelServerOptions = {}) {
  let task: Task | null = initial;
  let stamp = 0;
  let projects = options.projects ?? [];
  let labels = options.labels ?? [];
  const comments = [...(options.comments ?? [])];
  const events = [...(options.events ?? [])];
  const log: Seen[] = [];
  const holds = new Map<Write, Deferred>();
  const refusals = new Map<Write, Reply[]>();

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
  const touch = (t: Task): Task => {
    stamp += 1;
    const at = new Date(Date.UTC(2026, 11, 3, 9, 0, stamp)).toISOString().replace(".000", "");
    return { ...t, updated_at: at };
  };
  /** Waits while write is held, then gives the refusal queued for it, if any. */
  const turn = async (write: Write): Promise<Reply | undefined> => {
    const hold = holds.get(write);
    if (hold) await hold.promise;
    return refusals.get(write)?.shift();
  };
  const ours = (id: unknown) => task !== null && id === task.id;

  server.use(
    http.get("/api/v1/me", async ({ request }) => {
      await record(request);
      return HttpResponse.json(me);
    }),
    http.get("/api/v1/projects", async ({ request }) => {
      await record(request);
      return HttpResponse.json(projects);
    }),
    http.get("/api/v1/projects/:id/labels", async ({ request, params }) => {
      await record(request);
      if (!projects.some((p) => p.id === params.id)) return notFound();
      return HttpResponse.json(
        labels
          .filter((l) => l.project_id === params.id)
          .sort((a, b) => byCodePoint(a.name, b.name) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0)),
      );
    }),
    // ops.CreateProject: the name trimmed; projects may share one.
    http.post("/api/v1/projects", async ({ request }) => {
      const seen = await record(request);
      const refusal = await turn("POST projects");
      if (refusal) return refusal();
      serial += 1;
      const p: Project = {
        id: `9e000000-0000-4000-8000-${String(serial).padStart(12, "0")}`,
        name: (JSON.parse(seen.body) as { name: string }).name.trim(),
        is_personal: false,
        created_at: "2026-12-03T09:30:00Z",
        updated_at: "2026-12-03T09:30:00Z",
      };
      projects = [...projects, p];
      return HttpResponse.json(p);
    }),
    // ops.CreateLabel: in a project of the caller's, its name free among
    // the project's live labels ignoring case, as typed entry compares
    // names (nameKey; labels_project_id_folded_name_live_key), and a
    // refusal names the label that has it.
    http.post("/api/v1/projects/:id/labels", async ({ request, params }) => {
      const seen = await record(request);
      const refusal = await turn("POST project labels");
      if (refusal) return refusal();
      const project = projects.find((p) => p.id === params.id);
      if (project === undefined) return notFound();
      const name = (JSON.parse(seen.body) as { name: string }).name.trim();
      const taken = labels.find(
        (l) => l.project_id === project.id && nameKey(l.name) === nameKey(name),
      );
      if (taken !== undefined) {
        return gray(400, "VALIDATION_ERROR", "Invalid request", {
          fields: { name: [SERVER.labelNameTaken(taken.name)] },
        })();
      }
      const made = label(name, project);
      labels = [...labels, made];
      return HttpResponse.json(made);
    }),
    http.get("/api/v1/tasks/:id", async ({ request, params }) => {
      await record(request);
      return ours(params.id) ? HttpResponse.json(task) : notFound();
    }),
    http.get("/api/v1/tasks/:id/events", async ({ request, params }) => {
      const seen = await record(request);
      if (!ours(params.id)) return notFound();
      const limit = Number(seen.url.searchParams.get("limit") ?? "200");
      return HttpResponse.json(events.slice(0, limit));
    }),
    http.get("/api/v1/tasks/:id/comments", async ({ request, params }) => {
      await record(request);
      return ours(params.id) ? HttpResponse.json(comments) : notFound();
    }),
    http.patch("/api/v1/tasks/:id", async ({ request, params }) => {
      const seen = await record(request);
      const refusal = await turn("PATCH");
      if (refusal) return refusal();
      if (!ours(params.id) || task === null) return notFound();
      task = touch(applyPatch(task, JSON.parse(seen.body) as TaskPatch));
      return HttpResponse.json(task);
    }),
    http.put("/api/v1/tasks/:id/labels", async ({ request, params }) => {
      const seen = await record(request);
      const refusal = await turn("PUT labels");
      if (refusal) return refusal();
      if (!ours(params.id) || task === null) return notFound();
      const ids = [...new Set((JSON.parse(seen.body) as { label_ids: string[] }).label_ids)];
      if (ids.length > 50) {
        return gray(400, "VALIDATION_ERROR", "Invalid request", {
          fields: { label_ids: [SERVER.tooManyLabels] },
        })();
      }
      const project = task.project_id;
      const chosen = ids.map((id) => labels.find((l) => l.id === id && l.project_id === project));
      if (chosen.some((l) => l === undefined)) {
        return gray(400, "VALIDATION_ERROR", "Invalid request", {
          fields: { label_ids: [SERVER.labelNotInProject] },
        })();
      }
      const sorted = (chosen as Label[]).sort(
        (a, b) => byCodePoint(a.name, b.name) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0),
      );
      task = touch({
        ...task,
        label_ids: sorted.map((l) => l.id),
        labels: sorted.map((l) => l.name),
      });
      return HttpResponse.json(task);
    }),
    http.post("/api/v1/tasks/:id/move", async ({ request, params }) => {
      const seen = await record(request);
      const refusal = await turn("POST move");
      if (refusal) return refusal();
      if (!ours(params.id) || task === null) return notFound();
      const { project_id } = JSON.parse(seen.body) as { project_id: string };
      const to = projects.find((p) => p.id === project_id);
      if (to === undefined) return notFound();
      let removed: string[] = [];
      if (to.id !== task.project_id) {
        removed = task.labels;
        task = touch({
          ...task,
          project_id: to.id,
          project_name: to.name,
          labels: [],
          label_ids: [],
        });
      }
      return HttpResponse.json({ task, removed_labels: removed } satisfies MoveResult);
    }),
    http.post("/api/v1/tasks/:id/skip", async ({ request, params }) => {
      const seen = await record(request);
      const refusal = await turn("POST skip");
      if (refusal) return refusal();
      if (!ours(params.id) || task === null) return notFound();
      const on = (JSON.parse(seen.body) as { occurrence_date?: string }).occurrence_date;
      if (task.rrule === null)
        return gray(400, "VALIDATION_ERROR", "Only a repeating task can be skipped")();
      if (task.completed_at !== null || (on !== undefined && on !== task.due_date)) {
        return gray(400, "VALIDATION_ERROR", SERVER.guard)();
      }
      if (options.skipTo === undefined) return gray(400, "VALIDATION_ERROR", SERVER.noLater)();
      task = touch({ ...task, due_date: options.skipTo, display_due_date: options.skipTo });
      return HttpResponse.json(task);
    }),
    http.post("/api/v1/tasks/:id/reopen", async ({ request, params }) => {
      await record(request);
      const refusal = await turn("POST reopen");
      if (refusal) return refusal();
      if (!ours(params.id) || task === null) return notFound();
      const last = events[0];
      if (task.completed_at !== null) {
        task = touch({ ...task, completed_at: null });
      } else if (task.rrule !== null && last?.kind === "completed" && last.occurrence_date) {
        const due = last.occurrence_date;
        task = touch({ ...task, due_date: due, display_due_date: due });
      } else {
        return gray(400, "VALIDATION_ERROR", SERVER.notCompleted)();
      }
      return HttpResponse.json(task);
    }),
    http.delete("/api/v1/tasks/:id", async ({ request, params }) => {
      await record(request);
      const refusal = await turn("DELETE");
      if (refusal) return refusal();
      if (!ours(params.id)) return gray(404, "NOT_FOUND", "That task was deleted")();
      task = null;
      return new HttpResponse(null, { status: 204 });
    }),
    http.post("/api/v1/tasks/:id/comments", async ({ request, params }) => {
      const seen = await record(request);
      const refusal = await turn("POST comments");
      if (refusal) return refusal();
      if (!ours(params.id) || task === null) return notFound();
      const body = (JSON.parse(seen.body) as { body: string }).body.trim();
      const c: Comment = {
        id: `c0000000-0000-4000-8000-${String(comments.length + 1).padStart(12, "0")}`,
        task_id: task.id,
        author_id: me.id,
        body,
        created_at: "2026-12-03T09:30:00Z",
        updated_at: "2026-12-03T09:30:00Z",
      };
      comments.push(c);
      return HttpResponse.json(c);
    }),
  );

  /**
   * "<METHOD> <route> <body>" for a request to the task: "PUT labels {…}",
   * "PATCH {…}", "DELETE"; and for a create, "POST projects {…}" and "POST
   * project labels {…}".
   */
  const describe = (s: Seen): string => {
    if (s.url.pathname === "/api/v1/projects") return `${s.method} projects ${s.body}`;
    if (/^\/api\/v1\/projects\/[^/]+\/labels$/.test(s.url.pathname)) {
      return `${s.method} project labels ${s.body}`;
    }
    const route = /^\/api\/v1\/tasks\/[^/]+(?:\/(.+))?$/.exec(s.url.pathname)?.[1];
    return [s.method, route, s.body].filter((part) => part !== undefined && part !== "").join(" ");
  };

  return {
    /** The task as the server holds it now; null once deleted. */
    get task(): Task | null {
      return task;
    },
    set task(t: Task | null) {
      task = t;
    },
    /** Replaces the caller's projects: one deleted, or left, elsewhere. */
    set projects(ps: Project[]) {
      projects = ps;
    },
    /** Every project's live labels, as the server holds them now. */
    get labels(): Label[] {
      return labels;
    },
    /** Replaces every project's labels: one created or deleted elsewhere. */
    set labels(ls: Label[]) {
      labels = ls;
    },
    /** The caller's projects, as the server holds them now. */
    get projects(): Project[] {
      return projects;
    },
    comments,
    events,
    log,
    /** The writes, in the order they arrived, as describe writes them. */
    writes: (): string[] => log.filter((s) => s.method !== "GET").map(describe),
    /** How many reads of path (a pathname or a pattern) there have been. */
    reads: (path: string | RegExp): number =>
      log.filter(
        (s) =>
          s.method === "GET" &&
          (typeof path === "string" ? s.url.pathname === path : path.test(s.url.pathname)),
      ).length,
    hold(write: Write) {
      holds.set(write, deferred());
    },
    release(write: Write) {
      holds.get(write)?.resolve();
      holds.delete(write);
    },
    refuseNext(write: Write, reply: Reply) {
      refusals.set(write, [...(refusals.get(write) ?? []), reply]);
    },
  };
}

export type PanelServer = ReturnType<typeof fakePanelServer>;

/** The toasts shown now, as text, and each action as a button: what the shell's Toaster shows. */
export function ToastProbe() {
  const toasts = useToasts();
  return (
    <ul aria-label="Toasts">
      {toasts.map((t) => (
        <li key={t.id}>
          <p>{t.title}</p>
          {t.description !== undefined && <p>{t.description}</p>}
          {t.action && (
            <button type="button" onClick={t.action.onClick}>
              {t.action.label}
            </button>
          )}
        </li>
      ))}
    </ul>
  );
}

/**
 * The text of each toast shown, its title and description joined by " / ".
 * Read from the page, not by role: a modal dialog hides the rest of the
 * page from the accessibility tree while it is open.
 */
export function toastTexts(): string[] {
  const list = document.querySelector('[aria-label="Toasts"]');
  if (!list) throw new Error("toastTexts: no toasts list on the page");
  return [...list.querySelectorAll("li")].map((li) =>
    [...li.querySelectorAll("p")].map((p) => p.textContent).join(" / "),
  );
}

/** The host the shell supplies (task-host.tsx), with the pieces and the toaster. */
function Host({ children, complete }: { children: ReactNode; complete?: (t: Task) => void }) {
  const gate = useRefetchGate();
  const host = useMemo<TaskPanelHost>(
    () => ({
      notify: (title) => void toast.show({ title }),
      report: (err, verbed) => void report(err, verbed, gate),
      complete,
      ...taskPieces,
    }),
    [gate, complete],
  );
  return <TaskPanelHostProvider host={host}>{children}</TaskPanelHostProvider>;
}

/** The shell as the panel needs it: the home and its rows in main, the panel at /task/:id, and the toasts. */
function Shell({ layout, rows }: { layout: Layout; rows: Task[] }) {
  const location = useLocation();
  const { pathname, search } = location;
  const taskId = /^\/task\/([^/]+)$/.exec(pathname)?.[1];
  return (
    <>
      {/* On a phone the task's sheet lies over the page, inert behind it. */}
      <main id="main" inert={layout === "phone" && taskId !== undefined}>
        <h1>Home</h1>
        <HomeProbe />
        <ul>
          {rows.map((t) => (
            <li key={t.id} id={`row-${t.id}`}>
              <Link {...taskLink(location, t.id)}>{t.title}</Link>
            </li>
          ))}
        </ul>
      </main>
      {taskId !== undefined && <TaskRoute taskId={taskId} layout={layout} />}
      <footer>
        <p data-testid="where">{pathname + search}</p>
        <ToastProbe />
      </footer>
    </>
  );
}

/**
 * Runs the fake clock 200 ms in small steps: long enough for anything
 * already on its way to arrive, and far short of a retry's wait or a
 * request's 30-second attempt timeout, so that a test may say what has not
 * happened while a request is held (settleSteps would run into that timeout).
 */
export async function brief(): Promise<void> {
  for (let i = 0; i < 20; i++) await act(() => vi.advanceTimersByTimeAsync(10));
}

/** Where the app is: the router's path and query. */
export const where = () => screen.getByTestId("where").textContent;

/** Whether the panel has the task on screen: its last field is there. */
export const panelLoaded = () => screen.queryByRole("button", { name: /^Priority: / }) !== null;

/**
 * The panel open on t at /task/<id> (or at url), as the shell will show it,
 * against fakePanelServer, with the home (whose reads are homes) beside it
 * on desktop. Waits until the task is on screen, unless url leaves it shut.
 */
export async function openPanel(
  t: Task,
  options: PanelServerOptions & {
    me: User;
    layout?: Layout;
    url?: string;
    rows?: Task[];
    complete?: (t: Task) => void;
    /** Handlers that answer before the fake server's. */
    handlers?: HttpHandler[];
  },
) {
  const layout = options.layout ?? "desktop";
  const srv = fakePanelServer(t, options.me, options);
  if (options.handlers) server.use(...options.handlers);
  const homes = answers("get", "/api/internal/home", ok({}));
  const url = options.url ?? `/task/${t.id}`;
  const view = renderWithProviders(
    <Host complete={options.complete}>
      <Shell layout={layout} rows={options.rows ?? [t]} />
    </Host>,
    { layout, url },
  );
  if (url.startsWith("/task/")) await settle(panelLoaded);
  return { srv, homes, layout, user: screenUser(), ...view };
}
