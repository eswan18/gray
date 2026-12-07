import { useQueryClient } from "@tanstack/react-query";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type RefObject,
} from "react";
import { useMatch } from "react-router";

import { isApiError } from "@/api/errors";
import { useMe } from "@/api/hooks";
import { useRefetchGate } from "@/api/refetch-gate";
import type { Project, Task, TaskPatch, User } from "@/api/types.gen";
import { useComplete, useCompletionState } from "@/features/complete/use-complete";
import { forgetJustAdded } from "@/features/quick-add/just-added";
import { taskQuestion } from "@/features/manage/questions";
import { DueLayer } from "@/features/row-menu/due-layer";
import { useLiveTask } from "@/features/row-menu/live-task";
import { DesktopMenu } from "@/features/row-menu/menu-desktop";
import { PhoneSheet } from "@/features/row-menu/menu-phone";
import type { RowMenuStore, Session } from "@/features/row-menu/store";
import { rescheduledToast } from "@/features/task/action-words";
import { ConfirmDialog } from "@/features/task/confirm-dialog";
import { useLabelsChange, type Named } from "@/features/task/fields/labels-field";
import { useMoveTask } from "@/features/task/fields/project-field";
import { GONE_MESSAGE } from "@/features/task/open-task";
import { useTaskActionSends } from "@/features/task/task-actions";
import { useTaskPanelHost } from "@/features/task/task-host";
import { useGoToTask, useTaskClose } from "@/features/task/task-navigation";
import { useTaskEdit } from "@/features/task/use-task-edit";
import { focusBackToRow, rowFocusTarget, rowLeaving, rowsAroundTask } from "@/lib/focus-return";
import { useLayout } from "@/lib/use-layout";
import { toast } from "@/ui/toast-store";

/** What is open of a session: its menu (or the phone's sheet), the Due editor, the delete's question; or nothing. */
export type View = "menu" | "due" | "delete" | null;

/** What a choice in the menu opens or does once the menu has closed and let go of focus. */
type FollowUp =
  { kind: "open" } | { kind: "due" } | { kind: "delete" } | { kind: "move"; to: Project };

/** A box in the viewport: where a menu or the Due editor hangs from. */
export type Box = { left: number; top: number; width: number; height: number };

/** What the menu's items do, for the desktop's menu and the phone's sheet alike. */
export type RowActions = {
  /** The task as the menu shows it. */
  task: Task;
  me: User;
  /** Being completed, unanswered: only Open is offered. */
  completing: boolean;
  /** Completed, or being completed: no edits are offered. */
  done: boolean;
  skippable: boolean;
  reopenable: boolean;
  /** The project a move is on its way to, if one is. */
  moving: string | null;
  /** Each closes the menu after (the sheet's own choices too). */
  open(): void;
  complete(): void;
  reopen(): void;
  skip(): void;
  due(): void;
  priority(value: number): void;
  project(to: Project): void;
  remove(): void;
  /** Toggles a label, the menu staying open. */
  label(label: Named, on: boolean): void;
  /** "New label…" (the phone's sheet, from the panel's picker). */
  addLabel: ReturnType<typeof useLabelsChange>["addNew"];
  /** The server's refusal of the last label change, for beside the labels. */
  labelsRefused: string | undefined;
};

const isNotFound = (err: unknown) => isApiError(err) && err.kind === "not-found";

/** The box of el, in the viewport. */
function boxOf(el: Element): Box {
  const r = el.getBoundingClientRect();
  return { left: r.left, top: r.top, width: r.width, height: r.height };
}

/** Where a desktop menu hangs from: the pointer, or the row's ⋮ (or the row's end, without one). */
function menuAnchor(session: Session): Box {
  const { opener } = session;
  if (opener.kind === "point") return { left: opener.x, top: opener.y, width: 0, height: 0 };
  if (session.more?.isConnected) return boxOf(session.more);
  const row = boxOf(session.row);
  return { left: row.left + row.width, top: row.top, width: 0, height: row.height };
}

/** The task's row as it is now (it may have moved, or gone): its box, else the box it had. */
function rowBox(session: Session): Box {
  const row = document.getElementById(`row-${session.task.id}`) ?? session.row;
  return boxOf(row);
}

/**
 * One row menu, from its opening until it and everything it opened have
 * closed (web design 6, "Quick actions"): on desktop a menu (menu-desktop),
 * on a phone a sheet (menu-phone); then, by its choices, the Due editor
 * (due-layer), the delete's question, a move's question (useMoveTask's).
 * It holds the task's id, not its row: the task shown is the cache's
 * newest copy (useLiveTask), and every change goes through the same
 * machinery as the panel's (useTaskEdit, useTaskChange's turn, the
 * refetch gate, completion with Undo).
 *
 * Focus goes back, once everything has closed, to what had it when the
 * menu opened (the row's ⋮, its link), else the task's row wherever it now
 * is, else a row that was beside it, else main (focusBackToRow); not after
 * a click elsewhere, which put focus where it went, nor once a newer menu
 * has opened. A task found gone (a change answered not found) closes
 * everything, saying so; one gone from every list read since, as the menu
 * is open, closes it with a note.
 */
