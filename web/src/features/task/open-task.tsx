import {
  useCallback,
  useEffect,
  useRef,
  type KeyboardEvent,
  type ReactNode,
  type Ref,
  type RefObject,
} from "react";

import { useQueryClient } from "@tanstack/react-query";
import { useLocation, useNavigate } from "react-router";

import { isApiError, messages } from "@/api/errors";
import { useMe } from "@/api/hooks";
import { keys } from "@/api/keys";
import { useRefetchGate } from "@/api/refetch-gate";
import { useTaskPanelHost } from "@/features/task/task-host";
import { forgetJustAdded } from "@/features/quick-add/just-added";
import { useShownTask } from "@/features/task/use-task-edit";
import { useDocumentTitle } from "@/lib/document-title";
import { captureFocus, returnFocusAfter, rowLeaving } from "@/lib/focus-return";
import { NOT_FOUND_MESSAGE } from "@/lib/report";
import { Button } from "@/ui/button";

/** What the panel says, as it closes, about a task that is not there (web design 7): the app's words for a 404. */
export const GONE_MESSAGE = NOT_FOUND_MESSAGE;

/** What a task's address carries when it replaced the address the app was opened at. */
export type FirstEntry = { firstEntry: true };

/**
 * What the panel and the phone's screen show: the task as shown (with the
 * edits not yet answered) and the signed-in user, and how to close for a
 * task that is gone. A task answered 404 (deleted elsewhere, or a stale
 * link) closes the panel once, with the message and a refetch of the
 * lists, so that the row goes too.
 *
 * The address carries the task's whole id (web design 6), which is the
 * key every write to the task uses (keys.task). One opened by a short id
 * or another reference, as the CLI prints and a person may paste, is read
 * by it once, and the address is then replaced by the whole id's, the
 * task's copy put under its key first: otherwise the panel would go on
 * reading a key no edit writes, and show each edit undone once answered.
 */
export function useOpenTask(taskId: string, onClose: () => void) {
  const host = useTaskPanelHost();
  const gate = useRefetchGate();
  const { query, shown } = useShownTask(taskId);
  const me = useMe();
  const qc = useQueryClient();
  const navigate = useNavigate();
  // The address as the task was opened, and whether it has been replaced:
  // once, from the address it was opened at, never again as the address
  // changes (a Back pressed before this panel has gone would otherwise
  // bring it back).
  const location = useLocation();
  const arrival = useRef({ key: location.key, state: location.state as unknown });
  const replaced = useRef(false);
  const read = query.data;
  useEffect(() => {
    if (read === undefined || read.id === taskId || replaced.current) return;
    replaced.current = true;
    if (qc.getQueryData(keys.task(read.id)) === undefined) {
      qc.setQueryData(keys.task(read.id), read);
    }
    // Where the app started stays where it started: Back from it must not
    // leave the app (useTaskClose).
    const { key, state } = arrival.current;
    const first: FirstEntry | null = key === "default" ? { firstEntry: true } : null;
    void navigate(`/task/${read.id}`, { replace: true, state: first ?? state });
  }, [read, taskId, qc, navigate]);
  const closed = useRef(false);
  const gone = useCallback(() => {
    if (closed.current) return;
    closed.current = true;
    host.notify(GONE_MESSAGE);
    gate.invalidateLists();
    // Its row goes when the lists are read again: focus goes to another.
    rowLeaving(taskId);
    // The "Just added" strip lets it go now, the lists perhaps held back.
    forgetJustAdded(qc, taskId);
    onClose();
  }, [host, gate, onClose, taskId, qc]);

  const notFound = isApiError(query.error) && query.error.kind === "not-found";
  useEffect(() => {
    if (notFound) gone();
  }, [notFound, gone]);

  const failure = notFound ? null : (query.error ?? me.error);
  const retry = () => {
    if (query.isError) void query.refetch();
    if (me.isError) void me.refetch();
  };
  // Read by another reference, the task is not shown here: the address is
  // about to hold its whole id, and the panel it then opens shows it, so no
  // edit can be begun in this one, which goes.
  const resolving = read !== undefined && read.id !== taskId;
  const task = resolving ? undefined : shown;
  useDocumentTitle(task?.title ?? "");
  return { task, me: me.data, gone, failure, retry };
}

/**
 * Focus for the panel or the screen (web design 11): onto the title's
 * heading once there is one, and, after the panel has closed, back where
 * it came from (focus-return.ts). container is the panel's own element,
 * which stays while only the task it shows changes.
 */
export function usePanelFocus(
  container: RefObject<HTMLElement | null>,
  heading: RefObject<HTMLElement | null>,
  taskId: string,
  ready: boolean,
): void {
  // A passive effect: the panel's own element, its parent's, has its ref
  // only once its children's layout effects have run. It runs before the
  // effect below moves focus, so opener is what had focus before.
  useEffect(() => {
    const opener = captureFocus();
    const panel = container.current;
    return () => {
      if (panel) returnFocusAfter(panel, taskId, opener);
    };
  }, [container, taskId]);

  const focused = useRef(false);
  useEffect(() => {
    if (!ready || focused.current) return;
    focused.current = true;
    heading.current?.focus();
  }, [ready, heading]);
}

/**
 * Escape from anywhere in the panel closes it, unless something inside
 * has already used the key (an editor cancelling its edit, a dialog or a
 * menu closing itself; each prevents its default) or it was pressed with a
 * modifier or while composing text.
 */
export function closeOnEscape(onClose: () => void) {
  return (e: KeyboardEvent) => {
    if (e.key !== "Escape" || e.defaultPrevented || e.nativeEvent.isComposing) return;
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    e.preventDefault();
    onClose();
  };
}

/** While the task is read: placeholder bars, and the region marked busy. */
export function TaskLoading({ titleId }: { titleId: string }) {
  return (
    <div aria-busy="true" className="flex flex-col gap-3">
      <p id={titleId} className="sr-only">
        Loading the task…
      </p>
      <div aria-hidden="true" className="h-6 w-3/4 rounded-sm bg-chip" />
      <div aria-hidden="true" className="h-4 w-1/2 rounded-sm bg-chip" />
      <div aria-hidden="true" className="h-4 w-2/3 rounded-sm bg-chip" />
    </div>
  );
}

/** The task or the user could not be read: why, and Try again. */
export function TaskProblem({
  titleId,
  headingRef,
  failure,
  layout,
  onRetry,
  heading: Heading = "h2",
}: {
  titleId: string;
  headingRef: Ref<HTMLHeadingElement>;
  failure: unknown;
  layout: "desktop" | "phone";
  onRetry(): void;
  heading?: "h1" | "h2";
}): ReactNode {
  return (
    <div className="flex flex-col items-start gap-2">
      <Heading id={titleId} ref={headingRef} tabIndex={-1} className="font-semibold text-fg">
        Couldn't open the task
      </Heading>
      <p className="text-muted">{isApiError(failure) ? failure.message : messages.server}</p>
      <Button variant="plain" size={layout} onClick={onRetry}>
        Try again
      </Button>
    </div>
  );
}
