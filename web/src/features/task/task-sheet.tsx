import * as Dialog from "@radix-ui/react-dialog";
import {
  memo,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  type CSSProperties,
  type RefObject,
} from "react";

import { useSheetDrag } from "@/features/phone/use-sheet-drag";
import { useVisibleArea, type VisibleArea } from "@/features/phone/viewport";
import { leaveEscapeToTheTask } from "@/features/task/escape";
import {
  closeOnEscape,
  TaskLoading,
  TaskProblem,
  useOpenTask,
  usePanelFocus,
} from "@/features/task/open-task";
import { SheetBody, SheetFrameProvider, SheetHeader } from "@/features/task/sheet-frame";
import { TaskBoundary } from "@/features/task/task-boundary";
import { useTaskPanelHost } from "@/features/task/task-host";
import { TaskView } from "@/features/task/task-view";
import { cn } from "@/ui/cn";
import { scrim } from "@/ui/surface";

/**
 * The strip of the page left above the sheet, past the top's safe area
 * (the status bar of the app installed to the home screen): enough of the
 * page to see that the sheet lies over it, and a 44 px target, the
 * phone's, to tap to close it.
 */
export const SHEET_GAP = 44;

export type TaskSheetProps = {
  /** The task's whole id, from the address (/task/<id>). */
  taskId: string;
  /** Closes the sheet: the shell goes back in the app's history, or home when there is none (useTaskClose). */
  onClose(): void;
};

/**
 * The task on a phone (web design 6, "On a phone"): a sheet over the page it was
 * opened from, a modal dialog named by the task's title. It rises from the
 * bottom (not with reduced motion) and covers the screen but a strip at the
 * top, where the page behind shows, dimmed: a layer over the page, not a
 * page. Its header holds a grab handle, the task's actions and Close; the
 * task below it scrolls on its own (sheet-frame.tsx).
 *
 * It closes, each way through onClose and so the same way: by Close; a tap
 * on the dimmed page above it; Escape, unless something on top of the task
 * used the key (escape.ts); dragging its header down past a quarter of its
 * height, or flicking it down (use-sheet-drag.ts); and, the address being
 * the task's, by the browser's or the system's Back, which takes the
 * address back to the list, where the shell no longer shows the sheet.
 *
 * As a modal (Radix Dialog): focus moves into it, to the task's title once
 * it shows (usePanelFocus) and to the sheet itself until then; Tab stays
 * inside; the page behind is hidden from assistive technology, takes no
 * press and does not scroll (the shell makes it inert too); and when it
 * closes, focus goes back to the task's row (focus-return.ts). A dialog or
 * popover opened from it lies above it and closes alone. The toasts lie
 * above it too, in reach (ui/toast.tsx), and a press on one is the
 * toast's: Radix counts them a part of every dialog (a branch of its
 * layers), so it does not close the sheet.
 *
 * Its foot sits on the visual viewport's, as the add sheet's does: with the
 * on-screen keyboard up, the sheet is raised above it and shortened to
 * what shows, and the field being typed in is kept in sight.
 */
