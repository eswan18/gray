import type { QueryClient } from "@tanstack/react-query";

import { addLabel, addProject } from "@/api/cache";
import { isApiError } from "@/api/errors";
import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { Label, Project } from "@/api/types.gen";
import { messageOf } from "@/lib/report";

/**
 * Making a project or a label from a picker (web design 6, "A new project or label"): one create,
 * sent once (routes.ts, kind "once"; the CLI's gray project add and gray
 * label add send theirs once too), its answer put in the cached lists at
 * once (api/cache.ts's addProject and addLabel). What the caller gets back
 * is what was made, or what to say beside the name's field.
 *
 * The server's rules (api/internal/ops): a name is 1 to 100 characters
 * after trimming, with no NUL, and a label's is not shaped like a date
 * shortcut, such as 3d (all checked here first, names.ts; whatever the
 * server refuses in the name anyway is shown in its words, nameMessage);
 * projects may share a name; a label's must not be another live label's
 * of its project, as the database compares names (exactly: the builtin
 * C.UTF-8 collation is deterministic), and one that is answers 400
 * VALIDATION_ERROR naming the field name, "already in use" (ops'
 * uniqueFields, labels_project_id_name_live_key). Any member of a project
 * may make its labels (the labels_insert policy); a project the caller is
 * not in, or one deleted, answers 404.
 */

export const LABEL_UNKNOWN =
  "Gray didn't confirm the label was created; it may or may not have been. Check the project's labels before adding it again.";
export const PROJECT_UNKNOWN =
  "Gray didn't confirm the project was created; it may or may not have been. Check the list of projects before adding it again.";
export const LABEL_OFFLINE = "You're offline, so the label wasn't created.";
export const PROJECT_OFFLINE = "You're offline, so the project wasn't created.";
export const LABEL_PROJECT_GONE = "This project was deleted, or you're no longer in it.";

/** A label of that name the project has already: the one to offer instead. */
export function labelExists(name: string): string {
  return `There's already a label “${name}” in this project.`;
}

export type LabelMade =
  | { ok: true; label: Label }
  /** Not made, or perhaps made: why, and a live label of the name to offer, if the project has one. */
  | { ok: false; message: string; existing?: Label };

export type ProjectMade = { ok: true; project: Project } | { ok: false; message: string };

/** The project's labels as the cache holds them, or as read now when asked (fresh), or undefined when they cannot be read. */
async function labelsOf(qc: QueryClient, projectId: string, fresh: boolean) {
  if (!fresh) return qc.getQueryData<Label[]>(keys.labels(projectId));
  try {
    return await qc.fetchQuery({
      queryKey: keys.labels(projectId),
      queryFn: ({ signal }) => api.labels(projectId, signal),
      staleTime: 0,
    });
  } catch {
    return undefined;
  }
}

const named = (labels: readonly Label[] | undefined, name: string) =>
  labels?.find((l) => l.name === name);

/** The server's words for the name, from a refusal; null when it names some other field or none. */
function nameMessage(err: unknown): string | null {
  if (!isApiError(err) || err.kind !== "validation") return null;
  const msgs = err.fields.name ?? [];
  return msgs.length > 0 ? msgs.join(" ") : null;
}

/**
 * Makes a label named name (normalized and checked: names.ts) in
 * projectId. A name one of the project's labels already has, as the cache
 * holds them, sends nothing and offers that label. When the server refuses
 * the name, or does not say whether it made the label, the labels are read
 * again, and a live label of the name is offered; a label whose making is
 * unknown is never treated as made.
 */
export async function makeLabel(
  qc: QueryClient,
  projectId: string,
  name: string,
): Promise<LabelMade> {
  const known = named(await labelsOf(qc, projectId, false), name);
  if (known) return { ok: false, message: labelExists(name), existing: known };
  if (navigator.onLine === false) return { ok: false, message: LABEL_OFFLINE };
  let label: Label;
  try {
    label = await api.createLabel(projectId, name);
  } catch (err) {
    const refused = nameMessage(err);
    if (refused !== null) {
      // Most likely a label of that name made elsewhere since the list was read.
      const now = named(await labelsOf(qc, projectId, true), name);
      return now
        ? { ok: false, message: labelExists(name), existing: now }
        : { ok: false, message: refused };
    }
    if (isApiError(err) && err.kind === "outcome-unknown") {
      const now = named(await labelsOf(qc, projectId, true), name);
      return { ok: false, message: LABEL_UNKNOWN, existing: now };
    }
    if (isApiError(err) && err.kind === "not-found") {
      void qc.invalidateQueries({ queryKey: keys.projects, exact: true });
      return { ok: false, message: LABEL_PROJECT_GONE };
    }
    return { ok: false, message: messageOf(err) };
  }
  await addLabel(qc, label);
  return { ok: true, label };
}

/**
 * Makes a project named name (normalized and checked: names.ts). Projects
 * may share a name, so nothing is offered instead; a project whose making
 * is unknown is never treated as made, and the projects are read again so
 * that the picker lists it if it was.
 */
export async function makeProject(qc: QueryClient, name: string): Promise<ProjectMade> {
  if (navigator.onLine === false) return { ok: false, message: PROJECT_OFFLINE };
  let project: Project;
  try {
    project = await api.createProject(name);
  } catch (err) {
    const refused = nameMessage(err);
    if (refused !== null) return { ok: false, message: refused };
    if (isApiError(err) && err.kind === "outcome-unknown") {
      void qc.invalidateQueries({ queryKey: keys.projects, exact: true });
      return { ok: false, message: PROJECT_UNKNOWN };
    }
    return { ok: false, message: messageOf(err) };
  }
  await addProject(qc, project);
  return { ok: true, project };
}