export function RowMenuSession({ session, store }: { session: Session; store: RowMenuStore }) {
  const me = useMe().data;
  const layout = useLayout();
  // Nothing to show without the user (the session gate has them), or once
  // the window has changed layout under the menu.
  const ends = me === undefined || layout !== session.layout;
  useEffect(() => {
    if (ends) store.end(session.key);
  }, [ends, store, session.key]);
  if (ends) return null;
  return <SessionBody session={session} store={store} me={me} />;
}

function SessionBody({ session, store, me }: { session: Session; store: RowMenuStore; me: User }) {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const host = useTaskPanelHost();
  const goToTask = useGoToTask();
  const closeTask = useTaskClose();
  const openTaskId = useMatch("/task/:id")?.params.id;
  const complete = useComplete();
  const { completing: shownCompleted, unanswered } = useCompletionState();
  const id = session.task.id;
  const phone = session.layout === "phone";

  // The newest copy the cache holds, else the last one seen.
  const live = useLiveTask(id);
  const [seen, setSeen] = useState<Task | null>(live ?? null);
  if (live !== undefined && live !== seen) setSeen(live);
  const task = live ?? seen ?? session.task;

  const [view, setView] = useState<View>("menu");
  // A choice waits for the menu to close and let go of focus.
  const followUp = useRef<FollowUp | null>(null);
  const [waiting, setWaiting] = useState(false);
  const [dueBox, setDueBox] = useState<Box | null>(null);
  const [menuBox] = useState(() => menuAnchor(session));
  const [around] = useState(() => rowsAroundTask(id));
  // The menu was left by a click or focus elsewhere: focus stays there.
  const outside = useRef(false);
  // That the task is gone, or has left the lists, is said once.
  const told = useRef(false);
  const [labelsRefused, setLabelsRefused] = useState<string>();

  const newer = useCallback(() => {
    const now = store.get();
    return now !== null && now.key !== session.key;
  }, [store, session.key]);
  const returnFocus = useCallback(() => {
    if (!newer()) focusBackToRow(id, session.returnTo, around);
  }, [newer, id, session.returnTo, around]);
  // For a question (ConfirmDialog), which gives focus back to a ref.
  const returnRef = useMemo<RefObject<HTMLElement | null>>(
    () => ({
      get current() {
        return newer() ? null : rowFocusTarget(id, session.returnTo, around);
      },
    }),
    [newer, id, session.returnTo, around],
  );

  const closeEverything = useCallback(() => {
    followUp.current = null;
    setWaiting(false);
    setView(null);
  }, []);

  /** A change answered not found: the task is gone. */
  const gone = useCallback(() => {
    if (told.current) return;
    told.current = true;
    toast.show({ title: GONE_MESSAGE });
    gate.invalidateLists();
    closeEverything();
  }, [gate, closeEverything]);

  // Gone from every list read since it opened (deleted or completed
  // elsewhere, say): the menu cannot say what it would act on.
  useEffect(() => {
    if (live !== undefined || seen === null || told.current) return;
    told.current = true;
    toast.show({ title: `“${seen.title}” is no longer in this list.` });
    closeEverything();
  }, [live, seen, closeEverything]);

  // The open menu's ⋮, pressed again.
  const closes = useSyncExternalStore(store.subscribe, store.closeRequests, store.closeRequests);
  const [seenCloses, setSeenCloses] = useState(closes);
  if (closes !== seenCloses) {
    setSeenCloses(closes);
    if (view === "menu") setView(null);
  }

  const edit = useTaskEdit(task);
  const { mutateAsync } = edit;
  /** A field's save in the Due editor: as the panel's (TaskView), the task found gone said once. */
  const save = useCallback(
    (patch: TaskPatch) =>
      mutateAsync(patch).catch((err: unknown) => {
        if (isNotFound(err)) gone();
        throw err;
      }),
    [mutateAsync, gone],
  );
  /** A refusal of a change made with no field on screen: the task found gone, said once, or a toast. */
  const refused = useCallback(
    (err: unknown) => {
      if (isNotFound(err)) gone();
      else host.report(err, "saved");
    },
    [gone, host],
  );
  /** A change made with no field on screen (Priority): a refusal is a toast. */
  const send = useCallback(
    (patch: TaskPatch) => {
      mutateAsync(patch).catch(refused);
    },
    [mutateAsync, refused],
  );
  /**
   * A quick date, as send; one that moved a repeating task onto a day some
   * months or years lack says that its repeat skips them, as the CLI warns
   * (rescheduledToast): the Due editor that would say so has closed.
   */
  const sendDate = useCallback(
    (patch: TaskPatch) => {
      mutateAsync(patch).then((saved) => {
        const said = rescheduledToast(saved);
        if (said) toast.show(said);
      }, refused);
    },
    [mutateAsync, refused],
  );

  const move = useMoveTask(task, session.layout, returnRef, gone);
  const labels = useLabelsChange(
    task,
    (message) => {
      setLabelsRefused(message);
      if (message !== undefined && !phone) {
        toast.show({ title: "Couldn't change the labels", description: message });
      }
    },
    gone,
  );
  const sends = useTaskActionSends(task, me, {
    readHistory: view === "menu",
    onNotFound: gone,
    onDeleted: () => {
      // Its going is this menu's own doing: no note.
      told.current = true;
      forgetJustAdded(qc, id);
      if (openTaskId === id) {
        rowLeaving(id);
        closeTask();
      }
    },
  });

  // Everything has closed: the session ends, and the row is no longer current.
  useEffect(() => {
    if (view === null && !waiting && !move.asking) store.end(session.key);
  }, [view, waiting, move.asking, store, session.key]);

  const plan = (f: FollowUp) => {
    followUp.current = f;
    setWaiting(true);
  };

  /**
   * The menu, or the sheet, has closed and let go of focus (its
   * onCloseAutoFocus): what was chosen goes on, or focus goes back.
   */
  const afterMenu = (e: Event) => {
    e.preventDefault();
    const f = followUp.current;
    followUp.current = null;
    setWaiting(false);
    if (newer()) return;
    switch (f?.kind) {
      case "open":
        // The panel, or the task's sheet, takes focus.
        goToTask(id);
        return;
      case "due":
        setDueBox(rowBox(session));
        setView("due");
        return;
      case "delete":
        setView("delete");
        return;
      case "move":
        if (!move.choose(f.to)) returnFocus();
        return;
      default:
        if (!outside.current) returnFocus();
    }
  };

  // Sent and not yet answered: Open alone. Answered, its Undo window still
  // open, the row shows it completed, and so does the menu, a repeating
  // task's whose next occurrence the cache already holds too.
  const completing = unanswered.has(id);
  const done = shownCompleted.has(id) || task.completed_at !== null;
  const closeMenu = () => setView((v) => (v === "menu" ? null : v));
  const actions: RowActions = {
    task,
    me,
    completing,
    done,
    skippable: sends.skippable,
    reopenable: sends.reopenable,
    moving: move.moving,
    open: () => {
      plan({ kind: "open" });
      closeMenu();
    },
    complete: () => {
      void complete(task);
      closeMenu();
    },
    reopen: () => {
      sends.onReopen();
      closeMenu();
    },
    skip: () => {
      sends.onSkip();
      closeMenu();
    },
    due: () => {
      plan({ kind: "due" });
      closeMenu();
    },
    priority: (value) => {
      if (value !== task.priority) send({ priority: value });
      closeMenu();
    },
    project: (to) => {
      if (to.id !== task.project_id) plan({ kind: "move", to });
      closeMenu();
    },
    remove: () => {
      plan({ kind: "delete" });
      closeMenu();
    },
    label: labels.toggle,
    addLabel: labels.addNew,
    labelsRefused,
  };
  const question = taskQuestion(task.title);

  return (
    <>
      {phone ? (
        <PhoneSheet
          open={view === "menu"}
          onClose={closeMenu}
          actions={actions}
          onCloseAutoFocus={afterMenu}
        />
      ) : (
        <DesktopMenu
          open={view === "menu"}
          onClose={closeMenu}
          actions={actions}
          anchor={menuBox}
          opener={session.opener}
          more={session.more}
          onCloseAutoFocus={afterMenu}
          onOutside={() => {
            outside.current = true;
          }}
        />
      )}
      <DueLayer
        open={view === "due"}
        onClose={() => setView((v) => (v === "due" ? null : v))}
        task={task}
        me={me}
        today={session.today}
        layout={session.layout}
        anchor={dueBox}
        save={save}
        send={sendDate}
        onCloseAutoFocus={(e) => {
          e.preventDefault();
          returnFocus();
        }}
      />
      <ConfirmDialog
        open={view === "delete"}
        onOpenChange={(open) => {
          if (!open) setView((v) => (v === "delete" ? null : v));
        }}
        title={question.title}
        description={question.description}
        confirmLabel={question.confirm}
        danger
        onConfirm={sends.onDelete}
        layout={session.layout}
        returnFocus={returnRef}
      />
      {move.confirm}
    </>
  );
}