export function TaskSheet({ taskId, onClose }: TaskSheetProps) {
  const titleId = useId();
  const ref = useRef<HTMLDivElement>(null);
  const visible = useVisibleArea();
  const drag = useSheetDrag(onClose);
  useTypingInSight(ref, visible);

  const dragging = drag.offset > 0 && !drag.settling && !drag.leaving;
  const moved = drag.leaving ? "0 100%" : drag.offset > 0 ? `0 ${drag.offset}px` : undefined;
  const style: CSSProperties = {
    ...(visible
      ? {
          bottom: visible.bottom,
          height: `calc(${visible.height}px - ${SHEET_GAP}px - env(safe-area-inset-top))`,
        }
      : {}),
    ...(moved ? { translate: moved } : {}),
  };
  // The same while the sheet is dragged, so that the task in it is not
  // drawn again with every move of the finger: only the sheet moves.
  const raised = (visible?.bottom ?? 0) > 0;
  const frame = useMemo(() => ({ onClose, drag: drag.bind, raised }), [onClose, drag.bind, raised]);

  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay
          data-sheet-backdrop=""
          style={
            drag.leaving
              ? { opacity: 0 }
              : drag.offset > 0
                ? { opacity: 1 - drag.progress }
                : undefined
          }
          className={cn(
            scrim,
            "motion-safe:transition-opacity motion-safe:duration-200 motion-safe:starting:opacity-0",
            dragging && "transition-none",
          )}
        />
        <Dialog.Content
          ref={ref}
          // A phone's sheet: the toasts lie under its header (ui/toast.tsx),
          // whose band is this sheet's, the highest a sheet's header reaches.
          data-phone-sheet=""
          aria-labelledby={titleId}
          aria-describedby={undefined}
          // Focus goes to the title once the task shows (usePanelFocus);
          // until then to the sheet itself, not to its first button.
          onOpenAutoFocus={(e) => {
            e.preventDefault();
            ref.current?.focus();
          }}
          onEscapeKeyDown={leaveEscapeToTheTask}
          onKeyDown={closeOnEscape(onClose)}
          style={style}
          className={cn(
            "fixed inset-x-0 bottom-0 z-40 flex flex-col outline-none",
            // Where there is no visualViewport (the style above sizes it
            // where there is): the window's height less SHEET_GAP's 44 px.
            "h-[calc(100dvh-44px-env(safe-area-inset-top))]",
            "rounded-t-lg border-t border-line bg-raised text-fg",
            "shadow-[0_-4px_14px_rgba(0,0,0,0.12)]",
            "motion-safe:transition-transform motion-safe:duration-200 motion-safe:ease-out",
            "motion-safe:starting:translate-y-full",
            // With less motion, nothing of it transitions at all: index.css
            // makes every change of every property a 0.01 ms transition
            // then, and the sheet's new height, read as the keyboard comes
            // up (useTypingInSight), would be the old one.
            "motion-reduce:transition-none",
            dragging && "transition-none",
          )}
        >
          <SheetFrameProvider value={frame}>
            {/* Keyed by the task: another task opened in the sheet starts afresh. */}
            <TaskBoundary key={taskId} titleId={titleId} layout="phone" onClose={onClose}>
              <SheetTask taskId={taskId} titleId={titleId} container={ref} onClose={onClose} />
            </TaskBoundary>
          </SheetFrameProvider>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

const SheetTask = memo(function SheetTask({
  taskId,
  titleId,
  container,
  onClose,
}: TaskSheetProps & { titleId: string; container: RefObject<HTMLElement | null> }) {
  const { actions: Actions } = useTaskPanelHost();
  const { task, me, gone, failure, retry } = useOpenTask(taskId, onClose);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const ready = task !== undefined && me !== undefined;
  usePanelFocus(container, headingRef, taskId, ready || failure !== null);

  return (
    <>
      <SheetHeader>
        {ready && Actions && <Actions task={task} me={me} layout="phone" place="header" />}
      </SheetHeader>
      <SheetBody>
        {ready ? (
          <TaskView
            task={task}
            me={me}
            layout="phone"
            titleId={titleId}
            headingRef={headingRef}
            onGone={gone}
          />
        ) : failure !== null ? (
          <TaskProblem
            titleId={titleId}
            headingRef={headingRef}
            failure={failure}
            layout="phone"
            onRetry={retry}
            heading="h1"
          />
        ) : (
          <TaskLoading titleId={titleId} />
        )}
      </SheetBody>
    </>
  );
});

/** What takes typing: a field the on-screen keyboard comes up for. */
const TYPED = "input, textarea, select, [contenteditable='true']";

/**
 * Keeps the field being typed in within sight as the visible area changes:
 * the on-screen keyboard coming up shortens the sheet from below, which
 * would leave a field low in it, the comment box most of all, under its
 * new foot. With it, what sends it, where it fits: the field's form (a
 * date's Save), or the controls beside it (the comment's Add comment). The
 * sheet's body is scrolled, never the page behind it.
 */
function useTypingInSight(sheet: RefObject<HTMLElement | null>, visible: VisibleArea | null) {
  const height = visible?.height;
  const bottom = visible?.bottom;
  useLayoutEffect(() => {
    const el = document.activeElement;
    if (!(el instanceof HTMLElement) || !el.matches(TYPED) || !sheet.current?.contains(el)) return;
    const body = el.closest<HTMLElement>("[data-sheet-body]");
    if (!body) return;
    const margin = 12;
    const room = body.getBoundingClientRect();
    const group = el.closest("form") ?? el.parentElement;
    const whole = group?.getBoundingClientRect();
    const shown =
      group && whole && body.contains(group) && whole.height <= room.height - 2 * margin
        ? whole
        : el.getBoundingClientRect();
    if (shown.bottom > room.bottom - margin) {
      body.scrollTop += shown.bottom - (room.bottom - margin);
    } else if (shown.top < room.top + margin) {
      body.scrollTop -= room.top + margin - shown.top;
    }
  }, [height, bottom, sheet]);
}
