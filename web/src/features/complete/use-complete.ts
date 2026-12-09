import { notifyManager, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useCallback } from "react";

import { cachedTask, kept, markCompleting, putTaskInLists, replaceTask } from "@/api/cache";
import { isApiError } from "@/api/errors";
import { actOnOccurrence } from "@/api/history";
import { keys } from "@/api/keys";
import { useRefetchGate, type RefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { DateString, Home, Task, User } from "@/api/types.gen";
import { completionsOf, type Completions } from "@/features/complete/completions";
import { RING_MS } from "@/features/complete/timing";
import { ADVANCED_MS, createUndo, UNDO_WINDOW_MS, type Undo } from "@/features/complete/undo";
import { completedToast, reopenedToast, type TaskToast } from "@/features/task/action-words";
import { hasChangesWaiting, sendInTurn, shownNow } from "@/features/task/use-task-edit";
import { prefersReducedMotion } from "@/lib/motion";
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
 * How a completion was asked for. "press": the round checkbox, the
 * panel's, or x, which ring first (RING_MS), a second press meanwhile
 * cancelling; "menu": a row's menu's Complete, which rings too, and asks
 * for nothing more while it does; "swipe": a phone's swipe, a gesture of
 * its own already, which completes at once.
 */
export type CompleteHow = "press" | "menu" | "swipe";

/**
 * Completes a task from anywhere: a row's checkbox, the panel's, the x
 * key, a row's menu, a swipe. The task panel takes it as its host's
 * complete:
 *
 *   const complete = useComplete();
 *   <TaskPanelHostProvider host={{ ..., complete }}>
 *
 * Every caller gets the same ring, rows and undo, since they are the
 * app's, not the caller's: unmounting the caller changes nothing.
 */
export function useComplete(): (task: Task, how?: CompleteHow) => Promise<void> {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  return useCallback((task: Task, how?: CompleteHow) => complete(qc, gate, task, how), [qc, gate]);
}

/**
 * One completion, with undo, from the press to the window's close. In
 * order (the times are timing.ts's):
 *
 *   1. The ring sweeps (RING_MS), unless the reader asks for less motion
 *      or it was a swipe. Nothing is sent or held meanwhile: a second
 *      press cancels it, and nothing has happened. Leaving the screen
 *      changes nothing, since the ring is the store's; a page hidden or
 *      closed ends it at once, and the completion is sent.
 *   2. Sent: the refetch gate is held, and the row is shown completed
 *      (markCompleting), after any read of the lists already under way is
 *      stopped, so that its older answer cannot undo it. Its check draws
 *      (CHECK_MS). A toast says so, with Undo, and the completion is sent
 *      (actOnOccurrence: the client's history check after a retry), in the
 *      task's turn: after any change of it from the panel made before now
 *      is answered, naming the occurrence of the server's copy as that
 *      answer left it (sendInTurn).
 *   3. The row leaves with the others (Completions.settle: HOLD_MS after
 *      the last check drawn, while no ring sweeps): it collapses
 *      (COLLAPSE_MS) and is gone, the screens leaving it out
 *      (useShownSections, useShownTasks). A repeating task's leaves as a
 *      one-off's, answered or not: its next date is never shown where it
 *      was completed, and the toast says it.
 *   4. Refused, or with no answer: the row is put back as it was, opening
 *      out again if it had gone, and the toast says why; there is no
 *      window. Answered: the window opens: UNDO_WINDOW_MS from the answer,
 *      paused while the person is in the notifications (WCAG 2.2.1), with
 *      a countdown on the toast, which now says, from the answer, when a
 *      repeating task is due next, or that it repeats no more
 *      (completedToast). The task stays busy through it: another press
 *      does nothing.
 *   5. Undo, pressed before the answer or inside the window, puts the row
 *      back at once, and sends the reopen once the completion is answered,
 *      never before; its toast names the date the task is due on again
 *      (reopenedToast). A refused reopen says the server's words and shows
 *      the task completed again.
 *   6. However it ends (expired, undone, refused, its toast dismissed or
 *      let go for a newer one), once its row has left, the task stops
 *      being completed, the lists and the task are read again once, and
 *      the hold is released, exactly once, in that order, so that the last
 *      of several windows to close reads them once. A row gone stays off
 *      the screen until that read has ended, so that it never shows again
 *      on the way out. A repeating task's next occurrence, where that read
 *      holds it in a list, then opens out there, highlighted for
 *      ADVANCED_MS (Completions.arrive).
 *
 * The window lives here and in the toast store, the ring and the rows in
 * the completions store, not in a component, so leaving the screen does
 * not leave the gate held, nor a press unsent.
 */
export async function complete(
  qc: QueryClient,
  gate: RefetchGate,
  task: Task,
  how: CompleteHow = "press",
): Promise<void> {
  const store = completionsOf(qc);
  if (store.isRinging(task.id)) {
    if (how === "press") store.cancel(task.id);
    return;
  }
  if (!completable(qc, store, task)) return;
  const reduced = prefersReducedMotion();
  if (how !== "swipe" && !reduced) {
    if (!(await store.ring(task.id, RING_MS))) return;
    // Completed meanwhile, by a read that landed during the ring.
    if (!completable(qc, store, task)) return;
  }
  await send(qc, gate, store, task, reduced);
}

/**
 * Whether task has a completion to make: one at a time, and a completed
 * task has none, whether the caller's copy says so or the cache's newer
 * one does (a caller may hold the task as it was a moment before the
 * answer).
 */
function completable(qc: QueryClient, store: Completions, task: Task): boolean {
  if (task.completed_at !== null || store.isBusy(task.id)) return false;
  return (cachedTask(qc, task.id)?.completed_at ?? null) === null;
}

/** complete's steps 2 to 6, from the ring's end (or the press, without one) to the window's close. */
async function send(
  qc: QueryClient,
  gate: RefetchGate,
  store: Completions,
  task: Task,
  reduced: boolean,
): Promise<void> {
  // A change of the task from the panel still on its way, made before
  // now: the completion waits for it (sendInTurn, below).
  const waited = hasChangesWaiting(qc, task.id);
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

  // The row's way off the screen: settled once it has left, or is back.
  let left!: () => void;
  const hasLeft = new Promise<void>((resolve) => (left = resolve));
  /** Undo was pressed, or the completion failed: the row is back as it was. */
  let back = false;
  /** The completion stands, and its answer is a repeating task's next occurrence, open. */
  let next = false;
  let restore = () => {};

  /** At the rows' time to leave: a repeating task's row as a one-off's, never showing its next date where it was completed. */
  const leave = () => {
    if (!back) store.collapse(task.id, reduced, left);
  };
  /** Shows the task as it was before the press: an Undo, a refused completion. */
  const putBack = () => {
    back = true;
    restore();
    store.back(task.id);
    left();
  };

  try {
    void qc.cancelQueries({ queryKey: keys.taskLists, predicate: kept });
    void qc.cancelQueries({ queryKey: keys.task(task.id), predicate: kept });
    restore = markCompleting(qc, task);
    store.start(task.id, leave, reduced);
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
            putBack();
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
      // In the task's turn: after the panel's changes made before now are
      // answered. The occurrence named is then the server's copy's, as
      // their last answer left it, not the one the screen showed with them
      // on top (a due date edit on its way would name a date the server
      // does not hold yet, and be refused).
      done = await sendInTurn(qc, task.id, "task-complete", () =>
        actOnOccurrence(waited ? serverCopy(qc, task) : task, "completed"),
      );
    } catch (err) {
      undo.failed();
      putBack();
      // After a wait, the rows show the server's copy with the changes
      // still waiting on top, not the task as it was when pressed, whose
      // changes have been answered since.
      if (waited) putTaskInLists(qc, shownNow(qc, task));
      tell(describeFailure(err, "completed"), FAILED_MS, true);
      return;
    }
    store.answered(task.id);

    // A completed answer is shown everywhere, but where Undo has put the
    // row back. A repeating task's is its next occurrence, open: that is
    // its own key alone, the panel's; the lists keep the row as pressed,
    // gone from the screen or put back, until they are read again.
    if (done.completed_at !== null && !back) replaceTask(qc, done);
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
      next = done.completed_at === null;
      toast.dismiss(id);
      // A toast dismissed early: the row still leaves with the others
      // before the lists are read, which would take it away at once.
      await hasLeft;
      return;
    }

    try {
      const reopened = await api.reopenTask(task.id);
      replaceTask(qc, reopened);
      tell(reopenedToast(reopened, todayOf(qc)), REOPENED_MS, false);
    } catch (err) {
      // Still as the completion left it: a one-off's row shown so until the
      // lists are read; a repeating task's leaves again, at once, rather
      // than show its next date where it was completed.
      if (done.completed_at === null) {
        next = true;
        store.collapse(task.id, true, () => {});
      } else {
        putTaskInLists(qc, done);
      }
      tell(reopenFailure(err), UNDO_FAILED_MS, true);
    }
  } finally {
    store.end(task.id);
    stopPausing();
    gate.taskChanged(task.id);
    if (store.isGone(task.id)) {
      // Off the screen until the read the release runs has ended, and the
      // screens have been told of its answer, which no longer holds it, or
      // holds a repeating task's next occurrence, which arrives.
      const arrived = next;
      void gate
        .nextRead()
        .then(() =>
          notifyManager.schedule(() =>
            arrived ? store.arrive(task.id, ADVANCED_MS) : store.forget(task.id),
          ),
        );
    }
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
