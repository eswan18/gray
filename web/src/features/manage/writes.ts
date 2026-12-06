import type { QueryClient, QueryKey } from "@tanstack/react-query";

import { kept } from "@/api/cache";
import { isApiError } from "@/api/errors";
import { keys } from "@/api/keys";
import type { RefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { FilterPatch, Label, Project, SavedFilter } from "@/api/types.gen";
import { byCodePoint, byNameThenId } from "@/lib/order";
import { describeFailure, messageOf } from "@/lib/report";
import { nameKey } from "@/lib/typed/typed";
import { toast } from "@/ui/toast-store";

/**
 * Renaming and deleting projects, labels and saved filters, and making and
 * changing saved filters (phase 2 design 7), as the Manage screen sends
 * them; a project's and a label's create are the pickers' (makeProject,
 * makeLabel, features/pickers/create.ts).
 *
 * Each sends through its route function (a rename or a change a PATCH,
 * repeatable, which the client retries once; a create and a delete once,
 * never again after an answer that does not say), then writes the cached
 * lists as the design's 7.5 says, stopping first a read of the list on its
 * way that would land over what is shown (api/cache.ts's kept). None of
 * these lists is a task list; what a change does to the task lists (a
 * project's name on its tasks, its tasks gone, a label's name on its
 * tasks, a filter's clause) is read again through the refetch gate, and
 * only through it. A deleted project's screen and a deleted filter's tasks
 * are removed from the cache, never read again.
 *
 * What went wrong is said as the design's 7.6 says: a refusal of a name
 * beside its field, in the server's words or, for a name in use, the
 * app's; an answer that does not say, as "may or may not"; offline,
 * unsent; and a thing already deleted elsewhere, in a toast, the thing
 * then forgotten and its list read again. A delete has no field, so it
 * says everything in a toast. Nothing here rejects.
 */

/** The query client and the refetch gate, through which every task list is read again. */
export type Clients = { qc: QueryClient; gate: Pick<RefetchGate, "invalidateLists"> };

/** What is renamed, deleted or saved, as the words name it. */
export type Thing = "project" | "label" | "filter";

/**
 * A rename's or a filter's save's answer: done; or what to say beside the
 * form's field (field, when the server named one: the name or the clause),
 * the form staying open; or gone, already deleted elsewhere: a toast said
 * so, it is no longer listed, and the form closes.
 */
export type Changed<T> =
  | { ok: true; value: T }
  | { ok: false; gone: false; message: string; field?: "name" | "where" }
  | { ok: false; gone: true };

/** A delete's answer: done (or already done elsewhere), or not, a toast having said why. */
export type Removed = { ok: true } | { ok: false };

/**
 * What a thing's own screen does once the server has it gone (deleted now,
 * or already: already true), before the caches forget it: it leaves for
 * the Overview, so that nothing on screen reads the thing again as its
 * caches go (a read of a project's screen would answer not found).
 */
export type Leave = (already: boolean) => Promise<void> | void;

export function offline(thing: Thing, verbed: string): string {
  return `You're offline, so the ${thing} wasn't ${verbed}.`;
}

export function renameUnknown(thing: "project" | "label"): string {
  return `Gray didn't confirm the ${thing} was renamed; it may or may not have been.`;
}

export const FILTER_CREATE_UNKNOWN =
  "Gray didn't confirm the filter was saved; it may or may not have been. Check your saved filters before saving it again.";
export const FILTER_CHANGE_UNKNOWN =
  "Gray didn't confirm the filter was changed; it may or may not have been.";

/** A rename or a delete of what someone else (another tab, the CLI) deleted first. */
export function alreadyDeleted(thing: Thing, name: string): string {
  return `The ${thing} “${name}” was already deleted.`;
}

/** A label's name another label of the project has, ignoring case: that label, as it is spelled. */
export function labelNameTaken(projectName: string, labelName: string): string {
  return `${projectName} already has a label named “${labelName}”.`;
}

/** A filter's name another of the person's filters has (the server's "already in use"). */
export function filterNameTaken(name: string): string {
  return `You already have a filter named “${name}”.`;
}

/** The server's answer for a name already in use, on the field name (ops' uniqueFields). */
const IN_USE = "already in use";

/** Saved filters as the server lists them: by name, by code point (names are unique among a person's live filters). */
function byName(a: SavedFilter, b: SavedFilter): number {
  return byCodePoint(a.name, b.name) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}

/**
 * Writes the cached list under key by change, once a read of it on its way
 * that would land over what is shown is stopped; with nothing cached yet,
 * the list is read instead.
 */
async function writeList<T>(
  qc: QueryClient,
  key: QueryKey,
  change: (list: readonly T[]) => T[],
): Promise<void> {
  await qc.cancelQueries({ queryKey: key, exact: true, predicate: kept });
  const list = qc.getQueryData<T[]>(key);
  if (list === undefined) {
    void qc.invalidateQueries({ queryKey: key, exact: true });
    return;
  }
  qc.setQueryData<T[]>(key, change(list));
}

/** Marks the list under key to be read again (now, if something shows it). */
function readAgain(qc: QueryClient, key: QueryKey): void {
  void qc.invalidateQueries({ queryKey: key, exact: true });
}

const isOffline = () => navigator.onLine === false;
const notFound = (err: unknown) => isApiError(err) && err.kind === "not-found";
const unknown = (err: unknown) => isApiError(err) && err.kind === "outcome-unknown";

/**
 * The server's refusal of the name: its words on the field name (400), or a
 * 409's message (a name in use, as the label-case design words it); null
 * for any other failure.
 */
function nameRefusal(err: unknown): string | null {
  if (!isApiError(err)) return null;
  if (err.kind === "conflict") return err.message;
  if (err.kind !== "validation") return null;
  const msgs = err.fields.name ?? [];
  return msgs.length > 0 ? msgs.join(" ") : null;
}

/** The server's words on the field where (a clause it refused); null when none. */
function whereRefusal(err: unknown): string | null {
  if (!isApiError(err) || err.kind !== "validation") return null;
  const msgs = err.fields.where ?? [];
  return msgs.length > 0 ? msgs.join(" ") : null;
}

const said = (message: string, field?: "name" | "where"): Changed<never> =>
  field === undefined
    ? { ok: false, gone: false, message }
    : { ok: false, gone: false, message, field };

// Projects.

/**
 * The project is gone (deleted, here or elsewhere): out of the projects,
 * its labels and its screen forgotten, and every task list read again, its
 * tasks having left them all. Its screen's key is removed first, so that
 * the gate's reading of the lists does not ask for it.
 */
async function forgetProject({ qc, gate }: Clients, projectId: string): Promise<void> {
  await writeList<Project>(qc, keys.projects, (list) => list.filter((p) => p.id !== projectId));
  qc.removeQueries({ queryKey: keys.labels(projectId), exact: true });
  qc.removeQueries({ queryKey: keys.projectHome(projectId), exact: true });
  gate.invalidateLists();
}

/**
 * Renames project to name (checked and made one line, names.ts). Names
 * need not be unique. Its tasks show its name, so every task list is read
 * again.
 */
export async function renameProject(
  clients: Clients,
  project: Project,
  name: string,
): Promise<Changed<Project>> {
  const { qc, gate } = clients;
  if (isOffline()) return said(offline("project", "renamed"));
  let renamed: Project;
  try {
    renamed = await api.updateProject(project.id, { name });
  } catch (err) {
    if (notFound(err)) {
      await forgetProject(clients, project.id);
      readAgain(qc, keys.projects);
      toast.show({ title: alreadyDeleted("project", project.name) });
      return { ok: false, gone: true };
    }
    const refused = nameRefusal(err);
    if (refused !== null) return said(refused, "name");
    if (unknown(err)) {
      readAgain(qc, keys.projects);
      gate.invalidateLists();
      return said(renameUnknown("project"));
    }
    return said(messageOf(err));
  }
  // In place: the server lists projects by when they were made.
  await writeList<Project>(qc, keys.projects, (list) =>
    list.map((p) => (p.id === renamed.id ? renamed : p)),
  );
  gate.invalidateLists();
  return { ok: true, value: renamed };
}

/**
 * Deletes project, sent once: the server soft-deletes the project row, and
 * its tasks, labels and comments are then not found anywhere. The personal
 * project is refused (400), in the server's words. Gone, leave runs first,
 * when given (its own screen's).
 */
export async function deleteProject(
  clients: Clients,
  project: Project,
  leave?: Leave,
): Promise<Removed> {
  const { qc, gate } = clients;
  if (isOffline()) {
    toast.show({ title: offline("project", "deleted") });
    return { ok: false };
  }
  try {
    await api.deleteProject(project.id);
  } catch (err) {
    if (notFound(err)) {
      await leave?.(true);
      await forgetProject(clients, project.id);
      readAgain(qc, keys.projects);
      toast.show({ title: alreadyDeleted("project", project.name) });
      return { ok: true };
    }
    const t = describeFailure(err, "deleted", "the project");
    if (t) toast.show(t);
    if (unknown(err)) {
      readAgain(qc, keys.projects);
      gate.invalidateLists();
    }
    return { ok: false };
  }
  await leave?.(false);
  await forgetProject(clients, project.id);
  return { ok: true };
}

// Labels.

/** The label is gone: out of its project's labels, and every task list read again, its tasks no longer having it. */
async function forgetLabel({ qc, gate }: Clients, label: Label): Promise<void> {
  await writeList<Label>(qc, keys.labels(label.project_id), (list) =>
    list.filter((l) => l.id !== label.id),
  );
  gate.invalidateLists();
}

/** The project's labels as read now, or undefined when they cannot be read. */
async function freshLabels(qc: QueryClient, projectId: string): Promise<Label[] | undefined> {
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

/**
 * Renames label, of the project named projectName, to name (checked and
 * made one line, names.ts). A name another live label of the project has,
 * ignoring case, is refused by the server; the labels are then read again,
 * and the one that has it is named as it is spelled, else the server's
 * words are said. A label may take its own name in another case. Tasks
 * show their labels' names, so every task list is read again.
 */
export async function renameLabel(
  clients: Clients,
  label: Label,
  projectName: string,
  name: string,
): Promise<Changed<Label>> {
  const { qc, gate } = clients;
  if (isOffline()) return said(offline("label", "renamed"));
  let renamed: Label;
  try {
    renamed = await api.updateLabel(label.id, { name });
  } catch (err) {
    if (notFound(err)) {
      await forgetLabel(clients, label);
      readAgain(qc, keys.labels(label.project_id));
      readAgain(qc, keys.projects);
      toast.show({ title: alreadyDeleted("label", label.name) });
      return { ok: false, gone: true };
    }
    const refused = nameRefusal(err);
    if (refused !== null) {
      const key = nameKey(name);
      const other = (await freshLabels(qc, label.project_id))?.find(
        (l) => l.id !== label.id && nameKey(l.name) === key,
      );
      return said(other ? labelNameTaken(projectName, other.name) : refused, "name");
    }
    if (unknown(err)) {
      readAgain(qc, keys.labels(label.project_id));
      gate.invalidateLists();
      return said(renameUnknown("label"));
    }
    return said(messageOf(err));
  }
  await writeList<Label>(qc, keys.labels(label.project_id), (list) =>
    list.map((l) => (l.id === renamed.id ? renamed : l)).sort(byNameThenId),
  );
  gate.invalidateLists();
  return { ok: true, value: renamed };
}

/**
 * Deletes label, sent once: the server soft-deletes it and, in the same
 * transaction, takes it off every task that has it; the tasks stay. Their
 * labels changed, so every task list is read again.
 */
export async function deleteLabel(clients: Clients, label: Label): Promise<Removed> {
  const { qc, gate } = clients;
  if (isOffline()) {
    toast.show({ title: offline("label", "deleted") });
    return { ok: false };
  }
  try {
    await api.deleteLabel(label.id);
  } catch (err) {
    if (notFound(err)) {
      await forgetLabel(clients, label);
      readAgain(qc, keys.labels(label.project_id));
      toast.show({ title: alreadyDeleted("label", label.name) });
      return { ok: true };
    }
    const t = describeFailure(err, "deleted", "the label");
    if (t) toast.show(t);
    if (unknown(err)) {
      readAgain(qc, keys.labels(label.project_id));
      gate.invalidateLists();
    }
    return { ok: false };
  }
  await forgetLabel(clients, label);
  return { ok: true };
}

// Saved filters.

/** Another of the cached filters named name, exactly as the server compares them; undefined when none, or when they are not cached. */
function filterNamed(qc: QueryClient, name: string, not?: string): SavedFilter | undefined {
  return qc.getQueryData<SavedFilter[]>(keys.filters)?.find((f) => f.id !== not && f.name === name);
}

/** A filter save's refusal, beside its field: a name in use in the app's words, else the server's. */
function filterRefusal(err: unknown, name: string): Changed<never> | null {
  const refusedName = nameRefusal(err);
  if (refusedName !== null) {
    return said(refusedName.includes(IN_USE) ? filterNameTaken(name) : refusedName, "name");
  }
  const refusedWhere = whereRefusal(err);
  return refusedWhere !== null ? said(refusedWhere, "where") : null;
}

/** The filter is gone: out of the filters, which are read again, its tasks forgotten. */
async function forgetFilter(qc: QueryClient, filterId: string): Promise<void> {
  await writeList<SavedFilter>(qc, keys.filters, (list) => list.filter((f) => f.id !== filterId));
  qc.removeQueries({ queryKey: keys.filterTasks(filterId), exact: true });
}

/**
 * Saves a new filter: name (checked and made one line, names.ts) and
 * where, exactly as given (the caller has had the server check it). A name
 * another of the cached filters has is refused unsent. Nothing has run it
 * yet, so no task list is read again.
 */
export async function createFilter(
  { qc }: Clients,
  name: string,
  where: string,
): Promise<Changed<SavedFilter>> {
  if (filterNamed(qc, name)) return said(filterNameTaken(name), "name");
  if (isOffline()) return said(offline("filter", "saved"));
  let made: SavedFilter;
  try {
    made = await api.createFilter({ name, where });
  } catch (err) {
    const refused = filterRefusal(err, name);
    if (refused !== null) return refused;
    if (unknown(err)) {
      readAgain(qc, keys.filters);
      return said(FILTER_CREATE_UNKNOWN);
    }
    return said(messageOf(err));
  }
  await writeList<SavedFilter>(qc, keys.filters, (list) =>
    [...list.filter((f) => f.id !== made.id), made].sort(byName),
  );
  return { ok: true, value: made };
}

/**
 * Changes filter to the name and clause given, sending only what changed
 * (nothing, when nothing did). A name another of the cached filters has is
 * refused unsent. A changed clause changes what the filter's list holds,
 * so every task list is read again then; a new name changes none.
 */
export async function updateFilter(
  clients: Clients,
  filter: SavedFilter,
  next: { name: string; where: string },
): Promise<Changed<SavedFilter>> {
  const { qc, gate } = clients;
  const patch: FilterPatch = {};
  if (next.name !== filter.name) patch.name = next.name;
  if (next.where !== filter.where) patch.where = next.where;
  if (patch.name === undefined && patch.where === undefined) return { ok: true, value: filter };
  if (patch.name !== undefined && filterNamed(qc, patch.name, filter.id)) {
    return said(filterNameTaken(patch.name), "name");
  }
  if (isOffline()) return said(offline("filter", "saved"));
  const runsAgain = patch.where !== undefined;
  let changed: SavedFilter;
  try {
    changed = await api.updateFilter(filter.id, patch);
  } catch (err) {
    if (notFound(err)) {
      await forgetFilter(qc, filter.id);
      readAgain(qc, keys.filters);
      toast.show({ title: alreadyDeleted("filter", filter.name) });
      return { ok: false, gone: true };
    }
    const refused = filterRefusal(err, next.name);
    if (refused !== null) return refused;
    if (unknown(err)) {
      readAgain(qc, keys.filters);
      if (runsAgain) gate.invalidateLists();
      return said(FILTER_CHANGE_UNKNOWN);
    }
    return said(messageOf(err));
  }
  await writeList<SavedFilter>(qc, keys.filters, (list) =>
    list.map((f) => (f.id === changed.id ? changed : f)).sort(byName),
  );
  if (runsAgain) gate.invalidateLists();
  return { ok: true, value: changed };
}

/**
 * Deletes filter, sent once; tasks are not changed, so no task list is
 * read again. Gone, leave runs first, when given (its own screen's).
 */
export async function deleteFilter(
  { qc }: Clients,
  filter: SavedFilter,
  leave?: Leave,
): Promise<Removed> {
  if (isOffline()) {
    toast.show({ title: offline("filter", "deleted") });
    return { ok: false };
  }
  try {
    await api.deleteFilter(filter.id);
  } catch (err) {
    if (notFound(err)) {
      await leave?.(true);
      await forgetFilter(qc, filter.id);
      readAgain(qc, keys.filters);
      toast.show({ title: alreadyDeleted("filter", filter.name) });
      return { ok: true };
    }
    const t = describeFailure(err, "deleted", "the filter");
    if (t) toast.show(t);
    if (unknown(err)) readAgain(qc, keys.filters);
    return { ok: false };
  }
  await leave?.(false);
  await forgetFilter(qc, filter.id);
  return { ok: true };
}
