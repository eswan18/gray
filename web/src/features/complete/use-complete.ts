import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useCallback } from "react";

import { cachedTask, kept, markCompleting, putTaskInLists, replaceTask } from "@/api/cache";
import { isApiError } from "@/api/errors";
import { actOnOccurrence } from "@/api/history";
import { keys } from "@/api/keys";
import { useRefetchGate, type RefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { DateString, Home, Task, User } from "@/api/types.gen";
import { completionsOf } from "@/features/complete/completions";
import { ADVANCED_MS, createUndo, UNDO_WINDOW_MS, type Undo } from "@/features/complete/undo";
import { completedToast, reopenedToast, type TaskToast } from "@/features/task/action-words";
import { hasChangesWaiting, sendInTurn, shownNow } from "@/features/task/use-task-edit";
import { describeFailure, messageOf } from "@/lib/report";
import { DEFAULT_DURATION_MS, subscribeToPause, toast, toastsPaused } from "@/ui/toast-store";

export { useCompletionState } from "@/features/complete/completions";

/**
 * How long the words after a window stay: the completion's failure; the
 * reopen's answer, as long as the panel's Reopen's toast, the same words
 * (reopenedToast), which name the date the task is due on again; and the
 * reopen's failure.
 */
const FAILED_MS = 5_000;
const REOPENED_MS = DEFAULT_DURATION_MS;
const UNDO_FAILED_MS = 6_000;

/**
 * Completes a task from anywhere: a row's checkbox, the panel's, the x
 * key, a swipe. The task panel takes it as its host's complete:
 *
 *   const complete = useComplete();
 *   <TaskPanelHostProvider host={{ ..., complete }}>
 *
 * Every caller gets the same undo, since the window and its toast are the
 * app's, not the caller's: unmounting the caller changes nothing.
 */
export function useComplete(): (task: Task) => Promise<void> {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  return useCallback((task: Task) => complete(qc, gate, task), [qc, gate]);
}

/**
 * One completion, with undo (web design 6), from the press to the window's
 * close. In order:
 *
 *   1. The refetch gate is held, and the row is shown completed at once
 *      (markCompleting), after any read of the lists already under way is
 *      stopped, so that its older answer cannot undo it.
 *   2. A toast says so, with Undo, and the completion is sent
 *      (actOnOccurrence: the client's history check after a retry), in
 *      the task's turn: after any change of it from the panel made
 *      before the press is answered, naming the occurrence of the
 *      server's copy as that answer left it (sendInTurn).
 *   3. Refused, or with no answer: the row is put back and the toast says
 *      why; there is no window. Answered: the task stays being completed
 *      (the store's completing) through the window, and a repeating
 *      task's answer, its next occurrence, is its own key alone, the rows
 *      keeping the task as pressed, so that neither its row nor its panel
 *      looks open again while Undo is offered. The window opens:
 *      UNDO_WINDOW_MS, paused while the person is in the notifications
 *      (WCAG 2.2.1), with a countdown on the toast, which now says, from
 *      the answer, when a repeating task is due next, or that it repeats
 *      no more (completedToast).
 *   4. Undo, pressed before the answer or inside the window, sends the
 *      reopen once the completion is answered, never before; its toast
 *      names the date the task is due on again (reopenedToast). A refused
 *      reopen says the server's words and leaves the task completed.
 *   5. However it ends (expired, undone, refused, its toast dismissed or
 *      let go for a newer one), the task stops being completed, the lists
 *      and the task are read again once, and the hold is released,
 *      exactly once, in that order, so that the last of several windows
 *      to close reads them once. Expired, the rows still hold the task as
 *      pressed until that read places it: a one-off leaves its list, and
 *      a repeating task's row shows its new date, highlighted for
 *      ADVANCED_MS from the window's close.
 *
 * The window lives here and in the toast store, not in a component, so
 * leaving the screen does not leave the gate held.
 */
export async function complete(qc: QueryClient, gate: RefetchGate, task: Task): Promise<void> {
  const store = completionsOf(qc);
  // One completion of a task at a time; a completed task has none to make,
  // whether the caller's copy says so or the cache's newer one does (a
  // caller may hold the task as it was a moment before the answer).
  if (task.completed_at !== null || store.isCompleting(task.id)) return;
  if ((cachedTask(qc, task.id)?.completed_at ?? null) !== null) return;
  // A change of the task from the panel still on its way, made before
  // this press: the completion waits for it (sendInTurn, below).
  const waited = hasChangesWaiting(qc, task.id);
  store.start(task.id);
  const release = gate.hold();
  const undo = createUndo();
  const stopPausing = followPause(undo);
  const title = task.title;
  let gone = false;
  let id = "";
  /** The toast's new words, or a new toast when the person no longer has it: a failure is always told. */
  const tell = (t: TaskToast | null, duration: number, always: boolean) => {
    const words = t && {
      title: t.title,
      description: t.description,
      titleLines: t.titleLines,
      action: undefined,
      countdown: undefined,
      duration,
    };
    if (!words) toast.dismiss(id);
    else if (!gone) toast.update(id, words);
    else if (always) toast.show(words);
  };

  try {
    void qc.cancelQueries({ queryKey: keys.taskLists, predicate: kept });
    void qc.cancelQueries({ queryKey: keys.task(task.id), predicate: kept });
    const restore = markCompleting(qc, task);
    id = toast.show({
      title: `Completed “${title}”`,
      action: {
        label: "Undo",
        altText: `Undo completing “${title}”`,
        onClick: () => {
          if (undo.request()) {
            toast.update(id, {
              title: `Reopening “${title}”…`,
              action: undefined,
              countdown: undefined,
            });
          }
        },
      },
      duration: Infinity,
      onClose: () => {
        gone = true;
        undo.close();
      },
    });

    let done: Task;
    try {
      // In the task's turn: after the panel's changes made before the
      // press are answered. The occurrence named is then the server's
      // copy's, as their last answer left it, not the one the screen
      // showed with them on top (a due date edit on its way would name a
      // date the server does not hold yet, and be refused).
      done = await sendInTurn(qc, task.id, "task-complete", () =>
        actOnOccurrence(waited ? serverCopy(qc, task) : task, "completed"),
      );
    } catch (err) {
      undo.failed();
      restore();
      // After a wait, the rows show the server's copy with the changes
      // still waiting on top, not the task as it was when pressed, whose
      // changes have been answered since.
      if (waited) putTaskInLists(qc, shownNow(qc, task));
      tell(describeFailure(err, "completed"), FAILED_MS, true);
      return;
    }
    store.answered(task.id);

    // A completed answer is shown everywhere. A repeating task's is its
    // next occurrence, open: that is its own key alone, and the rows keep
    // the task as pressed, completed, until the window closes and the
    // lists are read again, so that it does not look open while Undo is
    // offered.
    if (done.completed_at !== null) replaceTask(qc, done);
    else qc.setQueryData(keys.task(task.id), done);
    // The window opens, and the toast says what the server did that the
    // row cannot: a repeating task's next due date, or that it repeats no
    // more (the title as pressed, so that the screen reader, which heard
    // it then, now hears the new words alone).
    if (undo.answered()) {
      const { description, titleLines } = completedToast(title, done, todayOf(qc));
      toast.update(id, { countdown: UNDO_WINDOW_MS, description, titleLines });
    }
    if ((await undo.result) === "expired") {
      toast.dismiss(id);
      if (done.completed_at === null) store.advance(task.id, ADVANCED_MS);
      return;
    }

    try {
      const reopened = await api.reopenTask(task.id);
      replaceTask(qc, reopened);
      tell(reopenedToast(reopened, todayOf(qc)), REOPENED_MS, false);
    } catch (err) {
      tell(reopenFailure(err), UNDO_FAILED_MS, true);
    }
  } finally {
    store.end(task.id);
    stopPausing();
    gate.taskChanged(task.id);
    release();
  }
}

/**
 * The task as the server last answered with it: its own key, which the
 * answer to each of the panel's changes writes (use-task-edit.ts); task
 * when that is not kept. Read only after a wait for those changes: without
 * one, task (the row's or the panel's copy, with no change on top) is as
 * new, and a key no screen has shown for a while may be older.
 */
function serverCopy(qc: QueryClient, task: Task): Task {
  return qc.getQueryData<Task>(keys.task(task.id)) ?? task;
}

/**
 * The account's today, as the app last read it, by which a toast says
 * "today": GET /me's, as the panel's toasts read it, else the Overview's;
 * null before either has answered.
 */
function todayOf(qc: QueryClient): DateString | null {
  return qc.getQueryData<User>(keys.me)?.today ?? qc.getQueryData<Home>(keys.home)?.today ?? null;
}

/** The words for a refused reopen: the server's, which leave the task completed; or that nobody knows. */
function reopenFailure(err: unknown): TaskToast | null {
  if (isApiError(err) && (err.kind === "outcome-unknown" || err.kind === "signed-out")) {
    return describeFailure(err, "reopened");
  }
  return { title: "Couldn't undo", description: messageOf(err) };
}

/** Pauses undo while the notifications are paused, from now on; returns what stops it. */
function followPause(undo: Undo): () => void {
  const stop = subscribeToPause((paused) => (paused ? undo.pause() : undo.resume()));
  if (toastsPaused()) undo.pause();
  return stop;
}
